package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStreamingModel(t *testing.T) {
	var n int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[{"id":"test-model"}]}`)
			return
		}
		var v struct {
			Stream   bool
			Messages []object
		}
		if json.NewDecoder(r.Body).Decode(&v) != nil || !v.Stream || r.Header.Get("Authorization") != "Bearer test" {
			t.Error("模型请求参数错误")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 0 {
			fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call1","function":{"name":"current_time","arguments":"{"}}]}}]}`+"\n\ndata: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			n++
			return
		}
		if len(v.Messages) != 3 || v.Messages[2]["role"] != "tool" || v.Messages[2]["tool_call_id"] != "call1" || v.Messages[2]["content"] == "工具或路径未授权" {
			t.Errorf("工具消息不正确 %+v", v)
		}
		fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"测"}}]}`+"\n\ndata: "+`{"choices":[{"delta":{"content":"试"}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	t.Setenv("OPENAI_API_BASE", server.URL)
	t.Setenv("OPENAI_API_KEY", "test")
	cfg := Config{ModelBackend: "openai_api", OpenAI: ModelConfig{Model: "test", Stream: true, MaxTokens: 32, MaxHistoryMessages: 2, TimeoutSecs: 2}}
	m, e := cfg.modelClient()
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(m.listModels(t.Context()), "test-model") {
		t.Fatal("清单未返回")
	}
	reply, e := m.ask(t.Context(), "", []message{{"user", "时间"}}, toolScope{cfg: ToolConfig{Enabled: true, MaxRounds: 1}})
	if e != nil || reply != "测试" {
		t.Fatal(reply, e)
	}
	var partial modelReply
	if readModelStream(strings.NewReader("data: {}\n"), false, &partial) == nil {
		t.Fatal("截断的流不能当作成功")
	}
}

func TestClaudeStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v struct{ System []object }
		if r.Header.Get("anthropic-version") != "version-test" || json.NewDecoder(r.Body).Decode(&v) != nil || len(v.System) != 1 || dict(v.System[0]["cache_control"])["type"] != "ephemeral" {
			t.Error("缺少缓存或版本头")
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		fmt.Fprint(w, `event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"完成"}}

data: {"type":"content_block_stop","index":0}

data: {"type":"message_stop"}
`)
	}))
	defer server.Close()
	t.Setenv("ANTHROPIC_API_BASE", server.URL)
	t.Setenv("ANTHROPIC_API_KEY", "test")
	cfg := Config{ModelBackend: "claude_api", Claude: ModelConfig{Model: "test", Stream: true, APIVersion: "version-test", PromptCache: true, MaxTokens: 32, MaxHistoryMessages: 2, TimeoutSecs: 2}}
	m, e := cfg.modelClient()
	if e != nil {
		t.Fatal(e)
	}
	if v, e := m.ask(t.Context(), "test", []message{{"user", "test"}}, toolScope{}); e != nil || v != "完成" {
		t.Fatal(e, v)
	}
}

