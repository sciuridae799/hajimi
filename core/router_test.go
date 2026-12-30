package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hajimi-go/core"
)

func TestIntentRouting(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	started := make(chan string, 8)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		text := body.Messages[len(body.Messages)-1].Content
		if strings.Contains(body.Messages[0].Content, "连续发来的两段话") {
			var hint map[string]any
			json.Unmarshal([]byte(text), &hint)
			answer := `{"action":"queue"}`
			switch hint["新消息"] {
			case "这个先放后台，帮我写提纲":
				answer = `{"action":"fork_takeover","new_task":"帮我写提纲"}`
			case "现在做到哪里了？":
				answer = `{"action":"fork_side","progress":true}`
			case "等一下，改用 Go":
				answer = `{"action":"interrupt"}`
			}
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}}}})
			return
		}
		if text == "分析日志" || text == "写脚本" {
			started <- text
			select {
			case <-release:
			case <-r.Context().Done():
				return
			case <-ctx.Done():
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{
			"content": fmt.Sprintf("%d|%s", len(body.Messages), text),
		}}}})
	}))
	defer server.Close()
	defer cancel()
	t.Setenv("OPENAI_API_BASE", server.URL)
	t.Setenv("OPENAI_API_KEY", "mock")
	cfg := core.Config{RouterEnabled: true, ChannelBackend: "qq_onebot", StatePath: filepath.Join(t.TempDir(), "sessions.json"),
		ModelBackend: "openai_api", OpenAI: core.ModelConfig{Model: "mock", MaxHistoryMessages: 20, TimeoutSecs: 5, MaxTokens: 64}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	send := func(user int64, text string) <-chan core.TaskResult {
		return chat.Submit(ctx, core.Incoming{Channel: "qq", UserID: user, IsGroup: true, GroupID: 42, AtBot: true, Text: text})
	}
	get := func(done <-chan core.TaskResult) core.TaskResult {
		t.Helper()
		r := <-done
		if r.Err != nil {
			t.Fatal(r.Err)
		}
		return r
	}
	waitFor := func(name string) {
		t.Helper()
		select {
		case got := <-started:
			if got != name {
				t.Fatalf("正在执行 %s，期望 %s", got, name)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	first := send(7, "分析日志")
	waitFor("分析日志")
	later := send(7, "等你做完再写小结")
	explicit := send(7, "/a queue 先停一下")
	quoted := send(7, "解释一下「停止」是什么意思")
	if r := get(send(8, "这个先放后台，帮我写提纲")); !strings.Contains(r.Reply, "只有任务发起人") {
		t.Fatal(r)
	}
	if r := get(send(7, "现在做到哪里了？")); r.Command.Kind != core.ForkSide || !strings.Contains(r.Reply, "分析日志") {
		t.Fatal(r)
	}
	if r := get(send(7, "/a status")); !strings.Contains(r.Reply, "排队 3") {
		t.Fatal(r)
	}
	next := get(send(7, "这个先放后台，帮我写提纲"))
	if next.Command.Kind != core.ForkTakeover || !strings.HasPrefix(next.Reply, "1|") || !strings.Contains(next.Reply, "原任务=分析日志") || !strings.HasSuffix(next.Reply, "当前发言：帮我写提纲") {
		t.Fatal(next)
	}
	old := send(7, "/a new 写脚本")
	waitFor("写脚本")
	fix := get(send(7, "等一下，改用 Go"))
	if !errors.Is((<-old).Err, context.Canceled) || fix.Current.ID == next.Current.ID ||
		!strings.HasPrefix(fix.Reply, "1|写脚本") || !strings.Contains(fix.Reply, "改用 Go") {
		t.Fatal(fix)
	}
	close(release)
	if r := get(first); !r.Background {
		t.Fatal(r)
	}
	for i, ch := range []<-chan core.TaskResult{later, explicit, quoted} {
		if r := get(ch); r.Current.ID != next.Current.ID || r.Current.Messages != i+2 {
			t.Fatal(r)
		}
	}
}
