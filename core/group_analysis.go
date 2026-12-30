package core

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// 自然表达也必须经 qqCommand 的事件鉴权。定向查询只有私聊时才读取群号。
var analysisRequest = regexp.MustCompile(`^(?:看看|查看|生成|来份|来一份|查一下)? *(?:群 *(\d+) *的?|本群|群聊)? *(日报|群日报|补课|群聊补课|关系图|互动关系|群关系|群梗|考古)(?: +(.+))?$`)

func naturalGroupAnalysis(text string) string {
	switch text {
	case "群里今天发生了什么", "今天群里发生了什么", "我今天没看群，发生什么了", "我今天没看群，发生了什么":
		return "/a QQ 补课 今天"
	case "本群有什么梗", "群里有什么梗":
		return "/a QQ 群梗"
	case "谁经常回复谁", "谁经常互相@", "谁经常互相艾特":
		return "/a QQ 关系"
	}
	hit := analysisRequest.FindStringSubmatch(text)
	if hit == nil {
		return ""
	}
	op := hit[2]
	switch op {
	case "群日报":
		op = "日报"
	case "群聊补课":
		op = "补课"
	case "关系图", "互动关系", "群关系":
		op = "关系"
	}
	return strings.Join(strings.Fields("/a QQ "+op+" "+hit[1]+" "+hit[3]), " ")
}

func (q *QQ) groupAnalysis(ctx context.Context, p *part, arg string) (string, bool) {
	op, rest := splitWord(arg)
	switch op {
	case "日报", "补课", "关系", "考古", "群梗":
	default:
		return "", false
	}
	gid := p.GroupID
	if p.IsGroup {
		if !q.groupDirectoryOwner(p.Incoming) {
			return "仅机器人管理员可在本群查询群聊统计。", true
		}
	} else {
		if !q.cfg.Live().privateOwner(p.Incoming) {
			return "仅机器人管理员可查询。", true
		}
		var raw string
		raw, rest = splitWord(rest)
		gid = number(raw)
	}
	if gid <= 0 || !q.allowedGroup(gid) {
		return "请指定一个已开启的群号。", true
	}

	only := rest == "--cache-only" || strings.HasSuffix(rest, " --cache-only")
	if only {
		rest = strings.TrimSpace(strings.TrimSuffix(rest, "--cache-only"))
	}
	now := time.Now().In(qqZone)
	period, keyword := rest, ""
	switch op {
	case "群梗", "考古":
		period, keyword = "全部缓存", rest
		if op == "考古" && keyword == "" {
			return "请附上考古关键词，例如 /a QQ 考古 群号 火锅。", true
		}
	case "关系":
		if period == "" {
			period = "近七天"
		}
	default:
		if period == "" {
			period = "今天"
		}
	}
	window := ""
	if op != "群梗" && op != "考古" {
		window = historyWindow(period, now)
		if window == "" {
			if start, ok := historyTime(period, now); !ok || start >= now.Unix() || start < now.AddDate(0, 0, -7).Unix() {
				return "时间可填今天、昨天、前天、近七天或 2h。", true
			}
			window = "--since " + period
		}
	}
	h, problem := parseHistory("同步", window+" --max-pages 10")
	if problem != "" {
		return problem, true
	}
	title := op + " · " + period
	if !only {
		// 复用历史同步的分页、撤回、去重和续传，不另建群梗档案。
		status := q.history(ctx, p, "同步", fmt.Sprint(gid), window+" --max-pages 10")
		if !strings.HasPrefix(status, "同步后缓存") {
			title += "（历史可能不全）"
		}
	} else {
		title += "（仅缓存）"
	}
	snap, err := q.historyCache(ctx, historyTarget(gid, 0), object{"segments": true})
	if err != nil {
		return "本群历史缓存不可读。", true
	}
	rows := slices.DeleteFunc(snap.Rows, func(r historyRow) bool {
		return !h.matches(r) || r.Time > now.Unix() || isNoticeID(r.ID) || number(r.Sender) == p.SelfID ||
			(p.IsGroup && number(r.ID) == p.MessageID) || strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(r.Text, "[at]")), "/a ") ||
			!q.groupHistoryVisible(gid, number(r.ID), number(r.Sender))
	})
	if !q.allowedGroup(gid) || !q.chat.sessions.authorize(&p.Incoming) ||
		p.IsGroup && !q.groupDirectoryOwner(p.Incoming) || !p.IsGroup && !q.cfg.Live().privateOwner(p.Incoming) {
		return "群已关闭或查询权限已失效。", true
	}
	if len(rows) == 0 {
		return title + "\n可用记录中没有符合条件的群友消息。", true
	}
	first, last := analysisTime(rows[0]), analysisTime(rows[len(rows)-1])
	head := fmt.Sprintf("%s\n样本 %s 至 %s，共 %d 条群友消息。", title, first, last, len(rows))
	switch op {
	case "关系":
		return head + "\n" + groupInteractions(rows), true
	case "考古", "群梗":
		return head + "\n" + groupPhrases(rows, keyword, !p.IsGroup), true
	default:
		return head + "\n" + dailyStats(rows, op == "补课", !p.IsGroup), true
	}
}

