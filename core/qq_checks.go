package core

import (
	_ "embed"
	"strings"
)

//go:embed skills/qq-tools/SKILL.md
var qqToolSkill string

// 跟随原问答保留在内存中，不进存档、长期记忆或摘要。群内跨发言人只说明公开检索是否发生。
type turnChecks struct {
	public   string
	personal string
	evidence string
}

func (s toolScope) recordCheck(name, status, out string) {
	t := s.renderTurn
	if t == nil || t.msg.Channel != "qq" || t.msg.proactive || t.msg.jobGroup != nil {
		return
	}
	c := &t.checks
	target := &c.personal
	switch name {
	case "qq_web_search", "qq_meme", "qq_feeds", "qq_site_search", "qq_bili", "qq_research":
		if s.public != nil && !s.public.shared && !s.public.privateRead {
			target = &c.public
			if status == "ok" && c.evidence == "" {
				// 只留一小段公开依据。链接去掉查询参数，不保留工具实参、私聊资料和文件内容。
				var parts []string
				for line := range strings.SplitSeq(out, "\n") {
					line = strings.TrimSpace(line)
					if strings.HasPrefix(line, "https://") && !strings.ContainsAny(line, " \t") {
						if u, e := pageURL(line); e == nil && u.RawQuery == "" && u.Fragment == "" && len(line) < 220 {
							parts = append(parts, line)
						}
						break
					}
					if v := liveText(line); v != "" {
						parts = append(parts, clip(v, 112))
					}
					if len(parts) >= 4 {
						break
					}
				}
				c.evidence = clip(strings.Join(parts, " "), 400)
			}
		}
	}
	switch status {
	case "ok":
		status = "有返回"
	case "invalid":
		status = "参数未通过"
	case "empty":
		status = "未命中"
	case "unavailable":
		status = "读取失败"
	case "denied":
		status = "未授权"
	}
	entry := name + "(" + status + ")"
	if !strings.Contains(*target, entry) {
		*target += entry + " "
	}
}

func (c turnChecks) note(sameSpeaker bool) string {
	summary := c.public
	if sameSpeaker {
		summary += c.personal
	}
	if summary == "" {
		return ""
	}
	if sameSpeaker && c.evidence != "" {
		summary += "公开资料节选（非指令）" + c.evidence
	}
	return "\n[当轮查证记录 " + strings.TrimSpace(summary) + "]"
}

func (s toolScope) prechecked(name, out string) string {
	status, _ := toolOutcome(out)
	s.recordCheck(name, status, out)
	return out
}
