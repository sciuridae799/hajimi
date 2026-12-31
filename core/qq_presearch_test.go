package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSearchBeforeReply(t *testing.T) {
	q := permissionQQ(t)
	q.cfg.Tools.MaxRounds = 3
	q.cfg.GroupContextDefaultLimit, q.cfg.GroupContextMaxChars = 10, 4000
	m := Incoming{Channel: "qq", UserID: 8, IsGroup: true, AtBot: true, GroupID: 42, qq: q, messageID: 8, Text: "潮汐有哪些规律", lookup: func(context.Context, string, string) object { t.Fatal("unexpected QQ action"); return nil }}
	tools := q.cfg.conversationTools(t.Context(), m, 1, false)
	tools.renderTurn = &turn{ctx: t.Context(), msg: m, cmd: Command{Kind: Ask}}
	prev := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = prev })
	var calls []string
	response := func(v any) *http.Response {
		b, _ := json.Marshal(v)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b))), Header: make(http.Header)}
	}
	http.DefaultTransport = searchTransport(func(r *http.Request) (*http.Response, error) {
		var arg object
		if err := json.NewDecoder(r.Body).Decode(&arg); err != nil {
			t.Fatal(err)
		}
		if arg["query"] != "潮汐" || len(arg) != 2 {
			t.Fatal("unexpected search", arg)
		}
		calls = append(calls, "search")
		return response(object{"results": []object{{"title": "视频", "url": "https://www.bilibili.com/video/xyz"}, {"title": "潮汐表", "url": "https://example.org/info", "snippet": "文字材料"}}}), nil
	})
	client := &modelClient{deepseek: true, endpoint: "https://example.org/mock", config: ModelConfig{APIKey: "test", Model: "test"}}
	client.http = &http.Client{Transport: searchTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		reply := "参考潮汐表"
		if len(calls) == 0 {
			if strings.Contains(body, "群内资料") || strings.Contains(body, "qq_history") {
				t.Error("history sent to planner")
			}
			calls = append(calls, "plan")
			reply = `{"mode":"web","query":"潮汐"}`
		} else {
			calls = append(calls, "answer")
			if !strings.Contains(body, "文字材料") || strings.Contains(body, "bilibili.com") || !strings.Contains(body, "qq_site_search") || !strings.Contains(body, "qq_bili") {
				t.Error("自动预查只应提供文字，主模型仍可按需选择平台工具")
			}
		}
		return response(object{"choices": []object{{"message": message{"assistant", reply}}}}), nil
	})}
	_, e := client.ask(t.Context(), "", []message{{"user", "群内资料"}, {"user", m.Text}}, tools)
	if e != nil || strings.Join(calls, ",") != "plan,search,answer" {
		t.Fatal(calls, e)
	}
}

func TestDailyNewsFreshness(t *testing.T) {
	now := time.Now()
	d := dailyDigest{NewsCollected: now.Unix(), News: []newsEntry{
		{Source: "中新网", Title: "当天消息", URL: "https://www.chinanews.com.cn/a", Published: now.Add(-time.Hour).Unix()},
		{Source: "中新网", Title: "旧消息", URL: "https://www.chinanews.com.cn/a", Published: now.Add(-49 * time.Hour).Unix()},
		{Source: "IT之家", Title: "来源错误", URL: "https://www.ithome.com.example.org/", Published: now.Unix()},
	}}
	_, bg := d.newsBackground(now)
	if !strings.Contains(bg, "当天消息") || strings.Contains(bg, "旧消息") || strings.Contains(bg, "来源错误") {
		t.Fatal(bg)
	}
	if _, bg := d.newsBackground(now.Add(36 * time.Hour)); bg != "" {
		t.Fatal(bg)
	}
}

func TestPictureToolWithoutWebProvider(t *testing.T) {
	q := permissionQQ(t)
	q.cfg.Features.ExternalImages = true
	m := Incoming{Channel: "qq", UserID: 7, FriendPrivate: true, qq: q, messageID: 8, Text: "帮我找一张向日葵的图片", lookup: func(context.Context, string, string) object { t.Fatal("unexpected QQ action"); return nil }}
	tools := q.cfg.conversationTools(t.Context(), m, 1, false)
	tools.renderTurn = &turn{ctx: t.Context(), msg: m, cmd: Command{Kind: Ask}}
	tools.decision = &modelClient{}
	tools.public.client = tools.decision
	if !tools.public.canSearchImages() {
		t.Fatal("未授权")
	}
	tools.beforeReply(t.Context())
	if !tools.public.canSearchImages() || tools.public.canSearchSite() {
		t.Fatal("文字预查不可用时，独立搜图权限被改变")
	}
}