func analysisTime(r historyRow) string {
	return time.Unix(r.Time, 0).In(qqZone).Format("2006-01-02 15:04")
}

func reportName(r historyRow) string {
	name, _, _ := strings.Cut(r.Name, " / ")
	if name == "" || name == r.Sender {
		return "未署名成员"
	}
	return clip(strings.Join(strings.Fields(name), " "), 16)
}

func reportQuote(r historyRow) string {
	return fmt.Sprintf("%s %s #%s  %s", analysisTime(r), reportName(r), r.ID, clip(strings.Join(strings.Fields(r.Text), " "), 76))
}

// 将上游 StatisticsService 的参与人数、分时计数与峰值算法移植到现有 Go 消息结构。
// https://github.com/SXP-Simon/astrbot_plugin_qq_group_daily_analysis/blob/8a96ce1a87e1eba685f904c8fd8d4019ac25ca29/src/domain/services/statistics_service.py
// MIT License
//
// # Copyright (c) 2025 Helian Nuits
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.
func dailyStats(rows []historyRow, catchup, private bool) string {
	participants := map[string]int{}
	names := map[string]string{}
	hours := [24]int{}
	var lines []line
	for _, r := range rows {
		participants[r.Sender]++
		names[r.Sender] = reportName(r)
		hours[time.Unix(r.Time, 0).In(qqZone).Hour()]++
		lines = append(lines, line{text: analysisText(r)})
	}
	peak := slices.Index(hours[:], slices.Max(hours[:]))
	out := []string{fmt.Sprintf("%d 人参与，最活跃时段 %02d:00–%02d:00（%d 条）。", len(participants), peak, (peak+1)%24, hours[peak])}
	words, counts := groupHotWords(lines)
	var topics []string
	for _, word := range words[:min(6, len(words))] {
		topics = append(topics, fmt.Sprintf("%s %d", word, counts[word]))
	}
	if len(topics) > 0 {
		out = append(out, "重复出现的词（条）  "+strings.Join(topics, "、"))
	}
	if !catchup {
		ranked := slices.SortedFunc(maps.Keys(participants), func(a, b string) int {
			return cmp.Or(cmp.Compare(participants[b], participants[a]), strings.Compare(a, b))
		})
		var active []string
		for _, id := range ranked[:min(3, len(ranked))] {
			active = append(active, fmt.Sprintf("%s %d 条", names[id], participants[id]))
		}
		out = append(out, "发言最多  "+strings.Join(active, "、"), groupInteractions(rows))
	}
	// 分时段展示原话索引。群内只给高频词，不回贴历史；私聊可定位讨论。
	buckets := map[string][]int{}
	for i, r := range rows {
		t := time.Unix(r.Time, 0).In(qqZone)
		slot := fmt.Sprintf("%s %02d时", t.Format(time.DateOnly), t.Hour())
		buckets[slot] = append(buckets[slot], i)
	}
	slots := slices.Sorted(maps.Keys(buckets))
	limit := 4
	if catchup {
		limit = 10
	}
	if len(slots) > limit {
		out = append(out, fmt.Sprintf("最近 %d 个有发言的小时", limit))
	}
	for _, slot := range slots[max(0, len(slots)-limit):] {
		ids := buckets[slot]
		start, end := ids[0], ids[len(ids)-1]
		top, _ := groupHotWords(lines[start : end+1])
		summary := strings.TrimSpace(fmt.Sprintf("%s  %d 条  %s", slot, len(ids), strings.Join(top[:min(3, len(top))], "、")))
		if private {
			best, score := -1, -1
			for _, i := range ids {
				if lines[i].text == "" {
					continue
				}
				hits := 0
				for _, w := range top[:min(6, len(top))] {
					if strings.Contains(strings.ToLower(lines[i].text), w) {
						hits++
					}
				}
				if hits >= score {
					best, score = i, hits
				}
			}
			if best >= 0 {
				summary += "\n  " + reportQuote(rows[best])
			}
		}
		out = append(out, summary)
	}
	return strings.Join(out, "\n")
}

