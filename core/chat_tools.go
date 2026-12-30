package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// 当前聊天的工具使用事件绑定的会话键。公开分享、主动插话及后台执行都不能借用。
func (s toolScope) chatActions() []string {
	t := s.renderTurn
	if t == nil || t.ctx == nil || t.ctx.Err() != nil || t.msg.qq == nil || t.msg.messageID == 0 || t.msg.proactive || t.msg.jobGroup != nil || t.msg.Card.URL != "" {
		return nil
	}
	m := t.msg
	q := m.qq
	if !q.chat.sessions.authorize(&m) || m.IsGroup && (!q.allowedGroup(m.GroupID) || !m.AtBot && !m.ReplyToBot) {
		return nil
	}
	cfg := q.cfg.Live()
	if !cfg.Tools.Enabled {
		return nil
	}
	actions := []string{"进度", "会话列表"}
	if cfg.privateOwner(m) {
		actions = append(actions, "当前模型", "模型列表")
	}
	if cfg.Interactions.Stickers {
		actions = append(actions, "贴纸列表")
	}
	if cfg.MemoryDir != "" && len(m.media)+len(m.refs) == 0 && (!m.IsGroup || m.AtBot) {
		actions = append(actions, "自动记忆")
	}
	return actions
}

func (s toolScope) chatInfo(args json.RawMessage) string {
	const denied = "工具或路径未授权"
	var arg struct{ Action string }
	if json.Unmarshal(args, &arg) != nil {
		return denied
	}
	for _, a := range s.chatActions() {
		if a != arg.Action {
			continue
		}
		t := s.renderTurn
		m := t.msg
		q := m.qq
		key, e := m.chatKey()
		if e != nil {
			return denied
		}
		switch a {
		case "会话列表":
			r, err := q.chat.sessions.apply(key, Command{Kind: List}, m)
			if err != nil {
				return "无法读取会话。"
			}
			r.UUIDs = nil
			return r.SessionList()
		case "进度":
			v, ok := q.chat.chats.Load(key)
			if !ok {
				return "当前没有其他任务。"
			}
			sched := v.(*scheduler)
			sched.mu.Lock()
			status := sched.status(t)
			sched.mu.Unlock()
			if q.cfg.privateOwner(m) {
				status += fmt.Sprintf("，独立后台运行中 %d", q.cfg.runningJobs(key))
			}
			return status
		case "当前模型":
			return t.modelName
		case "模型列表":
			if s.decision != nil {
				return s.decision.listModels(t.ctx)
			}
		case "自动记忆":
			book, e := q.cfg.learned(m, key)
			if e != nil {
				return denied
			}
			if book.Paused {
				return "本聊天中你的自动记忆已关闭。"
			}
			if m.IsGroup {
				t.scopedMemory = true
			}
			result, err := q.cfg.manageLearned(m, key, "记忆管理 列表")
			if err == nil {
				return result
			}
		case "贴纸列表":
			m.Text = "/a 贴纸"
			result, _ := q.native(m)
			return result.Reply
		}
	}
	return denied
}

func (s *qqReadScope) groupReport(action, period, query string) string {
	const denied = "工具或路径未授权"
	m := s.msg
	if !s.files || !m.IsGroup || m.jobGroup != nil || m.proactive || m.qq == nil {
		return denied
	}
	group := ""
	if s.privateGroup {
		gid := m.GroupID
		m.IsGroup, m.GroupID = false, 0
		if !m.qq.cfg.Live().privateOwner(m) || !m.qq.allowedGroup(gid) {
			return denied
		}
		group = fmt.Sprint(gid) + " "
	} else if !m.qq.groupDirectoryOwner(m) {
		return denied
	}
	if action == "" {
		action = "日报"
	}
	switch action {
	case "群梗", "考古":
		if strings.Contains(query, "--") || !strings.Contains(m.Text, query) {
			return denied
		}
		period = query
	case "日报", "补课", "关系":
		if period != "" && historyWindow(period, time.Now()) == "" {
			return denied
		}
	default:
		return denied
	}
	s.remaining--
	p := &part{QQEvent: QQEvent{Incoming: m, SelfID: m.selfID, MessageID: m.messageID, Lookup: m.lookup}}
	result, _ := m.qq.groupAnalysis(s.ctx, p, action+" "+group+period)
	return clip(result, s.chars)
}

func (s toolScope) qqAction(name string, args json.RawMessage) string {
	const denied = "工具或路径未授权"
	var arg struct{ Action, Target string }
	if !s.directAction() || s.renderTurn.shareRead || len(s.renderTurn.msg.media) > 0 || json.Unmarshal(args, &arg) != nil {
		return denied
	}
	t := s.renderTurn
	m := t.msg
	q := m.qq
	p := &part{QQEvent: QQEvent{Incoming: m, SelfID: m.selfID, MessageID: m.messageID, Lookup: m.lookup}}
	cfg := q.cfg.Live()
	if t.actions.setting != "" {
		return t.actions.setting
	}
	switch name {
	case "qq_memory_setting":
		op := map[string]string{"memory_on": "开启", "memory_off": "关闭"}[arg.Action]
		if op == "" || cfg.MemoryDir == "" || !s.confirmed(arg.Action) {
			return denied
		}
		key, e := m.chatKey()
		if e != nil {
			return denied
		}
		result, e := cfg.manageLearned(m, key, "记忆管理 "+op)
		if e != nil {
			return "没有保存记忆设置。"
		}
		t.learnedFacts = nil
		t.actions.setting = result
	case "qq_mention":
		if !q.groupDirectoryOwner(m) || !cfg.Interactions.Mentions || cfg.Interactions.OwnerCommandOnly || arg.Target == "" {
			return denied
		}
		if arg.Target == "OTHER" {
			if !s.confirmed("mention_other") {
				return denied
			}
			arg.Target = "另一个人"
		} else if arg.Target == "另一个人" || !strings.Contains(m.Text, arg.Target) || !s.confirmed("mention") {
			return denied
		}
		t.actions.setting = q.mentionMember(t.ctx, p, arg.Target)
		if t.actions.setting == "" {
			t.actions.setting = "本轮点名请求已处理，请勿重复。"
		}
	case "qq_private_lookup":
		if !cfg.groupPrivateLookup(m) || !s.confirmed("private_lookup") {
			return denied
		}
		t.actions.setting = q.privateLookup(t.ctx, p, m.Text)
		if t.actions.setting == "" {
			t.actions.setting = "本轮私人查询已处理，不要重复提交，群内不展示内容。"
		}
	default:
		return denied
	}
	return t.actions.setting
}
