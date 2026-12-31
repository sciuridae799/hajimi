package core

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var mentionNumber = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
var selectedMember = regexp.MustCompile(`^\[at:([1-9][0-9]{0,17})\]$`)

// 只接受直接命令或经复核的单一目标，群号和成员身份由 QQ 事件确定。
func (q *QQ) mentionMember(ctx context.Context, p *part, name string) string {
	return q.memberAction(ctx, p, name, true, false)
}

func (q *QQ) memberAction(ctx context.Context, p *part, name string, at, poke bool) string {
	if !at && !poke || at && !q.cfg.Interactions.Mentions || poke && !q.cfg.Interactions.Poke || !p.IsGroup || !p.AtBot || p.proactive || !q.allowedGroup(p.GroupID) || len(q.cfg.OwnerQQ) != 1 || p.UserID != q.cfg.OwnerQQ[0] {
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
	if target == 0 || target == p.SelfID || !q.chat.sessions.authorize(&Incoming{Channel: "qq", GroupID: p.GroupID, IsGroup: true, UserID: target}) {
		return "没找到可点名的群友。"
	}
	// 合并消息中只撤回一条时，整轮上下文仍可能有效。每个动作前都核对原消息。
	recalled := func() bool {
		q.mu.Lock()
		defer q.mu.Unlock()
		return !q.recalled[key].IsZero()
	}
	if recalled() || ctx.Err() != nil || !q.allowedGroup(p.GroupID) || !q.chat.sessions.authorize(&p.Incoming) {
		return ""
	}
	if at {
		result, ok := requestAPI(ctx, p.Lookup, "send_group_msg", object{"group_id": p.GroupID, "message": []object{{"type": "at", "data": object{"qq": fmt.Sprint(target)}}}})
		if !ok || number(field(dict(result), "message_id")) == 0 {
			return "QQ 未确认点名结果。"
		}
	}
	if poke {
		if recalled() {
			return ""
		}
		if ctx.Err() != nil || !q.allowedGroup(p.GroupID) || !q.chat.sessions.authorize(&p.Incoming) || !q.chat.sessions.authorize(&Incoming{Channel: "qq", IsGroup: true, GroupID: p.GroupID, UserID: target}) {
			return "戳一戳已取消。"
		}
		if _, ok := requestAPI(ctx, p.Lookup, "group_poke", object{"group_id": p.GroupID, "user_id": target}); !ok {
			if at {
				return "已经点名，QQ 未确认戳一戳。"
			}
			return "QQ 未确认戳一戳。"
		}
	}
	return ""
}

// 只折叠名称中的空白和分隔符。纯数字仍须完整匹配 QQ 号。
func memberLabel(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.In(r, unicode.Pd) || r == '_' {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

const unclearMember = "请说具体的群名片或 QQ 号。"

func matchOneMember(rows []any, p *part, name string, remaining bool) (int64, string) {
	byNumber := mentionNumber.MatchString(name)
	var foundMe, foundOwner bool
	var target int64
	best, ambiguous := 0, false
	label := memberLabel(name)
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
		score := 0
		if byNumber {
			if fmt.Sprint(id) == name {
				score = 3
			}
		} else if label != "" {
			for _, key := range []string{"card", "nickname"} {
				v := strings.TrimSpace(field(row, key))
				switch {
				case v == name:
					score = 3
				case memberLabel(v) == label:
					score = max(score, 2)
				case utf8.RuneCountInString(label) >= 2 && strings.Contains(memberLabel(v), label):
					score = max(score, 1)
				}
			}
		}
		if score > best {
			best, target, ambiguous = score, id, false
		} else if score > 0 && score == best && target != id {
			ambiguous = true
		}

	}
	if ambiguous {
		return 0, "匹配到多位群友，请给完整群名片或 QQ 号。"
	}
	if remaining && (!foundMe || !foundOwner || target == 0) {
		return 0, unclearMember
	}
	return target, ""
}
