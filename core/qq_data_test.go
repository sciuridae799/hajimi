package core

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestHistorySameSecondAndFallback(t *testing.T) {
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "s.json"), ManagedGroups: true, ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}}
	q := (&Chat{sessions: &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}}).QQ(t.Context())
	p := &part{}
	p.UserID = 7
	calls := 0
	p.Lookup = func(ctx context.Context, kind, raw string) object {
		calls++
		if kind == "reply" {
			return nil
		}
		if kind == "get_friend_list" {
			return object{"ok": true, "result": []any{object{"user_id": 99, "nickname": "Lily", "remark": "小白花"}}}
		}
		var args object
		if json.Unmarshal([]byte(raw), &args) != nil {
			t.Fatal(raw)
		}
		end := -number(field(args, "message_id"))
		if end == 0 {
			end = 100
		}
		var rows []any
		for i := max(1, end-number(field(args, "count"))+1); i <= end; i++ {
			row := object{"sender": object{"user_id": 7, "card": "小星星", "nickname": "闪闪发光"}, "message_id": -i, "time": 888, "raw_message": fmt.Sprint("正文", i)}
			if kind == "get_group_msg_history" {
				row["group_id"] = 42
				row["message_seq"] = i
			}
			rows = append(rows, row)
		}
		return object{"ok": true, "result": object{"messages": rows}}
	}
	for _, chat := range []string{"42", "私聊"} {
		for _, n := range []int{20, 40, 60} {
			r := q.history(t.Context(), p, "同步", chat, "--limit 20")
			if !strings.Contains(r, fmt.Sprintf("缓存 %d 条", n)) {
				t.Fatal(chat, r)
			}
		}
		start := calls
		for _, query := range []string{"--sender 小星星", "闪闪发光", "小星星"} {
			r := q.history(t.Context(), p, "搜索", chat, query+" --cache-only --limit 2")
			if !strings.Contains(r, "#-99 ") || !strings.Contains(r, "#-100 ") || strings.Index(r, "#-99 ") > strings.Index(r, "#-100 ") {
				t.Fatal(chat, r)
			}
		}
		if r := q.messagePreview(t.Context(), p, chat, "-99 --cache-only"); !strings.Contains(r.Reply, "正文99") || calls != start {
			t.Fatal(r.Reply, calls, start)
		}
		if r := q.messagePreview(t.Context(), p, chat, "-99"); !strings.Contains(r.Reply, "正文99") {
			t.Fatal(r.Reply)
		}
	}
	q.recallHistory(42, 7, -99)
	if r := q.messagePreview(t.Context(), p, "42", "-99"); strings.Contains(r.Reply, "正文99") {
		t.Fatal("撤回消息仍可读")
	}
	if r := q.directoryTask(t.Context(), p, "好友 小白花"); !strings.Contains(r.Reply, "Lily") {
		t.Fatal(r)
	}
}

func TestQQPreviewAndGroupProfile(t *testing.T) {
	in := 3300
	cfg := Config{SelectableModels: []string{"foo"}, ManagedGroups: true, ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}}
	m := &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}, Profiles: map[int64]groupProfile{42: {Voice: "transcript", ProactiveModel: "foo", ProactiveContext: 18, TypingMS: &in}}}}
	q := (&Chat{sessions: m}).QQ(t.Context())
	out := q.editGroup("42")
	for _, word := range []string{"语音 转写", "插话模型 foo", "插话上下文 18", "输入等待 3300"} {
		if !strings.Contains(out, word) {
			t.Fatal(out)
		}
	}
	cfg.SelectableModels = []string{"bar"}
	if p := cfg.groupSettings(m.state.Profiles, 42); p.ProactiveModel != "" {
		t.Fatalf("已移除的插话模型仍在生效 %q", p.ProactiveModel)
	}
	const pic = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	p := &part{}
	p.UserID = 7
	p.Lookup = func(ctx context.Context, kind, raw string) object {
		switch kind {
		case "reply":
			if raw == "1" {
				return object{"group_id": 42, "message": []any{object{"type": "forward", "data": object{"id": "a"}}}}
			}
		case "forward":
			if raw == "a" {
				return object{"messages": []any{object{"type": "text", "data": object{"text": "一级"}}, object{"type": "forward", "data": object{"id": "b"}}}}
			}
			return object{"messages": []any{object{"type": "text", "data": object{"text": "二级"}}}}
		case "get_essence_msg_list":
			return object{"ok": true, "result": []any{object{"message_id": 2, "sender_id": 31, "content": []any{object{"type": "file", "data": object{"file_name": "a.txt", "base64": "bG9jYWw="}}}}, object{"message_id": 3, "group_id": 43, "sender_id": 31, "content": "别的群"}}}
		case "get_group_root_files":
			return object{"ok": true, "result": object{"files": []any{object{"file_id": "img", "file_name": "test.png"}}}}
		case "get_group_file_url":
			return object{"ok": true, "result": object{"base64": pic}}
		}
		return nil
	}
	if v := q.messagePreview(t.Context(), p, "42", "1 --depth 1"); !strings.Contains(v.Reply, "一级") || strings.Contains(v.Reply, "二级") {
		t.Fatal(v)
	}
	if v := q.messagePreview(t.Context(), p, "42", "1 --depth 2"); !strings.Contains(v.Reply, "二级") {
		t.Fatal(v)
	}
	if v := q.messagePreview(t.Context(), p, "42", "2 附件"); !strings.Contains(v.Reply, "local") {
		t.Fatal(v)
	}
	if v := q.messagePreview(t.Context(), p, "42", "3 附件"); strings.Contains(v.Reply, "别的群") {
		t.Fatal(v)
	}
	s := qqReadScope{ctx: t.Context(), client: &modelClient{deepseek: true}, files: true, msg: Incoming{Channel: "qq", UserID: 7, IsGroup: true, GroupID: 42, lookup: p.Lookup, qq: q}, remaining: 3, chars: 500}
	got := s.read("qq_read_file", json.RawMessage(`{"query":"test.png"}`))
	if len(s.picture) != 2 || field(dict(s.picture[1]["image_url"]), "url") != "data:image/png;base64,"+pic {
		t.Fatal(got)
	}
}
