package core

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var qqZone = time.FixedZone("CST", 8*3600)

type historyQuery struct {
	record                              func(int64)
	sender, before, after, resumeBefore string
	since, until                        int64
	pattern                             *regexp.Regexp
	limit, around, pages, depth         int
	cache, refresh, descending          bool
	export, partial, more               bool
	only, expandReply, expandForward    bool
	term                                string
}

func historyTime(s string, now time.Time) (int64, bool) {
	switch strings.ToLower(s) {
	case "today", "今天", "yesterday", "昨天":
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		if s == "昨天" || strings.EqualFold(s, "yesterday") {
			day = day.AddDate(0, 0, -1)
		}
		return day.Unix(), true
	}
	if len(s) >= 9 && len(s) <= 11 && number(s) > 0 {
		return number(s), true
	}
	if strings.HasSuffix(s, "w") || strings.HasSuffix(s, "周") {
		weeks := number(strings.TrimSuffix(strings.TrimSuffix(s, "w"), "周"))
		if weeks <= 0 || weeks > 521 {
			return 0, false
		}
		return now.AddDate(0, 0, -7*int(weeks)).Unix(), true
	}
	if strings.HasSuffix(s, "d") {
		s = strings.TrimSuffix(s, "d") + "天"
	}
	if strings.HasSuffix(s, "天") {
		n := number(strings.TrimSuffix(s, "天"))
		if n <= 0 || n > 3650 {
			return 0, false
		}
		return now.AddDate(0, 0, -int(n)).Unix(), true
	}
	if d, e := time.ParseDuration(s); e == nil && d > 0 {
		return now.Add(-d).Unix(), true
	}
	if t, e := time.Parse(time.RFC3339, s); e == nil {
		return t.Unix(), true
	}
	if t, e := time.ParseInLocation("2006-01-02T15:04:05", s, qqZone); e == nil {
		return t.Unix(), true
	}
	if t, e := time.ParseInLocation("2006-01-02T15:04", s, qqZone); e == nil {
		return t.Unix(), true
	}
	t, e := time.ParseInLocation("2006-01-02", s, qqZone)
	return t.Unix(), e == nil
}

// 中文选项和 qqscope 参数都可用。时间范围采用左闭右开，消息编号是游标，不能按数字大小排序。
func parseHistory(cmd, filter string) (historyQuery, string) {
	h := historyQuery{limit: 50, cache: cmd == "搜索", export: cmd == "导出"}
	if cmd == "同步" {
		h.limit = 5000
	}
	var words []string
	var regex, explicitQuery bool
	now := time.Now().In(qqZone)
	const invalid = "查询参数有误。示例 /a QQ 搜索 私聊 关键词 --since 7d --context 1 --limit 10"
	for filter != "" {
		var k, v string
		k, filter = splitWord(filter)
		switch k {
		case "--json":
			if cmd != "历史" && cmd != "搜索" && cmd != "导出" {
				return h, invalid
			}
			h.export = true
		case "--":
			explicitQuery = true
			words = append(words, filter)
			filter = ""
		case "--query", "-q":
			explicitQuery = true
			v, filter = splitWord(filter)
			if v == "" {
				return h, invalid
			}
			words = append(words, v)
		case "--regex", "正则":
			regex = true
		case "--sync", "--refresh", "刷新":
			h.refresh = true
			h.cache = false
		case "--expand-reply", "展开引用":
			h.expandReply = true
		case "--expand-forward", "展开转发":
			h.expandForward = true
		case "--depth", "深度":
			v, filter = splitWord(filter)
			if h.depth = int(number(v)); h.depth < 1 || h.depth > 3 {
				return h, "转发深度请填 1 到 3。"
			}
			h.expandForward = true
		case "--cache-only", "仅缓存":
			h.cache, h.only = true, true
		case "--sender", "发言人", "--since", "最近", "起始", "--until", "截止", "--limit", "条数", "--context", "上下文", "--max-pages", "页数", "--order", "排序", "--before", "早于", "--after", "晚于":
			v, filter = splitWord(filter)
			n, e := strconv.Atoi(v)
			switch k {
			case "--sender", "发言人":
				if v == "" || e == nil && n <= 0 {
					return h, invalid
				}
				h.sender = v
			case "--before", "早于":
				if (e != nil || n == 0) && !isNoticeID(v) {
					return h, invalid
				}
				h.before = v
				if isNoticeID(v) {
					h.only, h.cache = true, true
				}
			case "--after", "晚于":
				if (e != nil || n == 0) && !isNoticeID(v) {
					return h, invalid
				}
				h.after = v
				if isNoticeID(v) {
					h.only, h.cache = true, true
				}
			case "--order", "排序":
				switch v {
				case "asc", "正序":
				case "desc", "倒序":
					h.descending = true
				default:
					return h, invalid
				}
			case "--since", "起始", "最近", "--until", "截止":
				if clock, rest := splitWord(filter); len(v) == 10 && (len(clock) == 5 || len(clock) == 8) && clock[2] == ':' {
					v, filter = v+"T"+clock, rest
				}
				t, ok := historyTime(v, now)
				if !ok {
					return h, invalid
				}
				if k == "--until" || k == "截止" {
					h.until = t
				} else {
					h.since = t
				}
			case "--context", "上下文":
				if e != nil || n < 0 || n > 5 {
					return h, invalid
				}
				h.around = n
			case "--max-pages", "页数":
				if e != nil || n < 1 || n > 100 {
					return h, invalid
				}
				h.pages = n
			default:
				if e != nil || n <= 0 || n > 5000 || cmd != "同步" && n > 200 {
					return h, invalid
				}
				h.limit = n
			}
		default:
			if strings.HasPrefix(k, "--") {
				return h, invalid
			}
			words = append(words, k)
		}
	}
	if h.only && (h.refresh || cmd == "同步") || h.since != 0 && h.until != 0 && h.until <= h.since {
		return h, invalid
	}
	if !explicitQuery && cmd != "搜索" && len(words) == 1 && (number(words[0]) != 0 || isNoticeID(words[0])) {
		if isNoticeID(words[0]) {
			h.only, h.cache = true, true
		}
		h.before = words[0]
		words = nil
	}
	if cmd == "搜索" && len(words) == 0 && h.sender == "" {
		return h, "请提供搜索词或发言人。"
	}
	if len(words) > 0 {
		expr := strings.Join(words, " ")
		if !regex {
			if len([]rune(expr)) >= 3 && h.around == 0 && h.before == "" && h.after == "" {
				h.term = expr
			}
			expr = regexp.QuoteMeta(expr)
		}
		re, e := regexp.Compile("(?i)" + expr)
		if e != nil {
			return h, "正则表达式无效。"
		}
		h.pattern = re
	}
	if h.pages == 0 {
		// 同步时最新页可能全部重叠，OneBot 也可能在下一页重复游标消息。
		h.pages = min(100, 3+(h.limit-1)/49)
		if cmd != "同步" {
			h.pages = 10
		}
	}
	return h, ""
}

