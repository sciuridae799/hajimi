package core

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

type directoryFilter struct {
	export                  *directoryExport
	query, sender, operator string
	since, until            int64
	limit, offset           int
	asc                     bool
}

func parseDirectoryFilter(cmd, input string) (directoryFilter, string) {
	f := directoryFilter{limit: 30}
	invalid := "用 /a QQ 成员 群号 -q 关键词，支持昵称、群名片、头衔和 QQ 号。"
	if cmd == "公告" || cmd == "活跃" || cmd == "荣誉" {
		invalid = "用 /a QQ " + cmd + " 群号 [关键词] --limit 10 --offset 0"
	}
	if cmd == "精华" {
		invalid = "用 /a QQ 精华 群号 -q 关键词 --since 7d --limit 10 --order desc。发言人和设置人请写 QQ 号。"
	}
	var terms []string
	now := time.Now().In(qqZone)
	for input != "" {
		k, rest := splitWord(input)
		input = rest
		switch k {
		case "--":
			terms = append(terms, input)
			input = ""
		case "--query", "-q", "关键词":
			v, rest := splitWord(input)
			if v == "" {
				return f, invalid
			}
			input = rest
			terms = append(terms, v)
		case "--sender", "发言人", "--operator", "设置人", "--since", "起始", "--until", "截止", "--limit", "条数", "--offset", "跳过", "--order", "排序":
			if cmd == "成员" {
				return f, invalid
			}
			v, rest := splitWord(input)
			input = rest
			switch k {
			case "--sender", "发言人", "--operator", "设置人":
				if cmd != "精华" {
					return f, invalid
				}
				id, err := strconv.ParseInt(v, 10, 64)
				if err != nil || id <= 0 {
					return f, invalid
				}
				if k == "--sender" || k == "发言人" {
					f.sender = fmt.Sprint(id)
				} else {
					f.operator = fmt.Sprint(id)
				}
			case "--since", "起始", "--until", "截止":
				if cmd != "精华" {
					return f, invalid
				}
				v = strings.Trim(v, "\"'")
				if clock, rest := splitWord(input); len(v) == 10 && len(clock) >= 5 && clock[2] == ':' {
					v, input = v+"T"+strings.Trim(clock, "\"'"), rest
				}
				t, ok := historyTime(v, now)
				if !ok {
					return f, invalid
				}
				if k == "--until" || k == "截止" {
					f.until = t
				} else {
					f.since = t
				}
			case "--limit", "条数", "--offset", "跳过":
				n, err := strconv.Atoi(v)
				if err != nil {
					return f, invalid
				}
				if k == "--limit" || k == "条数" {
					f.limit = max(1, min(n, 100))
				} else {
					f.offset = max(0, n)
				}
			case "--order", "排序":
				if cmd == "荣誉" {
					return f, invalid
				}
				switch v {
				case "asc", "正序":
					f.asc = true
				case "desc", "倒序":
					f.asc = false
				default:
					return f, invalid
				}
			}
		default:
			if strings.HasPrefix(k, "--") {
				return f, invalid
			}
			terms = append(terms, k)
		}
	}
	if f.until > 0 && f.since > f.until {
		return f, invalid
	}
	f.query = strings.ToLower(strings.Trim(strings.Join(terms, " "), "\"'"))
	return f, ""
}

func (f directoryFilter) matches(values ...string) bool {
	for _, s := range values {
		if strings.Contains(strings.ToLower(s), f.query) {
			return true
		}
	}
	return false
}

