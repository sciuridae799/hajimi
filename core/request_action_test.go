package core

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func permissionQQ(t *testing.T) *QQ {
	t.Helper()
	cfg := Config{ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}, FullAccessQQ: []int64{9}, ManagedGroups: true,
		StatePath: filepath.Join(t.TempDir(), "sessions.json"), Tools: ToolConfig{Enabled: true, OwnerOnly: true},
		Interactions: InteractionConfig{Mentions: true, Poke: true}, Features: FeatureConfig{Outbound: true}}
	sm, err := cfg.OpenSessionManager()
	if err != nil {
		t.Fatal(err)
	}
	sm.state.Groups = []int64{42}
	sm.state.Blocked = []int64{12}
	return (&Chat{sessions: sm}).QQ(t.Context())
}

func TestMemberActionScope(t *testing.T) {
	q := permissionQQ(t)
	var sent []string
	m := Incoming{Channel: "qq", UserID: 7, IsGroup: true, GroupID: 42, AtBot: true, qq: q, messageID: 1, selfID: 99, Text: "叫青柠并戳一下"}
	m.lookup = func(_ context.Context, action, args string) object {
		if action == "get_group_member_list" {
			return object{"ok": true, "result": []any{object{"user_id": 11, "card": "27-青柠"}, object{"user_id": 12, "card": "小蓝"}}}
		}
		if !strings.Contains(args, "11") || !strings.Contains(args, "42") {
			t.Errorf("unexpected target %s", args)
		}
		sent = append(sent, action)
		return object{"ok": true, "result": object{"message_id": 66}}
	}
	s := toolScope{cfg: q.cfg.Tools, renderTurn: &turn{ctx: t.Context(), msg: m, cmd: Command{Kind: Ask}}}
	r := requestedAction{Action: "both", Target: "青柠"}
	for _, user := range []int64{8, 9} {
		s.renderTurn.msg.UserID = user
		if s.canAddressMember() || s.canManage() {
			t.Fatalf("non-owner %d got owner tools", user)
		}
		s.applyRequest("qq_mention", r)
	}
	s.renderTurn.msg = m
	s.renderTurn.msg.AtBot = false
	if s.canAddressMember() {
		t.Fatal("passive message authorized")
	}
	s.renderTurn.msg = m
	s.renderTurn.msg.Text = "叫小蓝"
	s.applyRequest("qq_mention", requestedAction{Action: "at", Target: "小蓝"})
	if len(sent) != 0 {
		t.Fatal(sent)
	}
	s.renderTurn.msg = m
	s.renderTurn.msg.messageID = 2
	for range 2 {
		s.applyRequest("qq_mention", r)
	}
	if !slices.Equal(sent, []string{"send_group_msg", "group_poke"}) {
		t.Fatal(sent)
	}
}

func TestConfirmationScope(t *testing.T) {
	q := permissionQQ(t)
	m := Incoming{Channel: "qq", UserID: 7, FriendPrivate: true, qq: q, messageID: 1}
	prepare := func() string {
		p := q.prepareConfirmation(m, requestedAction{Action: "代发群", Target: "42", Value: "测试"}, "预览")
		_, rest, ok := strings.Cut(p, "「确认 ")
		code, _, end := strings.Cut(rest, "」")
		if !ok || !end || !confirmationCode.MatchString(code) {
			t.Fatal("missing confirmation code")
		}
		return "确认 " + code
	}
	sent := 0
	confirm := func(user, id int64, text string) string {
		r := <-q.Submit(QQEvent{Incoming: Incoming{Channel: "qq", UserID: user, FriendPrivate: true, Text: text}, MessageID: id, Lookup: func(_ context.Context, k, args string) object {
			if k != "send_group_msg" || !strings.Contains(args, "42") || !strings.Contains(args, "测试") {
				t.Errorf("unexpected action %s %s", k, args)
			}
			sent++
			return object{"ok": true, "result": object{"message_id": 123}}
		}})
		return r.Reply
	}
	code := prepare()
	if !strings.Contains(confirm(9, 2, code), "无效") || sent != 0 {
		t.Fatal("wrong sender")
	}
	if confirm(7, 3, code) != "QQ 已确认发送。" || sent != 1 {
		t.Fatal("not delivered once")
	}
	if !strings.Contains(confirm(7, 4, code), "无效") || sent != 1 {
		t.Fatal("replayed")
	}
	code = prepare()
	a, _ := q.directory.Load(pendingKey{0, 7})
	a.(*pendingAction).until = time.Now().Add(-time.Second)
	if !strings.Contains(confirm(7, 5, code), "失效") || sent != 1 {
		t.Fatal("expired")
	}
}
