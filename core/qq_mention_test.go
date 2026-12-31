package core

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestMentionCommandOnly(t *testing.T) {
	cfg := Config{ManagedGroups: true, OwnerQQ: []int64{19418}, FullAccessQQ: []int64{29418}, ChannelBackend: "qq_onebot", Interactions: InteractionConfig{Mentions: true, OwnerCommandOnly: true}}
	s := &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}, Blocked: []int64{20}}}
	q := (&Chat{sessions: s}).QQ(t.Context())
	e := QQEvent{Incoming: Incoming{Channel: "qq", UserID: 19418, GroupID: 42, IsGroup: true, AtBot: true}}
	var target string
	e.Lookup = func(ctx context.Context, kind, ref string) object {
		var params object
		if json.Unmarshal([]byte(ref), &params) != nil || params["group_id"] != float64(42) {
			t.Error("wrong scope")
		}
		if kind == "get_group_member_list" {
			return object{"ok": true, "result": []any{object{"user_id": 19418}, object{"user_id": 12, "card": "小王", "nickname": "同名"}, object{"user_id": 13, "card": "同名"}, object{"user_id": 20}, object{"user_id": 50, "group_id": 1}}}
		}
		if kind != "send_group_msg" || target != "" {
			t.Error("unexpected send", kind)
		}
		a := params["message"].([]any)
		if len(a) != 1 || dict(a[0])["type"] != "at" {
			t.Error("expected one at")
		}
		target = field(dict(dict(a[0])["data"]), "qq")
		return object{"ok": true, "result": object{"message_id": -12}}
	}
	for input, want := range map[string]string{"/a 点名 小王": "12", "/a 点名 12": "12", "/a 点名 我": "19418", "/a 点名 [at:12]": "12", "/a 点名 全体成员": "", "/a 点名 同名": "", "/a 点名 [at:12] [at:13]": "", "/a 点名 20": "", "/a 点名 50": ""} {
		target = ""
		e.MessageID++
		e.Text = input
		r := <-q.Submit(e)
		if target != want || want != "" && r.Reply != "" {
			t.Fatal(input, target, r.Reply)
		}
		if want != "" {
			<-q.Submit(e)
		}
	}
	target = ""
	e.UserID = 29418
	e.MessageID++
	e.Text = "/a 点名 小王"
	if !strings.Contains((<-q.Submit(e)).Reply, "管理员") || target != "" {
		t.Fatal("wrong authority")
	}
	r := TaskResult{SessionResult: SessionResult{Command: Command{Kind: Ask}, Reply: "[at:29418]好"}}
	q.decorate(e.Incoming, nil, &r)
	if r.Mention != 0 {
		t.Fatal("model mention")
	}
}
func TestJoinOnlyConfiguredApplicant(t *testing.T) {
	cfg := Config{ManagedGroups: true, OwnerQQ: []int64{19418}, StatePath: filepath.Join(t.TempDir(), "s.json"), Features: FeatureConfig{Approvals: true}, JoinRules: []JoinRule{{Groups: []int64{42}, Users: []int64{19418}, Action: "approve"}}}
	q := (&Chat{sessions: &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}}).QQ(t.Context())
	for _, user := range []string{"29418", "19418"} {
		q.saveRequest(object{"user_id": user, "group_id": 42, "request_type": "group", "sub_type": "add", "flag": user}, nil)
	}
	rows, e := q.requests()
	if e != nil || len(rows) != 2 || rows[0].Due != 0 || rows[1].Decision != "同意" {
		t.Fatal(rows, e)
	}
}

func TestRemainingGroupMember(t *testing.T) {
	cfg := Config{ManagedGroups: true, ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}, Interactions: InteractionConfig{Mentions: true, OwnerCommandOnly: true}}
	q := (&Chat{sessions: &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}}).QQ(t.Context())
	e := QQEvent{SelfID: 99, Incoming: Incoming{Text: "/a 点名 另一个人", Channel: "qq", UserID: 7, GroupID: 42, IsGroup: true, AtBot: true}}
	for i, ids := range [][]int{{7, 99, 15}, {7, 99}, {7, 99, 15, 16}, {7, 15}, {99, 15}} {
		e.MessageID = int64(100 + i)
		sent := false
		e.Lookup = func(ctx context.Context, kind, ref string) object {
			if kind == "get_group_member_list" {
				var rows []any
				for _, id := range ids {
					rows = append(rows, object{"user_id": id})
				}
				return object{"ok": true, "result": rows}
			}
			if kind != "send_group_msg" || !strings.Contains(ref, `"qq":"15"`) {
				t.Error(kind, ref)
			}
			sent = true
			return object{"ok": true, "result": object{"message_id": 1}}
		}
		r := <-q.Submit(e)
		if sent != (i == 0) || (r.Reply == "") != sent {
			t.Fatal(i, r.Reply)
		}
	}
}

func TestRecallBetweenMentionAndPoke(t *testing.T) {
	q := permissionQQ(t)
	m := Incoming{Channel: "qq", UserID: 7, GroupID: 42, IsGroup: true, AtBot: true}
	p := &part{QQEvent: QQEvent{Incoming: m, SelfID: 99, MessageID: 123}}
	mentioned := false
	p.Lookup = func(_ context.Context, action, _ string) object {
		switch action {
		case "get_group_member_list":
			return object{"ok": true, "result": []any{object{"user_id": 11, "card": "青柠"}}}
		case "send_group_msg":
			mentioned = true
			<-q.Submit(QQEvent{Incoming: m, MessageID: p.MessageID, Notice: "recall"})
			return object{"ok": true, "result": object{"message_id": 66}}
		default:
			t.Errorf("撤回后仍发起 %s", action)
			return nil
		}
	}
	q.memberAction(t.Context(), p, "青柠", true, true)
	if !mentioned {
		t.Fatal("未点名")
	}
}
