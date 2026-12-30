package core

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// 与 qq.py resolve_emoji_like_id 一致，OneBot 需要十进制字符串。
func reactionID(raw string) int64 {
	s := strings.TrimSpace(raw)
	if id, ok := faceNames[strings.TrimPrefix(s, "/")]; ok {
		return int64(id)
	}
	if n, err := strconv.ParseUint(s, 10, 32); err == nil && n <= utf8.MaxRune {
		return int64(n)
	}
	s = strings.TrimSpace(strings.NewReplacer("\ufe0f", "", "\ufe0e", "").Replace(s))
	if ch, size := utf8.DecodeRuneInString(s); size == len(s) && ch > 127 && ch != utf8.RuneError {
		return int64(ch)
	}
	return 0
}

func (q *QQ) quotedReaction(ctx context.Context, p *part, raw string, set bool) string {
	raw, here := strings.CutPrefix(raw, "本条 ")
	emoji := reactionID(raw)
	if !p.IsGroup {
		return "私聊不能把表情贴在原消息上。可以发 /a 表情 捂脸，单独发送 QQ 原生表情。"
	}
	if emoji == 0 {
		return "请在群里引用消息，@ 我发 /a 回应 赞、单个表情或表情编号。"
	}
	if here && len(p.Refs) == 0 && q.cfg.canReact(p.Incoming) {
		return q.setReaction(ctx, p.Incoming, p.MessageID, emoji, set, false)
	}
	for _, ref := range p.Refs {
		if field(ref, "type") == "reply" {
			id := number(field(dict(ref["data"]), "id"))
			return q.setReaction(ctx, p.Incoming, id, emoji, set, false)
		}
	}
	return "请在群里引用要贴表情的消息，@ 我发 /a 回应 赞。"
}

func (cfg *Config) canReact(m Incoming) bool {
	return m.IsGroup && m.lookup != nil && m.messageID != 0 && !m.loopWarning &&
		cfg.Interactions.Stickers && m.profile.active(cfg) && m.profile.frequency(cfg) > 0 &&
		(cfg.ManagedGroups || slices.Contains(cfg.Proactive.Groups, m.GroupID)) &&
		len(m.refs) == 0 && len(m.media) == 0 && m.Card.URL == "" &&
		!strings.Contains(strings.ToLower(m.Text), "[react:") && !strings.Contains(strings.ToLower(m.contextText), "[react:")
}

func (m Incoming) reactionLimit() int {
	if m.proactive {
		return 2
	}
	return 3
}

var reactionOnly = regexp.MustCompile(`(?:只(?:要|需|用|管)?|光|仅)(?:给.{0,15})?(?:贴|点|赞|加|回应)|(?:贴|点|加|回应).{0,20}(?:就好|即可|就行|别说话|不用回)`)
var reactionTag = regexp.MustCompile(`^\[react:(-?[0-9]+):([^:\]\r\n]{1,20})\](?:\r?\n|$)`)

// 仅处理模型回复开头的独立指令行。原文、群引用或目录工具返回的文字不能直接触发。
func (q *QQ) modelReaction(ctx context.Context, m Incoming, r *TaskResult) bool {
	if r.Err != nil || r.Background || r.Command.Kind != Ask || !q.cfg.canReact(m) {
		return false
	}
	// 只含动作与静默标记时，模型可能把标记紧跟在最后一条动作后面。
	silent := silentReply(actionTag.ReplaceAllString(r.Reply, ""))
	if strings.HasPrefix(strings.TrimSpace(r.Reply), "[react:") && silent {
		r.Reply = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(r.Reply), "[[noreply]]"))
	}
	var chosen [][2]int64
	for {
		s := strings.TrimSpace(r.Reply)
		tag := reactionTag.FindStringSubmatch(s)
		if tag == nil {
			break
		}
		if len(chosen) < m.reactionLimit() {
			chosen = append(chosen, [2]int64{number(tag[1]), reactionID(tag[2])})
		}
		r.Reply = strings.TrimSpace(s[len(tag[0]):])
	}
	// 只有表情时不向 QQ 输出会话切换提示，即使网关拒绝了该次回应。
	if len(chosen) > 0 && (silent || r.Reply == "" || reactionOnly.MatchString(m.Text) || strings.Contains(strings.ToLower(r.Reply), "[[noreply]]") || actionReceipt(r.Reply)) {
		r.Reply = ""
		r.Current = Session{}
	}
	reacted, rejected := false, false
	for _, pair := range chosen {
		switch q.setReaction(ctx, m, pair[0], pair[1], true, true) {
		case "":
			reacted = true
		case reactionUnconfirmed:
			rejected = true
		}
	}
	// 对重复推送和过期目标保持静默，网关实际拒绝时不能假装已经成功。
	if rejected && !reacted && !m.proactive && r.Reply == "" {
		r.Reply = reactionUnconfirmed
	}
	return reacted
}

