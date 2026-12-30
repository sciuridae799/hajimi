package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII="

func TestGroupRollingContextAndOlderMedia(t *testing.T) {
	cfg := &Config{ChannelBackend: "qq_onebot", AllowedGroups: []int64{42}, GroupContextGroups: []int64{42},
		GroupContextDefaultLimit: 30, GroupContextMaxChars: 8000, Interactions: InteractionConfig{ShareFollowupSecs: 3600}}
	g := &groupLog{}
	q := &QQ{cfg: cfg, chat: &Chat{sessions: &SessionManager{config: cfg}}, groups: map[int64]*groupLog{42: g}}
	add := func(id, user int64, kind, text string, age time.Duration) {
		g.add(&part{QQEvent: QQEvent{MessageID: id, Timestamp: time.Now().Add(-age).Unix(), MediaKind: kind, HasMedia: kind != "",
			Incoming: Incoming{GroupID: 42, IsGroup: true, UserID: user, Text: text, AtBot: id%2 == 0}}}, cfg)
	}
	add(1, 8, "", "https://xhslink.com/a/fixture", 45*time.Minute)
	add(2, 7, "sticker", "", 25*time.Minute)
	for id := int64(3); id <= 110; id++ {
		add(id, 9, "", fmt.Sprintf("发言%d ", id)+strings.Repeat("字", 950), 0)
	}
	g.delivered = g.serial
	add(2, 7, "sticker", "", 0)
	if len(g.lines) != 110 || g.serial != g.delivered {
		t.Fatal("重连时重复加入旧消息")
	}
	m := Incoming{qq: q, Channel: "qq", IsGroup: true, AtBot: true, GroupID: 42, UserID: 7, Text: "我之前发的表情包里有什么？"}
	m.lookup = func(ctx context.Context, kind, ref string) object {
		if kind != "reply" || ref != "2" {
			t.Fatal(kind, ref)
		}
		return object{"group_id": 42, "user_id": 7, "message_id": 2, "message_type": "group", "message": []any{object{"type": "mface", "data": object{"base64": tinyPNG}}}}
	}
	req := m
	g.context(cfg, &req)
	if len(req.groupContext) != 30 || len([]rune(req.contextText)) > 8000 || !strings.Contains(req.contextText, "发言81 ") || !strings.Contains(req.contextText, "发言110 ") || strings.Contains(req.contextText, "新增") {
		t.Fatal("滚动背景数量、字数或交付标记不正确")
	}
	scope := &qqReadScope{ctx: t.Context(), msg: req, client: &modelClient{}, remaining: 2, publicSource: &qqReadScope{}}
	if pic, ok := scope.visibleImage(0); !ok || pic.id != 2 || scope.viewImage(2, false) != "已附上可读取的图片。" || len(scope.picture) != 2 || scope.seen[2] || !scope.publicSource.privateRead {
		t.Fatal("未能独立于滚动文字窗口读取本人表情包")
	}
	next := m
	next.UserID, next.Text = 8, "你怎么看"
	g.attachSharedNote(&next, cfg)
	if next.noteMessage != 1 || next.recentNote.URL == "" {
		t.Fatal("分享追问提前失效")
	}
	add(111, 8, "", "换个话题", 0)
	next = m
	next.UserID, next.Text = 8, "你怎么看"
	g.attachSharedNote(&next, cfg)
	if next.noteMessage != 0 {
		t.Fatal("换话题后误关联旧链接")
	}
	next = m
	next.UserID, next.profile.Context, next.profile.MaxChars = 8, 3, 340
	g.context(cfg, &next)
	if len(next.recentPictures) != 0 || len(next.groupContext) != 3 || len([]rune(next.contextText)) > 340 {
		t.Fatal("跨用户或超出本群显式配置")
	}
	g.lines[1].stamp = time.Now().Add(-31 * time.Minute)
	next = m
	g.context(cfg, &next)
	if len(next.recentPictures) != 0 {
		t.Fatal("过期图片")
	}
	for id := int64(112); id <= 205; id++ {
		add(id, 9, "", "新消息", 0)
	}
	if len(g.lines) != 200 || g.lines[0].id != 6 {
		t.Fatal("群缓存未按 200 条滚动")
	}
}

