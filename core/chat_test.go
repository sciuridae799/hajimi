package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hajimi-go/core"
)

func TestChat(t *testing.T) {
	requests := make(chan string, 12)
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test" {
			t.Error("请求路径、方法或鉴权不匹配")
		}
		var data struct {
			Model    string
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data.Model != "mock" || len(data.Messages) == 0 {
			t.Errorf("错误的请求 %+v, %v", data, err)
			w.WriteHeader(400)
			return
		}
		var trace []string
		for _, m := range data.Messages {
			trace = append(trace, m.Role+"="+m.Content)
		}
		requests <- strings.Join(trace, ",")
		switch data.Messages[len(data.Messages)-1].Content {
		case "失败":
			w.WriteHeader(401)
		case "取消":
			close(started)
			<-r.Context().Done()
		default:
			fmt.Fprint(w, `{"choices":[{"message":{"content":"好"}}]}`)
		}
	}))
	defer server.Close()
	t.Setenv("OPENAI_API_BASE", server.URL)
	t.Setenv("OPENAI_API_KEY", "test")
	t.Setenv("OPENAI_MODEL", "mock")
	path := filepath.Join(t.TempDir(), "sessions.json")
	cfg := core.Config{StatePath: path, ChannelBackend: "qq_onebot", AllowedUsers: []int64{7, 8}, ModelBackend: "openai_api", OpenAI: core.ModelConfig{MaxHistoryMessages: 2, TimeoutSecs: 5, MaxTokens: 64}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	send := func(user int64, text string) core.SessionResult {
		t.Helper()
		r, err := chat.Handle(t.Context(), core.Incoming{Channel: "qq", UserID: user, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	send(9, "名单外")
	if r := send(7, "第一问"); r.Reply != "好" || r.Current.ID != 1 {
		t.Fatal(r)
	}
	send(7, "/a new 第二问")
	send(7, "/a 1")
	send(8, "另一个人")
	send(7, "追问")
	_, err = chat.Handle(t.Context(), core.Incoming{Channel: "qq", UserID: 7, Text: "/a new 失败"})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
		}
	}()
	_, err = chat.Handle(ctx, core.Incoming{Channel: "qq", UserID: 7, Text: "取消"})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if r := send(7, "/a ls"); r.Current.ID != 1 || r.Current.Messages != 2 || len(r.Sessions) != 2 {
		t.Fatal(r)
	}
	send(7, "继续")
	want := []string{"user=第一问", "user=第二问", "user=另一个人", "user=第一问,assistant=好,user=追问", "user=失败", "user=追问,assistant=好,user=取消", "user=追问,assistant=好,user=继续"}
	if len(requests) != len(want) {
		t.Fatalf("实际 %d 次请求", len(requests))
	}
	for _, w := range want {
		if got := <-requests; got != w {
			t.Errorf("实际 %s, 期望 %s", got, w)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "追问") {
		t.Fatalf("会话索引 %s, %v", data, err)
	}
}
