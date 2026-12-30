package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestQQPrivateGroupTarget(t *testing.T) {
	cfg := Config{ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}, AllowedGroups: []int64{42, 44}, Tools: ToolConfig{Enabled: true, OwnerOnly: true}}
	q := (&Chat{sessions: &SessionManager{config: &cfg}, model: groupScopeModel(t)}).QQ(t.Context())
	admin := Incoming{Channel: "qq", UserID: 7, qq: q}
	admin.lookup = func(_ context.Context, kind, args string) object {
		if kind != "get_group_list" {
			t.Fatal(kind, args)
		}
		return object{"ok": true, "result": []any{object{"group_name": "园艺社", "group_id": 42}, object{"group_name": "荷花池", "group_id": 44}, object{"group_name": "重名社", "group_id": 45}, object{"group_name": "重名社", "group_id": 42}}}
	}
	q.setFileContext(admin, 2, 42, "原目录")
	for _, tc := range []struct {
		text  string
		fresh bool
		group int64
		hint  string
	}{
		{"这份文件是什么", false, 42, "原目录"}, {"继续读", false, 42, "原目录"}, {"这个群有谁", false, 42, "原目录"},
		{"这份文件是什么", true, 0, ""}, {"看看园艺社有哪些成员", true, 42, ""}, {"看看荷花池有哪些文件", false, 44, ""},
		{"未加入群有哪些文件", false, 0, ""}, {"更换到未加入的群里看看文件", false, 0, ""}, {"舞蹈社的文件", false, 0, ""},
		{"43群有哪些文件", false, 0, ""}, {"群43有哪些文件", false, 0, ""}, {"44群谁在", true, 44, ""},
		{"群42与群44有哪些成员", false, 0, ""}, {"园艺社和荷花池的成员", false, 0, ""}, {"重名社群文件", false, 0, ""},
		{"群 42 和其他群", false, 0, ""}, {"群 42 和44的文件", false, 0, ""}, {"继续读舞蹈社的文件", false, 0, ""},
		{"换群后继续读", false, 0, ""}, {"换到群44继续读", false, 44, ""},
	} {
		admin.Text = tc.text
		scope := cfg.conversationTools(t.Context(), admin, 2, tc.fresh)
		if tc.group == 0 {
			if scope.qq != nil {
				t.Error(tc.text, "意外选择", scope.qq.msg.GroupID)
			}
		} else if scope.qq == nil || !scope.qq.files || scope.qq.msg.GroupID != tc.group || scope.qq.fileHint != tc.hint {
			t.Error(tc.text, scope.qq)
		}
	}
	q.setFileContext(admin, 2, 44, "新目录")
	admin.Text = "继续读"
	if s := cfg.conversationTools(t.Context(), admin, 2, false); s.qq == nil || s.qq.msg.GroupID != 44 || s.qq.fileHint != "新目录" {
		t.Fatal("换群后未使用新目录")
	}
	for _, tc := range []struct {
		text        string
		bound, want int64
	}{
		{"群42文件", 0, 42}, {"群42文件", 44, -1}, {"群42和其他群", 42, -1},
		{"群 42 和其他群", 0, -1}, {"继续读", 0, 0}, {"园艺社成员", 42, 42},
	} {
		j := backgroundJob{Tasks: []string{tc.text}, Options: []jobTask{{Group: tc.bound}}}
		gid := j.readGroup(0)
		if gid != tc.want {
			t.Fatal(tc.text, gid)
		}
		admin.Text, admin.jobGroup = tc.text, &gid
		s := cfg.conversationTools(t.Context(), admin, 2, false)
		if tc.want <= 0 && s.qq != nil || tc.want > 0 && (s.qq == nil || s.qq.msg.GroupID != tc.want || s.qq.fileHint != "") {
			t.Fatal(tc.text, s.qq)
		}
	}
	admin.jobGroup = nil
	for _, text := range []string{"群42的成员有谁", "群42的文件有哪些"} {
		admin.Text = text
		if got, ok := ParseIncoming(admin); !ok || got.Kind != Ask || got.Argument != admin.Text {
			t.Fatal("误把自然问句变成筛选条件", got)
		}
		if s := cfg.conversationTools(t.Context(), admin, 2, false); s.qq == nil || s.qq.msg.GroupID != 42 {
			t.Fatal(text)
		}
	}
}

