package core

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestHistoryRecallDuringSync(t *testing.T) {
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "s.json"), ManagedGroups: true, ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}}
	c := Chat{sessions: &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}}
	q := c.QQ(t.Context())
	p := &part{}
	p.UserID = 7
	const body = "旧同步不应恢复我"
	for _, key := range []string{"group-42", "private-7"} {
		if _, err := q.historyCache(t.Context(), key, object{"rows": []historyRow{{ID: "-8", Sender: "7", Text: body, Time: 100}}}); err != nil {
			t.Fatal(err)
		}
	}
	pending, release := make(chan struct{}), make(chan struct{})
	p.Lookup = func(_ context.Context, kind, raw string) object {
		if kind == "get_group_msg_history" {
			select {
			case <-pending:
			default:
				close(pending)
			}
			<-release
		}
		m := object{"message_id": -8, "time": 100, "user_id": 7, "raw_message": body}
		if kind == "get_group_msg_history" {
			m["group_id"] = 42
		}
		return object{"ok": true, "result": object{"messages": []any{m}}}
	}
	reply := make(chan string, 1)
	go func() { reply <- q.history(t.Context(), p, "搜索", "42", body) }()
	<-pending
	<-q.Submit(QQEvent{Notice: "recall", MessageID: -8, Incoming: Incoming{IsGroup: true, GroupID: 42, Channel: "qq", UserID: 7}})
	close(release)
	if got := <-reply; strings.Contains(got, body) {
		t.Fatal(got)
	}
	if got := q.history(t.Context(), p, "搜索", "私聊", body+" --cache-only"); !strings.Contains(got, body) {
		t.Fatal(got)
	}
	<-q.Submit(QQEvent{Notice: "recall", MessageID: -8, Incoming: Incoming{Channel: "qq", UserID: 7}})
	quoted := q.historyLookup(func(context.Context, string, string) object {
		<-q.Submit(QQEvent{Notice: "recall", MessageID: 11, Incoming: Incoming{IsGroup: true, GroupID: 42, Channel: "qq", UserID: 7}})
		return object{"group_id": 42, "raw_message": body}
	}, 42, 7)
	if quoted(t.Context(), "reply", "11") != nil {
		t.Fatal("等待引用时撤回的消息仍可见")
	}
	q = c.QQ(t.Context())
	for _, scope := range []string{"42", "私聊"} {
		if got := q.history(t.Context(), p, "缓存", scope, ""); !strings.Contains(got, "缓存 0 条") {
			t.Fatal(got)
		}
		if got := q.history(t.Context(), p, "清缓存", scope, ""); !strings.Contains(got, "已清空") {
			t.Fatal(got)
		}
		for _, filter := range []string{body + " --sync", body + " --cache-only", body + " --before 55"} {
			if got := q.history(t.Context(), p, "搜索", scope, filter); !strings.Contains(got, "没有匹配") {
				t.Fatal(got)
			}
		}
	}
}

func TestHistorySyncProgress(t *testing.T) {
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "s.json"), ManagedGroups: true, ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}}
	q := (&Chat{sessions: &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}}).QQ(t.Context())
	p := &part{}
	p.UserID = 7
	calls := 0
	p.Lookup = func(_ context.Context, kind, raw string) object {
		calls++
		var args object
		if json.Unmarshal([]byte(raw), &args) != nil || kind != "get_group_msg_history" {
			t.Fatal(kind)
		}
		end := number(field(args, "message_id"))
		if end == 0 {
			end = 90
		}
		var rows []any
		for i := max(1, end-number(field(args, "count"))+1); i <= end; i++ {
			sender := 7
			if i == 10 {
				sender = 9
			}
			rows = append(rows, object{"group_id": 42, "message_id": i, "user_id": sender, "time": 100 + i, "raw_message": "示例内容"})
		}
		return object{"ok": true, "result": object{"messages": rows}}
	}
	ask := func(cmd, arg string) string { return q.history(t.Context(), p, cmd, "42", arg) }
	if got := ask("历史", "--sender 9 --limit 1"); calls != 2 || !strings.Contains(got, "#10 ") {
		t.Fatal(got, calls)
	}
	ask("清缓存", "")
	for _, count := range []string{"10", "20", "30"} {
		if got := ask("同步", "--limit 10"); !strings.Contains(got, "缓存 "+count+" 条") {
			t.Fatal(got)
		}
	}
	ask("清缓存", "")
	calls = 0
	if got := ask("搜索", "示例内容 --limit 1"); !strings.Contains(got, "#90 ") || calls != 1 {
		t.Fatal(got, calls)
	}
	if got := ask("搜索", "示例内容 --limit 1 --sync"); !strings.Contains(got, "#90 ") || calls != 3 {
		t.Fatal(got, calls)
	}
	if got := ask("历史", "--cache-only --sender 9 --limit 1"); !strings.Contains(got, "#10 ") || calls != 3 {
		t.Fatal(got, calls)
	}
}
