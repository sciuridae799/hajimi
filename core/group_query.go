package core

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// 只统计本群为上下文保留的近期消息，不额外读取 QQ 历史或调用模型。
func (q *QQ) groupQuery(msg Incoming, cmd string) string {
	cfg := q.cfg.Live()
	if !msg.IsGroup {
		return "请在已开启的群里 @ 我，再发 /a " + cmd + "。"
	}
	g := q.groups[msg.GroupID]
	var lines []line
	if g != nil && msg.profile.contextEnabled(cfg, msg.GroupID) {
		g.pruneIgnored(cfg)
		limit := msg.profile.Context
		if limit <= 0 {
			limit = cfg.GroupContextDefaultLimit
		}
		lines = g.lines[max(0, len(g.lines)-limit):]
	}
	if cmd == "群状态" {
		p := msg.profile
		model := ""
		if slices.Contains(cfg.OwnerQQ, msg.UserID) {
			name, _ := q.displayGroupModel(msg)
			model = "\n模型 " + name
		}
		proactive := "关闭"
		if p.active(cfg) && p.frequency(cfg) > 0 && (cfg.ManagedGroups || slices.Contains(cfg.Proactive.Groups, msg.GroupID)) {
			proactive = fmt.Sprintf("开启（频率 %d）", p.frequency(cfg))
		}
		return fmt.Sprintf("本群已开启回复%s\n主动插话 %s\n当前保留 %d 条背景消息\n长回复折叠阈值 %d 字（0 关闭）", model, proactive, len(lines), p.fold(cfg))
	}
	words, counts := groupHotWords(lines)
	if len(words) == 0 {
		return "暂时没有在多条近期群消息里重复出现的词。"
	}
	rows := []string{fmt.Sprintf("最近 %d 条群背景消息里的高频词（按消息条数统计）", len(lines))}
	for _, w := range words[:min(8, len(words))] {
		rows = append(rows, fmt.Sprintf("%s  %d 条", w, counts[w]))
	}
	return strings.Join(rows, "\n")
}

func groupHotWords(lines []line) ([]string, map[string]int) {
	counts := map[string]int{}
	for _, l := range lines {
		for term := range terms(l.text) {
			if len([]rune(term)) < 2 || len([]rune(term)) > 16 || strings.IndexFunc(term, unicode.IsLetter) < 0 {
				continue
			}
			switch term {
			case "这个", "那个", "就是", "一个", "可以", "我们", "他们", "你们", "什么", "怎么", "感觉", "没有", "http", "https", "com", "www":
				continue
			}
			counts[term]++
		}
	}
	var words []string
	for w, n := range counts {
		if n >= 2 {
			words = append(words, w)
		}
	}
	slices.SortFunc(words, func(a, b string) int {
		if counts[a] != counts[b] {
			return counts[b] - counts[a]
		}
		return strings.Compare(a, b)
	})
	return words, counts
}