func TestJobBoundMessagePreview(t *testing.T) {
	d, err := os.MkdirTemp("/tmp", "job-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(d)
	cfg := Config{ChannelBackend: "qq_onebot", StatePath: filepath.Join(d, "state"), OwnerQQ: []int64{7}, AllowedGroups: []int64{42}, Tools: ToolConfig{Enabled: true, OwnerOnly: true}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := (&Chat{sessions: &SessionManager{config: &cfg}, model: groupScopeModel(t)}).QQ(ctx)
	var forwarded, media atomic.Int32
	lookup := func(ctx context.Context, kind, raw string) object {
		var args object
		json.Unmarshal([]byte(raw), &args)
		var result any
		switch kind {
		case "get_group_list":
			result = []any{object{"group_name": "园艺社", "group_id": 42}}
		case "get_msg":
			gid := 42
			if field(args, "message_id") == "25" {
				gid = 43
			}
			result = object{"message_id": args["message_id"], "group_id": gid, "user_id": 8, "message": []any{object{"type": "forward", "data": object{"id": "ref"}}}}
		case "get_forward_msg":
			if field(args, "id") != "ref" {
				t.Error(args)
			}
			forwarded.Add(1)
			result = object{"messages": []any{object{"message": []any{object{"type": "text", "data": object{"text": "转发正文"}}, object{"type": "file", "data": object{"file_id": "first", "name": "a.txt"}}}}}}
		case "get_file":
			if field(args, "file") != "first" {
				t.Error(args)
			}
			media.Add(1)
			result = object{"base64": "c2NvcGVkIGZpbGU="}
		case "get_essence_msg_list":
			result = []any{}
		default:
			t.Error(kind, raw)
		}
		return object{"ok": true, "result": result}
	}
	q.watchJobReads(ctx, lookup)
	admin := Incoming{Channel: "qq", UserID: 7, qq: q, lookup: lookup}
	release := filepath.Join(d, "bin")
	os.MkdirAll(release, 0700)
	os.WriteFile(filepath.Join(release, "release"), []byte("20261230T101157Z"), 0600)
	t.Setenv("MON3TR_BUSY_FILE", "fake")
	cfg.path = filepath.Join(d, "hajimi.toml")
	if !q.chat.sessions.authorize(&admin) {
		t.Fatal("测试管理员未获授权")
	}
	key, _ := admin.chatKey()
	result := q.chat.jobCommand(ctx, admin, key, "续接 查园艺社的成员和消息")
	ids := cfg.jobIDs()
	if len(ids) != 1 {
		t.Fatal(result)
	}
	j, e := cfg.loadJob(ids[0], key)
	if e != nil || j.option(0).Group != 42 {
		t.Fatal(result, j, e)
	}
	j.Status = "运行中"
	j.Started = time.Now()
	if err := saveJSON(filepath.Join(cfg.jobDir(j.ID), "job.json"), j); err != nil {
		t.Fatal(err)
	}
	gid := j.readGroup(0)
	admin.Text = j.Tasks[0]
	admin.jobGroup = &gid
	admin.lookup = cfg.jobLookup(j.ID, 0)
	s := cfg.conversationTools(ctx, admin, 0, true)
	if s.qq == nil || !s.qq.files {
		t.Fatal("缺群工具")
	}
	for _, id := range []int64{24, 25} {
		s.qq.seen[id] = true
	}
	if got := s.call("qq_message", json.RawMessage(`{"id":"24","media":true}`)); !strings.Contains(got, "scoped file") || !strings.Contains(got, "转发正文") {
		t.Fatal(got)
	}
	if got := s.call("qq_message", json.RawMessage(`{"id":"25","media":true}`)); strings.Contains(got, "scoped file") || strings.Contains(got, "转发正文") {
		t.Fatal(got)
	}
	if forwarded.Load() != 1 || media.Load() != 1 {
		t.Fatal(forwarded.Load(), media.Load())
	}
	for _, action := range []string{"get_image", "get_file", "get_forward_msg", "send_group_msg"} {
		if admin.lookup(ctx, action, `{"group_id":42,"file":"first"}`) != nil {
			t.Fatal(action)
		}
	}
}

func groupScopeModel(t *testing.T) *modelClient {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		json.NewDecoder(r.Body).Decode(&body)
		result := "none"
		switch body.Messages[1].Content {
		case "这份文件是什么", "继续读", "这个群有谁":
			if strings.Contains(body.Messages[0].Content, "previous") {
				result = "previous"
			}
		case "查园艺社的成员和消息", "看看园艺社有哪些成员", "看看荷花池有哪些文件", "园艺社和荷花池的成员", "重名社群文件", "舞蹈社的文件", "继续读舞蹈社的文件":
			result = "named"
		}
		json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"content": `{"action":"` + result + `"}`}}}})
	}))
	t.Cleanup(srv.Close)
	return &modelClient{http: srv.Client(), endpoint: srv.URL, config: ModelConfig{TimeoutSecs: 4}}
}