func TestQQRecentPictureAndNamedCall(t *testing.T) {
	turns := make(chan bool, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if strings.Contains(string(data), "最近的图片编号是 2") && !strings.Contains(string(data), "tool_call_id") {
			if strings.Contains(string(data), "data:image/") {
				t.Error("模型选择看图之前就加载了图片")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"view","function":{"name":"qq_view_image","arguments":"{\"id\":\"2\"}"}}]}}]}`)
			return
		}
		turns <- strings.Contains(string(data), "data:image/png;base64,"+tinyPNG)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"收到了"}}]}`)
	}))
	defer server.Close()
	t.Setenv("OPENAI_API_BASE", server.URL)
	t.Setenv("OPENAI_API_KEY", "local")
	cfg := Config{BotName: "哈基米", ChannelBackend: "qq_onebot", ManagedGroups: true, GroupContextDefaultLimit: 12, GroupContextMaxChars: 3000,
		Tools: ToolConfig{Enabled: true, OwnerOnly: true, MaxRounds: 2}, Proactive: ProactiveConfig{Enabled: true, Frequency: 200, MaxStaleness: 10},
		StatePath: filepath.Join(t.TempDir(), "sessions.json"), ModelBackend: "openai_api", OpenAI: ModelConfig{Model: "test", TimeoutSecs: 4, MaxTokens: 80, MaxHistoryMessages: 6}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	chat.sessions.state.Groups = []int64{42, 43}
	q := chat.QQ(t.Context())
	event := QQEvent{Incoming: Incoming{Channel: "qq", UserID: 7, GroupID: 42, IsGroup: true}, MessageID: 1}
	event.Lookup = func(ctx context.Context, kind, ref string) object {
		if kind != "reply" || ref != "2" {
			t.Errorf("unexpected lookup %s %s", kind, ref)
			return nil
		}
		return object{"group_id": 42, "user_id": 7, "message_id": 2, "message_type": "group", "message": []any{object{"type": "image", "data": object{"base64": tinyPNG}}}}
	}
	event.Text = "天气不错"
	<-q.Submit(event)
	event.HasMedia, event.MediaKind, event.Text, event.MessageID = true, "image", "", 2
	<-q.Submit(event)
	event.UserID, event.MessageID = 8, 3
	<-q.Submit(event)
	event.UserID, event.AtBot, event.HasMedia, event.MediaKind, event.Text = 7, true, false, "", "上一张图片里有什么？"
	ask := func(id int64, picture bool) {
		t.Helper()
		event.MessageID = id
		if r := <-q.Submit(event); r.Err != nil || r.Reply == "" {
			t.Fatal(id, r)
		}
		select {
		case got := <-turns:
			if got != picture {
				t.Fatal(id, got, picture)
			}
		case <-time.After(time.Second):
			t.Fatal("no inference")
		}
	}
	ask(4, true)
	event.GroupID = 43
	ask(5, false)
	event.GroupID = 42
	<-q.Submit(QQEvent{Incoming: event.Incoming, MessageID: 2, Notice: "recall"})
	ask(6, false)
	if q.groups[42].count != 1 {
		t.Fatal("direct questions reset count", q.groups[42].count)
	}
	event.AtBot = false
	event.Text = cfg.BotName + " 在吗，今天有什么好玩的？"
	ask(7, false)
	event.MessageID++
	if r, ok := <-q.Submit(event); ok || len(turns) != 0 || q.groups[42].count != 1 {
		t.Fatal("cooldown", r)
	}
}

