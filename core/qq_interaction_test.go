package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestQQInteractionOffline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&req) == nil && strings.Contains(req.Messages[len(req.Messages)-1].Content, "给我这句话贴一个表情") {
			fmt.Fprint(w, `{"choices":[{"message":{"content":"[react:14:赞]\n[[noreply]]"}}]}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"[react:-12:✨]\n贴好了。"}}]}`)
	}))
	defer server.Close()
	t.Setenv("OPENAI_API_BASE", server.URL)
	t.Setenv("OPENAI_API_KEY", "local")
	cfg := Config{ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}, ManagedGroups: true, GroupContextDefaultLimit: 10, GroupContextMaxChars: 500,
		Proactive: ProactiveConfig{Enabled: true, Frequency: 200, MaxStaleness: 5}, Interactions: InteractionConfig{Stickers: true},
		StatePath: filepath.Join(t.TempDir(), "sessions.json"), ModelBackend: "openai_api", OpenAI: ModelConfig{Model: "test", TimeoutSecs: 3, MaxTokens: 50, MaxHistoryMessages: 4}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	chat.sessions.state.Groups = []int64{42}
	q := chat.QQ(t.Context())
	var actions []object
	group := 42
	lookup := func(ctx context.Context, kind, ref string) object {
		switch kind {
		case "reply":
			return object{"group_id": group, "user_id": 8, "message_id": ref}
		case "set_msg_emoji_like":
			var x object
			if json.Unmarshal([]byte(ref), &x) != nil {
				t.Error(ref)
			}
			actions = append(actions, x)
		default:
			t.Error("unexpected action", kind)
		}
		return object{"ok": true}
	}
	m := QQEvent{Incoming: Incoming{Channel: "qq", IsGroup: true, GroupID: 42, UserID: 8, AtBot: true, Text: "今天拿奖了"}, MessageID: -12, Lookup: lookup}
	if r := <-q.Submit(m); r.Err != nil || r.Reply != "" || r.Current.ID != 0 || len(actions) != 1 || actions[0]["emoji_id"] != "10024" || actions[0]["set"] != true {
		t.Fatal(r, actions)
	}
	if r := <-q.Submit(m); r.Reply != "" || r.Current.ID != 0 {
		t.Fatal("纯回应不应发送会话编号", r)
	}
	if len(actions) != 1 {
		t.Fatal("网关重放同一条消息后重复回应")
	}
	m.MessageID = 14
	m.Text = "给我这句话贴一个表情"
	if r := <-q.Submit(m); r.Reply != "" || r.Current.ID != 0 || len(actions) != 2 || actions[1]["emoji_id"] != "76" || actions[1]["message_id"] != float64(14) {
		t.Fatal("当前消息只贴赞", r, actions)
	}
	actions = actions[:1]
	m.MessageID = 13
	m.Refs = []object{{"type": "reply", "data": object{"id": "-12"}}}
	m.Text = "/a 取消回应 ❤️"
	if r := <-q.Submit(m); r.Reply != "" || len(actions) != 2 || actions[1]["emoji_id"] != "10084" || actions[1]["set"] != false {
		t.Fatal(r, actions)
	}
	group = 43
	<-q.Submit(m)
	group = 42
	<-q.Submit(QQEvent{Incoming: m.Incoming, MessageID: -12, Notice: "recall"})
	<-q.Submit(m)
	if len(actions) != 2 {
		t.Fatal("异群或撤回后仍贴表情")
	}
	m.Refs = nil
	send := func(user int64, text string) string {
		e := m
		e.UserID = user
		e.IsGroup = false
		e.GroupID = 0
		e.Text = "/a 转交 " + text
		return (<-q.Submit(e)).Reply
	}
	first := send(8, "群文件搜索：支持按名称查找")
	if !strings.Contains(first, "仅本地存档") {
		t.Fatal(first)
	}
	id := strings.TrimSuffix(strings.Fields(first)[1], "。仅本地存档，未发送私信。")
	if s := send(8, "群文件搜索功能"); !strings.Contains(s, "已登记，"+id) {
		t.Fatal(s)
	}
	if s := send(9, "列表"); strings.Contains(s, id) {
		t.Fatal("泄露他人需求")
	}
	if s := send(8, "处理 "+id+" 已完成"); !strings.Contains(s, "管理员") {
		t.Fatal(s)
	}
	if s := send(7, "处理 "+id+" 已完成 验收通过"); !strings.Contains(s, "已记录") {
		t.Fatal(s)
	}
	if s := send(7, "查看 "+id); !strings.Contains(s, "验收通过") {
		t.Fatal(s)
	}
	q = chat.QQ(t.Context())
	if s := send(8, "列表"); !strings.Contains(s, "已完成") || strings.Contains(s, "验收通过") {
		t.Fatal(s)
	}
}
