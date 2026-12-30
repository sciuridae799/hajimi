package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestModelSelectionCareAndWake(t *testing.T) {
	calls := make(chan string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			fmt.Fprint(w, `{"data":[{"id":"available"}]}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		calls <- r.URL.Path + " " + string(b)
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"模拟结果"}}]}`)
	}))
	defer srv.Close()
	for name, path := range map[string]string{"DEEPSEEK": "default", "OPENAI": "owner"} {
		t.Setenv(name+"_API_BASE", srv.URL+"/"+path)
		t.Setenv(name+"_API_KEY", "local")
		t.Setenv(name+"_MODEL", "")
	}
	cfg := Config{ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}, AllowedGroups: []int64{42}, ModelBackend: "deepseek_api", DeepSeek: ModelConfig{Model: "default", TimeoutSecs: 3, MaxHistoryMessages: 12, MaxTokens: 80}, SelectableModels: []string{"new"}, StatePath: filepath.Join(t.TempDir(), "s.json"), MemoryDir: t.TempDir()}
	cfg.OpenAI = cfg.DeepSeek
	cfg.Runtime.Owner = ModelChoice{Backend: "openai_api", Model: "private"}
	cfg.Runtime.Group = ModelChoice{Model: "group-model"}
	cfg.Features.Outbound = true
	c, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	m := Incoming{Channel: "qq", UserID: 7}
	send := func(msg Incoming, cmd, want string) {
		t.Helper()
		msg.Text = cmd
		v, e := c.Handle(t.Context(), msg)
		if e != nil || !strings.Contains(v.Reply, want) {
			t.Fatalf("%s => %q %v", cmd, v.Reply, e)
		}
	}
	checkCall := func(want ...string) {
		t.Helper()
		select {
		case call := <-calls:
			for _, s := range want {
				if !strings.Contains(call, s) {
					t.Fatalf("缺少 %q，收到 %s", s, clip(call, 300))
				}
			}
		case <-time.After(time.Second):
			t.Fatal("未收到模型请求")
		}
	}
	send(Incoming{Channel: "qq", UserID: 8}, "/a model switch new", "管理员")
	send(m, "/a model", "available")
	send(m, "/a model switch new", "new")
	c, err = cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	send(m, "试一下", "模拟结果")
	checkCall("/owner/", `"model":"new"`)
	g := Incoming{Channel: "qq", IsGroup: true, GroupID: 42, AtBot: true, UserID: 7}
	q := c.QQ(t.Context())
	if name, _ := q.displayGroupModel(g); name != "group-model" {
		t.Fatal(name)
	}
	send(g, "/a model switch new", "new")
	send(g, "/a model switch default", "group-model")
	if !strings.Contains(q.careCommand(m, "开启 20:00 本机问候"), "20:00") {
		t.Fatal("无法约定")
	}
	cfg.life(m, "记录 合成生活记录")
	count := 0
	for i := 0; i < 2; i++ {
		q.checkCare(t.Context(), func(ctx context.Context, kind, arg string) object {
			if kind != "send_private_msg" || !strings.Contains(arg, "模拟结果") {
				t.Fatal(kind, arg)
			}
			count++
			return object{"ok": true}
		}, time.Date(2026, 12, 30, 20, 0, 0, 0, qqZone))
	}
	if count != 1 {
		t.Fatalf("定时消息数 %d", count)
	}
	checkCall("/owner/", `"model":"new"`, "本机问候", "合成生活记录")
	send(m, "/a model switch default", "private")
	c.sessions.authorize(&m)
	key, _ := m.chatKey()
	j := backgroundJob{SessionID: c.sessions.currentID(key), Owner: 7, Key: key, ID: "job1", Status: "已完成", Tasks: []string{"统计"}, Results: []string{"总数为618"}}
	if !strings.Contains(c.wakeJob(t.Context(), j, m, j.report()), "总数为618") {
		t.Fatal("没有投递")
	}
	if len(calls) != 0 {
		t.Fatal("未要求唤醒模型")
	}
	j.Plan.WakeInstruction = "简述影响"
	if !strings.Contains(c.wakeJob(t.Context(), j, m, j.report()), "模拟结果") {
		t.Fatal("没有继续处理")
	}
	checkCall("/owner/", `"model":"private"`, "总数为618", "简述影响")
	c.noteJob(j, j.report())
	send(m, "继续上一次的结果", "模拟结果")
	checkCall("/owner/", "总数为618")
	send(m, "/a new", "")
	if c.wakeJob(t.Context(), j, m, j.report()) != j.report() || len(calls) > 0 {
		t.Fatal("切换会话后仍请求了模型")
	}
}