// 实际启动本地协议替身，不连接第三方服务或读取真实帐号。
func TestExternalModelProtocols(t *testing.T) {
	if _, e := exec.LookPath("python3"); e != nil {
		t.Skip("需要 Python 3 运行离线协议替身")
	}
	t.Setenv("DEEPSEEK_API_KEY", "must-not-leak")
	for _, backend := range []string{"agy_acp", "claude_acp", "codex_app_server"} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "driver")
			if err := os.WriteFile(bin, []byte(protocolDouble), 0700); err != nil {
				t.Fatal(err)
			}
			doc := filepath.Join(dir, "skills", "demo")
			if e := os.MkdirAll(doc, 0700); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(filepath.Join(doc, "SKILL.md"), []byte("demo text"), 0600); e != nil {
				t.Fatal(e)
			}
			if err := os.WriteFile(filepath.Join(doc, "guide.txt"), []byte("guide"), 0600); err != nil {
				t.Fatal(err)
			}
			d := DriverConfig{Bin: bin, Enabled: true, Model: "mock", TimeoutSecs: 5, SkillFiles: []string{"demo/guide.txt"}, OwnerCommands: []string{"pwd"}, OwnerOutput: true}
			cfg := Config{StatePath: filepath.Join(dir, "state.json"), OwnerQQ: []int64{7}, ModelBackend: backend, Runtime: RuntimeConfig{Codex: d, Agy: d, ACP: d, SkillsDir: filepath.Dir(doc), OwnerSkills: []string{"demo"}}}
			base, e := cfg.modelClient()
			if e != nil {
				t.Fatal(e)
			}
			if _, e = cfg.turnModel(base, Incoming{Channel: "qq", UserID: 8}, Ask, "qq:guest:private:8", 0); e == nil {
				t.Fatal("访客越权")
			}
			m := Incoming{Channel: "qq", UserID: 7}
			for i, want := range []string{"new", "resume"} {
				client, e := cfg.turnModel(base, m, Ask, "qq:owner:private:7", uint64(i))
				if e != nil {
					t.Fatal(e)
				}
				answer, e := client.ask(t.Context(), "mock", []message{{"user", "hello"}}, toolScope{})
				if e != nil || answer != want {
					t.Fatalf("回放失败 %s %s %v", backend, answer, e)
				}
				client.driver.bind(1)
				if i == 0 && !strings.Contains(client.listModels(t.Context()), "protocol-mock") {
					t.Fatal("运行时未返回模型目录")
				}
				if matches, _ := filepath.Glob(filepath.Join(client.driver.home, "turn-*")); len(matches) != 0 {
					t.Fatal("工作区未清理")
				}
			}
		})
	}
}

const protocolDouble = `#!/usr/bin/env python3
import sys, os, json, subprocess, shlex, pathlib
assert "DEEPSEEK_API_KEY" not in os.environ
if sys.argv[1:] == ["models"]:
    print("protocol-mock")
    sys.exit(0)
if not pathlib.Path.cwd().name.startswith("list-"):
    work=pathlib.Path(os.environ["HAJIMI_GUEST_MEDIA_DIR"])
    assert (work/"skills/demo/SKILL.md").read_text()=="demo text"
    assert (work/"skills/demo/guide.txt").read_text()=="guide"
def emit(**value):print(json.dumps(value),flush=True)
if "-p" in sys.argv:
    assert pathlib.Path.cwd().name=="empty_cwd" and work!=pathlib.Path.cwd()
    hooks=json.loads((pathlib.Path.home()/".gemini/config/hooks.json").read_text())
    command=hooks["hooks"]["PreToolUse"][0]["hooks"][0]["command"]
    for f,expected in [("skills/demo/SKILL.md","allow"),("../forbidden","deny")]:
        body=json.dumps({"toolCall":{"name":"read_file","args":{"path":os.path.abspath(work/f)}}})
        v=subprocess.check_output(shlex.split(command),input=body,text=True)
        assert json.loads(v)["decision"]==expected
    emit(event="init",conversation_id="t1")
    emit(event="step_update",step_update={"step_type":"agent_response","text_delta":"resume" if "--conversation" in sys.argv else "new"})
    emit(event="result",result={"status":"SUCCESS"})
    sys.exit(0)
while True:
    line=sys.stdin.readline()
    if not line:break
    msg=json.loads(line)
    name=msg["method"]
    if "id" not in msg:continue
    def reply(**value):emit(id=msg["id"],result=value)
    if name=="initialize":reply(capabilities={"loadSession":True})
    elif name=="model/list":reply(data=[{"id":"protocol-mock"}])
    elif name.startswith("thread/"):
        assert msg["params"]["sandbox"]=="read-only"
        result="resume" if name=="thread/resume" else "new"
        if result=="resume": reply(threadId="t1")
        else: reply(thread={"id":"t1"})
    elif name=="turn/start":
        if result=="resume": reply(turnId="m1")
        else: reply(turn={"id":"m1"})
        emit(method="item/agentMessage/delta",params={"turnId":"old","delta":"wrong"})
        emit(method="turn/completed",params={"turnId":"old","status":"completed"})
        emit(method="item/commandExecution/requestApproval",id=9,params={"command":"blocked"})
        assert json.loads(sys.stdin.readline())["result"]["decision"]=="decline"
        for method,params,expected in [
            ("commandExecution",{"command":["/bin/sh","-c","pwd"]},"accept"),
            ("fileChange",{"files":["output/demo.txt"]},"accept"),
            ("fileChange",{"files":["output/demo.txt","outside.txt"]},"decline")]:
            emit(method=f"item/{method}/requestApproval",id=10,params=params)
            assert json.loads(sys.stdin.readline())["result"]["decision"]==expected
        emit(method="item/agentMessage/delta",params={"turnId":"m1","delta":result})
        emit(method="turn/completed",params={"turn":{"id":"m1","status":"completed"}})
    elif name in ("session/new","session/load"):
        result="resume" if name=="session/load" else "new"
        emit(method="session/update",params={"sessionId":"t1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ignore"}}})
        session="t2" if result=="resume" else "t1"
        reply(sessionId=session,models={"currentModelId":"mock","availableModels":[{"modelId":"protocol-mock"}]})
    elif name=="session/prompt":
        assert msg["params"]["sessionId"]==session
        emit(method="session/request_permission",id=9,params={"toolCall":{"kind":"edit"},"options":[{"kind":"allow_once","optionId":"yes"},{"kind":"reject_once","optionId":"no"}]})
        assert json.loads(sys.stdin.readline())["result"]["outcome"]=={"outcome":"selected","optionId":"no"}
        emit(method="session/request_permission",id=10,params={"toolCall":{"kind":"execute","rawInput":{"command":"pwd"}},"options":[{"kind":"allow_once","optionId":"yes"}]})
        assert json.loads(sys.stdin.readline())["result"]["outcome"]["optionId"]=="yes"
        emit(method="session/update",params={"sessionId":session,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":result}}})
        reply(stopReason="end_turn")
    else:raise AssertionError(name)
`

