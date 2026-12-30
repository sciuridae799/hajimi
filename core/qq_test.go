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
	"time"
)

func TestQQProactiveAndRecall(t *testing.T) {
	for i := 1; i <= 50; i++ {
		if triggerChance(i, 200) != 0 {
			t.Fatal("冷却期不应触发")
		}
	}
	if p := triggerChance(51, 200); p <= 0 || p >= 1 {
		t.Fatal(p)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	requests := make(chan string, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		text := body.Messages[len(body.Messages)-1].Content
		requests <- text
		if strings.Contains(text, "正在处理") {
			select {
			case <-r.Context().Done():
			case <-ctx.Done():
			}
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"收到"}}]}`)
	}))
	defer server.Close()
	t.Setenv("OPENAI_API_BASE", server.URL)
	t.Setenv("OPENAI_API_KEY", "local")
	cfg := Config{ChannelBackend: "qq_onebot", GroupContextGroups: []int64{42}, GroupContextDefaultLimit: 10, GroupContextMaxChars: 1000,
		StatePath: filepath.Join(t.TempDir(), "sessions.json"), ModelBackend: "openai_api", OpenAI: ModelConfig{Model: "test", TimeoutSecs: 3, MaxTokens: 40, MaxHistoryMessages: 4}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	q := chat.QQ(ctx)
	group := Incoming{Channel: "qq", IsGroup: true, GroupID: 42, UserID: 7, Text: "已撤回的背景"}
	<-q.Submit(QQEvent{Incoming: group, MessageID: 1})
	<-q.Submit(QQEvent{Incoming: group, MessageID: 1, Notice: "recall"})
	group.Text = "保留的背景"
	<-q.Submit(QQEvent{Incoming: group, MessageID: 2})
	group.AtBot = true
	group.Text = "正在处理"
	done := q.Submit(QQEvent{Incoming: group, MessageID: 3})
	select {
	case text := <-requests:
		if strings.Contains(text, "已撤回") || !strings.Contains(text, "保留的背景") {
			t.Fatal(text)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	<-q.Submit(QQEvent{Incoming: group, MessageID: 3, Notice: "recall"})
	if got := <-done; got.Reply != "" || got.Err != nil {
		t.Fatal(got)
	}
	group.Text = "插话"
	group.proactive = true
	if result, err := chat.Handle(ctx, group); err != nil || result.Reply != "收到" || result.Current.ID != 0 {
		t.Fatal(result, err)
	}
	if !strings.Contains(<-requests, "可选的群聊插话") {
		t.Fatal("缺少主动回复提示")
	}
	if chat.sessions.currentID("qq:group:42") != 0 {
		t.Fatal("撤回或插话不应创建会话")
	}
}

func TestClaudeToolResult(t *testing.T) {
	r := modelReply{Content: json.RawMessage(`[{"type":"tool_use","id":"a","name":"current_time","input":{}},{"type":"tool_use","id":"b","name":"shell","input":{}}]`)}
	result := r.results(true, toolScope{cfg: ToolConfig{Enabled: true}})
	blocks := result[1].(message).Content.([]object)
	if _, err := time.Parse(time.RFC3339, blocks[0]["content"].(string)); err != nil || blocks[1]["content"] != "工具或路径未授权" || blocks[1]["tool_use_id"] != "b" {
		t.Fatal(blocks)
	}
}
