package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClassifierFeedback(t *testing.T) {
	for _, first := range []string{
		`{"choices":[{"finish_reason":"length","message":{"content":"","reasoning_content":"private-reasoning"}}]}`,
		`{"choices":[{"message":{"content":"{\"action\":\"unknown\"}"}}]}`,
	} {
		n := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, _ := io.ReadAll(r.Body)
			body := string(data)
			n++
			if !strings.Contains(body, "楼里怎么说") || strings.Contains(body, "max_tokens") || strings.Contains(body, "private-reasoning") || strings.Contains(body, `"tools"`) {
				t.Error("重试应保留原问，不携带工具、内部推理或额外的输出上限")
			}
			if n == 1 {
				fmt.Fprint(w, first)
				return
			}
			if !strings.Contains(body, "校验未通过") || strings.Contains(first, "unknown") != strings.Contains(body, "unknown") {
				t.Error("未保留校验反馈")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"comments\"}"}}]}`)
		}))
		m := modelClient{deepseek: true, http: srv.Client(), endpoint: srv.URL}
		got := m.classify(t.Context(), "comments 表示评论。", "楼里怎么说", "comments")
		srv.Close()
		if got != "comments" || n != 2 {
			t.Fatal(got, n)
		}
	}
}

func TestSpeakerAndActionScope(t *testing.T) {
	cfg := &Config{ChannelBackend: "qq_onebot", ModelBackend: "deepseek_api", OwnerQQ: []int64{7}, AllowedGroups: []int64{42}, GroupContextGroups: []int64{42}, GroupContextDefaultLimit: 10, GroupContextMaxChars: 1000, MemoryDir: t.TempDir(), Tools: ToolConfig{Enabled: true, OwnerOnly: true, MaxRounds: 3, Root: t.TempDir(), OwnerDocuments: true, BackgroundTasks: true}}
	model := &modelClient{deepseek: true}
	q := (&Chat{sessions: &SessionManager{config: cfg}, model: model}).QQ(t.Context())
	scope := func(id, group int64, text string) toolScope {
		m := Incoming{Channel: "qq", UserID: id, GroupID: group, IsGroup: group != 0, AtBot: group != 0, Text: text, qq: q, messageID: 2, lookup: func(context.Context, string, string) object { return nil }}
		if !q.chat.sessions.authorize(&m) {
			t.Fatal("授权失败")
		}
		s := cfg.conversationTools(t.Context(), m, 1, true)
		s.renderTurn = &turn{ctx: t.Context(), msg: m, cmd: Command{Ask, text}}
		s.decision = model
		return s
	}
	for _, v := range []struct {
		id, group int64
		drink     string
	}{{7, 0, "红茶"}, {7, 42, "绿茶"}, {8, 42, "豆浆"}, {8, 0, "咖啡"}} {
		m := scope(v.id, v.group, "我爱喝"+v.drink).renderTurn.msg
		key, _ := m.chatKey()
		if e := cfg.capture(m, key, extractFacts(m.Text, m.IsGroup)); e != nil {
			t.Fatal(e)
		}
	}
	for _, id := range []int64{7, 8} {
		s := scope(id, 42, "饮料那事还记得吧")
		want, other := "绿茶", "豆浆"
		if id == 8 {
			want, other = other, want
		}
		out := s.call("qq_my_memory", json.RawMessage(`{"query":"偏好 饮料"}`))
		if !strings.Contains(out, want) || strings.Contains(out, other) || strings.Contains(out, "红茶") || strings.Contains(out, "咖啡") || !s.renderTurn.scopedMemory || !s.public.privateRead {
			t.Fatal("群内回忆越界或未隔离")
		}
	}
	for _, ids := range [][2]int64{{7, 42}, {8, 42}, {8, 0}, {7, 0}} {
		s := scope(ids[0], ids[1], "把日程落到 行程.md 里")
		owner := ids == [2]int64{7, 0}
		if s.canStartJob() != owner || (s.documentName() == "行程.md") != owner {
			t.Fatal(ids)
		}
		if !owner && s.call("owner_document", json.RawMessage(`{"content":"越权"}`)) != "工具或路径未授权" {
			t.Fatal(ids)
		}
	}
	s := scope(7, 0, "帮我找小红书上阳台种菜的新手教程")
	if !siteKeywords(s.renderTurn.msg, "阳台种菜 新手") || siteKeywords(s.renderTurn.msg, "阳台种菜 私有笔记") {
		t.Fatal("不应将上下文词汇带入站内检索")
	}
	if scope(7, 0, "新建 ../行程.md").documentName() != "" {
		t.Fatal("路径越界")
	}
}
