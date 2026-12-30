package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSemanticDigest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Content string }
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("无法读取模型消息")
			return
		}
		answer := "普通回答"
		switch {
		case strings.Contains(req.Messages[0].Content, "语义检索器"):
			if len(req.Messages) != 2 || strings.Contains(req.Messages[1].Content, "古筝") {
				t.Error("检索意外包含候选记录")
			}
			answer = "[\"古筝\"]"
		case strings.Contains(req.Messages[0].Content, "聊天摘要与新增"):
			answer = "已约定展览时间"
		default:
			for _, m := range req.Messages {
				if strings.Contains(m.Content, "古筝") {
					answer = "语义命中"
				}
				if strings.Contains(m.Content, "已约定展览时间") {
					answer = "有摘要"
				}
			}
		}
		json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"content": answer}}}})
	}))
	defer srv.Close()
	t.Setenv("OPENAI_API_KEY", "mock")
	t.Setenv("OPENAI_API_BASE", srv.URL)
	dir := t.TempDir()
	cfg := Config{StatePath: filepath.Join(dir, "s"), MemoryDir: dir, ModelBackend: "openai_api", ChannelBackend: "qq_onebot", OpenAI: ModelConfig{Model: "test", MaxHistoryMessages: 2, TimeoutSecs: 4, MaxTokens: 512}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	send := func(user int64, s string) string {
		r, err := chat.Handle(context.Background(), Incoming{Channel: "qq", UserID: user, Text: s})
		if err != nil {
			t.Fatal(err)
		}
		return r.Reply
	}
	send(7, "我擅长古筝")
	send(7, "/a new")
	if send(7, "我会演奏哪种弦乐器") != "语义命中" || send(8, "我会演奏哪种弦乐器") == "语义命中" {
		t.Fatal("未召回本人记录或发生串号")
	}
	for i := 0; i < 7; i++ {
		send(9, fmt.Sprintf("会议时间%d", i))
	}
	if got := send(9, "继续"); got != "有摘要" {
		t.Fatal(got)
	}
	chat, err = cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	if send(9, "继续") != "有摘要" || send(9, "/a new 新问题") == "有摘要" {
		t.Fatal("重启恢复或新会话隔离失败")
	}
}

func TestCorrectionDuringAttachment(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	gate, started := make(chan struct{}), make(chan struct{})
	var loads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		if strings.Contains(string(payload), "连续发来的两段话") {
			json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"content": `{"action":"interrupt"}`}}}})
			return
		}
		if !strings.Contains(string(payload), "再短点") {
			select {
			case <-r.Context().Done():
			case <-ctx.Done():
			}
			return
		}
		if !strings.Contains(string(payload), "收到语音资料") {
			t.Error("原材料和补充应一起提交")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"已压缩"}}]}`)
	}))
	defer server.Close()
	t.Setenv("OPENAI_API_KEY", "mock")
	t.Setenv("OPENAI_API_BASE", server.URL)
	cfg := Config{RouterEnabled: true, StatePath: filepath.Join(t.TempDir(), "state.json"), ModelBackend: "openai_api", ChannelBackend: "qq_onebot", OpenAI: ModelConfig{Model: "test", MaxHistoryMessages: 2, TimeoutSecs: 2, MaxTokens: 124}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	old := chat.Submit(ctx, Incoming{UserID: 7, Channel: "qq", messageID: 1, Text: "先总结语音", media: []MediaSource{func(ctx context.Context) ([]Attachment, error) {
		if loads.Add(1) == 1 {
			close(started)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-gate:
			return []Attachment{{Kind: "record", Transcript: "收到语音资料"}}, nil
		}
	}}})
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("未读取语音")
	}
	fix := chat.Submit(ctx, Incoming{UserID: 7, Channel: "qq", messageID: 2, Text: "再短点"})
	close(gate)
	if r := <-old; r.Err != context.Canceled || r.Reply != "" {
		t.Fatal("原回复未取消", r)
	}
	if r := <-fix; r.Err != nil || loads.Load() != 1 || r.Reply != "已压缩" || r.Current.Messages != 1 {
		t.Fatal("纠偏未生效", r)
	}
}
