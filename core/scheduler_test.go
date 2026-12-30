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

func TestScheduler(t *testing.T) {
	// 模拟服务只在收到放行信号时结束长请求，避免依赖时间差。
	started := make(chan string, 8)
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
			return
		}
		text := data.Messages[len(data.Messages)-1].Content
		if strings.HasPrefix(text, "等待") {
			started <- text
			select {
			case <-release:
			case <-ctx.Done():
				return
			case <-r.Context().Done():
				return
			}
		}
		if text == "出错" {
			w.WriteHeader(503)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":"收到 %d 条"}}]}`, len(data.Messages))
	}))
	defer server.Close()
	defer cancel()
	t.Setenv("OPENAI_API_BASE", server.URL)
	t.Setenv("OPENAI_API_KEY", "mock")
	cfg := core.Config{ChannelBackend: "qq_onebot", OwnerQQ: []int64{1}, StatePath: filepath.Join(t.TempDir(), "state.json"), ModelBackend: "openai_api", OpenAI: core.ModelConfig{Model: "mock", MaxHistoryMessages: 20, TimeoutSecs: 5, MaxTokens: 64}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	group := core.Incoming{Channel: "qq", IsGroup: true, GroupID: 42, AtBot: true, UserID: 7}
	submit := func(text string) <-chan core.TaskResult {
		msg := group
		msg.Text = text
		return chat.Submit(ctx, msg)
	}
	get := func(ch <-chan core.TaskResult) core.TaskResult {
		t.Helper()
		select {
		case r := <-ch:
			if r.Err != nil {
				t.Fatal(r.Err)
			}
			return r
		case <-ctx.Done():
			t.Fatal("等待结果超时")
			return core.TaskResult{}
		}
	}
	checkStart := func(want string) {
		t.Helper()
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("实际启动 %s，期望 %s", got, want)
			}
		case <-ctx.Done():
			t.Fatal("未收到模型请求")
		}
	}

	old := submit("等待取消")
	checkStart("等待取消")
	first := submit("/a queue 排队一")
	second := submit("排队二")
	waitCtx, drop := context.WithCancel(ctx)
	msg := group
	msg.Text = "取消等待"
	waiting := chat.Submit(waitCtx, msg)
	drop()
	if !errors.Is((<-waiting).Err, context.Canceled) {
		t.Fatal("队列取消失败")
	}
	group.UserID = 8
	if r := get(submit("/a stop")); !strings.Contains(r.Reply, "只有任务发起人") {
		t.Fatal(r)
	}
	if r := get(submit("/a status")); !strings.Contains(r.Reply, "排队 2") {
		t.Fatal(r)
	}
	if r := get(submit("/a fork 看进度")); r.Current.ID != 0 || r.Reply != "收到 1 条" {
		t.Fatal(r)
	}
	group.UserID = 1
	replacement := submit("/a stop 改做这个")
	if !errors.Is((<-old).Err, context.Canceled) {
		t.Fatal("前台取消失败")
	}
	for i, ch := range []<-chan core.TaskResult{replacement, first, second} {
		if r := get(ch); r.Current.Messages != i+1 || r.Reply != fmt.Sprintf("收到 %d 条", i*2+1) {
			t.Fatal(r)
		}
	}

	background := submit("等待后台")
	checkStart("等待后台")
	next := get(submit("/a takeover 新任务"))
	if next.Current.ID != 2 || next.Current.Messages != 1 {
		t.Fatal(next)
	}
	if r := get(submit("/a jobs")); !strings.Contains(r.Reply, "等待后台") {
		t.Fatal(r)
	}
	close(release)
	if r := get(background); !r.Background || r.Current.ID != 1 || r.Current.Messages != 4 {
		t.Fatal(r)
	}
	if r := get(submit("/a ls")); r.Current.ID != 2 || len(r.Sessions) != 2 {
		t.Fatal(r)
	}
	failure := submit("出错")
	after := submit("/a queue 后续")
	if (<-failure).Err == nil {
		t.Fatal("预期模型失败")
	}
	if r := get(after); r.Current.ID != 2 || r.Reply != "收到 3 条" {
		t.Fatal(r)
	}
	if r := get(submit("/a status")); !strings.Contains(r.Reply, "前台空闲") || !strings.Contains(r.Reply, "后台 0") {
		t.Fatal(r)
	}
}