func (h historyQuery) excerpt(text string) string {
	text = publicShareHistory(text)
	if h.pattern != nil {
		if at := h.pattern.FindStringIndex(text); at != nil {
			left := []rune(text[:at[0]])
			if len(left) > 70 {
				return "…" + clip(string(left[len(left)-70:])+text[at[0]:], 159)
			}
		}
	}
	return clip(text, 160)
}

func (h historyQuery) matches(r historyRow) bool {
	return r.Time >= h.since && (h.until == 0 || r.Time < h.until) &&
		(h.sender == "" || h.sender == r.Sender || number(h.sender) == 0 && strings.Contains(strings.ToLower(r.Name), strings.ToLower(h.sender))) &&
		(h.pattern == nil || h.pattern.MatchString(r.Text+" "+r.Sender) || r.Name != "" && h.pattern.MatchString(r.Name))
}

func (h historyQuery) render(rows []historyRow) string {
	if h.after != "" {
		i := slices.IndexFunc(rows, func(r historyRow) bool { return r.ID == h.after })
		if i < 0 {
			return "未找到起点消息，请先同步该时间段。"
		}
		rows = rows[i+1:]
	}
	if h.before != "" {
		i := slices.IndexFunc(rows, func(r historyRow) bool { return r.ID == h.before })
		if i >= 0 {
			rows = rows[:i]
		} else if h.cache {
			return "缓存未包含该消息编号。"
		}
	}
	rows = slices.DeleteFunc(rows, func(r historyRow) bool { return r.Time < h.since || h.until > 0 && r.Time >= h.until })
	include := map[int]bool{}
	hits := 0
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if !h.matches(r) {
			continue
		}
		if hits >= h.limit {
			h.more = true
			break
		}
		hits++
		if h.export {
			h.resumeBefore = r.ID
		}
		for j := max(0, i-h.around); j <= min(len(rows)-1, i+h.around); j++ {
			include[j] = true
		}
	}
	var selected []historyRow
	var lines []string
	for i, r := range rows {
		if include[i] {
			if h.export {
				selected = append(selected, r)
				continue
			}
			if id := number(r.ID); id != 0 && h.record != nil {
				h.record(id)
			}
			sender := strings.TrimSpace(r.Sender + " " + r.Name)
			lines = append(lines, fmt.Sprintf("%s #%s %s %s", time.Unix(r.Time, 0).In(qqZone).Format("01-02 15:04"), r.ID, sender, h.excerpt(r.Text)))
		}
	}
	if h.export {
		return h.exportJSON(selected)
	}
	if len(lines) == 0 {
		return "没有匹配的消息，可先用 /a QQ 同步 加群号或「私聊」。"
	}
	if h.descending {
		slices.Reverse(lines)
	}
	return strings.Join(lines, "\n")
}
