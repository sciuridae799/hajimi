package core

import (
	"strings"
	"testing"
	"time"
)

func TestGroupSeparateNote(t *testing.T) {
	raw := "https://www.xiaohongshu.com/explore/example?xsec_token=private-test"
	cfg := &Config{GroupContextDefaultLimit: 15}
	for _, c := range []struct {
		who    int64
		text   string
		age    int
		attach bool
	}{{7, "你怎么看", 2, true}, {7, "评价一下", 80, true}, {7, "这篇讲了什么？", 6, true}, {8, "你怎么看", 1, false}, {7, "你怎么看", 360, false}, {7, "现在几点", 1, false}} {
		g := &groupLog{}
		g.add(&part{QQEvent: QQEvent{MessageID: 1, Timestamp: time.Now().Unix() - int64(c.age), Incoming: Incoming{UserID: 7, IsGroup: true, Text: raw, Card: ShareCard{URL: raw}}}}, cfg)
		m := Incoming{IsGroup: true, AtBot: true, UserID: c.who, Text: c.text}
		g.attachSharedNote(&m, &Config{Interactions: InteractionConfig{ShareFollowupSecs: 300}})
		cmd, _ := ParseIncoming(m)
		if (cmd.Kind == Platform && strings.Contains(cmd.Argument, raw)) != c.attach || strings.Contains(g.lines[0].text, "private-test") {
			t.Fatal(c)
		}
	}
}

func TestGroupQuotedShareAndFollowup(t *testing.T) {
	cfg := &Config{GroupContextDefaultLimit: 15, Interactions: InteractionConfig{ShareFollowupSecs: 300}}
	raw := "https://xhslink.com/a/source?xsec_token=test"
	g := &groupLog{}
	for i, url := range []string{raw, "https://xhslink.com/a/later"} {
		g.add(&part{QQEvent: QQEvent{MessageID: int64(i + 1), Incoming: Incoming{UserID: 7, IsGroup: true, Text: url}}}, cfg)
	}
	m := Incoming{UserID: 7, IsGroup: true, AtBot: true, Text: "怎么看", refs: []referenceSource{{refs: []object{{"type": "reply", "data": object{"id": "1"}}}}}}
	other := m
	other.UserID = 8
	g.attachSharedNote(&other, cfg)
	if other.noteMessage != 0 {
		t.Fatal("不能读取他人分享")
	}
	g.attachSharedNote(&m, cfg)
	if m.Card.URL != raw || m.noteMessage != 1 {
		t.Fatal("显式引用未优先定位原卡")
	}
	g.add(&part{QQEvent: QQEvent{Incoming: Incoming{UserID: 7, IsGroup: true, AtBot: true, Text: "怎么看", noteMessage: m.noteMessage}, MessageID: 3}}, cfg)
	next := Incoming{UserID: 7, IsGroup: true, AtBot: true, Text: "作者有哪些证据？"}
	for _, stage := range []string{"可用", "过期", "撤回"} {
		switch stage {
		case "过期":
			g.lines[0].stamp = time.Now().Add(-6 * time.Minute)
		case "撤回":
			g.lines = g.lines[1:]
		}
		check := next
		g.attachSharedNote(&check, cfg)
		if stage == "可用" && check.recentNote.URL != raw || stage != "可用" && check.noteMessage != 0 {
			t.Fatal(stage, check.noteMessage)
		}
	}
	if !wantsNoteText("发一下全文") || !wantsNoteText("原文") || wantsNoteText("分析全文") || wantsNoteText("不要发原文") {
		t.Fatal("原文意图")
	}
}

func TestDirectLinkFollowupScope(t *testing.T) {
	cfg := &Config{Interactions: InteractionConfig{ShareFollowupSecs: 300}}
	q := (&Chat{sessions: &SessionManager{config: cfg}}).QQ(t.Context())
	raw := "https://tieba.baidu.com/p/5613632607"
	send := func(id int64, text string) Incoming {
		m := Incoming{Channel: "qq", UserID: id, messageID: 213, Text: text}
		q.privateShare(&m, cfg)
		return m
	}
	send(7, raw)
	if send(8, "再看下刚才的帖子").noteMessage != 0 {
		t.Fatal("读取了其他私聊")
	}
	if m := send(7, "刚才的帖子是哪年发的？"); m.Card.URL != raw || m.noteMessage != 213 {
		t.Fatal("没关联原帖")
	}
	q.notice(qqKey{user: 7}, &part{QQEvent: QQEvent{Notice: "recall", MessageID: 213, Incoming: Incoming{UserID: 7}}})
	if send(7, "再看下刚才的帖子").noteMessage != 0 {
		t.Fatal("撤回后仍可追问")
	}
	send(7, raw)
	if send(7, "看看群里还有什么文件").noteMessage != 0 {
		t.Fatal("无关问题误触发")
	}
	send(7, raw)
	send(7, "/a 新会话")
	if send(7, "再看下刚才的帖子").noteMessage != 0 {
		t.Fatal("跨会话追问")
	}
}
