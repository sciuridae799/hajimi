package core

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRequestAndReplyPolicy(t *testing.T) {
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "state.json"), ManagedGroups: true, OwnerQQ: []int64{99}, JoinRules: []JoinRule{{Group: 10, Contains: "确认", Decision: "同意", Delay: 60}}}
	m := &SessionManager{config: &cfg, state: sessionState{Groups: []int64{10}}}
	q := (&Chat{sessions: m}).QQ(t.Context())
	count := 0
	fake := func(ctx context.Context, kind, ref string) map[string]any {
		count++
		if kind == "get_group_system_msg" {
			return object{"ok": true, "result": []any{object{"group_id": "10", "flag": "two"}}}
		}
		if kind != "set_group_add_request" || !strings.Contains(ref, "two") {
			t.Fatalf("意外操作 %s", kind)
		}
		return object{"ok": true}
	}
	event := object{"request_type": "group", "sub_type": "add", "group_id": "10", "user_id": "12", "flag": "one", "comment": "确认"}
	q.saveRequest(event, fake)
	q.saveRequest(event, fake)
	if result := q.review(t.Context(), fake, "审批", "1 同意"); count != 0 || !strings.Contains(result, "未开启") {
		t.Fatal(result, count)
	}
	cfg.Features.Approvals = true
	event["flag"] = "two"
	q.saveRequest(event, fake)
	rows, e := q.requests()
	if e != nil || len(rows) != 2 || rows[0].Due != 0 || rows[1].Due < time.Now().Unix()+57 {
		t.Fatal(rows, e)
	}
	if result := q.review(t.Context(), fake, "审批", "1 同意"); count != 1 || !strings.Contains(result, "没有执行") {
		t.Fatal(result, count)
	}
	if result := q.review(t.Context(), fake, "审批", "2 同意"); count != 3 || !strings.Contains(result, "已确认") {
		t.Fatal(result, count)
	}
	q.review(t.Context(), fake, "审批", "2 同意")
	if count != 3 {
		t.Fatal("已处理的申请被重放")
	}
	cfg.Proactive.MaxStaleness = 1
	g := groupLog{lines: []line{{id: 5, user: 22}}}
	msg := Incoming{IsGroup: true, GroupID: 10, UserID: 33, proactive: true, groupContext: g.lines}
	result := func() TaskResult {
		return TaskResult{SessionResult: SessionResult{Command: Command{Kind: Ask}, Reply: "[reply:5][at:22]收到"}}
	}
	r := result()
	q.decorate(msg, &g, &r)
	if r.Quote != 5 || r.Mention != 0 || r.Reply != "收到" {
		t.Fatal(r)
	}
	g.lines = nil
	r = result()
	q.decorate(msg, &g, &r)
	if r.Reply != "" {
		t.Fatal("撤回后仍插话")
	}
}

func TestOfflineQQ(t *testing.T) {
	rule := JoinRule{Target: "answer", All: []string{"Blue"}, Any: []string{"fox", "cat"}, None: []string{"dog"}}
	if !rule.matches("问题：dog\n答案：BLUE cat") || rule.matches("答案: blue fox DOG") || rule.matches("问题：blue\n答案：cat") {
		t.Fatal("入群答案条件没有正确生效")
	}
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "session.json"), ManagedGroups: true, ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}}
	m := &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}
	q := (&Chat{sessions: m}).QQ(t.Context())
	notice := object{"sub_type": "poke", "time": 123, "user_id": 8, "group_id": 42, "target_id": 9}
	q.recordNotice(notice)
	q.recordNotice(notice)
	snap, err := q.historyCache(t.Context(), "group-42", object{"term": "戳了戳"})
	if err != nil || len(snap.Rows) != 1 || snap.Count != 0 {
		t.Fatal("通知归档或去重失败", err)
	}
	calls := 0
	p := &part{}
	p.UserID = 7
	p.Lookup = func(ctx context.Context, kind, params string) object {
		calls++
		if kind != "get_group_msg_history" {
			t.Fatal(kind)
		}
		return object{"ok": true, "result": object{"messages": []any{
			object{"message_id": 1, "group_id": 42, "user_id": 8, "time": 134, "raw_message": "梅花开了"},
			object{"message_id": 2, "group_id": 43, "user_id": 8, "time": 135, "raw_message": "梅花开了，不应出现"},
		}}}
	}
	// 常规搜索会刷新最新一页，只有显式 --cache-only 才不请求 OneBot。
	for _, query := range []string{"梅花开", "梅花开 --cache-only"} {
		r := q.history(t.Context(), p, "搜索", "42", query)
		if calls != 1 || !strings.Contains(r, "梅花开了") || strings.Contains(r, "不应出现") {
			t.Fatal(r, calls)
		}
	}
}
