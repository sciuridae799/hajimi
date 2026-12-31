package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQQPageInputIsolation(t *testing.T) {
	q := permissionQQ(t)
	q.cfg.GroupContextDefaultLimit, q.cfg.GroupContextMaxChars = 10, 4000
	const link = "https://example.org/doc?section=morning#read"
	m := Incoming{Channel: "qq", GroupID: 42, UserID: 8, IsGroup: true, AtBot: true, messageID: 17,
		Text: "请解释 " + link, qq: q, lookup: func(context.Context, string, string) object { return nil }}
	cmd, key, err := q.chat.sessions.prepare(&m)
	if err != nil || cmd.Kind != Ask || cmd.Argument != "请解释 https://example.org/doc" {
		t.Fatal(cmd, err)
	}
	tr := &turn{ctx: t.Context(), msg: m, cmd: cmd}
	s := q.cfg.conversationTools(t.Context(), m, 1, false)
	s.renderTurn = tr
	if s.pageLink() != link {
		t.Fatal("原地址只应提供给读取器", s.pageLink())
	}
	result, err := q.chat.sessions.commit(key, cmd, nil, "已阅读", 8, tr)
	if err != nil {
		t.Fatal(err)
	}
	history, _ := q.chat.sessions.recentFor(result.Current.ID, 8, 11)
	raw, err := os.ReadFile(q.cfg.StatePath)
	if err != nil || len(history) != 2 || strings.Contains(fmt.Sprint(history), "morning") || strings.Contains(string(raw), "morning") {
		t.Fatal("地址参数被带入后续问答或会话文件", err)
	}
}

func TestQQDirectoryPagination(t *testing.T) {
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "state.json"), ChannelBackend: "qq_onebot", ManagedGroups: true, OwnerQQ: []int64{7}, Tools: ToolConfig{Enabled: true, OwnerOnly: true}, GroupContextMaxChars: 3000, GroupContextDefaultLimit: 15}
	q := (&Chat{sessions: &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}}).QQ(t.Context())
	lookup := func(_ context.Context, kind, args string) object {
		var a object
		json.Unmarshal([]byte(args), &a)
		var items []any
		switch kind {
		case "get_group_root_files":
			for i := 1; i <= 12; i++ {
				items = append(items, object{"file_id": fmt.Sprintf("q%02d", i), "file_name": fmt.Sprintf("资料%02d.txt", i)})
			}
			return object{"ok": true, "result": object{"files": items}}
		case "get_group_msg_history":
			start, end := 1, 50
			if field(a, "message_id") != "" {
				start, end = 0, 0
			}
			for i := start; i <= end; i++ {
				text := "日志"
				if i == 2 || i == 0 {
					text = "内容"
				}
				items = append(items, object{"message_id": 100 + i, "group_id": 42, "user_id": 8, "time": 1234 + i, "message": text})
			}
			return object{"ok": true, "result": object{"messages": items}}
		}
		return nil
	}
	m := Incoming{qq: q, Channel: "qq", GroupID: 42, IsGroup: true, AtBot: true, UserID: 7, lookup: lookup}
	s := cfg.conversationTools(t.Context(), m, 1, false)
	one := s.call("qq_files", json.RawMessage("{}"))
	two := s.call("qq_files", json.RawMessage(`{"offset":10}`))
	if !strings.Contains(one, "共匹配 12") || !strings.Contains(one, "--offset 10") || strings.Contains(one, "资料11") || strings.Contains(two, "资料10") || !strings.Contains(two, "资料12") || strings.Contains(two, "下一页") {
		t.Fatal(one, two)
	}
	p := &part{QQEvent: QQEvent{Incoming: Incoming{Channel: "qq", UserID: 7}, Lookup: lookup}}
	page := q.history(t.Context(), p, "搜索", "42", "内容 --limit 1 --json")
	if !strings.Contains(page, `"next_before":"102"`) || !strings.Contains(page, `"partial":true`) {
		t.Fatal(page)
	}
	last := q.history(t.Context(), p, "搜索", "42", "内容 --limit 1 --before 102 --json")
	if !strings.Contains(last, `"message_id":"100"`) || strings.Contains(last, "next_before") {
		t.Fatal(last)
	}
}

