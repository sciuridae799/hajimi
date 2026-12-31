package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 原版 QQ 在群聊和私聊中均提供只读 memescope。沿用本项目群聊的串子开关。
func (cfg *Config) memeAvailable(m Incoming) bool {
	if !cfg.Tools.Enabled || m.Channel != "qq" || m.qq == nil || m.lookup == nil || m.jobGroup != nil || m.Card.URL != "" || len(m.media) != 0 {
		return false
	}
	if !m.qq.chat.sessions.authorize(&m) {
		return false
	}
	if m.IsGroup {
		banter := m.profile.Banter
		if m.proactive && m.profile.ProactiveBanter != nil {
			banter = *m.profile.ProactiveBanter
		}
		if !banter || !(m.AtBot || m.ReplyToBot || m.proactive) || !m.qq.allowedGroup(m.GroupID) {
			return false
		}
	} else if m.GroupID != 0 || m.proactive {
		return false
	}
	st, err := os.Stat(filepath.Join(filepath.Dir(cfg.path), "scripts/core/memescope"))
	return err == nil && st.Mode().IsRegular()
}

func (s *qqReadScope) canLookUpMeme() bool {
	return !s.noSearch && s.msg.qq != nil && !privateSearchContent.MatchString(s.msg.Text) && s.msg.qq.cfg.Live().memeAvailable(s.msg)
}

// memescope 列表按相关度排序。同名条目可能排在后面，详情地址使用 slug 而非标题。
func exactMemeSlug(list, query string) string {
	for line := range strings.SplitSeq(list, "\n") {
		rank, item, ok := strings.Cut(line, ". ")
		if !ok || len(rank) != 2 || rank[0] != ' ' || rank[1] < '1' || rank[1] > '9' {
			continue
		}
		rest, ok := strings.CutPrefix(item, query)
		if !ok {
			continue
		}
		if tail, ok := strings.CutPrefix(rest, " (slug: "); ok {
			if slug, _, found := strings.Cut(tail, ")"); found {
				return slug
			}
		} else if rest == "" || strings.HasPrefix(rest, " [") || strings.HasPrefix(rest, " (") {
			return query
		}
	}
	return ""
}

func (s *qqReadScope) lookUpMeme(action, query string) string {
	if !s.canLookUpMeme() || s.textOnly && action == "hot" {
		return "工具或路径未授权"
	}
	m := s.msg
	var args []string
	switch action {
	case "recent", "hot":
		args = []string{action, "--limit", "5"}
	case "detail":
		// 词条标识来自上一次公开查询，可能长于输入的中文梗词。
		if query == "" || strings.HasPrefix(query, "-") || !strings.Contains(s.memeResults, query) {
			return "请先搜索该词条。"
		}
		args = []string{"detail", query}
	case "", "search":
		if !publicSearchTerm(m, query) && !(s.publicPost && searchTerm.MatchString(query) && s.publicTopic(query)) {
			return "请仅查公开梗词，不传姓名、号码或整段对话。"
		}
		args = []string{"search", query, "--limit", "5"}
	default:
		return "未知查询方式。"
	}
	s.remaining--
	const unavailable = "这次没有取得梗的资料，不确定时别猜出处。"
	dir, err := workspace()
	if err != nil {
		return unavailable
	}
	defer removeMedia(dir)
	ctx, cancel := context.WithTimeout(s.ctx, 12*time.Second)
	defer cancel()
	out, err := m.qq.cfg.scope(ctx, dir, "memescope", args...)
	if err != nil || out == "" || !s.canLookUpMeme() {
		return unavailable
	}
	if s.textOnly && action == "detail" {
		lines := strings.Split(out, "\n")
		for i, l := range lines {
			if strings.HasPrefix(l, "溯源视频：") {
				lines[i] = ""
			}
		}
		out = strings.Join(lines, "\n")
	}
	s.memeResults = clip(publicShareHistory(actionTag.ReplaceAllString(out, "")), 2400)
	return s.memeResults
}
