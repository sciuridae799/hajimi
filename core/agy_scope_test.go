package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 启动真实子进程、PreToolUse 和临时 qqscope，OneBot 与模型都用离线替身。
func TestAGYScopedTools(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "desktop"))
	bin := filepath.Join(root, "agy")
	if e := os.WriteFile(bin, []byte(agyToolDouble), 0700); e != nil {
		t.Fatal(e)
	}
	cfg := Config{ChannelBackend: "qq_onebot", ModelBackend: "agy_acp", OwnerQQ: []int64{7}, FullAccessQQ: []int64{9}, AllowedGroups: []int64{42}, MemberReadGroups: []int64{42}, GroupContextDefaultLimit: 15, GroupContextMaxChars: 3000, GroupContextGroups: []int64{42}, StatePath: filepath.Join(root, "state.json"), GuestImageCooldown: 60, Features: FeatureConfig{GuestImages: true}, Tools: ToolConfig{Enabled: true, OwnerOnly: true, OwnerDocuments: true, BackgroundTasks: true, AGYImages: true, MaxRounds: 4, Root: filepath.Join(root, "files")}, AGYConfig: AGYConfig{OwnerMode: "plan", OwnerCWD: filepath.Join(root, "workspace"), GuestCWD: filepath.Join(root, "empty")}, Runtime: RuntimeConfig{Agy: DriverConfig{Enabled: true, Bin: bin, Guest: true, TimeoutSecs: 25}}}
	os.Mkdir(cfg.Tools.Root, 0700)
	c, e := cfg.OpenChat()
	if e != nil {
		t.Fatal(e)
	}
	q := c.QQ(t.Context())
	lookup := func(ctx context.Context, action, raw string) object {
		var a object
		if json.Unmarshal([]byte(raw), &a) != nil || field(a, "group_id") != "42" {
			t.Errorf("unexpected group %s %s", action, raw)
			return nil
		}
		switch action {
		case "get_group_member_list":
			return object{"ok": true, "result": []any{object{"group_id": 42, "user_id": 8, "card": "橘子"}, object{"group_id": 43, "user_id": 10, "card": "别群"}}}
		case "get_group_msg_history":
			return object{"ok": true, "result": object{"messages": []any{object{"group_id": 42, "time": time.Now().Unix(), "message_id": 21, "user_id": 8, "message": []any{object{"type": "text", "data": object{"text": "花期"}}}}}}}
		}
		t.Errorf("unexpected %s", action)
		return nil
	}
	ask := func(uid, gid int64, text string) SessionResult {
		r, e := c.Handle(t.Context(), Incoming{Channel: "qq", UserID: uid, IsGroup: gid > 0, GroupID: gid, AtBot: gid > 0, FullAccess: true, Text: text, qq: q, messageID: 51, lookup: lookup})
		if e != nil {
			t.Fatal(text, e)
		}
		return r
	}
	r := ask(8, 42, "查下花期和成员 MEMBER")
	if !strings.Contains(r.Reply, "橘子") || !strings.Contains(r.Reply, "花期") || strings.Contains(r.Reply, "别群") {
		t.Fatal(r.Reply)
	}
	for _, id := range []int64{8, 9} {
		if got := ask(id, 0, "保存为花期.md GUEST"); got.Reply != "受限" {
			t.Fatal(got.Reply)
		}
	}
	first := ask(7, 0, "帮我保存为花期.md WRITE")
	if !strings.Contains(first.Reply, "已保存") {
		t.Fatal(first.Reply)
	}
	if got := ask(7, 0, "再保存为花期.md WRITE"); !strings.Contains(got.Reply, "未覆盖") {
		t.Fatal(got.Reply)
	}
	if got, e := os.ReadFile(filepath.Join(cfg.Tools.Root, "owner/generated/花期.md")); e != nil || string(got) != "花开了" {
		t.Fatal(e, string(got))
	}
	if got := ask(8, 42, "画一张花 DRAW"); len(got.Images) != 1 || got.Reply != "完成" {
		t.Fatal(got.Reply, len(got.Images))
	}
	if got := ask(8, 42, "画一张花 AGAIN"); len(got.Images) != 0 || got.Reply != "冷却" {
		t.Fatal(got.Reply)
	}
	owner := Incoming{Channel: "qq", UserID: 7, FullAccess: true}
	k, _ := owner.chatKey()
	j := backgroundJob{Key: k, Owner: 7, ID: "abcdef123456", Status: "已完成", SessionID: c.sessions.currentID(k), Plan: jobPlan{WakeInstruction: "WAKE"}}
	if got := c.wakeJob(t.Context(), j, owner, "花期"); !strings.Contains(got, "已总结") {
		t.Fatal(got)
	}
}

