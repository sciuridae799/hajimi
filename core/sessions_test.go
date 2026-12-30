package core_test

import (
	"errors"
	"path/filepath"
	"testing"

	"hajimi-go/core"
)

func TestSessionManager(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "sessions.json")
	manager, err := core.OpenSessionManager(path)
	if err != nil {
		t.Fatal(err)
	}
	send := func(msg core.Incoming, text string) core.SessionResult {
		t.Helper()
		msg.Text = text
		r, err := manager.Handle(msg)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s 用户%d %q → 当前 #%d，消息 %d 条，预览 %q",
			msg.Channel, msg.UserID, text, r.Current.ID, r.Current.Messages, r.Current.Preview)
		return r
	}

	alice := core.Incoming{Channel: "qq", UserID: 7}
	first := send(alice, "分析   日志").Current
	if first != (core.Session{ID: 1, Preview: "分析 日志", Messages: 1}) {
		t.Fatal(first)
	}
	if got := send(alice, "/a new").Current; got.ID != 0 || got.Messages != 0 {
		t.Fatal(got)
	}
	if got := send(alice, "/a ls"); got.Current.ID != 0 || len(got.Sessions) != 1 {
		t.Fatal(got)
	}
	if got := send(alice, "另一个话题").Current; got.ID != 2 {
		t.Fatal(got)
	}
	send(alice, "/a 1")
	bob := core.Incoming{Channel: "qq", UserID: 8}
	if got := send(bob, "/a ls"); len(got.Sessions) != 0 {
		t.Fatal(got)
	}
	bob.Text = "/a 1"
	if _, err := manager.Handle(bob); !errors.Is(err, core.ErrSessionNotFound) {
		t.Fatalf("跨用户切换应失败，实际错误 %v", err)
	}

	group := core.Incoming{Channel: "qq", IsGroup: true, GroupID: 42, AtBot: true, UserID: 7, FullAccess: true}
	shared := send(group, "/a new 讨论方案").Current
	group.UserID, group.FullAccess = 8, false
	if got := send(group, "接着聊").Current; got.ID != shared.ID || got.Messages != 2 {
		t.Fatal(got)
	}
	group.GroupID = 43
	if got := send(group, "/a ls"); len(got.Sessions) != 0 {
		t.Fatal(got)
	}
	send(group, "另一个群")

	manager, err = core.OpenSessionManager(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := send(alice, "/a ls"); got.Current != first || len(got.Sessions) != 2 || got.Sessions[1].Preview != "另一个话题" {
		t.Fatal(got)
	}
	if got := send(alice, "继续分析").Current; got.ID != 1 || got.Messages != 2 {
		t.Fatal(got)
	}
	if got := send(bob, "/a new").Current; got.ID != 0 {
		t.Fatal(got)
	}
}
