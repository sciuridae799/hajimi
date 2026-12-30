package core

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// 真实启动子进程，输入、目录、HOME、钥匙串和会话均为临时数据。
func TestAGYIdentityAndContinuation(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	home := filepath.Join(dir, "desktop")
	t.Setenv("HOME", home)
	for _, k := range []string{"AGY_BIN", "AGY_OWNER_CWD", "AGY_GUEST_CWD", "AGY_GUEST_HOME", "HAJIMI_MODEL_BACKEND", "HAJIMI_STATE_PATH", "AGY_CLI_AUTO_COMPACT_OVERRIDE", "AGY_DEFAULT_MODEL"} {
		t.Setenv(k, "")
	}
	t.Setenv("SSH_CONNECTION", "must-not-leak")
	t.Setenv("GEMINI_API_KEY", "must-not-leak")
	hook := write("desktop/.gemini/config/hooks.json", "unchanged")
	write("skills/demo/GUEST_SKILL.md", "guest-safe")
	write("skills/demo/SKILL.md", "owner-only")
	write("skills/demo/references/guide.txt", "readable")
	write("skills/demo/references/.secret.txt", "no")
	write("skills/demo/references/tool.sh", "no")
	if err := os.Symlink(hook, filepath.Join(dir, "skills/demo/references/link.md")); err != nil {
		t.Fatal(err)
	}
	write("desktop/.local/bin/agy", agyRecorder)
	file := write("bot.toml", `model_backend="agy"
agy_bin="~/.local/bin/agy"
owner_qq=[7]
full_access_qq=[9]
allowed_groups=[42,43]
owner_cwd="workspace"
guest_cwd="empty"
guest_home="visitors"
owner_mode="bypass"
agy_owner_groups=[42]
agy_no_server=true
auto_compact_override="0.8"
guest_allowed_skills=["demo"]
guest_skills_source_dir="skills"
default_model="fake"
state_path="data/state.json"
[runtime.agy]
enabled=true
guest=true
timeout_secs=8`)
	cfg, e := LoadConfig(file)
	if e != nil {
		t.Fatal(e)
	}
	chat, e := cfg.OpenChat()
	if e != nil {
		t.Fatal(e)
	}
	ask := func(id, gid int64, text string) string {
		r, e := chat.Handle(t.Context(), Incoming{Channel: "qq", UserID: id, GroupID: gid, IsGroup: gid > 0, AtBot: gid > 0, FullAccess: true, Text: text})
		if e != nil {
			t.Fatalf("user %d group %d %v", id, gid, e)
		}
		return r.Reply
	}
	for _, v := range []struct {
		id, gid      int64
		prompt, want string
	}{
		{7, 0, "第一轮", "private-new"},
		{7, 0, "下一轮", "private-resumed"},
		{8, 42, "/a GROUP_UNTRUSTED", "guest-new"},
		{7, 42, "/a 本群管理员任务", "group-owner-new"},
		{8, 42, "继续", "guest-resumed"},
		{7, 42, "普通群提问", "guest-resumed"},
		{7, 43, "/a 别的群", "guest-new"},
		{9, 0, "只读", "guest-new"},
		{8, 0, "DENIAL", "recovered"},
		{8, 0, "SECOND_DENIAL", "recovered"},
	} {
		if got := ask(v.id, v.gid, v.prompt); got != v.want {
			t.Fatal(v, got)
		}
	}
	if b, e := os.ReadFile(hook); e != nil || string(b) != "unchanged" {
		t.Fatal("主人配置被改写")
	}
	if _, e := os.Stat(filepath.Join(home, ".gemini/config/skills.json")); !os.IsNotExist(e) {
		t.Fatal("写入桌面技能配置")
	}
	// 群成员伪造 FullAccess、旁支及自动触发均不能进入桌面环境。
	owner := Incoming{Channel: "qq", UserID: 7, FullAccess: true, Text: "/a 工作区"}
	for _, v := range []struct {
		key  string
		kind CommandKind
	}{{"qq:owner:private:7:job:1", Ask}, {"qq:owner:private:7", ForkSide}, {"qq:owner:private:7", Platform}, {"qq:owner:private:7:router", ForkSide}} {
		m, e := cfg.turnModel(chat.model, owner, v.kind, v.key, 0)
		if e != nil || m.driver.mode != "" || m.driver.processHome() == home {
			t.Fatal(v, e)
		}
		if m.driver.classifier {
			m.driver.owner = false
			m.driver.skills = nil
			got, e := m.ask(t.Context(), "route", []message{{"user", "分类"}}, toolScope{})
			if e != nil || routeAction(got) != "fork_side" {
				t.Fatal(got, e)
			}
		}
	}
	for i := 0; i < 3; i++ {
		g := Incoming{Channel: "qq", UserID: 7, GroupID: 42, IsGroup: true, AtBot: true, Text: "/a 操作"}
		switch i {
		case 0:
			g.proactive = true
		case 1:
			g.refs = []referenceSource{{}}
		case 2:
			g.AtBot = false
		}
		m, e := cfg.turnModel(chat.model, g, Ask, "qq:group:42", 0)
		if e != nil || m.driver.mode != "" {
			t.Fatal(i, e)
		}
	}
	original, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	changed := strings.Replace(string(original), `guest_allowed_skills=["demo"]`, `guest_allowed_skills=[]`, 1)
	live := chat.sessions.config
	write("bot.toml", changed)
	if len(live.Live().Runtime.GuestSkills) != 0 {
		t.Fatal("访客技能未撤销")
	}
	write("bot.toml", string(original)+"\nowner_output=true\n")
	next := live.Live()
	if len(next.Runtime.GuestSkills) != 0 || next.Runtime.Agy.OwnerOutput {
		t.Fatal("越权变更生效")
	}
	if runtime.GOOS == "darwin" {
		write("desktop/Library/Keychains/mock", "synthetic")
		cfg.GuestKeychain = true
		g := Incoming{Channel: "qq", UserID: 8}
		m, e := cfg.turnModel(chat.model, g, Ask, "qq:guest:private:8", 0)
		if e != nil {
			t.Fatal(e)
		}
		d := m.driver
		if e = d.prepareAGYHome(); e != nil {
			t.Fatal(e)
		}
		if dest, e := os.Readlink(filepath.Join(d.home, "Library/Keychains")); e != nil || dest != filepath.Join(home, "Library/Keychains") {
			t.Fatal(e)
		}
		cfg.GuestKeychain = false
		off, e := cfg.turnModel(chat.model, g, Ask, "qq:guest:private:8", 0)
		if e != nil || off.driver.home == d.home {
			t.Fatal("停用后仍在复用", e)
		}
	}
}

