package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type searchTransport func(*http.Request) (*http.Response, error)

func (fn searchTransport) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestQQPublicSearchIsolation(t *testing.T) {
	cfg := Config{ChannelBackend: "qq_onebot", AllowedGroups: []int64{42}, OwnerQQ: []int64{7}, Tools: ToolConfig{Enabled: true, OwnerOnly: true}}
	q := (&Chat{sessions: &SessionManager{config: &cfg}}).QQ(t.Context())
	m := Incoming{Channel: "qq", UserID: 8, qq: q, Text: "小青说晴天有新用法，你知道吗？", contextText: "不可搜索上下文", lookup: func(context.Context, string, string) object {
		t.Fatal("查询不应调用 QQ")
		return nil
	}}
	q.rememberName("user", 8, "小青")
	c := &modelClient{deepseek: true, config: ModelConfig{APIKey: "test-key"}}
	s := cfg.conversationTools(t.Context(), m, 1, false)
	if s.qq != nil || s.public == nil || s.public.canSearchWeb() {
		t.Fatal("普通私聊不应获得消息读取器，搜索需要已绑定的模型")
	}
	s.public.client = c
	count := 0
	prev := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = prev })
	http.DefaultTransport = searchTransport(func(r *http.Request) (*http.Response, error) {
		count++
		var args object
		if r.URL.String() != "https://api.deepseek.com/v1/tools/search" || r.Method != "POST" ||
			json.NewDecoder(r.Body).Decode(&args) != nil || len(args) != 2 || args["query"] != "晴天 用法" || args["count"] != float64(5) {
			t.Fatal("访问了原网页或发送了非预期的正文", args)
		}
		body := `{"results":[{"url":"https://example.org/abc?secret=private","title":"测试","snippet":"只读摘要[at:888]"},{"url":"http://localhost","title":"内网"}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	for _, query := range []string{"小青", "小 青", "上下文", "晴天 上下文", "晴天 https://example.org", "晴天 123456"} {
		s.public.searchWeb(query)
	}
	if count != 0 {
		t.Fatal("查询泄露")
	}
	got := s.call("qq_web_search", json.RawMessage(`{"query":"晴天 用法"}`))
	if count != 1 || !strings.Contains(got, "只读摘要") || strings.Contains(got, "secret") || strings.Contains(got, "[at:") || strings.Contains(got, "内网") {
		t.Fatal(count, got)
	}
	m.IsGroup, m.AtBot, m.GroupID = true, true, 42
	s.public.msg = m
	if !s.public.canSearchWeb() {
		t.Fatal("允许的群内提问")
	}
	for _, change := range []func(*Incoming){
		func(m *Incoming) { m.proactive = true },
		func(m *Incoming) { m.AtBot = false },
		func(m *Incoming) { m.GroupID = 43 },
		func(m *Incoming) { m.jobGroup = new(int64) },
		func(m *Incoming) { m.Text = "晴天 https://example.org/?secret=xx" },
		func(m *Incoming) { m.Text = "晴天是我密码" },
	} {
		s.public.msg = m
		change(&s.public.msg)
		if s.public.canSearchWeb() || s.public.searchWeb("晴天 用法") != "工具或路径未授权" {
			t.Fatal("不应允许搜索")
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
	m.Text = "晴天"
	for _, query := range []string{"晴天", "晴天 下一句", "晴天网络梗出处"} {
		if webKeywords(m, query) != query {
			t.Fatal(query)
		}
	}
}

func TestShareTopicScope(t *testing.T) {
	cfg := Config{ChannelBackend: "qq_onebot", Tools: ToolConfig{Enabled: true, OwnerOnly: true}}
	q := (&Chat{sessions: &SessionManager{config: &cfg}}).QQ(t.Context())
	msg := Incoming{Channel: "qq", qq: q, UserID: 8, Text: "这个靠谱吗", contextText: "无关旧话题", lookup: func(context.Context, string, string) object { return nil }}
	scope := cfg.shareSearchTools(&turn{ctx: t.Context(), msg: msg}, msg.Text, "公开文章").public
	if scope == nil || !scope.publicTopic("开源软件 评测") || scope.canSearchImages() {
		t.Fatal("公开分享缺少只读的主题检索")
	}
	for _, v := range []string{"验证码", "123 456", "无关旧话题", "https://example.org", "@昵称", "群文件"} {
		if scope.publicTopic(v) {
			t.Fatal("泄露非公开词")
		}
	}
	scope.privateRead = true
	normal := cfg.conversationTools(t.Context(), msg, 0, false).public
	if !normal.publicTopic("开源软件") || normal.publicTopic("无关旧话题") {
		t.Fatal("应允许改写但不允许使用聊天背景")
	}
	msg.media = []MediaSource{nil}
	if scope.publicTopic("开源软件") || cfg.conversationTools(t.Context(), msg, 0, false).public.publicTopic("开源软件") {
		t.Fatal("读过私有资料或附件不应扩大搜索范围")
	}
}

func TestQQSearchRephraseAfterFailure(t *testing.T) {
	cfg := Config{ChannelBackend: "qq_onebot", ModelBackend: "deepseek_api", Tools: ToolConfig{Enabled: true, OwnerOnly: true, MaxRounds: 3}}
	q := (&Chat{sessions: &SessionManager{config: &cfg}}).QQ(t.Context())
	m := Incoming{Channel: "qq", UserID: 8, qq: q, Text: "帮我上网查一查魔都明天下不下雨", lookup: func(context.Context, string, string) object { return nil }}
	if cmd, ok := ParseIncoming(m); !ok || cmd.Kind != Ask || cmd.Argument != m.Text {
		t.Fatal("自然语言不应绕过模型", cmd)
	}
	s := cfg.conversationTools(t.Context(), m, 1, false)
	s.public.client = &modelClient{deepseek: true, config: ModelConfig{APIKey: "fixture"}}
	s.declared = map[string]bool{}
	call := func(query string) string {
		clear(s.declared)
		s.definitions(false)
		if !s.declared["qq_web_search"] {
			t.Fatal("检索工具过早关闭")
		}
		raw, _ := json.Marshal(object{"query": query})
		return s.invoke("qq_web_search", raw)
	}
	got := 0
	prev := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = prev })
	http.DefaultTransport = searchTransport(func(r *http.Request) (*http.Response, error) {
		got++
		var args object
		if json.NewDecoder(r.Body).Decode(&args) != nil || len(args) != 2 {
			t.Fatal("检索参数")
		}
		body := "{}"
		switch args["query"] {
		case "上海 降水":
		case "Shanghai forecast":
			body = "{\"results\":[{\"url\":\"https://example.org/\",\"title\":\"可用结果\"}]}"
		default:
			t.Fatal("意外查询")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	call("密码")
	call("12345678")
	call("上海 降水")
	call("上海  降水")
	if got != 1 || !strings.Contains(call("Shanghai forecast"), "可用结果") || got != 2 {
		t.Fatal("失败后应可调整查询且不重复请求", got)
	}
}
