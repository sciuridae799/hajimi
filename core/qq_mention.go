package core

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var mentionNumber = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
var selectedMember = regexp.MustCompile(`^\[at:([1-9][0-9]{0,17})\]$`)

// 只接受直接命令或经复核的单一目标，群号和成员身份由 QQ 事件确定。
func (q *QQ) mentionMember(ctx context.Context, p *part, name string) string {
	if !q.cfg.Interactions.Mentions || !p.IsGroup || !p.AtBot || p.proactive || !q.allowedGroup(p.GroupID) || len(q.cfg.OwnerQQ) != 1 || p.UserID != q.cfg.OwnerQQ[0] {
		return "仅管理员可在已开启的群里点名。"
	}
	const usage = "请指定一位群友的 QQ 号、昵称或群名片。"
	if p.MessageID == 0 || p.HasMedia || len(p.Refs) > 0 || p.Card.URL != "" || strings.ContainsAny(name, "\r\n") {
		return usage
	}
	name = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(name, "@"), "＠"))
	if m := selectedMember.FindStringSubmatch(name); m != nil {
		name = m[1]
	}
	if strings.ContainsAny(name, "@＠[]，,、") {
		return usage
	}
	switch strings.ToLower(name) {
	case "", "0", "全体", "全体成员", "所有人", "大家", "all", "everyone":
		return usage
	case "我", "我一下":
		name = fmt.Sprint(p.UserID)
	}
	key := p.key()
	if _, used := q.directory.LoadOrStore(key, true); used {
		return ""
	}
	time.AfterFunc(5*time.Minute, func() { q.directory.Delete(key) })
	res, ok := requestAPI(ctx, p.Lookup, "get_group_member_list", object{"group_id": p.GroupID, "no_cache": true})
	rows, valid := res.([]any)
	if !ok || !valid {
		return "没能读取群成员。"
	}
	remaining := name == "另一个人"
	target, reason := matchOneMember(rows, p, name, remaining)
	if reason != "" {
		return reason
	}
	if target == 0 || !q.chat.sessions.authorize(&Incoming{Channel: "qq", GroupID: p.GroupID, IsGroup: true, UserID: target}) {
		return "没找到可点名的群友。"
	}
	q.mu.Lock()
	recalled := !q.recalled[key].IsZero()
	q.mu.Unlock()
	if recalled || ctx.Err() != nil || !q.allowedGroup(p.GroupID) || !q.chat.sessions.authorize(&p.Incoming) {
		return ""
	}
	result, ok := requestAPI(ctx, p.Lookup, "send_group_msg", object{"group_id": p.GroupID, "message": []object{{"type": "at", "data": object{"qq": fmt.Sprint(target)}}}})
	if !ok || number(field(dict(result), "message_id")) == 0 {
		return "QQ 未确认点名结果。"
	}
	return ""
}

const unclearMember = "请说具体的群名片或 QQ 号。"

func matchOneMember(rows []any, p *part, name string, remaining bool) (int64, string) {
	byNumber := mentionNumber.MatchString(name)
	var foundMe, foundOwner bool
	var target int64
	for _, v := range rows {
		row := dict(v)
		id := number(field(row, "user_id"))
		if g := number(field(row, "group_id")); id <= 0 || g != 0 && g != p.GroupID {
			if remaining {
				return 0, unclearMember
			}
			continue
		}
		if remaining {
			if id == p.SelfID {
				foundMe = true
				continue
			}
			if id == p.UserID {
				foundOwner = true
				continue
			}
			if target != 0 && target != id {
				return 0, unclearMember
			}
			target = id
			continue
		}
		if id == p.SelfID {
			continue
		}
		if byNumber && fmt.Sprint(id) != name || !byNumber && strings.TrimSpace(field(row, "card")) != name && strings.TrimSpace(field(row, "nickname")) != name {
			continue
		}
		if target != 0 && target != id {
			return 0, "有重名，请用 QQ 号。"
		}
		target = id
	}
	if remaining && (!foundMe || !foundOwner || target == 0) {
		return 0, unclearMember
	}
	return target, ""
}