func (q *QQ) members(rows []any, gid int64, f directoryFilter, viewer Incoming) string {
	memberView := viewer.IsGroup && !slices.Contains(q.cfg.Live().OwnerQQ, viewer.UserID)
	var lines []string
	var self, sender string
	for _, row := range rows {
		m := dict(row)
		if g := number(field(m, "group_id")); g != 0 && g != gid {
			continue
		}
		id, nick, card, title := field(m, "user_id"), field(m, "nickname"), field(m, "card"), field(m, "title")
		if id == "" || !f.matches(id, nick, card, title) {
			continue
		}
		f.export.pick(m, "user_id", "nickname", "card", "title", "role", "group_id", "join_time", "last_sent_time", "level")
		uid := number(id)
		q.rememberName("user", uid, nick)
		line := strings.TrimSpace(id + " " + nick)
		if memberView {
			line = nick
		}
		if card != "" {
			line += "　群名片 " + card
		}
		if title != "" {
			line += "　头衔 " + title
		}
		if role := map[string]string{"owner": "群主", "admin": "管理员", "member": "群成员"}[field(m, "role")]; role != "" {
			line += "　" + role
		}
		switch {
		case uid > 0 && uid == viewer.selfID:
			self = "【机器人本人】" + line
		case uid > 0 && uid == viewer.UserID:
			sender = "【提问者】" + line
		default:
			lines = append(lines, line)
		}
	}
	if f.export != nil {
		return f.export.render()
	}
	// 大群的工具结果会按字数截断，先放身份和总数。
	if sender != "" {
		lines = append([]string{sender}, lines...)
	}
	if self != "" {
		lines = append([]string{self}, lines...)
	}
	if len(lines) == 0 {
		return "没有匹配的群成员。"
	}
	if f.query == "" && self != "" && sender != "" {
		return fmt.Sprintf("群内共 %d 人（含机器人本人和提问者，另有 %d 人）\n%s", len(lines), len(lines)-2, strings.Join(lines, "\n"))
	}
	if memberView {
		return fmt.Sprintf("本群匹配 %d 人\n%s", len(lines), strings.Join(lines, "\n"))
	}
	return strings.Join(lines, "\n")
}

func essenceTime(ts int64) string {
	if ts <= 0 {
		return "--"
	}
	return time.Unix(ts, 0).In(qqZone).Format("2006-01-02 15:04")
}

func (f directoryFilter) essence(rows []any, gid int64, record ...func(int64)) string {
	// qq.py 用发送时间筛选，缺失时才取加精时间。截止时刻包含在内。
	type item struct {
		data object
		ts   int64
		text string
	}
	var matches []item
	for _, row := range rows {
		m := dict(row)
		if g := number(field(m, "group_id")); g != 0 && g != gid {
			continue
		}
		sender, operator := field(m, "sender_id"), field(m, "operator_id")
		ts := number(field(m, "sender_time"))
		if ts == 0 {
			ts = number(field(m, "operator_time"))
		}
		if f.sender != "" && f.sender != sender || f.operator != "" && f.operator != operator || ts < f.since || f.until > 0 && ts > f.until {
			continue
		}
		text := messageText(m)
		if f.matches(text, sender, operator, field(m, "sender_nick"), field(m, "operator_nick"), field(m, "message_id")) {
			matches = append(matches, item{m, ts, text})
		}
	}
	if f.export != nil && (len(matches) == 0 || f.offset >= len(matches)) {
		return f.export.render()
	}
	if len(matches) == 0 {
		return "没有匹配的精华消息。"
	}
	if f.offset >= len(matches) {
		return fmt.Sprintf("精华消息命中 %d 条，请减小 --offset。", len(matches))
	}
	slices.SortStableFunc(matches, func(a, b item) int {
		if f.asc {
			return cmp.Compare(a.ts, b.ts)
		}
		return cmp.Compare(b.ts, a.ts)
	})
	end := f.offset + min(len(matches)-f.offset, f.limit)
	header := fmt.Sprintf("精华消息命中 %d 条，显示第 %d 至 %d 条。", len(matches), f.offset+1, end)
	if end < len(matches) {
		header += fmt.Sprintf("下一页用 --offset %d。", end)
	}
	if f.export != nil {
		f.export.limit = f.limit
		end = len(matches)
	}
	lines := []string{header}
	for _, hit := range matches[f.offset:end] {
		m := hit.data
		if f.export != nil {
			f.export.add(object{"message_id": field(m, "message_id"), "sender_id": field(m, "sender_id"), "operator_id": field(m, "operator_id"), "time": hit.ts, "sender_nick": publicShareHistory(field(m, "sender_nick")), "operator_nick": publicShareHistory(field(m, "operator_nick")), "sender_time": field(m, "sender_time"), "operator_time": field(m, "operator_time"), "text": publicShareHistory(hit.text), "message": archivedSegments(m)})
			continue
		}
		id := field(m, "message_id")
		if len(record) > 0 && record[0] != nil && number(id) != 0 {
			record[0](number(id))
		}
		line := fmt.Sprintf("%s #%s %s(%s)　设置人 %s(%s) %s\n%s", essenceTime(number(field(m, "sender_time"))), id, field(m, "sender_nick"), field(m, "sender_id"), field(m, "operator_nick"), field(m, "operator_id"), essenceTime(number(field(m, "operator_time"))), strings.ReplaceAll(hit.text, "\n", " ↵ "))
		lines = append(lines, line)
	}
	if f.export != nil {
		return f.export.render()
	}
	return strings.Join(lines, "\n")
}
