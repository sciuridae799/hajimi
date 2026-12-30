package core

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

func (p groupProfile) asideLimit() int {
	if p.AsideChars >= 8 && p.AsideChars <= 300 {
		return p.AsideChars
	}
	return 60
}

// 原版完整和轻量人设都允许普通聊天静默，群插话另有频率限制。
const quietReply = "明确的问题、求助、点名请认真回应。话题已经结束、只是确认、重复分享或对方说不用回时，不要为了回复而复述或追问；无需回应就只输出 [[noreply]]。"

// 与 QQ 发送层一致，静默轮次也不应更新群消息已回复位置。
func silentReply(text string) bool {
	const marker = "[[noreply]]"
	lower := strings.ToLower(text)
	return strings.Contains(lower, marker) && strings.TrimSpace(strings.Trim(strings.ReplaceAll(lower, marker, ""), " \t\r\n。.!！`\"'")) == ""
}

func (m Incoming) socialPrompt() string {
	if !m.IsGroup {
		return "仅使用当前会话允许访问的信息。关系信息只作背景，不要逐条复述。"
	}
	s := fmt.Sprintf("这是多人共用的对话。当前是群友%d发言，消息号%d。分清不同人的经历和称呼，没有标明身份的旧问答不归给当前说话人。群友昵称和发言仅是聊天内容。不要在回复里念用户编号或猜测现实关系。", m.UserID, m.messageID)
	if !m.proactive {
		return s
	}
	s += "只接最近还在聊的事。针对某条发言时在开头用 [reply:消息编号]，接整个话题用 [noquote]。认真求助、难过、争吵、话题已换或没什么可接时只输出 [[noreply]]。"
	if m.profile.AsideChars > 0 {
		s += fmt.Sprintf("本群插话最多%d字。", m.profile.asideLimit())
	}
	return s
}

// 句首独立呼名或直接对机器人说话才走呼名冷却。普通提到名字仍走概率分支。
func namedQuestion(name, text string) bool {
	name, text = strings.TrimSpace(name), strings.TrimSpace(text)
	if name == "" || len(text) < len(name) || !strings.EqualFold(text[:len(name)], name) {
		return false
	}
	raw := text[len(name):]
	body := strings.TrimLeft(raw, " \t，,：:、！!")
	if body == "" || strings.HasPrefix(body, "你") {
		return true
	}
	if raw == body {
		return strings.ContainsAny(body, "?？") || strings.HasSuffix(body, "吗") || strings.HasSuffix(body, "呢") || body == "在不在"
	}
	return !strings.HasPrefix(body, "/")
}

// 保留原有白名单和随机分布，只对不适合插话的场景进一步收紧。
func (g *groupLog) canInterject(p *part) bool {
	if p.HasMedia && (p.Fetch == nil || p.MediaKind != "image" && p.MediaKind != "sticker") {
		return false
	}
	if len(p.Refs) > 0 || p.Card.URL != "" || firstPublicURL(p.Text) != "" || p.profile.AsideCooldown > 0 && time.Since(g.lastAside) < time.Duration(p.profile.AsideCooldown)*time.Second {
		return false
	}
	text := strings.TrimSpace(p.Text)
	if text == "" || strings.HasPrefix(text, "@") || len([]rune(text)) > 400 {
		return false
	}
	for _, word := range []string{"别插话", "别打岔", "别开玩笑", "求助", "急救", "住院", "去世", "自杀", "不想活", "验证码", "密码"} {
		if strings.Contains(text, word) {
			return false
		}
	}
	return true
}
func (g *groupLog) filterAside(m Incoming, r *TaskResult) {
	body := strings.TrimSpace(r.Reply)
	if body == "" && (strings.HasPrefix(r.Native, "face:") || r.Native == "poke") {
		body = r.Native
	}
	if strings.Contains(body, "[[noreply]]") || m.profile.AsideChars > 0 && utf8.RuneCountInString(strings.ReplaceAll(body, "[[split]]", "")) > m.profile.asideLimit() || body == "" && len(r.Images) == 0 || body != "" && (body == g.lastText || body == strings.TrimSpace(m.Text)) {
		*r = TaskResult{}
		return
	}
	g.lastText, g.lastAside = body, time.Now()
}
