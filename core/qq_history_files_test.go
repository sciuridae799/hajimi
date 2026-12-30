package core

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScopedQQReader(t *testing.T) {
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "s.json"), ManagedGroups: true, ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}}
	manager := &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}
	q := (&Chat{sessions: manager}).QQ(t.Context())
	msg := Incoming{Channel: "qq", UserID: 7, GroupID: 42, IsGroup: true}
	page, downloads := 0, 0
	now := time.Now().Unix()
	msg.lookup = func(ctx context.Context, kind, raw string) object {
		var args object
		if kind == "reply" {
			group := 42
			if raw == "91" {
				group = 43
			}
			return object{"group_id": group, "message": []any{object{"type": "file", "data": object{"name": "a.txt", "base64": "bG9jYWw="}}}}
		}
		if json.Unmarshal([]byte(raw), &args) != nil || field(args, "group_id") != "42" {
			t.Fatal(raw)
		}
		var result object
		switch kind {
		case "get_group_msg_history":
			page++
			var rows []any
			start, end := 2, 51
			if field(args, "message_id") == "2" {
				start, end = 1, 1
			} else if page > 2 {
				start, end = 3, 52
			}
			for i := start; i <= end; i++ {
				body := "未命中"
				if i == 1 || i == 52 {
					body = strings.Repeat("长", 1700) + "查找 --sync"
				}
				rows = append(rows, object{"group_id": 42, "message_id": i, "time": now - 100 + int64(i), "user_id": 10, "raw_message": body})
			}
			result = object{"messages": rows}
		case "get_group_root_files":
			result = object{"folders": []any{object{"folder_id": "/a", "folder_name": "材料"}, object{"folder_id": "/b", "folder_name": "档案"}}}
		case "get_group_files_by_folder":
			id := field(args, "folder_id")
			size := 1
			if id == "/b" {
				size = 9
			}
			result = object{"files": []any{object{"file_id": id + "1", "file_name": "文 档.txt", "file_size": size}}}
		case "get_group_file_url":
			downloads++
			if field(args, "file_id") != "/b1" {
				t.Fatal(raw)
			}
			result = object{"base64": "bG9jYWw="}
		default:
			t.Fatal(kind)
		}
		return object{"ok": true, "result": result}
	}
	var ids []int64
	read := func(cmd, arg string) string {
		return q.currentGroupRead(t.Context(), msg, cmd, arg, func(id int64) { ids = append(ids, id) }).Reply
	}
	if got := read("搜索", "--since 1w -- 查找 --sync"); page != 2 || !strings.Contains(got, "查找 --sync") || len(ids) != 1 || ids[0] != 1 {
		t.Fatal(got, ids, page)
	}
	if got := read("搜索", "--since 1w -- 查找 --sync"); page != 3 || !strings.Contains(got, "#52 ") || !strings.Contains(got, "#1 ") {
		t.Fatal(got, page)
	}
	if got := read("搜索", "--cache-only -- 查找 --sync"); page != 3 || !strings.Contains(got, "#52 ") {
		t.Fatal(got, page)
	}
	if got := read("文件", "--order size --limit 1 -- 文 档"); !strings.Contains(got, "档案/文 档.txt") || strings.Contains(got, "材料/") {
		t.Fatal(got)
	}
	if got := read("下载", "-- 文 档.txt"); !strings.Contains(got, "同名") || downloads != 0 {
		t.Fatal(got)
	}
	if got := read("下载", "-- 档案/文 档.txt"); !strings.Contains(got, "local") || downloads != 1 {
		t.Fatal(got)
	}
	if got := read("消息", "90 附件"); !strings.Contains(got, "local") {
		t.Fatal(got)
	}
	if got := read("消息", "91 附件"); strings.Contains(got, "local") {
		t.Fatal(got)
	}
}
