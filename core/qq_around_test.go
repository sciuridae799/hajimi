package core

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAroundQuoteAndPaging(t *testing.T) {
	cfg := Config{ChannelBackend: "qq_onebot", StatePath: filepath.Join(t.TempDir(), "state.json"), ManagedGroups: true, OwnerQQ: []int64{7}, Tools: ToolConfig{Enabled: true, OwnerOnly: true}, GroupContextDefaultLimit: 30, GroupContextMaxChars: 8000}
	q := (&Chat{sessions: &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}, Blocked: []int64{99}}}}).QQ(t.Context())
	calls := 0
	lookup := func(ctx context.Context, action, raw string) object {
		var args object
		if action != "get_group_msg_history" || json.Unmarshal([]byte(raw), &args) != nil || field(args, "group_id") != "42" {
			t.Fatal(action, raw)
		}
		calls++
		// 第一页最早一条就是目标，第二页重复游标；同秒消息编号与实际顺序相反。
		first, end := 20, 69
		if field(args, "message_id") == "980" {
			first, end = 1, 20
		}
		var rows []any
		for i := first; i <= end; i++ {
			user, group := 123456789, 42
			switch i {
			case 21:
				group = 43
			case 22:
				user = 99
			}
			rows = append(rows, object{"message_id": 1000 - i, "message_seq": i, "group_id": group, "user_id": user,
				"time": 12345, "message": fmt.Sprintf("第%d句 123456789 [at:123456789]", i)})
		}
		return object{"ok": true, "result": object{"messages": rows}}
	}
	m := Incoming{qq: q, Channel: "qq", GroupID: 42, IsGroup: true, AtBot: true, UserID: 8, lookup: lookup}
	m.refs = []referenceSource{{group: 42, user: 8, refs: []object{{"type": "reply", "data": object{"id": "980"}}}}}
	got := cfg.quoteAround(t.Context(), m, 980)
	if !strings.Contains(got, "引用前 10 条 · 引用后 10 条") || !strings.Contains(got, "[目标]") || !strings.Contains(got, "第10句") || !strings.Contains(got, "第32句") || strings.Index(got, "第10句") > strings.Index(got, "第20句") {
		t.Fatal(got, calls)
	}
	for _, hidden := range []string{"第9句", "第21句", "第22句", "第33句", "123456789", "[at:"} {
		if strings.Contains(got, hidden) {
			t.Fatal(hidden, got)
		}
	}
	before := calls
	scope := cfg.conversationTools(t.Context(), m, 1, true)
	if scope.qq == nil || scope.qq.limit != 30 || scope.qq.chars != 8000 || historyWindow("", time.Now()) != "--since 24h" {
		t.Fatal("群上下文或时段限制错误")
	}
	if result := scope.call("qq_around", json.RawMessage("{}")); !strings.Contains(result, "第20句") || calls != before {
		t.Fatal("完整窗口应直接读缓存", result, calls)
	}
	if result := scope.call("qq_around", json.RawMessage(`{"id":"981"}`)); strings.Contains(result, "第19句") || calls != before {
		t.Fatal("模型不能猜测编号", result)
	}
	scope.qq.msg.messageID = 981
	if result := scope.call("qq_around", json.RawMessage(`{"id":"981"}`)); !strings.Contains(result, "第19句") || scope.qq.seen[981] {
		t.Fatal("应能查当前群消息的前后文，不能扩大其他工具的已见范围", result)
	}
	scope.qq.privateGroup = true
	if result := scope.call("qq_around", json.RawMessage(`{"id":"981"}`)); !strings.HasPrefix(result, "请引用") {
		t.Fatal("代查时不能把私聊消息号当作群内消息号", result)
	}
	scope.qq.privateGroup = false
	before = calls
	q.recallHistory(42, 0, 980)
	if result := scope.call("qq_around", json.RawMessage("{}")); strings.Contains(result, "第") || calls != before {
		t.Fatal("撤回后不应读出任一邻居", result)
	}
	m.UserID, m.GroupID = 7, 43
	if cfg.quoteAround(t.Context(), m, 980) != "" || calls != before {
		t.Fatal("管理员不能跨群读取")
	}
	m.IsGroup, m.AtBot, m.GroupID, m.Text = false, false, 0, "群42消息 981 前后的讨论"
	admin := cfg.conversationTools(t.Context(), m, 1, true)
	if result := admin.call("qq_around", json.RawMessage(`{"id":"981"}`)); !strings.Contains(result, "第19句") {
		t.Fatal(result)
	}
}

func TestAroundPrivate(t *testing.T) {
	cfg := Config{ChannelBackend: "qq_onebot", StatePath: filepath.Join(t.TempDir(), "state.json"), OwnerQQ: []int64{7}, Tools: ToolConfig{Enabled: true, OwnerOnly: true}}
	q := (&Chat{sessions: &SessionManager{config: &cfg}}).QQ(t.Context())
	calls := 0
	m := Incoming{qq: q, Channel: "qq", UserID: 7, Text: "查消息 -14 前后", lookup: func(ctx context.Context, action, raw string) object {
		calls++
		if action != "get_friend_msg_history" || !strings.Contains(raw, `"user_id":7`) {
			t.Fatal(action, raw)
		}
		return object{"ok": true, "result": object{"messages": []any{
			object{"message_id": -14, "user_id": 7, "message": "私聊正文", "time": 12345},
			object{"message_id": 22, "user_id": 8, "message": "其他私聊", "time": 12346},
		}}}
	}}
	s := cfg.conversationTools(t.Context(), m, 1, true)
	defs, _ := json.Marshal(s.definitions(false))
	if !strings.Contains(string(defs), "qq_around") {
		t.Fatal("本私聊未向模型声明上下文工具")
	}
	r := s.call("qq_around", json.RawMessage(`{"id":"-14"}`))
	if !strings.Contains(r, "私聊正文") || !strings.Contains(r, "引用前 暂无 · 引用后 暂无") || strings.Contains(r, "其他私聊") {
		t.Fatal(r)
	}
	if result := q.aroundMessage(t.Context(), m, 22); strings.Contains(result, "私聊正文") {
		t.Fatal(result)
	}
	private := Incoming{Channel: "qq", UserID: 7, Text: "/a QQ 前后 -14"}
	result := <-q.Submit(QQEvent{Incoming: private, MessageID: 25, Lookup: func(context.Context, string, string) object { return nil }})
	if !strings.Contains(result.Reply, "引用后 未查到") || !strings.Contains(result.Reply, "私聊正文") {
		t.Fatal("历史接口暂不可用时，不能断定后续没有发言", result)
	}
	before := calls
	m.UserID = 8
	guest := cfg.conversationTools(t.Context(), m, 1, true)
	defs, _ = json.Marshal(guest.definitions(false))
	if strings.Contains(string(defs), "qq_around") || guest.call("qq_around", json.RawMessage(`{"id":"-14"}`)) != "工具或路径未授权" ||
		cfg.quoteAround(t.Context(), m, -14) != "" || strings.Contains(q.aroundMessage(t.Context(), m, -14), "私聊正文") || calls != before {
		t.Fatal("普通私聊不可读历史")
	}
}
