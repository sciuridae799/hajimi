package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestJobPlanRecoveryAndSynthesis(t *testing.T) {
	if _, _, err := parseJobPlan(`{"cwd":"/tmp"} 任务`); err == nil {
		t.Fatal("接受了计划之外的参数")
	}
	plan, body, err := parseJobPlan(`{"标题":"核对","并发":1,"汇总":"整合"} 甲 || 乙 || 丙`)
	if err != nil {
		t.Fatal(err)
	}
	var active, total atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Content string }
			Tools    []object
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 {
			t.Error("请求结构异常")
			return
		}
		if active.Add(1) > 1 {
			t.Error("超过并发限制")
		}
		defer active.Add(-1)
		n := total.Add(1)
		answer := req.Messages[1].Content
		if strings.Contains(req.Messages[0].Content, "汇总独立") {
			if n != 3 || len(req.Tools) != 0 || !strings.Contains(answer, `["甲已完成","乙","丙"]`) {
				t.Error(answer)
			}
			answer = "都完成了"
		} else if answer == "甲" {
			t.Error("重做了已落盘的任务")
		}
		time.Sleep(20 * time.Millisecond)
		json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"content": answer}}}})
	}))
	defer srv.Close()
	d := t.TempDir()
	config := filepath.Join(d, "settings.toml")
	if err := os.WriteFile(config, []byte("owner_qq=[7]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HAJIMI_CONFIG", config)
	t.Setenv("HAJIMI_STATE_PATH", filepath.Join(d, "state"))
	t.Setenv("HAJIMI_MODEL_BACKEND", "openai_api")
	t.Setenv("OPENAI_API_BASE", srv.URL)
	t.Setenv("OPENAI_API_KEY", "mock")
	cfg, e := LoadConfig("")
	if e != nil {
		t.Fatal(e)
	}
	j := backgroundJob{ID: "abcdef123456", Owner: 7, Key: "qq:owner:private:7", Status: "进程中断", Restartable: true, Created: time.Now(), Tasks: splitJobTasks(body), Results: []string{"甲已完成", "", ""}, Plan: plan}
	if err = saveJSON(filepath.Join(cfg.jobDir(j.ID), "job.json"), j); err != nil {
		t.Fatal(err)
	}
	chat, e := cfg.OpenChat()
	if e != nil || !chat.recoverJob(j.ID) {
		t.Fatal("恢复失败", e)
	}
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = []string{old[0], workerFlag, j.ID}
	if err := RunJobWorker(); err != nil {
		t.Fatal(err)
	}
	got, e := cfg.loadJob(j.ID, j.Key)
	if e != nil || got.Status != "已完成" || got.Summary != "都完成了" || total.Load() != 3 || chat.recoverJob(j.ID) {
		t.Fatal(got, e)
	}
}

func TestSemanticFollowupAndAliases(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Content string }
			Tools    []object
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) < 1 {
			t.Error("模型消息异常")
			return
		}
		answer := req.Messages[len(req.Messages)-1].Content
		if answer == "列个清单" {
			close(started)
			select {
			case <-ctx.Done():
			case <-r.Context().Done():
			}
			return
		}
		if strings.Contains(req.Messages[0].Content, "连续发来的两段话") {
			if len(req.Tools) > 0 {
				t.Error("路由不应有工具")
			}
			answer = `{"action":"interrupt"}`
		}
		json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"content": answer}}}})
	}))
	defer srv.Close()
	t.Setenv("OPENAI_API_KEY", "mock")
	t.Setenv("OPENAI_API_BASE", srv.URL)
	cfg := Config{RouterEnabled: true, ChannelBackend: "qq_onebot", StatePath: filepath.Join(t.TempDir(), "s"), ModelBackend: "openai_api", OpenAI: ModelConfig{Model: "mock", MaxTokens: 256, TimeoutSecs: 2, MaxHistoryMessages: 4}}
	chat, e := cfg.OpenChat()
	if e != nil {
		t.Fatal(e)
	}
	m := Incoming{Channel: "qq", UserID: 7, messageID: 1, Text: "列个清单"}
	old := chat.Submit(ctx, m)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	m.messageID, m.Text = 2, "预算别超过五百"
	next := chat.Submit(ctx, m)
	if r := <-old; r.Err != context.Canceled {
		t.Fatal(r.Err)
	}
	if r := <-next; r.Err != nil || !strings.Contains(r.Reply, "列个清单") || !strings.Contains(r.Reply, m.Text) {
		t.Fatal(r)
	}
	cfg.MemoryDir = t.TempDir()
	key, _ := m.chatKey()
	if e := cfg.capture(m, key, extractFacts("小林和我是同事", false)); e != nil {
		t.Fatal(e)
	}
	if _, e := cfg.manageLearned(m, key, "关系 别名 小林 阿林"); e != nil {
		t.Fatal(e)
	}
	if s, e := cfg.recallLearned(m, key, "阿林是谁"); e != nil || !strings.Contains(s, "同事") {
		t.Fatal(s, e)
	}
	if _, e := cfg.removeLearned(m, key, "小林"); e != nil {
		t.Fatal(e)
	}
	if book, e := cfg.learned(m, key); e != nil || len(book.Aliases) != 0 {
		t.Fatal(book, e)
	}
}