const agyToolDouble = `#!/usr/bin/env python3
import sys,os,pathlib,json,subprocess,shlex,re
home=pathlib.Path.home()
prompt=sys.argv[sys.argv.index("-p")+1]
cli=os.environ.get("MON3TR_SCOPE")
if sys.argv[sys.argv.index("--output-format")+1]=="json":
    assert not cli and home.name!="desktop"
    action="none" if "named" in prompt else "owner_document" if "WRITE" in prompt else "draw_image" if ("DRAW" in prompt or "AGAIN" in prompt) else "none"
    print(json.dumps({"status":"SUCCESS","structured_output":{"action":action}}));sys.exit(0)
def guard(name,**args):
    cmd=json.loads((home/".gemini/config/hooks.json").read_text())["hooks"]["PreToolUse"][0]["hooks"][0]["command"]
    return json.loads(subprocess.check_output(shlex.split(cmd),text=True,input=json.dumps({"toolCall":{"name":name,"args":args}})))["decision"]
def run(name,**args):
    raw=json.dumps(args,ensure_ascii=False)
    if home.name!="desktop":
        line=cli+" "+name+" '"+raw+"'"
        assert guard("run_command",CommandLine=line)=="allow"
        assert guard("run_command",CommandLine=line+" ; pwd")=="deny"
    return subprocess.check_output([cli,name,raw],text=True).strip()
thread="test-42"
if "WAKE" in prompt:
    assert not cli and home.name!="desktop" and "--conversation" not in sys.argv
    reply="已总结"
elif "AGAIN" in prompt:
    assert guard("generate_image",ImageName="rose")=="deny"
    reply="冷却"
elif "DRAW" in prompt:
    assert guard("generate_image",ImagePaths=["/etc/hosts"])=="deny"
    assert guard("generate_image",ImageName="rose")=="allow"
    assert guard("generate_image",ImageName="rose2")=="deny"
    path=home/".gemini/antigravity-cli/brain"/thread/"rose.png"
    path.parent.mkdir(parents=True,exist_ok=True)
    path.write_bytes(b"\x89PNG\r\n\x1a\nsynthetic")
    reply="完成 [image:"+str(path)+"]"
elif "WRITE" in prompt:
    assert home.name=="desktop" and "owner_document" in prompt
    reply=run("owner_document",filename="花期.md",content="花开了")
elif "GUEST" in prompt:
    assert "owner_document" not in prompt
    assert "未授权" in run("owner_document",content="禁止")
    reply="受限"
else:
    settings=json.loads(sys.argv[sys.argv.index("--settings")+1])["permissions"]
    assert "command(*)" not in settings["deny"]
    assert any(v.startswith("command(regex:") and re.fullmatch(v[14:-1],cli+" qq_members '{}'") for v in settings["allow"])
    assert guard("search_web",Query="花期")=="allow"
    assert guard("search_web",Query="上次的私聊")=="deny"
    assert "未授权" in run("owner_background")
    assert "未授权" in run("read_text",path="owner/secret")
    reply=run("qq_members")+" "+run("qq_history",query="花期")
print(json.dumps({"event":"result","result":{"status":"SUCCESS","response":reply,"conversation_id":thread}}))
`