func TestMemeLookupByModel(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{path: filepath.Join(dir, "hajimi.toml"), ChannelBackend: "qq_onebot", AllowedGroups: []int64{42}, BanterGroups: []int64{42}, OwnerQQ: []int64{7}, Tools: ToolConfig{Enabled: true, OwnerOnly: true}}
	q := (&Chat{sessions: &SessionManager{config: &cfg}}).QQ(t.Context())
	m := Incoming{qq: q, Channel: "qq", IsGroup: true, AtBot: true, GroupID: 42, UserID: 7, Text: "这个晴天梗是什么意思", lookup: func(context.Context, string, string) object { return nil }}
	os.MkdirAll(filepath.Join(dir, "scripts/core"), 0700)
	if err := os.WriteFile(filepath.Join(dir, "scripts/core/memescope"), []byte("import sys\nprint(' '.join(sys.argv[1:]))"), 0600); err != nil {
		t.Fatal(err)
	}
	if !q.chat.sessions.authorize(&m) {
		t.Fatal("group")
	}
	for _, question := range []string{"晴天是什么梗", "最近有什么梗"} {
		p := &part{QQEvent: QQEvent{Incoming: m}}
		p.Text = question
		if got, ok := ParseIncoming(p.Incoming); !ok || got.Kind != Ask || got.Argument != p.Incoming.Text {
			t.Fatalf("查梗跳过了模型 %q", got)
		}
	}
	s := cfg.conversationTools(t.Context(), m, 1, false)
	if !strings.Contains(fmt.Sprint(s.definitions(false)), "qq_meme") {
		t.Fatal("missing lookup")
	}
	if got := s.call("qq_meme", json.RawMessage(`{"query":"晴天"}`)); !strings.Contains(got, "search 晴天") {
		t.Fatal(got)
	}
	if got := s.call("qq_meme", json.RawMessage(`{"query":"号码1234567"}`)); strings.Contains(got, "search") {
		t.Fatal(got)
	}
	if got := s.call("qq_meme", json.RawMessage(`{"action":"detail","query":"晴天"}`)); got != "detail 晴天" {
		t.Fatal(got)
	}
	m.IsGroup, m.AtBot, m.GroupID = false, false, 0
	for _, user := range []int64{7, 8} {
		m.UserID, m.Text = user, "晴天是什么梗"
		if got, ok := ParseIncoming(m); !ok || got.Kind != Ask || got.Argument != m.Text {
			t.Fatal("私聊绕过了模型", got)
		}
		m.Text = "晴天"
		s := cfg.conversationTools(t.Context(), m, 1, false)
		defs := fmt.Sprint(s.definitions(false))
		if !strings.Contains(defs, "qq_meme") || strings.Contains(defs, "qq_history") != (user == 7) || user == 8 && strings.Contains(defs, "read_text") {
			t.Fatal("私聊工具范围不符", defs)
		}
		if got := s.call("qq_meme", json.RawMessage(`{"query":"晴天"}`)); got != "search 晴天 --limit 5" {
			t.Fatal(got)
		}
		if got := s.call("qq_meme", json.RawMessage(`{"query":"昨天"}`)); strings.Contains(got, "search") {
			t.Fatal("查询了本轮未出现的词", got)
		}
		if user == 8 {
			q.chat.sessions.state.Blocked = []int64{user}
			if got := s.call("qq_meme", json.RawMessage(`{"action":"hot"}`)); got != "工具或路径未授权" {
				t.Fatal("拉黑后仍可调用", got)
			}
		}
	}
	m.UserID = 7
	m.Text = "/a 梗 搜索 晴天"
	if command, ok := ParseIncoming(m); !ok || command.Kind != Platform || command.Argument != "梗 搜索 晴天" {
		t.Fatal("显式查梗应直接执行")
	}
	m.jobGroup = new(int64)
	if cfg.memeAvailable(m) {
		t.Fatal("后台任务不应获得私聊查梗工具")
	}
}
