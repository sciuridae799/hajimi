package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestQQCheckHistory(t *testing.T) {
	tr := &turn{msg: Incoming{Channel: "qq"}}
	s := toolScope{renderTurn: tr, public: &qqReadScope{}}
	s.prechecked("qq_web_search", "公开摘要\nhttps://example.org/page?key=test")
	s.recordCheck("qq_my_memory", "ok", "个人资料")
	s.public.privateRead = true
	s.recordCheck("qq_site_search", "ok", "私有主题")
	rows := make([]exchange, 7)
	rows[0] = exchange{Sender: 7, checks: tr.checks}
	rows[6] = rows[0]
	m := &SessionManager{state: sessionState{History: map[uint64][]exchange{1: rows}}}
	a, _ := m.recentFor(1, 20, 7)
	b, _ := m.recentFor(1, 20, 8)
	raw, _ := m.recent(1, 20)
	self, other := a[12].Content.(string), b[12].Content.(string)
	if !strings.Contains(self, "公开摘要") || !strings.Contains(self, "qq_my_memory") || strings.Contains(self, "个人资料") || strings.Contains(self, "key=test") || strings.Contains(self, "私有主题") {
		t.Fatal(self)
	}
	if !strings.Contains(other, "qq_web_search") || strings.Contains(other, "公开摘要") || strings.Contains(other, "qq_my_memory") || strings.Contains(other, "qq_site_search") {
		t.Fatal(other)
	}
	data, err := json.Marshal(m.state)
	if err != nil || strings.Contains(string(data), "qq_web_search") || a[0] != raw[0] || strings.Contains(raw[12].Content.(string), "查证") {
		t.Fatal("记录超出本次会话允许范围")
	}
}

func TestQQVersionQueries(t *testing.T) {
	q := permissionQQ(t)
	m := Incoming{qq: q, Text: "请比较原神 7.3 与 v3.1版本 更新时间"}
	s := qqReadScope{msg: m}
	for _, word := range []string{"原神 7.3", "v3.1版本 更新时间"} {
		if !s.publicTopic(word) || !siteKeywords(m, word) {
			t.Fatal(word)
		}
	}
	if siteKeywords(m, "原神 6.1") {
		t.Fatal("站内检索应逐字取词")
	}
	for _, word := range []string{"example.org", "12.34.56.78", "12345.6", "7.3/123", "7.3?key=test"} {
		m.Text = word
		s.msg = m
		if s.publicTopic(word) || siteKeywords(m, word) {
			t.Fatal(word)
		}
	}
}
