package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotPeerRoundTrip(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if os.WriteFile(path+".tmp", []byte(body), 0600) != nil || os.Rename(path+".tmp", path) != nil {
			t.Fatal(name)
		}
	}
	calls := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls <- r.URL.Path + " " + r.Header.Get("Authorization") + " " + string(b)
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"收到[CQ:at,qq=77]"}}]}`)
	}))
	defer srv.Close()
	t.Setenv("OPENAI_API_BASE", srv.URL)
	t.Setenv("OPENAI_API_KEY", "ordinary")
	t.Setenv("OPENAI_MODEL", "")
	t.Setenv("HAJIMI_PEERS_DIR", dir)
	write("cfg.toml", `model_backend="openai_compat"
default_model="fallback"
guest_skills_source_dir="guest-only"
guest_default_model="guest"
group_default_model="group"
owner_qq=[7]
allowed_groups=[42]
short_bubble_qq=[77]
debounce_text_ms=0
state_path="state.json"
router_backend="http"
router_model="route"
router_timeout_secs=18
router_api_url="`+srv.URL+`/separate"
router_api_key="isolated"
[group_context_limits]
42=3
[proactive_reply]
enabled=true
groups=[42]
`)
	write("private_77.toml", `model="personal"
system_prompt="private-marker"
short_bubble=false
voice_mode="text_only"`)
	write("group.md", "group-marker")
	write("group_42.toml", `model="peer-group"
system_prompt_path="group.md"
system_prompt="inline-marker"
voice_mode="native_only"
short_bubble=true
banter=false
group_context_limit=2
group_context_max_chars=500
group_forward_threshold=180
debounce_typing_max_ms=3999
[proactive_reply]
enabled=true
context_messages=250
max_staleness=0
model="aside"`)
	cfg, e := LoadConfig(filepath.Join(dir, "cfg.toml"))
	if e != nil {
		t.Fatal(e)
	}
	if cfg.OpenAI.Model != "fallback" || cfg.Runtime.RouterTimeoutSecs != 18 || cfg.Runtime.Guest.Model != "guest" || cfg.Runtime.Group.Model != "group" {
		t.Fatal("模型回退")
	}
	if cfg.Runtime.skillSource(true) != "" || cfg.Runtime.skillSource(false) != filepath.Join(dir, "guest-only") {
		t.Fatal("技能目录串用")
	}
	cfg.Interactions.Mentions = true
	chat, e := cfg.OpenChat()
	if e != nil {
		t.Fatal(e)
	}
	q := chat.QQ(t.Context())
	user := Incoming{Channel: "qq", UserID: 77}
	if !chat.sessions.authorize(&user) || user.profile.Short || user.profile.Voice != "transcript" || user.profile.Model != "personal" {
		t.Fatal(user.profile)
	}
	m := Incoming{Channel: "qq", GroupID: 42, IsGroup: true, UserID: 77, Text: "背景甲"}
	if !chat.sessions.authorize(&m) || m.profile.Voice != "audio" || m.profile.active(&cfg) || m.profile.staleness(&cfg) != 0 || m.profile.ProactiveContext != 200 || *m.profile.TypingMaxMS != 3999 || m.profile.frequency(&cfg) != 200 {
		t.Fatal(m.profile)
	}
	<-q.Submit(QQEvent{Incoming: m, MessageID: 121})
	m.Text = ""
	m.AtBot = true
	lookup := func(_ context.Context, k, id string) object {
		if k != "reply" || id != "81" {
			return nil
		}
		return object{"message_id": 81, "group_id": 42, "user_id": 88, "message": "原消息甲"}
	}
	out := <-q.Submit(QQEvent{Incoming: m, MessageID: 122, Lookup: lookup, Refs: []object{{"type": "reply", "data": object{"id": "81"}}}})
	if out.Err != nil || out.Quote != 81 || !out.Short || out.FoldAt != 180 || out.Mention != 77 {
		t.Fatal(out)
	}
	got := <-calls
	for _, s := range []string{`"model":"peer-group"`, "背景甲", "原消息甲", "group-marker", "inline-marker"} {
		if !strings.Contains(got, s) {
			t.Fatal("缺少", s)
		}
	}
	if strings.Contains(got, "private-marker") {
		t.Fatal("个人档案进入群聊")
	}
	m.Text = "/a ls"
	if r := <-q.Submit(QQEvent{Incoming: m, MessageID: 123}); !strings.Contains(r.SessionList(), "* #1") || strings.Contains(r.SessionList(), "peer-group") || len(r.SessionModels) > 0 {
		t.Fatal(r)
	}
	owner := m
	owner.UserID = cfg.OwnerQQ[0]
	if r := <-q.Submit(QQEvent{Incoming: owner, MessageID: 125}); !strings.Contains(r.SessionList(), "* #1 [peer-group]") {
		t.Fatal(r)
	}
	write("group_42.toml", "group_context_limit=0\nshort_bubble=false")
	m.Text = "不应缓存"
	m.AtBot = false
	<-q.Submit(QQEvent{Incoming: m, MessageID: 124})
	if q.groups[42] != nil || !chat.sessions.authorize(&m) || m.profile.contextEnabled(&cfg, 42) || m.profile.Short {
		t.Fatal("未关闭上下文")
	}
	write("group_42.toml", "banter=true\n[proactive_reply]\nenabled=true")
	if !chat.sessions.authorize(&m) || m.profile.Context != 3 || !m.profile.active(&cfg) || m.profile.ProactiveContext != 50 {
		t.Fatal(m.profile)
	}
	write("group_42.toml", "banter=[")
	if !chat.sessions.authorize(&m) || !m.profile.active(&cfg) {
		t.Fatal("写入中丢失有效档案")
	}
	if e := os.Mkdir(filepath.Join(dir, "group"), 0700); e != nil {
		t.Fatal(e)
	}
	write("group/42.toml", "model=\"native\"\nshort=true")
	if !chat.sessions.authorize(&m) || m.profile.Model != "native" || !m.profile.Short {
		t.Fatal(m.profile)
	}
	write("private_77.toml", "ignored=true")
	if chat.sessions.authorize(&m) || chat.sessions.authorize(&user) || q.groupHistoryVisible(42, 121, 77) {
		t.Fatal("已忽略用户仍可见")
	}
	quoted := q.historyLookup(func(context.Context, string, string) object {
		return object{"message_id": 121, "group_id": 42, "sender": object{"user_id": 77}, "message": "已忽略"}
	}, 42, 7)
	if quoted(t.Context(), "reply", "121") != nil {
		t.Fatal("引用了被忽略用户")
	}
	router, e := cfg.routeClient(cfg.Runtime.Router)
	if e != nil {
		t.Fatal(e)
	}
	_, e = router.ask(t.Context(), "", []message{{"user", "test"}}, toolScope{})
	if e != nil || !strings.HasPrefix(<-calls, "/separate Bearer isolated ") {
		t.Fatal("路由凭据未分开", e)
	}
}

func TestSnapshotRulePrecedence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.toml")
	if os.WriteFile(path, []byte(`peers_dir="."
