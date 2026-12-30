package core

import (
	"strings"
	"testing"
	"time"
)

func TestQQNaturalRoutes(t *testing.T) {
	for request, want := range map[string]string{
		"请帮我在B站搜 Go 教程":    "/a B站 搜索 Go 教程",
		"真香是什么梗？":          "/a 梗 搜索 真香",
		"搜索群 123456 消息 开会": "/a QQ 搜索 123456 开会",
		"帮我看看群 123456 的成员": "/a QQ 成员 123456",
		"看看群42的文件 报价":      "/a QQ 文件 42 -- 报价",
		"来张晚安贴纸":           "/a 贴纸 晚安",
		"发个比心表情包":          "/a 贴纸 比心",
		"查看我和小林的关系":        "/a 关系 小林",
		"搜索我的记忆里的饮品":       "/a 记忆搜索 饮品",
		"联网查一下 Go 教程":      "/a 搜索 Go 教程",
		"帮我代发 群 42 早上好":    "", "帮我审批通过": "", "查一下今天你在做什么": "", "论坛热门": "",
	} {
		p := &part{}
		p.Text = request
		if got := naturalCommand(p); got != want {
			t.Errorf("%s -> %q", request, got)
		}
		p.IsGroup = true
		p.ReplyToBot = true
		if naturalCommand(p) != "" {
			t.Fatal("引用不应触发命令")
		}
		p.AtBot = true
		p.proactive = true
		if naturalCommand(p) != "" {
			t.Fatal("主动插话不应触发工具")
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