func TestRoleAndAdvisory(t *testing.T) {
	seen := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Model string
			Tools []object
		}
		if json.NewDecoder(r.Body).Decode(&v) != nil || len(v.Tools) != 0 {
			t.Error("建议请求包含工具")
		}
		seen <- v.Model
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"stop\"}"}}]}`)
	}))
	defer server.Close()
	t.Setenv("OPENAI_API_BASE", server.URL)
	t.Setenv("OPENAI_API_KEY", "mock")
	t.Setenv("ANTHROPIC_API_KEY", "mock")
	t.Setenv("CLAUDE_MODEL", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "hajimi.toml")
	if e := os.WriteFile(path, []byte(`model_backend="openai_api"
owner_qq=[1]
[runtime.owner]
model="owner-test"
backend="claude_api"
[runtime.group]
model="group-test"
[runtime.side]
model="side-test"
[runtime.proactive]
model="proactive-test"
[runtime.router]
model="route-test"`), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := LoadConfig(path)
	if e != nil {
		t.Fatal(e)
	}
	base, e := cfg.modelClient()
	if e != nil {
		t.Fatal(e)
	}
	owner := Incoming{UserID: 1, Channel: "qq"}
	group := owner
	group.GroupID = 42
	group.IsGroup = true
	for _, c := range []struct {
		m    Incoming
		k    CommandKind
		want string
	}{
		{owner, Ask, "owner-test"}, {group, Ask, "group-test"}, {owner, ForkSide, "side-test"},
		{Incoming{Channel: "qq", UserID: 1, IsGroup: true, proactive: true}, Ask, "proactive-test"},
	} {
		m, e := cfg.turnModel(base, c.m, c.k, "unused", 0)
		if e != nil || m.config.Model != c.want || m.claude != (c.want == "owner-test") {
			t.Fatal(e, m.config.Model)
		}
	}
	cfg.routeAdvice(t.Context(), group, "停一下")
	if len(seen) != 0 {
		t.Fatal("群里意外启用了管理员接口")
	}
	if got := cfg.routeAdvice(t.Context(), owner, "停一下"); !strings.Contains(got, "/a 停止") || len(seen) != 1 || <-seen != "route-test" {
		t.Fatal(got)
	}
}