// 目标必须仍在模型实际看过的近期发言中。调用方持有 q.mu。
func (q *QQ) reactionTarget(m Incoming, target int64) *line {
	g := q.groups[m.GroupID]
	if g == nil || target != m.messageID && !slices.ContainsFunc(m.groupContext, func(l line) bool { return l.id == target }) {
		return nil
	}
	stale := m.profile.staleness(q.cfg.Live())
	var found *line
	for i := range g.lines {
		l := &g.lines[i]
		if l.id != target {
			continue
		}
		// 网关重连后可能重复推送同一个消息号。
		if l.reacted {
			return nil
		}
		if len(g.lines)-1-i <= stale && time.Since(l.stamp) <= 5*time.Minute {
			found = l
		}
	}
	return found
}

const reactionUnconfirmed = "QQ 没有确认这次表情回应。"

func (q *QQ) setReaction(ctx context.Context, m Incoming, target, emoji int64, set, automatic bool) string {
	const missing = "没有找到本群可回应的消息。"
	if !m.IsGroup || m.lookup == nil || ctx.Err() != nil || target == 0 || emoji == 0 || !q.allowedGroup(m.GroupID) {
		return missing
	}
	if automatic {
		q.mu.Lock()
		valid := q.reactionTarget(m, target) != nil
		q.mu.Unlock()
		if !valid {
			return missing
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	row := m.lookup(ctx, "reply", fmt.Sprint(target))
	if number(field(row, "group_id")) != m.GroupID || field(row, "message_type") == "private" || field(row, "message_id") != "" && number(field(row, "message_id")) != target {
		return missing
	}
	user := number(field(row, "user_id"))
	if user == 0 {
		user = number(field(dict(row["sender"]), "user_id"))
	}
	if !q.chat.sessions.authorize(&m) || user != 0 && !q.chat.sessions.authorize(&Incoming{Channel: "qq", IsGroup: true, GroupID: m.GroupID, UserID: user}) {
		return missing
	}
	q.mu.Lock()
	valid := q.recalled[recallKey{group: m.GroupID, id: target}].IsZero() && q.recalled[recallKey{group: m.GroupID, id: m.messageID}].IsZero() && ctx.Err() == nil
	if automatic {
		l := q.reactionTarget(m, target)
		valid = valid && l != nil && l.user == user && q.cfg.Live().canReact(m)
		if valid {
			l.reacted = true
		}
	}
	q.mu.Unlock()
	if !valid {
		return missing
	}
	_, ok := requestAPI(ctx, m.lookup, "set_msg_emoji_like", object{"message_id": target, "emoji_id": fmt.Sprint(emoji), "set": set})
	if !ok {
		if automatic {
			q.mu.Lock()
			if g := q.groups[m.GroupID]; g != nil {
				for i := range g.lines {
					if g.lines[i].id == target && g.lines[i].user == user {
						g.lines[i].reacted = false
					}
				}
			}
			q.mu.Unlock()
		}
		return reactionUnconfirmed
	}
	return ""
}
