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