func TestGrayTipAndRawExports(t *testing.T) {
	cfg := Config{ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}, AllowedGroups: []int64{42}, StatePath: filepath.Join(t.TempDir(), "s.json")}
	q := (&Chat{sessions: &SessionManager{config: &cfg}}).QQ(t.Context())
	for _, n := range []object{
		{"time": 123, "text": "甲"}, {"time": 123, "text": "乙"}, {"time": 123, "text": "甲"},
		{"time": 124, "raw_message": "丙"}, {"time": 125, "sub_type": "poke", "action": "拍了拍", "suffix": "的脑袋"},
	} {
		n["group_id"], n["user_id"], n["target_id"], n["notice_type"] = 42, 8, 9, "gray_tip"
		q.recordNotice(n)
	}
	snap, e := q.historyCache(t.Context(), "group-42", object{})
	if e != nil || len(snap.Rows) != 4 || !strings.Contains(fmt.Sprint(snap.Rows), "拍了拍 9的脑袋") {
		t.Fatal(snap, e)
	}
	p := &part{}
	p.Channel = "qq"
	p.UserID = 7
	p.Lookup = func(context.Context, string, string) object { t.Fatal("通知不应查实时接口"); return nil }
	for _, row := range snap.Rows {
		if v := q.messagePreview(t.Context(), p, "42", row.ID); v.Reply != row.Text {
			t.Fatal(v, row)
		}
	}
	page := q.history(t.Context(), p, "导出", "42", "--cache-only --limit 2")
	var cursor struct {
		Before string `json:"next_before"`
	}
	if json.Unmarshal([]byte(page), &cursor) != nil || !isNoticeID(cursor.Before) {
		t.Fatal(page)
	}
	next := q.history(t.Context(), p, "导出", "42", "--before "+cursor.Before)
	if strings.Count(next, "tip-") != 2 || strings.Contains(next, cursor.Before) {
		t.Fatal(page, next)
	}
	const body = "**618** [[split]] 促销"
	_, e = q.historyCache(t.Context(), "group-42", object{"rows": []historyRow{{Time: 126, ID: "87", Sender: "8", Text: body, Segments: []object{{"type": "forward", "data": object{"id": "mockres"}}}}}})
	if e != nil {
		t.Fatal(e)
	}
	if got := q.messagePreview(t.Context(), p, "42", "res:mockres --cache-only"); !strings.Contains(got.Reply, "618") {
		t.Fatal(got)
	}
	evt := QQEvent{MessageID: 101, Incoming: Incoming{UserID: 7, Channel: "qq", Text: "/a QQ 导出 42 --cache-only --query 618"}}
	v := <-q.Submit(evt)
	var data struct{ Messages []struct{ Text string } }
	if !v.Verbatim || json.Unmarshal([]byte(v.Reply), &data) != nil || len(data.Messages) != 1 || data.Messages[0].Text != body {
		t.Fatal(v)
	}
}

