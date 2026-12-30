package core

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// 调用方持有 q.mu。管理命令在合并消息、获取附件和请求模型前处理。
func (q *QQ) adminCommand(msg Incoming) (string, bool) {
	prefix, rest := splitWord(strings.TrimSpace(msg.Text))
	owner := !msg.IsGroup && slices.Contains(q.cfg.OwnerQQ, msg.UserID)
	if prefix != "/a" {
		if !owner {
			return "", false
		}
		rest = strings.TrimSpace(msg.Text)
	}
	cmd, arg := splitWord(rest)
	switch cmd {
	case "关心", "群设置", "管理", "开启群", "关闭群", "群列表", "拉黑", "解除拉黑", "黑名单":
	default:
		return "", false
	}
	if !owner {
		return "", true
	}
	if cmd == "关心" {
		return q.careCommand(msg, arg), true
	}
	if cmd == "管理" {
		return q.help(msg, "管理"), true
	}
	group := cmd == "开启群" || cmd == "关闭群" || cmd == "群列表"
	if group && !q.cfg.ManagedGroups {
		return "未启用私聊管理群名单。", true
	}

	m := q.chat.sessions
	m.mu.Lock()
	defer m.mu.Unlock()
	if cmd == "群设置" {
		return q.editGroup(arg), true
	}
	next := m.state
	ids := &next.Blocked
	if group {
		ids = &next.Groups
	}
	if cmd == "群列表" || cmd == "黑名单" {
		var lines []string
		for _, id := range *ids {
			lines = append(lines, strconv.FormatInt(id, 10))
		}
		if len(lines) == 0 {
			return cmd + "为空。", true
		}
		return cmd + "：\n" + strings.Join(lines, "\n"), true
	}
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != arg {
		return "请在命令后加空格和实际号码。\n" + q.help(msg, "管理"), true
	}
	if !group && (slices.Contains(q.cfg.OwnerQQ, id) || slices.Contains(q.cfg.FullAccessQQ, id)) {
		return "不能拉黑管理员。", true
	}
	if !group && slices.Contains(q.cfg.IgnoredUsers, id) {
		return "该账号在配置文件的固定忽略名单中。", true
	}
	add := cmd == "开启群" || cmd == "拉黑"
	if add != slices.Contains(*ids, id) {
		*ids = slices.Clone(*ids)
		if add {
			*ids = append(*ids, id)
			slices.Sort(*ids)
		} else {
			*ids = slices.DeleteFunc(*ids, func(n int64) bool { return n == id })
		}
		if err := saveJSON(m.path, next); err != nil {
			return "名单保存失败，原配置未变。", true
		}
		m.state = next
	}
	if cmd == "关闭群" || cmd == "拉黑" {
		for k, b := range q.bursts {
			if (group && k.group == id) || (!group && k.user == id) {
				q.clear(k, b)
			}
		}
		for k, job := range q.running {
			if (group && k.group == id) || (!group && job.user == id) {
				job.cancel()
			}
		}
	}
	if cmd == "拉黑" {
		for _, g := range q.groups {
			g.lines = slices.DeleteFunc(g.lines, func(l line) bool { return l.user == id })
		}
	}
	if cmd == "关闭群" {
		delete(q.groups, id)
	}
	if cmd == "开启群" && next.Profiles[id].active(q.cfg) && next.Profiles[id].frequency(q.cfg) > 0 {
		return fmt.Sprintf("群 %d 已开启回复和主动插话。", id), true
	}
	return fmt.Sprintf("已%s %d。", cmd, id), true
}
