package core

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// 模拟同一账号刚发过一条分享，覆盖私聊追问、群聊追问与原图序号。
func TestShareContext(t *testing.T) {
	cfg := &Config{ChannelBackend: "qq_onebot", AllowedGroups: []int64{42}, GroupContextDefaultLimit: 15, Interactions: InteractionConfig{ShareFollowupSecs: 300}}
	q := (&Chat{sessions: &SessionManager{config: cfg}}).QQ(t.Context())
	raw := "https://xhslink.com/o/example"
	cases := []struct {
		q   string
		ids []int
	}{
		{"第2张图写了什么", []int{2}}, {"第二张图写了啥", []int{2}}, {"第七张图呢", []int{7}},
		{"图二写了什么", []int{2}}, {"图12呢", []int{12}}, {"第十一张", []int{11}},
		{"看第二十张图", []int{20}}, {"第一张和第三张", []int{1, 3}}, {"图一和图二", []int{1, 2}},
		{"只读正文", nil}, {"只看正文", nil}, {"只要文字，不要图片", nil}, {"不要看图", nil}, {"只要文本", nil}, {"看图五和图七", []int{5, 7}},
	}
	for _, tc := range cases {
		for _, group := range []bool{false, true} {
			a := Incoming{Channel: "qq", qq: q, Text: raw, UserID: 7, IsGroup: group, AtBot: group, messageID: 123}
			m := a
			m.Text = tc.q
			m.messageID = 124
			if group {
				a.GroupID = 42
				a.qq = nil
				m.GroupID = 42
				g := &groupLog{}
				g.add(&part{QQEvent: QQEvent{MessageID: 123, Incoming: a}}, cfg)
				g.attachSharedNote(&m, cfg)
			} else {
				q.mu.Lock()
				q.privateShare(&a, cfg)
				q.privateShare(&m, cfg)
				q.mu.Unlock()
			}
			cmd, _ := ParseIncoming(m)
			if m.noteMessage != 123 || m.recentNote.URL != raw || m.Card.URL != "" || cmd.Kind != Ask || cmd.Argument != tc.q || !slices.Equal(sharePhotoIndices(shareRequest(m.Text, raw)), tc.ids) {
				t.Errorf("group=%v %s %v", group, tc.q, m.noteMessage)
			}
		}
	}
	original := Incoming{Channel: "qq", UserID: 7, qq: q, messageID: 123}
	original.cacheInitial(t.Context(), raw, &publicNote{Description: "已核对的原文"})
	original.noteMessage = 123
	cached, ok := original.liveShare(t.Context(), raw, nil)
	if !ok || cached == nil || cached.Description != "已核对的原文" {
		t.Fatal("缓存未命中")
	}
	original.UserID = 8
	if _, ok := original.liveShare(t.Context(), raw, nil); ok {
		t.Fatal("跨私聊缓存")
	}
}
func TestShareEvidence(t *testing.T) {
	for input, want := range map[string]string{"评论和弹幕哪个好笑": "both", "不要看评论，只看弹幕": "danmaku", "评论区先别看，只要原文": "original", "不要看弹幕，看下评论区": "comments", "只看正文": "body"} {
		if got := classifyShare(t, "bili", input, want); got != want {
			t.Errorf("%s 得到 %s", input, got)
		}
	}
	page := "<script>window.__INITIAL_STATE__=" + `{"note":{"noteDetailMap":{"abc":{"note":{"noteId":"abc","desc":"正确内容"}},"def":{"note":{"noteId":"def","desc":"推荐页"}}}}}` + "</script>"
	n, e := parseNotePage(strings.NewReader(page), "abc")
	if e != nil || n.Description != "正确内容" {
		t.Fatal(e)
	}
	for _, p := range []string{page, `<meta name="description" content="推荐商品">`} {
		if _, e := parseNotePage(strings.NewReader(p), "other"); e == nil {
			t.Fatal("不匹配的页面")
		}
	}
}
func TestGroupStatTool(t *testing.T) {
	s := toolScope{cfg: ToolConfig{Enabled: true, OwnerOnly: true}, declared: map[string]bool{}, schemas: map[string]object{}, readResults: map[string]string{}, qq: &qqReadScope{files: true, msg: Incoming{IsGroup: true, AtBot: true}}}
	s.definitions(false)
	if !s.declared["qq_group_stats"] {
		t.Fatal("工具不可见")
	}
	if got := s.invoke("qq_group_stats", json.RawMessage(`{"period":"昨天","group":"42"}`)); !strings.Contains(got, "字段") {
		t.Fatal(got)
	}
	s.readResults["qq_group_stats"+`{"period":"昨天"}`] = "统计结果"
	if got := s.invoke("qq_group_stats", json.RawMessage(`{ "period": "昨天" }`)); got != "统计结果" {
		t.Fatal(got)
	}
}
