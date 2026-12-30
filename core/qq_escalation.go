package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type escalation struct {
	ID, Created, Topic, Body, Status string
	User, Group, Message             int64
	History                          []escalationChange
}

type escalationChange struct {
	When, Status, Note string
	Admin              int64
}

func escalationText(s string, limit int) string {
	s = actionTag.ReplaceAllString(s, "")
	s = strings.NewReplacer("[[split]]", "", "[[noreply]]", "", "\x00", "").Replace(s)
	return clip(strings.Join(strings.Fields(s), " "), limit)
}

func escalationKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func bigramDice(a, b string) float64 {
	pairs := func(s string) map[string]bool {
		set := map[string]bool{}
		r := []rune(s)
		for i := 1; i < len(r); i++ {
			set[string(r[i-1:i+1])] = true
		}
		return set
	}
	x, y := pairs(a), pairs(b)
	if len(x) == 0 || len(y) == 0 {
		return 0
	}
	hits := 0
	for k := range x {
		if y[k] {
			hits++
		}
	}
	return 2 * float64(hits) / float64(len(x)+len(y))
}

// qqscope 的二元组相似度阈值。限定同一提出人和会话，避免通过重复提示推断别人的私聊。
func (e escalation) duplicate(next escalation) bool {
	if e.User != next.User || e.Group != next.Group || e.Status == "已撤回" {
		return false
	}
	a, b := escalationKey(e.Topic), escalationKey(next.Topic)
	if a == b || min(utf8.RuneCountInString(a), utf8.RuneCountInString(b)) >= 4 && (strings.Contains(a, b) || strings.Contains(b, a)) || bigramDice(a, b) >= 0.60 {
		return true
	}
	body := escalationKey(next.Body)
	return utf8.RuneCountInString(body) >= 10 && bigramDice(escalationKey(e.Body), body) >= 0.68
}

func (q *QQ) escalate(ctx context.Context, p *part, arg string) string {
	q.escalationMu.Lock()
	reply, notice := q.updateEscalation(p, arg)
	q.escalationMu.Unlock()
	if notice != "" && q.cfg.Features.Outbound && len(q.cfg.OwnerQQ) > 0 && !q.cfg.privateOwner(p.Incoming) && ctx.Err() == nil && q.chat.sessions.authorize(&p.Incoming) {
		return reply + dispatchText(ctx, p.Lookup, 0, q.cfg.OwnerQQ[0], notice)
	}
	if notice != "" {
		return reply + "仅本地存档，未发送私信。"
	}
	return reply
}

func (q *QQ) updateEscalation(p *part, arg string) (string, string) {
	path := filepath.Join(filepath.Dir(q.cfg.StatePath), "escalations.json")
	var records []escalation
	raw, err := os.ReadFile(path)
	if !os.IsNotExist(err) && (err != nil || json.Unmarshal(raw, &records) != nil) {
		return "需求档案读取失败，未改动原记录。", ""
	}
	now := time.Now().UTC().Add(8 * time.Hour)
	stamp := now.Format("2006-01-02 15:04")
	owner := q.cfg.privateOwner(p.Incoming)
	op, rest := splitWord(strings.TrimSpace(arg))
	switch op {
	case "":
		return "发 /a 转交 需求描述 登记，或发 /a 转交 列表 查看进度。", ""
	case "列表":
		var lines []string
		for i := len(records) - 1; i >= 0 && len(lines) < 30; i-- {
			e := records[i]
			if !owner && (e.User != p.UserID || e.Group != p.GroupID) {
				continue
			}
			lines = append(lines, fmt.Sprintf("%s %s %s", e.ID, e.Status, e.Topic))
		}
		if len(lines) == 0 {
			return "暂无需求记录。", ""
		}
		return strings.Join(lines, "\n"), ""
	case "查看", "处理":
		if !owner {
			return "请由管理员在私聊中使用。", ""
		}
		id, change := splitWord(rest)
		idx := slices.IndexFunc(records, func(e escalation) bool { return strings.EqualFold(e.ID, id) })
		if idx < 0 {
			return "未找到需求编号。", ""
		}
		e := &records[idx]
		if op == "查看" {
			scope := "私聊"
			if e.Group != 0 {
				scope = fmt.Sprintf("群 %d", e.Group)
			}
			lines := []string{fmt.Sprintf("%s %s %s\n%s 用户 %d 消息 #%d\n%s", e.ID, e.Status, e.Created, scope, e.User, e.Message, e.Body)}
			for _, h := range e.History[max(0, len(e.History)-20):] {
				lines = append(lines, fmt.Sprintf("%s 管理员 %d %s %s", h.When, h.Admin, h.Status, h.Note))
			}
			return strings.Join(lines, "\n"), ""
		}
		status, note := splitWord(change)
		if !slices.Contains([]string{"待处理", "处理中", "已完成", "已拒绝", "已撤回"}, status) {
			return "格式为 /a 转交 处理 编号 状态 备注。状态可用待处理、处理中、已完成、已拒绝、已撤回。", ""
		}
		e.Status = status
		e.History = append(e.History, escalationChange{stamp, status, escalationText(note, 240), p.UserID})
		if saveJSON(path, records) != nil {
			return "处理记录未保存。", ""
		}
		return e.ID + " " + e.Status + "。已记录，未通知提出人。", ""
	}
	body := escalationText(arg, 1200)
	topic, _, _ := strings.Cut(body, "：")
	e := escalation{Created: stamp, Topic: clip(topic, 60), Body: body, Status: "待处理", User: p.UserID, Group: p.GroupID, Message: p.MessageID}
	if escalationKey(e.Topic) == "" {
		return "请写上具体需求。", ""
	}
	prefix := "ESC-" + now.Format("20060102") + "-"
	n := 1
	for i := len(records) - 1; i >= 0; i-- {
		old := records[i]
		if old.duplicate(e) {
			return fmt.Sprintf("这项需求已登记，%s %s。", old.ID, old.Status), ""
		}
		if strings.HasPrefix(old.ID, prefix) {
			n++
		}
	}
	e.ID = fmt.Sprintf("%s%03d", prefix, n)
	if saveJSON(path, append(records, e)) != nil {
		return "需求未保存。", ""
	}
	return "已登记 " + e.ID + "。", fmt.Sprintf("%s 来自 %d 的留言\n%s", e.ID, e.User, e.Body)
}