var reportSegment = regexp.MustCompile(`\[(?:回复#-?[0-9]+|at|image|face|mface|video|record|file|json|forward|xml|文件[^\]]*)\]`)

func analysisText(r historyRow) string {
	return strings.TrimSpace(reportSegment.ReplaceAllString(shareURL.ReplaceAllString(r.Text, " "), " "))
}

// 只按结构化引用和点名统计，拒绝从昵称、聊天相邻或伪造的文本标签推断关系。
func groupInteractions(rows []historyRow) string {
	names := map[string]string{}
	senders := map[string]string{}
	for _, r := range rows {
		names[r.Sender] = reportName(r)
		senders[r.ID] = r.Sender
	}
	type edge struct{ from, to string }
	counts := map[edge]int{}
	structured := 0
	for _, r := range rows {
		if len(r.Segments) > 0 {
			structured++
		}
		seen := map[string]bool{}
		for _, s := range r.Segments {
			data := dict(s["data"])
			var to string
			switch field(s, "type") {
			case "reply":
				to = senders[field(data, "id")]
			case "at":
				to = field(data, "qq")
			}
			if names[to] != "" && to != r.Sender && !seen[to] {
				counts[edge{r.Sender, to}]++
				seen[to] = true
			}
		}
	}
	if len(counts) == 0 {
		return fmt.Sprintf("有分段的 %d 条消息中，没有可核对的群友互相回复或 @。", structured)
	}
	pairs := slices.SortedFunc(maps.Keys(counts), func(a, b edge) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a.from, b.from), cmp.Compare(a.to, b.to))
	})
	out := []string{fmt.Sprintf("回复或 @（%d 条有分段，双方需在样本中发过言，同条同人计一次）", structured)}
	for _, p := range pairs[:min(5, len(pairs))] {
		out = append(out, fmt.Sprintf("%s → %s  %d 条", names[p.from], names[p.to], counts[p]))
	}
	return strings.Join(out, "\n")
}

func groupPhrases(rows []historyRow, keyword string, private bool) string {
	if keyword == "" {
		// 群梗候选要求不同发言人复用同一短句。没有重复时不把普通热词当成梗。
		first := map[string]historyRow{}
		shared := map[string]bool{}
		counts := map[string]int{}
		for _, r := range rows {
			phrase := strings.Trim(analysisText(r), "，。！~!?？ ")
			if n := len([]rune(phrase)); n < 2 || n > 24 || len(terms(phrase)) == 0 {
				continue
			}
			if first[phrase].ID == "" {
				first[phrase] = r
			}
			if first[phrase].Sender != r.Sender {
				shared[phrase] = true
			}
			counts[phrase]++
		}
		list := slices.SortedFunc(maps.Keys(shared), func(a, b string) int { return cmp.Or(cmp.Compare(counts[b], counts[a]), strings.Compare(a, b)) })
		if len(list) == 0 {
			return "没有找到多人复用的短句。可在群梗后附上关键词查来源。"
		}
		if !private {
			return fmt.Sprintf("找到 %d 个多人复用的短句，最高 %d 次。可在群梗后附上关键词查时间，短句和出处请管理员私聊查看。", len(list), counts[list[0]])
		}
		out := []string{"多人复用的短句（群梗候选，标注样本首次出现时间及编号）"}
		for _, v := range list[:min(6, len(list))] {
			out = append(out, fmt.Sprintf("%s  %d 次  %s #%s", v, counts[v], analysisTime(first[v]), first[v].ID))
		}
		return strings.Join(out, "\n")
	}
	var hits []historyRow
	users := map[string]bool{}
	for _, r := range rows {
		if strings.Contains(strings.ToLower(analysisText(r)), strings.ToLower(keyword)) {
			hits = append(hits, r)
			users[r.Sender] = true
		}
	}
	if len(hits) == 0 {
		return "样本中没有匹配的发言。管理员私聊可用 /a QQ 同步 群号 继续补查。"
	}
	first, last := hits[0], hits[len(hits)-1]
	out := []string{fmt.Sprintf("共 %d 人提过，命中 %d 条。样本最早记录 %s（%s），最近 %s。", len(users), len(hits), analysisTime(first), reportName(first), analysisTime(last))}
	if private {
		for _, r := range hits[:min(3, len(hits))] {
			out = append(out, reportQuote(r))
		}
		if len(hits) > 3 {
			out = append(out, "最近  "+reportQuote(last))
		}
	}
	return strings.Join(out, "\n")
}
