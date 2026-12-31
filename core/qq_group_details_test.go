package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestQQGroupDetails(t *testing.T) {
	cfg := Config{ChannelBackend: "qq_onebot", ManagedGroups: true, OwnerQQ: []int64{7}, MemberReadGroups: []int64{42}, GroupContextDefaultLimit: 15, Tools: ToolConfig{Enabled: true}}
	q := (&Chat{sessions: &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42, 43}}}}).QQ(t.Context())
	results := object{
		"_get_group_notice":    []any{object{"publish_time": 1700000000, "pinned": 1, "message": object{"text": "周五开会", "image": []any{object{"url": "secret"}}}}},
		"get_group_honor_info": object{"group_id": 42, "current_talkative": object{"nickname": "龙井", "day_count": 2}, "emotion_list": []any{object{"nickname": "毛峰"}}},
		"get_group_member_list": []any{
			object{"group_id": 42, "user_id": 11, "nickname": "甲", "last_sent_time": 0},
			object{"group_id": 42, "user_id": 12, "nickname": "乙", "join_time": 1700000000, "last_sent_time": 1800000000, "level": "18"},
			object{"group_id": 43, "user_id": 13, "nickname": "别群"},
		},
	}
	calls := 0
	lookup := func(_ context.Context, action, raw string) object {
		calls++
		var arg object
		if json.Unmarshal([]byte(raw), &arg) != nil || field(arg, "group_id") != "42" || action == "get_group_honor_info" && arg["type"] != "all" {
			t.Error(action, raw)
		}
		return object{"ok": true, "result": results[action]}
	}
	m := Incoming{Channel: "qq", UserID: 7, IsGroup: true, AtBot: true, GroupID: 42, lookup: lookup, qq: q}
	ask := func(line string) string {
		m.Text = line
		return (<-q.Submit(QQEvent{Incoming: m, Lookup: lookup})).Reply
	}
	for line, want := range map[string]string{"/a QQ 公告": "[置顶] [1 张图] 周五开会", "/a QQ 荣誉 龙王": "龙井（2 天）", "/a QQ 荣誉 快乐": "毛峰", "/a QQ 活跃 --limit 1": "乙　等级 18　入群 2023", "/a QQ 活跃 --offset 1": "最后发言 --"} {
		if got := ask(line); !strings.Contains(got, want) || strings.Contains(got, "别群") || strings.Contains(got, "secret") {
			t.Fatal(line, got)
		}
	}
	if got := cfg.conversationTools(t.Context(), m, 1, true).call("qq_activity", json.RawMessage(`{"query":"乙"}`)); !strings.Contains(got, "等级 18") {
		t.Fatal(got)
	}
	m.UserID = 8
	n := calls
	ask("/a QQ 活跃")
	if calls != n {
		t.Fatal("成员越权")
	}
	m.UserID, m.IsGroup, m.GroupID = 7, false, 0
	if got := ask("/a QQ 公告 42 --json"); !json.Valid([]byte(got)) || strings.Contains(got, "secret") {
		t.Fatal(got)
	}
	results["get_group_honor_info"] = object{"group_id": 42}
	if got := ask("/a QQ 荣誉 42"); !strings.Contains(got, "暂未返回") {
		t.Fatal(got)
	}
}

func TestManagedGroupDefaults(t *testing.T) {
	cfg := Config{StatePath: t.TempDir() + "/sessions.json", ChannelBackend: "qq_onebot", ManagedGroups: true, OwnerQQ: []int64{7}, Tools: ToolConfig{Enabled: true, OwnerOnly: true},
		ManagedDefaults: ManagedGroupDefaults{MemberRead: true, Banter: true, DualAudio: true}}
	sm, err := cfg.OpenSessionManager()
	if err != nil {
		t.Fatal(err)
	}
	q := (&Chat{sessions: sm}).QQ(t.Context())
	admin := func(text string) {
		t.Helper()
		if _, ok := q.adminCommand(Incoming{Channel: "qq", UserID: 7, Text: text}); !ok {
			t.Fatal(text)
		}
	}
	member := Incoming{qq: q, Channel: "qq", IsGroup: true, AtBot: true, GroupID: 42, UserID: 9}
	if q.groupDirectoryMember(member) {
		t.Fatal("未开启的群获得权限")
	}
	admin("开启群 42")
	if !sm.authorize(&member) || !member.profile.Banter || member.profile.Voice != "both" || !q.memberCanRead(member, "成员") || !q.memberCanRead(member, "下载") || q.memberCanRead(member, "精华") || q.groupDirectoryOwner(member) {
		t.Fatal("新群默认权限不符")
	}
	admin("群设置 42 玩梗 关")
	admin("群设置 42 语音 转写")
	if !sm.authorize(&member) || member.profile.Banter || member.profile.Voice != "transcript" {
		t.Fatal("覆盖了单群设置")
	}
	admin("关闭群 42")
	if sm.authorize(&member) || q.groupDirectoryMember(member) {
		t.Fatal("关闭群后未收回权限")
	}
	q.cfg.ManagedGroups = false
	q.cfg.AllowedGroups = []int64{42}
	p := q.cfg.groupSettings(nil, 42)
	if p.Banter || p.Voice != "" || q.groupDirectoryMember(member) {
		t.Fatal("默认值影响未启用动态白名单的配置")
	}
}