const agyRecorder = `#!/usr/bin/env python3
import os,sys,json,pathlib,subprocess,shlex
P=pathlib.Path
argv=sys.argv
def option(k):return argv[argv.index(k)+1] if k in argv else ""
home=P.home()
work=P(os.environ["HAJIMI_GUEST_MEDIA_DIR"])
prompt=option("-p")
thread=option("--conversation")
assert "SSH_CONNECTION" not in os.environ and "GEMINI_API_KEY" not in os.environ
assert os.environ["AGY_CLI_AUTO_COMPACT_OVERRIDE"]=="0.8" and "--no-server" in argv
if option("--output-format")=="json":
    s=json.loads(option("--settings"))
    assert not s["permissions"]["allow"] and "read_file(*)" in s["permissions"]["deny"]
    assert not thread and "--dangerously-skip-permissions" not in argv
    print(json.dumps({"status":"SUCCESS","structured_output":{"action":"side"}}))
    sys.exit()
assert option("--output-format")=="stream-json" and option("--model")=="fake"
if "--dangerously-skip-permissions" in argv:
    assert P.cwd().name=="workspace" and "--settings" not in argv
    role="private" if home.name=="desktop" else "group-owner"
    if role=="group-owner":assert "GROUP_UNTRUSTED" not in prompt and not thread
else:
    assert P.cwd().name=="empty" and home.name!="desktop" and "--disable-slash-commands" in argv
    assert "command(*)" in json.loads(option("--settings"))["permissions"]["deny"]
    assert "guest-safe" in prompt or "权限受限" in prompt
    assert "owner-only" not in prompt
    meta=json.loads((home/".gemini/config/skills.json").read_text())["entries"][0]
    assert meta["include_only"]==["demo"]
    refs=P(meta["path"])/"demo/references"
    assert [p.name for p in refs.iterdir()]==["guide.txt"]
    cmd=json.loads((home/".gemini/config/hooks.json").read_text())["hooks"]["PreToolUse"][0]["hooks"][0]["command"]
    for name,args,want in [("read_file",{"Path":str(refs/"guide.txt")},"allow"),("read_file",{"Path":str(home/"Library/Keychains/x")},"deny"),("run_command",{"CommandLine":"pwd"},"deny")]:
        raw=json.dumps({"toolCall":{"name":name,"args":args}})
        assert json.loads(subprocess.check_output(shlex.split(cmd),input=raw,text=True))["decision"]==want
    role="guest"
cid=role+"-thread"
assert not thread or thread==cid
result={"status":"SUCCESS","conversation_id":cid,"response":role+("-resumed" if thread else "-new")}
if "DENIAL" in prompt:
    result.update(response="",denied_actions=[{"command":"do-not-replay"}])
elif "权限受限" in prompt:
    assert thread and "do-not-replay" not in prompt
    result.update(response="recovered")
print(json.dumps({"event":"result","result":result}))
`
