package core

import (
	"context"
	"strings"
	"testing"
)

func TestNativeQQAndDirectoryReplay(t *testing.T) {
	cfg := Config{ManagedGroups: true, OwnerQQ: []int64{7}, ChannelBackend: "qq_onebot", Interactions: InteractionConfig{Stickers: true}}
	s := &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}
	q := (&Chat{sessions: s}).QQ(t.Context())
	e := QQEvent{Incoming: Incoming{UserID: 7, Channel: "qq"}, MessageID: 13}
	for text, want := range map[string]string{"给我贴表情": "face:14", "qq原生的贴表情": "face:14", "发个捂脸": "face:264", "请给我发个QQ原生的捂脸表情": "face:264", "/a 表情 捂脸": "face:264", "/捂脸": "face:264"} {
		e.Text = text
		if r := <-q.Submit(e); r.Err != nil || r.Reply != "" || r.Native != want || len(r.Images) != 0 {
			t.Fatal(text, r)
		}
	}
	e.Text = "给这条消息贴个赞"
	if r := <-q.Submit(e); !strings.Contains(r.Reply, "私聊不能") || r.Native != "" {
		t.Fatal(r)
	}
	e.Text = "发个捂脸表情包"
	if got := naturalCommand(&part{QQEvent: e}); got != "/a 贴纸 捂脸" {
		t.Fatal(got)
	}
	for _, text := range []string{"/捂脸", "[noquote] /捂脸", "解释 /捂脸", "「/捂脸」"} {
		r := TaskResult{SessionResult: SessionResult{Command: Command{Kind: Ask}, Reply: text}}
		q.decorate(e.Incoming, nil, &r)
		if (r.Native == "face:264") != (text == "/捂脸" || text == "[noquote] /捂脸") {
			t.Fatal(r)
		}
	}
	g := &groupLog{}
	aside := Incoming{IsGroup: true, proactive: true, Text: "哈哈"}
	for _, expected := range []string{"face:264", ""} {
		r := TaskResult{SessionResult: SessionResult{Command: Command{Kind: Ask}, Reply: "/捂脸"}}
		q.decorate(aside, g, &r)
		g.filterAside(aside, &r)
		if r.Native != expected || r.Reply != "" {
			t.Fatal(r)
		}
	}
	e.Lookup = func(ctx context.Context, kind, ref string) object {
		switch kind {
		case "get_group_member_list":
			return object{"ok": true, "result": []any{object{"group_id": 42, "user_id": 102, "nickname": "Alice", "card": "果酱", "title": "黑猫", "role": "admin"}, object{"group_id": 43, "user_id": 103, "nickname": "Alice"}}}
		case "get_essence_msg_list":
			var rows []any
			for i := 1; i <= 5; i++ {
				rows = append(rows, object{"message_id": i, "sender_time": 1800000000 + i, "sender_id": 8, "sender_nick": "Alice", "operator_id": 9, "operator_nick": "Bob", "content": []any{object{"type": "text", "data": object{"text": "Price List"}}}})
			}
			return object{"ok": true, "result": rows}
		}
		t.Error(kind)
		return nil
	}
	for _, query := range []string{"-q aliCE", "--query 黑猫", "果酱", "102"} {
		e.Text = "/a QQ 成员 42 " + query
		if r := <-q.Submit(e); !strings.Contains(r.Reply, "102 Alice") || strings.Contains(r.Reply, "103") {
			t.Fatal(r)
		}
	}
	e.Text = "/a QQ 精华 42 -q price list --sender 8 --operator 9 --since 1800000002 --until 1800000004 --order asc --limit 1 --offset 2"
	if r := <-q.Submit(e); !strings.Contains(r.Reply, "命中 3 条") || !strings.Contains(r.Reply, "#4 Alice(8)") || strings.Contains(r.Reply, "#3 ") {
		t.Fatal(r)
	}
	e.Text = "/a QQ 精华 42 --query bob --order desc --limit 1"
	if r := <-q.Submit(e); !strings.Contains(r.Reply, "#5 Alice(8)") || !strings.Contains(r.Reply, "--offset 1") {
		t.Fatal(r)
	}
	e.UserID = 8
	if r := <-q.Submit(e); !strings.Contains(r.Reply, "请由管理员") {
		t.Fatal(r)
	}
}
