package core

import (
	"slices"
	"strings"
	"unicode"
)

// 简单倒排词项。中文使用相邻双字，英文以词为单位，避免把整份笔记发给模型。
func terms(s string) map[string]bool {
	out := map[string]bool{}
	var prev rune
	var word strings.Builder
	flush := func() {
		if word.Len() > 0 {
			out[word.String()] = true
			word.Reset()
		}
	}
	for _, r := range strings.ToLower(s) {
		if unicode.Is(unicode.Han, r) {
			flush()
			if prev != 0 {
				out[string([]rune{prev, r})] = true
			}
			prev = r
		} else {
			prev = 0
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				word.WriteRune(r)
			} else {
				flush()
			}
		}
	}
	flush()
	return out
}

func relevant(query string, parts []string, limit int) []string {
	type hit struct {
		text  string
		score int
	}
	tokens := terms(query)
	var hits []hit
	for _, p := range parts {
		score := 0
		for t := range terms(p) {
			if tokens[t] {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, hit{p, score})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.score - a.score })
	var out []string
	for _, v := range hits[:min(limit, len(hits))] {
		out = append(out, v.text)
	}
	return out
}

func recallMarkdown(query string, notes []string) []string {
	if len(notes) <= 2 && len(strings.Join(notes, "")) <= 1200 {
		return notes
	}
	var pieces []string
	for _, note := range notes {
		for _, paragraph := range strings.Split(note, "\n\n") {
			r := []rune(strings.TrimSpace(paragraph))
			for len(r) > 0 {
				end := min(len(r), 500)
				pieces = append(pieces, string(r[:end]))
				r = r[end:]
			}
		}
	}
	return relevant(query, pieces, 4)
}

func recallNotes(query string, notes map[string]string) map[string]string {
	var names []string
	for k := range notes {
		names = append(names, k)
	}
	slices.Sort(names)
	var keys []string
	result := map[string]string{}
	for _, k := range names {
		if k == "称呼" || k == "名字" || k == "语言" || k == "偏好" || strings.Contains(strings.ToLower(query), strings.ToLower(k)) {
			result[k] = notes[k]
			continue
		}
		keys = append(keys, k+" "+notes[k])
	}
	for _, h := range relevant(query, keys, 5) {
		k, _ := splitWord(h)
		result[k] = notes[k]
	}
	return result
}