func TestInlineTypingAndPolicy(t *testing.T) {
	cfg := Config{OwnerQQ: []int64{7}}
	cfg.Interactions.Mentions = true
	q := &QQ{cfg: &cfg}
	r := TaskResult{SessionResult: SessionResult{Command: Command{Kind: Ask}, Reply: "甲[at:7]乙[at:9]丙[at:8]"}}
	q.decorate(Incoming{UserID: 7, IsGroup: true, groupContext: []line{{user: 9}}}, nil, &r)
	if r.Layout != "甲\ue000乙\ue001丙" || len(r.Inline) != 2 || r.Inline[1].At != 9 {
		t.Fatal(r)
	}
	status := make(chan string, 1)
	tr := turn{ctx: t.Context(), msg: Incoming{Channel: "qq", UserID: 7, FriendPrivate: true, lookup: func(_ context.Context, k, v string) object { status <- k + v; return object{"ok": true} }}}
	tr.watchTyping()
	select {
	case v := <-status:
		if !strings.HasPrefix(v, "set_input_status") || !strings.Contains(v, `"user_id":7`) {
			t.Fatal(v)
		}
	case <-time.After(time.Second):
		t.Fatal("没有提示输入状态")
	}
	d := driverRequest{work: t.TempDir(), commands: []string{"pwd"}}
	d.output = filepath.Join(d.work, "output")
	if err := os.Mkdir(d.output, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(d.work, filepath.Join(d.output, "link")); err != nil {
		t.Fatal(err)
	}
	if !d.allowCommand(object{"command": []any{"/bin/sh", "-c", "pwd"}}) || d.allowCommand(object{"command": "pwd && date"}) || !d.allowChanges(object{"path": "output/test"}) || d.allowChanges(object{"files": []any{"output/test", "other"}}) || d.allowChanges(object{"path": "output/link/test"}) {
		t.Fatal("审批范围错误")
	}
}

func TestGroupRoutingAndPersonaRefresh(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	started, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Content string }
			Tools    []object
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) == 0 {
			t.Error("请求无效")
			return
		}
		prompt := request.Messages[len(request.Messages)-1].Content
		system := request.Messages[0].Content
		answer := system
		switch {
		case strings.Contains(system, "连续发来的两段话"):
			if strings.Contains(prompt, "群友的资料") {
				t.Error("敏感请求不应参与自动分类")
			}
			if len(request.Tools) != 0 {
				t.Error("分类调用附带了工具")
			}
			if strings.Contains(prompt, "另一位") {
				answer = `{"action":"fork_side"}`
			} else {
				answer = `{"action":"fork_takeover","new_task":"现在帮我写提纲"}`
			}
		case prompt == "主任务":
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return
			}
			answer = "处理完毕"
		case strings.Contains(prompt, "另一位") || strings.Contains(prompt, "旧任务退到后台") || strings.Contains(prompt, "当前发言：现在帮我写提纲"):
			answer = prompt
		}
		json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"content": answer}}}})
	}))
	defer srv.Close()
	defer cancel()
	t.Setenv("OPENAI_API_KEY", "mock")
	t.Setenv("OPENAI_API_BASE", srv.URL)
	dir := t.TempDir()
	put := func(name, value string) {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	put("SOUL.md", "完整提示")
	put("SOUL_LIGHT.md", "轻量提示")
	cfg := Config{RouterEnabled: true, ChannelBackend: "qq_onebot", StatePath: filepath.Join(dir, "state"), ModelBackend: "openai_api", OpenAI: ModelConfig{Model: "mock", MaxTokens: 256, TimeoutSecs: 5, MaxHistoryMessages: 16}, SoulPath: filepath.Join(dir, "SOUL.md"), SoulRefreshTurns: 2, MemoryDir: t.TempDir()}
	c, e := cfg.OpenChat()
	if e != nil {
		t.Fatal(e)
	}
	send := func(id, user int64, text string) <-chan TaskResult {
		return c.Submit(ctx, Incoming{Channel: "qq", UserID: user, IsGroup: true, GroupID: 42, AtBot: true, messageID: id, Text: text})
	}
	for i, want := range []string{"完整提示", "完整提示", "完整提示", "完整提示"} {
		if i == 3 {
			if e := os.WriteFile(filepath.Join(cfg.MemoryDir, "notice.md"), []byte("新笔记"), 0600); e != nil {
				t.Fatal(e)
			}
		}
		r := <-send(int64(i+1), 7, "聊聊天")
		if r.Err != nil || !strings.Contains(r.Reply, want) {
			t.Fatal(i, r.Err, clip(r.Reply, 120))
		}
	}
	old := send(5, 7, "主任务")
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	sensitive, cancelSensitive := context.WithCancel(ctx)
	blocked := c.Submit(sensitive, Incoming{Channel: "qq", UserID: 8, IsGroup: true, GroupID: 42, AtBot: true, messageID: 55, Text: "群友的资料"})
	cancelSensitive()
	if r := <-blocked; r.Err != context.Canceled {
		t.Fatal("敏感请求应可从队列撤回", r)
	}
	if r := <-send(6, 8, "另一位提问"); r.Err != nil || !strings.Contains(r.Reply, "主任务") {
		t.Fatal("群友插问", r)
	}
	if r := <-send(7, 7, "旧任务退到后台，现在帮我写提纲"); r.Err != nil || !strings.Contains(r.Reply, "上一轮任务已转入后台") || !strings.Contains(r.Reply, "主任务") {
		t.Fatal("接管", r)
	}
	close(release)
	if r := <-old; r.Err != nil || !r.Background || r.Reply != "处理完毕" {
		t.Fatal(r)
	}
}
