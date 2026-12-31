package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLocalFeedsOnDemand(t *testing.T) {
	t.Setenv("HAJIMI_FEEDS", "")
	q := permissionQQ(t)
	q.cfg.GroupContextDefaultLimit, q.cfg.GroupContextMaxChars = 10, 4000
	q.cfg.ManagedDefaults.Banter = true
	now := time.Now()
	q.cfg.StatePath = topicFixture(t, now).StatePath
	m := Incoming{Channel: "qq", UserID: 8, GroupID: 42, IsGroup: true, AtBot: true, messageID: 7, qq: q,
		Text: "梗吧最近有什么", lookup: func(context.Context, string, string) object { return nil }}
	q.chat.sessions.authorize(&m)
	s := q.cfg.conversationTools(t.Context(), m, 1, false)
	_, s.public.daily = q.cfg.dailyBackground(m, now)
	s.public.daily["新闻摘录"] = dailyList{"本地新闻", []string{"新闻样例"}}
	tools := fmt.Sprint(s.definitions(false))
	if !strings.Contains(tools, "梗吧榜单") || strings.Contains(tools, "猫踩键盘") || strings.Contains(tools, "新闻样例") {
		t.Fatal("只应提供来源名")
	}
	if got := s.call("qq_feeds", []byte(`{"site":"梗吧榜单","limit":1}`)); !strings.Contains(got, "猫踩键盘") || strings.Contains(got, "榜单词条2") || strings.Contains(got, "新闻样例") {
		t.Fatal(got)
	}
	if got := s.call("qq_feeds", []byte(`{"site":"新闻摘录"}`)); !strings.Contains(got, "新闻样例") || strings.Contains(got, "猫踩键盘") {
		t.Fatal(got)
	}
	s.public.noSearch = true
	if len(s.public.feedSites()) != 0 || s.call("qq_feeds", []byte(`{"site":"梗吧榜单"}`)) != "工具或路径未授权" {
		t.Fatal("离线模式不应重新开放榜单工具")
	}
}

func TestFeedScopeAndResults(t *testing.T) {
	t.Setenv("HAJIMI_FEEDS", "1")
	q := permissionQQ(t)
	q.cfg.GroupContextDefaultLimit, q.cfg.GroupContextMaxChars = 10, 4000
	m := Incoming{Channel: "qq", UserID: 8, IsGroup: true, AtBot: true, GroupID: 42, qq: q, Text: "E宝有啥能领的", lookup: func(context.Context, string, string) object { t.Fatal("unexpected QQ request"); return nil }}
	s := q.cfg.conversationTools(t.Context(), m, 1, false)
	s.public.client = &modelClient{deepseek: true, config: ModelConfig{APIKey: "test"}}
	s.declared = map[string]bool{}
	s.definitions(false)
	if !s.declared["qq_feeds"] {
		t.Fatal("missing feeds")
	}
	prev := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = prev })
	calls := 0
	http.DefaultTransport = searchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != feedsBase+"epic" || r.Method != "GET" {
			t.Fatalf("unexpected request %v", r.URL)
		}
		now := time.Now().UnixMilli()
		body := fmt.Sprintf(`[{"title":"可领","isFreeNow":true,"freeStartAt":1,"freeEndAt":%d,"url":"https://store.epicgames.com/store/zh-CN/p/test"},
  {"title":"过期","isFreeNow":true,"freeStartAt":1,"freeEndAt":2,"url":"https://store.epicgames.com/store/zh-CN/p/ended"},
  {"title":"预告","isFreeNow":false,"freeStartAt":%d,"freeEndAt":%d,"url":"https://store.epicgames.com/store/zh-CN/p/[]"}]`, now+3600000, now+3600000, now+7200000)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if out := s.call("qq_feeds", []byte(`{"site":"Epic喜加一"}`)); !strings.Contains(out, "可领") || strings.Contains(out, "过期") || strings.Contains(out, "预告") || !strings.Contains(s.public.feedIndex(out), "/p/test") {
		t.Fatal(out)
	}
	s.call("qq_feeds", []byte(`{"site":"https://example.com"}`))
	s.public.noSearch = true
	s.call("qq_feeds", []byte(`{"site":"Epic喜加一"}`))
	if calls != 1 {
		t.Fatalf("requests=%d", calls)
	}
}

func TestFeedIndexReplyOrder(t *testing.T) {
	s := qqReadScope{feedRefs: []feedRef{{"知乎", "甲问题", "/one"}, {"知乎", "乙问题", "/two"}, {"知乎", "丙问题", "/three"}}}
	index := s.feedIndex("先说丙问题，再说甲问题。")
	if !strings.HasPrefix(index, "\n知乎 · 丙问题 · /three\n知乎 · 甲问题 · /one") {
		t.Fatal(index)
	}
}

func TestFeedFollowupBySpeaker(t *testing.T) {
	now := time.Now()
	s := scheduler{lastFeeds: map[feedKey]feedSnapshot{
		{1, 8}: {now, "https://search.bilibili.com/all?keyword=月亮"},
		{1, 9}: {now, "https://example.org/sun"},
	}}
	if !strings.Contains(s.previousFeed(feedKey{1, 8}, now), "?keyword=月亮") ||
		s.previousFeed(feedKey{1, 9}, now) != "https://example.org/sun" ||
		s.previousFeed(feedKey{2, 8}, now) != "" || s.previousFeed(feedKey{1, 11}, now) != "" {
		t.Fatal("备查链接未正确隔离")
	}
	if s.previousFeed(feedKey{1, 8}, now.Add(10*time.Minute)) != "" || len(s.lastFeeds) != 0 {
		t.Fatal("过期链接仍在")
	}
}
