package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQQNaturalRoutes(t *testing.T) {
	for _, request := range []string{"请帮我在B站搜 Go 教程",
		"真香是什么梗？",
		"搜索群 123456 消息 开会",
		"帮我看看群 123456 的成员",
		"看看群42的文件 报价",
		"来张晚安贴纸",
		"发个比心表情包",
		"查看我和小林的关系",
		"搜索我的记忆里的饮品",
		"联网查一下 Go 教程",
		"帮我代发 群 42 早上好",
		"帮我审批通过",
		"查一下今天你在做什么",
		"论坛热门",
	} {
		for _, m := range []Incoming{{Text: request}, {Text: request, IsGroup: true, ReplyToBot: true}, {Text: request, IsGroup: true, AtBot: true, proactive: true}} {
			if cmd, ok := ParseIncoming(m); !ok || cmd.Kind != Ask || cmd.Argument != request {
				t.Fatal(request, cmd)
			}
		}
	}
}
func TestHistoryFiltersAndAside(t *testing.T) {
	h, err := parseHistory("搜索", "约(会|饭) --regex --sender 9 --context 1 --order desc --since 2h --limit 1")
	if err != "" {
		t.Fatal(err)
	}
	n := time.Now().Unix()
	rows := []historyRow{{ID: "1", Sender: "9", Text: "约饭", Time: n - 9000}, {ID: "2", Sender: "3", Text: "昨天", Time: n - 400}, {ID: "3", Sender: "9", Text: "约饭", Time: n - 399}, {ID: "4", Sender: "8", Text: "约会", Time: n - 398}, {ID: "5", Sender: "1", Text: "无关", Time: n}}
	got := h.render(rows)
	if !strings.Contains(got, "#3") || strings.Index(got, "#4") > strings.Index(got, "#2") || strings.Contains(got, "#1") || strings.Contains(got, "#5") {
		t.Fatal(got)
	}
	var g groupLog
	p := &part{}
	p.Text = "大家在吗"
	p.profile.AsideCooldown = 30
	var r TaskResult
	r.Reply = "在听呢"
	if !g.canInterject(p) {
		t.Fatal()
	}
	g.filterAside(p.Incoming, &r)
	if r.Reply == "" || g.canInterject(p) {
		t.Fatal("插话冷却")
	}
	g.filterAside(p.Incoming, &r)
	if r.Reply != "" {
		t.Fatal("重复插话")
	}
}

func TestModelFirstQueries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Content string }
			Tools    []struct{ Function struct{ Name string } }
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) < 2 {
			t.Error("缺少对话")
			return
		}
		names := map[string]bool{}
		for _, tool := range req.Tools {
			names[tool.Function.Name] = true
		}
		q := req.Messages[len(req.Messages)-1].Content
		reply := "由模型回答"
		if strings.Contains(q, "群公告") {
			owner := strings.HasSuffix(q, "群公告")
			if names["qq_notices"] != owner || names["qq_group_stats"] != owner || names["owner_notes"] || names["qq_mention"] || names["read_text"] {
				t.Error("群工具权限错误", names)
			}
		} else if strings.HasSuffix(q, "发个捂脸") {
			reply = "/捂脸"
		}
		json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"content": reply}}}})
	}))
	defer srv.Close()
	t.Setenv("OPENAI_API_BASE", srv.URL)
	t.Setenv("OPENAI_API_KEY", "mock")
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "sessions.json"), ChannelBackend: "qq_onebot", ModelBackend: "openai_api", OpenAI: ModelConfig{Model: "mock", MaxTokens: 128, TimeoutSecs: 3, MaxHistoryMessages: 4}, OwnerQQ: []int64{7}, AllowedGroups: []int64{42}, GroupContextGroups: []int64{42}, GroupContextDefaultLimit: 15, GroupContextMaxChars: 3000, Interactions: InteractionConfig{Stickers: true, Mentions: true, OwnerCommandOnly: true}, Tools: ToolConfig{Enabled: true, OwnerOnly: true, MaxRounds: 3}}
	c, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	q := c.QQ(t.Context())
	for i, txt := range []string{"群公告", "群公告啊", "查看我和小林的关系", "查看好友列表", "查看后台任务", "给我贴表情", "最近的生活记录", "发个捂脸"} {
		m := Incoming{Channel: "qq", UserID: 8, Text: txt}
		if i == 0 {
			m.UserID = 7
		}
		if i < 2 {
			m.IsGroup, m.AtBot, m.GroupID = true, true, 42
		}
		r := <-q.Submit(QQEvent{Incoming: m, MessageID: int64(i + 1), Lookup: func(context.Context, string, string) object { t.Error("未调用工具不应访问 QQ"); return nil }})
		if r.Err != nil || r.Command.Kind != Ask || r.Command.Argument != txt || txt == "发个捂脸" && r.Native != "face:264" || txt != "发个捂脸" && r.Reply != "由模型回答" {
			t.Fatal(txt, r)
		}
	}
	if !namedQuestion("哈基米", "哈基米听我说个事") || namedQuestion("哈基米", "哈基米，/a 任务") {
		t.Fatal("句首呼名不应限定疑问句或代执行命令")
	}
}
