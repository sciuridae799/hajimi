package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func (q *QQ) allowSocialPoke(m Incoming) bool {
	if m.Channel != "qq" || m.UserID <= 0 || m.IsGroup && !q.allowedGroup(m.GroupID) || m.qq == nil {
		return false
	}
	key := fmt.Sprintf("poke:%d:%d", m.GroupID, m.UserID)
	if _, busy := q.directory.LoadOrStore(key, true); busy {
		return false
	}
	time.AfterFunc(30*time.Minute, func() { q.directory.Delete(key) })
	return true
}

// 只允许管理员私聊调用，群号由本轮已鉴权的作用域决定，模型不能改写。
func (s toolScope) ownerRead(name string, args json.RawMessage) string {
	const denied = "工具或路径未授权"
	t := s.renderTurn
	m := t.msg
	q := m.qq
	var a struct{ Query string }
	if q == nil || !q.cfg.privateOwner(m) || t.ctx.Err() != nil || !q.chat.sessions.authorize(&m) || json.Unmarshal(args, &a) != nil {
		return denied
	}
	query := strings.TrimSpace(a.Query)
	p := &part{QQEvent: QQEvent{Incoming: m, Lookup: m.lookup}}
	switch name {
	case "owner_groups", "owner_friends":
		cmd := "群"
		if name == "owner_friends" {
			cmd = "好友"
		}
		return q.directoryTask(t.ctx, p, cmd+" "+query).Reply
	case "owner_notes":
		if len(m.media) > 0 || len(m.refs) > 0 || m.proactive || m.recentNote.URL != "" {
			return denied
		}
		return q.cfg.searchNotes(m, query)
	case "owner_pending":
		return q.review(t.ctx, p.Lookup, "申请", "")
	case "owner_jobs":
		key, _ := m.chatKey()
		if query == "" || query == "列表" {
			return q.chat.jobCommand(t.ctx, m, key, "列表")
		}
		if validJobID(query) {
			return q.chat.jobCommand(t.ctx, m, key, "查看 "+query)
		}
		return denied
	case "owner_user":
		if number(query) <= 0 || !strings.Contains(m.Text, query) {
			return denied
		}
		return q.directoryTask(t.ctx, p, "用户 "+query).Reply
	case "owner_life":
		return q.cfg.life(m, "查询 "+query)
	case "owner_repo":
		_, rest := splitWord(query)
		op, _ := splitWord(rest)
		switch op {
		case "搜索", "读取", "找文件", "目录", "日志", "状态":
		default:
			return denied
		}
		dir, err := workspace()
		if err != nil {
			return "资料目录不可用"
		}
		defer removeMedia(dir)
		// 模型自主查资料只使用已授权仓库的本地内容。
		cfg := *q.cfg.Live()
		cfg.Repositories = append([]RepoConfig(nil), cfg.Repositories...)
		for i := range cfg.Repositories {
			cfg.Repositories[i].Pull = 0
		}
		result, err := cfg.repoTask(t, dir, query)
		if err != nil {
			return "资料查询失败"
		}
		return clip(result, 5000)
	case "owner_requests":
		op := "列表"
		if query != "" && query != "列表" {
			op = "查看 " + query
		}
		return q.escalate(t.ctx, p, op)
	case "owner_members", "owner_essence":
		if s.qq == nil || !s.qq.files || !q.allowedGroup(s.qq.msg.GroupID) {
			return denied
		}
		cmd := "成员"
		if name == "owner_essence" {
			cmd = "精华"
		}
		return q.directoryTask(t.ctx, p, fmt.Sprintf("%s %d %s", cmd, s.qq.msg.GroupID, query)).Reply
	}
	return denied
}