func TestAttachmentPolicyAndStickerChoice(t *testing.T) {
	client := modelClient{deepseek: true}
	for _, mode := range []string{"audio", "both", "transcript"} {
		src := func(context.Context) ([]Attachment, error) {
			return []Attachment{{Kind: "record", Transcript: "图书馆"}}, nil
		}
		blocks, err := client.input(t.Context(), "听听", []MediaSource{src}, mode)
		raw, _ := json.Marshal(blocks)
		if err != nil || strings.Contains(string(raw), "input_audio") || !strings.Contains(string(raw), "图书馆") {
			t.Fatal(mode, err, string(raw))
		}
	}
	pictures := make([]Attachment, 8)
	for i := range pictures {
		pictures[i] = Attachment{Kind: "image", Base64: tinyPNG}
	}
	src := func(context.Context) ([]Attachment, error) { return pictures, nil }
	blocks, err := client.input(t.Context(), "看图", []MediaSource{src})
	if err != nil || len(blocks.([]object)) != 9 {
		t.Fatal(err)
	}
	pictures = append(pictures, pictures[0])
	if _, err := client.input(t.Context(), "看图", []MediaSource{src}); err == nil {
		t.Fatal("nine attachments accepted")
	}
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "state.json")}
	if err := os.Mkdir(cfg.stickerDir(), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"捂脸", "吃瓜", "加油"} {
		body, _ := base64.StdEncoding.DecodeString(tinyPNG)
		if err := os.WriteFile(filepath.Join(cfg.stickerDir(), name+".png"), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	q := &QQ{cfg: &cfg, groups: map[int64]*groupLog{42: {lines: []line{{stamp: time.Now(), text: "社死了", user: 7}}}}}
	m := Incoming{UserID: 7, GroupID: 42, IsGroup: true, AtBot: true, Channel: "qq"}
	if got := q.pickSticker(m, "有趣"); got != "捂脸" {
		t.Fatal(got)
	}
	if got := q.pickSticker(m, "有趣"); got == "捂脸" {
		t.Fatal("duplicate")
	}
	if got := q.pickSticker(m, "鼓励"); got != "加油" {
		t.Fatal(got)
	}
}

func TestQQOwnerImages(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}, Tools: ToolConfig{Enabled: true, Root: dir}, path: filepath.Join(dir, "hajimi.toml")}
	q := (&Chat{sessions: &SessionManager{config: &cfg}}).QQ(t.Context())
	ownerDir := filepath.Join(dir, "owner")
	if err := os.Mkdir(ownerDir, 0700); err != nil {
		t.Fatal(err)
	}
	img, _ := base64.StdEncoding.DecodeString(tinyPNG)
	if err := os.WriteFile(filepath.Join(ownerDir, "图.png"), img, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("图.png", filepath.Join(ownerDir, "链接.png")); err != nil {
		t.Fatal(err)
	}
	in := Incoming{Channel: "qq", UserID: 7, Text: "/a 发图 owner/图.png", qq: q}
	out, ok := q.native(in)
	if !ok || len(out.Images) != 1 || out.Images[0] != "base64://"+tinyPNG {
		t.Fatal("missing picture")
	}
	for _, m := range []Incoming{{Channel: "qq", UserID: 7, IsGroup: true, Text: in.Text}, {Channel: "qq", UserID: 8, Text: in.Text}, {Channel: "qq", UserID: 7, Text: "/a 发图 owner/链接.png"}, {Channel: "qq", UserID: 7, Text: "/a 发图 owner/../owner/图.png"}} {
		if r, _ := q.native(m); len(r.Images) != 0 {
			t.Fatal("unexpected picture")
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "scripts", "core"), 0700); err != nil {
		t.Fatal(err)
	}
	script := `import sys,base64,pathlib
root=pathlib.Path(sys.argv[2])
assert root.resolve()==pathlib.Path.cwd() and (root/'work/page.html').read_text()=='<b>test</b>'
(root/'out').mkdir()
(root/'out/sample.png').write_bytes(base64.b64decode('` + tinyPNG + `'))
`
	if err := os.WriteFile(filepath.Join(dir, "scripts", "core", "htmlscope"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	in.Text = "排版出图"
	in.messageID = 1
	task := &turn{msg: in, ctx: t.Context(), cmd: Command{Ask, in.Text}}
	tools := cfg.toolScope(in)
	tools.renderTurn = task
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"content": `{"action":"render_html"}`}}}})
	}))
	defer srv.Close()
	tools.decision = &modelClient{http: srv.Client(), endpoint: srv.URL, config: ModelConfig{TimeoutSecs: 5}}
	status := tools.call("render_html", json.RawMessage(`{"html":"<b>test</b>"}`))
	if len(task.extraImages) != 1 || task.extraImages[0] != "base64://"+tinyPNG {
		t.Fatal(status)
	}
}

func TestQQAsidePictureChoice(t *testing.T) {
	seen := make(chan bool, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seen <- strings.Count(string(raw), "data:image/png;base64,") == 1 && !strings.Contains(string(raw), "qq_image_search") && !strings.Contains(string(raw), "qq_web_search")
		fmt.Fprint(w, "{\"choices\":[{\"message\":{\"content\":\"[[noreply]]\"}}]}")
	}))
	defer srv.Close()
	t.Setenv("OPENAI_API_BASE", srv.URL)
	t.Setenv("OPENAI_API_KEY", "local")
	cfg := Config{BotName: "哈基米", ChannelBackend: "qq_onebot", ManagedGroups: true, GroupContextDefaultLimit: 15, GroupContextMaxChars: 3000,
		Tools: ToolConfig{Enabled: true, OwnerOnly: true, MaxRounds: 3}, Proactive: ProactiveConfig{Enabled: true, Frequency: 65, MaxStaleness: 20},
		StatePath: filepath.Join(t.TempDir(), "state.json"), ModelBackend: "openai_api", OpenAI: ModelConfig{Model: "test", TimeoutSecs: 5, MaxTokens: 128, MaxHistoryMessages: 6}}
	c, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	c.sessions.state.Groups = []int64{42}
	q := c.QQ(t.Context())
	fetches := 0
	e := QQEvent{Incoming: Incoming{Channel: "qq", IsGroup: true, GroupID: 42, UserID: 8}, MessageID: 1, HasMedia: true, MediaKind: "sticker", Fetch: func(context.Context) ([]Attachment, error) {
		fetches++
		return []Attachment{{Kind: "image", Base64: tinyPNG}, {Kind: "image", Base64: tinyPNG}, {Kind: "file"}}, nil
	}}
	<-q.Submit(e)
	if fetches != 0 || q.groups[42].count != 1 {
		t.Fatal("未抽中时不应取图")
	}
	e.MessageID++
	e.Text = "哈基米，这个好玩吗？"
	if r := <-q.Submit(e); r.Reply != "" || len(r.Images) > 0 || fetches != 1 || len(seen) != 1 || !<-seen {
		t.Fatal("图应只供本轮判断，可以选择不发言", r, fetches)
	}
}
