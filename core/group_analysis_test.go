package core

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGroupAnalysisHistory(t *testing.T) {
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "sessions.json"), ManagedGroups: true, ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}, IgnoredUsers: []int64{12}}
	chat := Chat{sessions: &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}}
	q := chat.QQ(t.Context())
	calls := 0
	lookup := func(ctx context.Context, kind, raw string) object {
		calls++
		var args object
		if json.Unmarshal([]byte(raw), &args) != nil || kind != "get_group_msg_history" || number(field(args, "group_id")) != 42 {
			t.Errorf("错误调用 %s %s", kind, raw)
			return nil
		}
		stamp := time.Now().Unix() - 60
		row := func(id, user int, name, body string, prefix ...any) object {
			return object{"group_id": 42, "sender": object{"user_id": user, "nickname": name}, "time": stamp + int64(id), "message_id": id, "message": append(prefix, object{"type": "text", "data": object{"text": body}})}
		}
		other := row(9, 8, "小林", "跨群")
		other["group_id"] = 43
		return object{"ok": true, "result": object{"messages": []any{
			row(1, 8, "小林", "红豆冰"),
			row(2, 9, "小周", "红豆冰", object{"type": "at", "data": object{"qq": "8"}}, object{"type": "reply", "data": object{"id": "1"}}),
			row(3, 9, "小周", "约好八点吃饭"),
			row(4, 12, "忽略", "不要看到我"),
			row(5, 99, "机器人", "红豆冰"), other,
		}}}
	}
	ask := func(group, user int64, text string) string {
		e := QQEvent{SelfID: 99, Incoming: Incoming{Channel: "qq", IsGroup: group != 0, GroupID: group, UserID: user, AtBot: group != 0, Text: text}, MessageID: 75, Lookup: lookup}
		return (<-q.Submit(e)).Reply
	}
	if s := ask(42, 8, "/a QQ 日报"); !strings.Contains(s, "管理员") || calls != 0 {
		t.Fatal(s, calls)
	}
	if s := ask(0, 7, "/a QQ 补课 43"); !strings.Contains(s, "已开启") || calls != 0 {
		t.Fatal(s, calls)
	}
	if s := ask(42, 7, "/a QQ 关系"); !strings.Contains(s, "小周 → 小林  1 条") || !strings.Contains(s, "共 3 条") || calls != 1 {
		t.Fatal(s, calls)
	}
	if s := ask(42, 7, "/a QQ 日报 2h --cache-only"); !strings.Contains(s, "2 人参与") || !strings.Contains(s, "小周 2 条") || strings.Contains(s, "约好八点吃饭") {
		t.Fatal(s)
	}
	q = chat.QQ(t.Context())
	for cmd, want := range map[string]string{
		"/a QQ 补课 42 2h --cache-only":  "共 3 条",
		"/a QQ 群梗 42 --cache-only":     "红豆冰  2 次",
		"/a QQ 考古 42 红豆冰 --cache-only": "小林 #1",
		"/a QQ 关系 42 7d --cache-only":  "小周 → 小林",
	} {
		s := ask(0, 7, cmd)
		if !strings.Contains(s, want) || calls != 1 || strings.Contains(s, "跨群") || strings.Contains(s, "忽略") {
			t.Fatal(cmd, s, calls)
		}
	}
	q.recallHistory(42, 8, 1)
	if s := ask(0, 7, "/a QQ 考古 42 红豆冰 --cache-only"); !strings.Contains(s, "命中 1 条") || strings.Contains(s, "小林") {
		t.Fatal(s)
	}
}
