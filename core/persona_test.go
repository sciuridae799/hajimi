package core_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hajimi-go/core"
)

func TestPersonaScopes(t *testing.T) {
	requests := make(chan string, 15)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) < 2 || body.Messages[0].Role != "system" {
			t.Error("缺少系统提示", err)
			w.WriteHeader(400)
			return
		}
		for _, m := range body.Messages[1:] {
			if m.Role == "system" {
				t.Error("重复注入人设")
			}
		}
		requests <- body.Messages[0].Content
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer server.Close()
	t.Setenv("OPENAI_API_BASE", server.URL)
	t.Setenv("OPENAI_API_KEY", "mock")
	dir := t.TempDir()
	mem := filepath.Join(dir, "memory")
	if err := os.MkdirAll(filepath.Join(mem, "owner"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("SOUL.md", "原始人设")
	write("memory/people.md", "公共笔记")
	write("memory/owner/private.md", "主人笔记")
	cfg := core.Config{ChannelBackend: "qq_onebot", OwnerQQ: []int64{1}, FullAccessQQ: []int64{2},
		SoulPath: filepath.Join(dir, "SOUL.md"), MemoryDir: mem,
		StatePath: filepath.Join(dir, "state.json"), ModelBackend: "openai_api", OpenAI: core.ModelConfig{Model: "mock", MaxTokens: 64, MaxHistoryMessages: 4, TimeoutSecs: 5}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	send := func(m core.Incoming, text string) {
		t.Helper()
		m.Text = text
		r, err := chat.Handle(t.Context(), m)
		if err != nil || r.Reply == "" {
			t.Fatalf("%s: %+v %v", text, r, err)
		}
	}
	owner := core.Incoming{Channel: "qq_onebot", UserID: 1}
	guest := core.Incoming{Channel: "qq", UserID: 3, FullAccess: true}
	group := core.Incoming{Channel: "qq", UserID: 1, IsGroup: true, GroupID: 42, AtBot: true}
	send(owner, "/a remember 称呼 主人昵称")
	send(guest, "/a remember 称呼 访客昵称")
	send(group, "/a remember 称呼 群聊覆盖")
	if len(requests) != 0 {
		t.Fatal("本地命令发出了模型请求")
	}
	check := func(m core.Incoming, text, soul string, private, personal, guestNote bool) {
		t.Helper()
		send(m, text)
		if len(requests) != 1 {
			t.Fatalf("期望一次模型请求，实际 %d", len(requests))
		}
		got := <-requests
		if !strings.Contains(got, soul) || !strings.Contains(got, "公共笔记") ||
			strings.Contains(got, "主人笔记") != private || strings.Contains(got, "主人昵称") != personal ||
			strings.Contains(got, "访客昵称") != guestNote || strings.Contains(got, "群聊覆盖") {
			t.Fatalf("记忆范围不符 %+v, %s", m, got)
		}
	}
	check(owner, "你好", "原始人设", true, true, false)
	write("SOUL.md", "更新人设")
	check(owner, "继续", "更新人设", true, true, false)
	check(group, "大家好", "更新人设", false, false, false)
	check(guest, "/a new 你好", "更新人设", false, false, true)
	check(core.Incoming{Channel: "qq", UserID: 2}, "你好", "更新人设", false, false, false)
	check(core.Incoming{Channel: "qq", UserID: 4}, "你好", "更新人设", false, false, false)
	send(guest, "/a forget 称呼")
	check(guest, "再问", "更新人设", false, false, false)
}
