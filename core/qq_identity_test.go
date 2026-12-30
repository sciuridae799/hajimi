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

func TestQQEventIdentityInMemberTool(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []object }
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) == 0 {
			t.Error("缺少模型消息")
			return
		}
		last := body.Messages[len(body.Messages)-1]
		if last["role"] != "tool" {
			if strings.Count(field(body.Messages[0], "content"), "你叫 哈基米。") != 1 {
				t.Error("身份提示缺失或重复")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"tool_calls":[{"id":"c","type":"function","function":{"name":"qq_members","arguments":"{}"}}]}}]}`)
			return
		}
		got := field(last, "content")
		if !strings.Contains(got, "共 3 人") || !strings.Contains(got, "另有 1 人") || !strings.Contains(got, "【机器人本人】登录昵称") || !strings.Contains(got, "【提问者】橘子") || strings.Contains(got, "888888") {
			t.Errorf("群友视图 %s", got)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"三位"}}]}`)
	}))
	defer server.Close()
	t.Setenv("OPENAI_API_BASE", server.URL)
	t.Setenv("OPENAI_API_KEY", "local")
	cfg := Config{BotName: "哈基米", ManagedGroups: true, MemberReadGroups: []int64{42}, OwnerQQ: []int64{7},
		ChannelBackend: "qq_onebot", GroupContextDefaultLimit: 12, GroupContextMaxChars: 3000,
		Tools: ToolConfig{Enabled: true, OwnerOnly: true, MaxRounds: 2}, StatePath: filepath.Join(t.TempDir(), "sessions.json"),
		ModelBackend: "openai_api", OpenAI: ModelConfig{Model: "test", TimeoutSecs: 4, MaxTokens: 80, MaxHistoryMessages: 6}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	chat.sessions.state.Groups = []int64{42}
	q := chat.QQ(t.Context())
	e := QQEvent{SelfID: 888888, Incoming: Incoming{Channel: "qq", UserID: 9, GroupID: 42, IsGroup: true, AtBot: true, Text: "我们这里除了你和我还有几位？"}}
	e.Lookup = func(_ context.Context, action, args string) object {
		if action != "get_group_member_list" {
			t.Errorf("意外调用 %s", action)
			return nil
		}
		return object{"ok": true, "result": []any{
			object{"user_id": 8, "nickname": "哈基米"}, object{"user_id": 9, "nickname": "橘子"},
			object{"user_id": 888888, "nickname": "登录昵称"}, object{"group_id": 43, "user_id": 10, "nickname": "别群"},
		}}
	}
	if r := <-q.Submit(e); r.Reply != "三位" {
		t.Fatal(r.Reply, r.Err)
	}
	e.Text = "/a QQ 成员 哈基米"
	if r := <-q.Submit(e); !strings.Contains(r.Reply, "哈基米") || strings.Contains(r.Reply, "机器人本人") {
		t.Fatal(r.Reply)
	}
}
