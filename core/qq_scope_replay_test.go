package core

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestGroupDirectoryOwnerScopeAndExport(t *testing.T) {
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "s.json"), ChannelBackend: "qq_onebot", ManagedGroups: true, GroupContextDefaultLimit: 15, GroupContextMaxChars: 3000, OwnerQQ: []int64{7}, FullAccessQQ: []int64{8}, Tools: ToolConfig{Enabled: true, OwnerOnly: true}}
	q := (&Chat{sessions: &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42, 43}}}}).QQ(t.Context())
	lookup := func(_ context.Context, action, args string) object {
		var arg object
		if json.Unmarshal([]byte(args), &arg) != nil || field(arg, "group_id") != "42" {
			t.Errorf("unexpected destination %s %s", action, args)
			return nil
		}
		var result any
		switch action {
		case "get_group_info":
			result = object{"group_id": 42, "group_name": "园艺社", "member_count": 6}
		case "get_group_member_list":
			result = []any{object{"group_id": 42, "user_id": 8, "card": "橘子"}, object{"group_id": 43, "user_id": 9, "card": "别群"}}
		case "get_essence_msg_list":
			result = []any{object{"group_id": 42, "message_id": 15, "sender_id": 8, "content": "花期"}}
		case "get_group_root_files":
			result = object{"files": []any{object{"file_id": "abc", "file_name": "花期.txt"}}}
		case "get_group_file_url":
			result = object{"base64": "bG9jYWw="}
		case "get_group_msg_history":
			result = object{"messages": []any{object{"group_id": 42, "time": 1234, "message_id": 15, "user_id": 8, "message": []any{
				object{"type": "text", "data": object{"text": "花期"}}, object{"type": "image", "data": object{"file": "x.png", "base64": "secret", "url": "https://example.invalid/secret"}}, object{"type": "at", "data": object{"qq": "8"}},
			}}}}
		default:
			t.Errorf("unexpected api %s", action)
		}
		return object{"ok": true, "result": result}
	}
	msg := Incoming{Channel: "qq", GroupID: 42, IsGroup: true, AtBot: true, UserID: 7, qq: q, lookup: lookup, groupContext: []line{{id: 15}}}
	s := cfg.conversationTools(t.Context(), msg, 1, true)
	if s.qq == nil || !s.qq.files || !s.qq.seen[15] || s.owner || s.task || s.call("list_files", json.RawMessage(`{"path":"owner/"}`)) != "工具或路径未授权" {
		t.Fatalf("wrong scope %+v", s)
	}
	for fn, want := range map[string]string{"qq_members": "橘子", "qq_group_info": "成员 6", "qq_essence": "花期", "qq_files": "花期.txt", "qq_read_file": "local"} {
		args := json.RawMessage(`{}`)
		if fn == "qq_read_file" {
			args = json.RawMessage(`{"query":"花期.txt"}`)
		}
		if got := s.call(fn, args); !strings.Contains(got, want) || strings.Contains(got, "别群") {
			t.Fatal(fn, got)
		}
	}
	for _, m := range []Incoming{
		{Channel: "qq", IsGroup: true, GroupID: 42, UserID: 8, AtBot: true},
		{Channel: "qq", IsGroup: true, GroupID: 42, UserID: 7, proactive: true},
		{Channel: "qq", IsGroup: true, GroupID: 44, UserID: 7, AtBot: true},
		{Channel: "qq", UserID: 8},
	} {
		m.qq, m.lookup = q, lookup
		s := cfg.conversationTools(t.Context(), m, 1, true)
		s.renderTurn = &turn{ctx: t.Context(), msg: m}
		if s.call("qq_members", json.RawMessage(`{}`)) != "工具或路径未授权" || s.call("qq_files", json.RawMessage(`{}`)) != "工具或路径未授权" {
			t.Fatal("directory visible")
		}
		if !m.IsGroup && (len(s.definitions(false)) != 2 || s.call("qq_help", json.RawMessage(`{"topic":"QQ"}`)) == "工具或路径未授权") {
			t.Fatal("guest help missing")
		}
	}
	run := func(m Incoming, line string) string {
		m.Text = "/a QQ " + line
		return (<-q.Submit(QQEvent{Incoming: m, Lookup: lookup})).Reply
	}
	if got := run(msg, "成员"); !strings.Contains(got, "橘子") {
		t.Fatal(got)
	}
	if got := run(msg, "导出 42"); strings.Contains(got, "花期") {
		t.Fatal(got)
	}
	owner := Incoming{Channel: "qq", UserID: 7}
	if got := run(owner, "同步 42"); !strings.Contains(got, "缓存 1 条") {
		t.Fatal(got)
	}
	got := run(owner, "导出 42 --cache-only")
	if !json.Valid([]byte(got)) || !strings.Contains(got, "x.png") || !strings.Contains(got, `"qq":"8"`) || strings.Contains(got, "secret") {
		t.Fatal(got)
	}
	q.recallHistory(42, 8, 15)
	if got := run(owner, "历史 42 --json"); !json.Valid([]byte(got)) || strings.Contains(got, "花期") || strings.Contains(got, "x.png") {
		t.Fatal(got)
	}
	if got := run(msg, "精华"); strings.Contains(got, "花期") {
		t.Fatal(got)
	}

	cfg.MemberReadGroups = []int64{42}
	guest := msg
	guest.UserID = 9
	guestTools := cfg.conversationTools(t.Context(), guest, 1, true)
	declared := map[string]bool{}
	for _, tool := range guestTools.definitions(false) {
		declared[field(dict(tool["function"]), "name")] = true
	}
	for _, test := range []struct{ fn, args, command, want string }{
		{"qq_members", "{}", "成员", "橘子"},
		{"qq_files", "{}", "文件 花期", "花期.txt"},
		{"qq_read_file", `{"query":"花期.txt"}`, "下载 花期.txt", "local"},
	} {
		if !declared[test.fn] || !strings.Contains(guestTools.call(test.fn, json.RawMessage(test.args)), test.want) || !strings.Contains(run(guest, test.command), test.want) {
			t.Fatal("普通群友未获得本群查询", test.fn)
		}
	}
	for _, fn := range []string{"qq_group_info", "qq_essence", "qq_group_status", "owner_members", "list_files", "read_text"} {
		if declared[fn] || !strings.Contains(guestTools.call(fn, json.RawMessage("{}")), "未授权") && fn != "qq_group_status" {
			t.Fatal("额外权限", fn)
		}
	}
	if got := guestTools.call("qq_message", json.RawMessage(`{"id":"15","media":true}`)); got != "工具或路径未授权" {
		t.Fatal("获得消息附件权限", got)
	}
	if got := run(guest, "群资料"); strings.Contains(got, "园艺社") || strings.Contains(run(guest, "成员 --json"), "橘子") {
		t.Fatal("本群以外的权限被开放")
	}
	for _, m := range []Incoming{
		{Channel: "qq", IsGroup: true, GroupID: 43, UserID: 9, AtBot: true},
		{Channel: "qq", IsGroup: true, GroupID: 42, UserID: 9, AtBot: true, proactive: true},
		{Channel: "qq", UserID: 9},
	} {
		m.qq, m.lookup = q, lookup
		scope := cfg.conversationTools(t.Context(), m, 1, true)
		if scope.call("qq_members", json.RawMessage("{}")) != "工具或路径未授权" || strings.Contains(run(m, "成员"), "橘子") {
			t.Fatal("查询越界")
		}
	}
	q.chat.sessions.state.Groups = []int64{43}
	if guestTools.call("qq_files", json.RawMessage("{}")) != "工具或路径未授权" {
		t.Fatal("移出白名单后仍可查文件")
	}
}
