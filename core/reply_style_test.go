package core

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReplyStyleAccessAndPersistence(t *testing.T) {
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "sessions.json"), ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}, FullAccessQQ: []int64{8}, Tools: ToolConfig{Enabled: true, OwnerOnly: true}}
	sm, err := cfg.OpenSessionManager()
	if err != nil {
		t.Fatal(err)
	}
	q := (&Chat{sessions: sm}).QQ(t.Context())
	scope := func(user, group int64, friend bool) toolScope {
		msg := Incoming{Channel: "qq", UserID: user, GroupID: group, FriendPrivate: friend, IsGroup: group > 0, AtBot: group > 0, messageID: 1, qq: q, Text: "调整以后说话的语气"}
		// 即使上层误传 owner 也必须由真实事件复核身份和来源。
		return toolScope{owner: true, cfg: cfg.Tools, decision: &modelClient{}, renderTurn: &turn{msg: msg, cmd: Command{Kind: Ask}, ctx: t.Context()}}
	}
	owner := scope(7, 0, true)
	if !owner.canEditStyle() {
		t.Fatal("owner denied")
	}
	quoted := scope(7, 0, true)
	quoted.renderTurn.msg.refs = []referenceSource{{}}
	for _, s := range []toolScope{scope(7, 42, false), scope(8, 0, true), scope(9, 0, true), scope(7, 0, false), quoted} {
		if s.canEditStyle() || s.call("owner_reply_style", json.RawMessage("{}")) != "工具或路径未授权" {
			t.Fatal("unexpected style access")
		}
	}
	apply := func(e styleEdit) {
		t.Helper()
		st := sm.replyStyle()
		var old replyStyleState
		if st != nil {
			old = *st
		}
		rules, err := e.apply(old)
		if err != nil {
			t.Fatal(err)
		}
		sm.saveReplyStyle(owner.renderTurn, st, e, rules)
		if !slices.Equal(sm.replyStyle().Rules, rules) {
			t.Fatal("style not saved")
		}
	}
	initial := []styleRule{{"全局", "详略", "先给结论"}, {"主人私聊", "语气", "熟悉轻松"}, {"群聊", "日常", "幽默一点"}, {"普通群友", "称呼", "少用昵称"}}
	apply(styleEdit{Action: "update", Rules: initial})
	sm, err = cfg.OpenSessionManager()
	if err != nil {
		t.Fatal(err)
	}
	q = (&Chat{sessions: sm}).QQ(t.Context())
	for _, c := range []struct {
		user, group int64
		want        []int
	}{{7, 0, []int{0, 1}}, {8, 0, []int{0}}, {7, 42, []int{0, 2}}, {9, 42, []int{0, 2, 3}}} {
		prompt := scope(c.user, c.group, c.group == 0).renderTurn.msg.replyStylePrompt()
		for i, r := range initial {
			if strings.Contains(prompt, r.Text) != slices.Contains(c.want, i) {
				t.Fatalf("wrong scope for %v: %s", c, r.Scope)
			}
		}
	}
	apply(styleEdit{Action: "update", Rules: []styleRule{{"", "详略", "讲清来由"}}})
	if len(sm.replyStyle().Rules) != 4 || sm.replyStyle().Rules[0].Text != "讲清来由" {
		t.Fatal("merge")
	}
	apply(styleEdit{Action: "undo"})
	if !slices.Equal(initial, sm.replyStyle().Rules) {
		t.Fatal("undo")
	}
	apply(styleEdit{Action: "reset", Scope: "全部"})
	if len(sm.replyStyle().Rules) > 0 {
		t.Fatal("reset")
	}
}

func TestReplyBreaks(t *testing.T) {
	if got := chatBubbles("[split]\n说明\n甲\n[split]\n乙"); got != "说明\n甲\n[[split]]\n乙" {
		t.Fatal(got)
	}
	whole := strings.Repeat("完整的一段。", 35)
	for _, c := range []struct {
		body string
		n    int
	}{{whole, 1}, {"上句\n下句", 2}, {"甲[[split]]乙[[split]]丙", 3}, {"1. 一\n2. 二", 1}, {"```\nx\ny\n```", 1}} {
		if got := strings.Count(chatBubbles(c.body), "[[split]]") + 1; got != c.n {
			t.Errorf("got %d want %d", got, c.n)
		}
	}
}