state_path="state.json"
allowed_groups=[42]
[[group_join_rules]]
name="fallback"
groups=[42]
action="reject"
delay_secs=180
[features]
approvals=true`), 0600) != nil {
		t.Fatal("cfg")
	}
	if os.WriteFile(filepath.Join(dir, "group_42.toml"), []byte(`[[join_rules]]
name="first"
action="approve"
equals="Blue"
delay_secs=60
group_name_keywords=[" Garden ","", "CLUB"]`), 0600) != nil {
		t.Fatal("peer")
	}
	cfg, e := LoadConfig(path)
	if e != nil {
		t.Fatal(e)
	}
	q := (&Chat{sessions: &SessionManager{config: &cfg}}).QQ(t.Context())
	q.rememberName("group", 42, "Garden Club")
	for i, s := range []string{"问题：red\n答案：blue", "问题：Blue\n答案：red"} {
		q.saveRequest(object{"request_type": "group", "sub_type": "add", "group_id": 42, "flag": fmt.Sprint(i), "user_id": 77, "comment": s}, nil)
	}
	rows, e := q.requests()
	if e != nil || len(rows) != 2 || rows[0].Rule != "first" || rows[0].Decision != "同意" || rows[0].Due-rows[0].Created != 60 || rows[1].Rule != "fallback" || rows[1].Decision != "拒绝" {
		t.Fatal(rows, e)
	}
	row := object{"flag": "0", "group_id": 42, "requester_uin": 77}
	sent := 0
	api := func(_ context.Context, kind, _ string) object {
		if kind == "get_group_system_msg" {
			return object{"ok": true, "result": []any{row}}
		}
		if kind == "set_group_add_request" {
			sent++
		}
		return object{"ok": true}
	}
	for _, n := range []any{true, "true", 1, "1"} {
		row["checked"] = n
		q.review(t.Context(), api, "审批", "1 同意")
	}
	row["checked"] = 0
	row["requester_uin"] = 78
	q.review(t.Context(), api, "审批", "1 同意")
	if sent != 0 {
		t.Fatal("已处理或错人")
	}
	row["requester_uin"] = 77
	q.review(t.Context(), api, "审批", "1 同意")
	q.review(t.Context(), api, "审批", "1 同意")
	if sent != 1 {
		t.Fatal(sent)
	}
	if matchGroupName("garden", []string{"Garden", "club"}) || matchGroupName("garden", []string{" "}) {
		t.Fatal("群名放宽")
	}
	if routeAction("结果 "+`{"action":"DETACH"}`) != "fork_takeover" || routeAction(`{"action":"ob"}`) != "fork_side" || routeAction("stop") != "" {
		t.Fatal("路由动作")
	}
}
