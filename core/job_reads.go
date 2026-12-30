package core

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// 后台 worker 不持有 QQ 凭据。主进程按已保存子任务重新确定账号和群，
// 只代理普通只读 OneBot 请求，不能向本地桥提交发言、审批或任意动作。
type jobRead struct {
	Job          string
	Index        int
	Action, Args string
}

func (cfg *Config) readSocket() string { return filepath.Join(cfg.jobRoot(), "read.sock") }

func (j backgroundJob) readGroup(i int) int64 {
	gid, ambiguous := groupNumberInText(j.Tasks[i])
	bound := j.option(i).Group
	if ambiguous || bound != 0 && gid != 0 && bound != gid {
		return -1
	}
	if bound != 0 {
		return bound
	}
	// 旧任务没有绑定字段，只接受正文里的唯一群号。
	return gid
}

func (q *QQ) jobReadScope(r jobRead) (Incoming, bool) {
	cfg := q.cfg.Live()
	if !cfg.Tools.Enabled || !validJobID(r.Job) || jobCancelled(cfg.jobDir(r.Job)) {
		return Incoming{}, false
	}
	job, e := cfg.loadJob(r.Job, "")
	if e != nil || job.Status != "运行中" || r.Index < 0 || r.Index >= len(job.Tasks) {
		return Incoming{}, false
	}
	msg := Incoming{Channel: "qq", UserID: job.Owner}
	if !cfg.privateOwner(msg) || !q.chat.sessions.authorize(&msg) {
		return Incoming{}, false
	}
	key, _ := msg.chatKey()
	var args object
	if key != job.Key || json.Unmarshal([]byte(r.Args), &args) != nil {
		return Incoming{}, false
	}
	gid := job.readGroup(r.Index)
	if gid == 0 {
		if !privateHistoryRequest(job.Tasks[r.Index]) {
			return Incoming{}, false
		}
	} else {
		if gid < 0 || !q.allowedGroup(gid) {
			return Incoming{}, false
		}
		msg.IsGroup, msg.GroupID = true, gid
		if !q.chat.sessions.authorize(&msg) {
			return Incoming{}, false
		}
	}
	switch r.Action {
	case "preview":
		return msg, number(field(args, "message_id")) != 0 && number(field(args, "group_id")) == gid && (gid > 0 || args["media"] != true)
	case "reply":
		return msg, number(field(args, "message_id")) != 0
	case "get_friend_msg_history":
		return msg, gid == 0 && number(field(args, "user_id")) == msg.UserID
	case "get_group_info", "get_group_member_list", "_get_group_notice", "get_group_honor_info", "get_essence_msg_list", "get_group_msg_history", "get_group_root_files", "get_group_files_by_folder", "get_group_file_url":
		return msg, gid > 0 && number(field(args, "group_id")) == gid
	}
	return Incoming{}, false
}

// 同 qqscope 一样先核对消息所属会话。只有主进程从此消息展开引用、转发及附件。
// worker 不能提交文件路径、媒体 URL、转发资源号或任意 OneBot 动作。
func (q *QQ) jobPreview(ctx context.Context, msg Incoming, r jobRead, lookup LookupFunc) object {
	var args object
	if json.Unmarshal([]byte(r.Args), &args) != nil {
		return nil
	}
	filter := strconv.FormatInt(number(field(args, "message_id")), 10)
	if args["media"] == true {
		filter += " 附件"
	}
	target := "私聊"
	if msg.IsGroup {
		target = strconv.FormatInt(msg.GroupID, 10)
	}
	p := &part{QQEvent: QQEvent{Incoming: msg, Lookup: func(ctx context.Context, kind, arg string) object {
		switch kind {
		case "reply":
			v, ok := requestAPI(ctx, lookup, "get_msg", object{"message_id": number(arg)})
			row := dict(v)
			if !ok || field(row, "message_id") != arg || number(field(row, "group_id")) != msg.GroupID {
				return nil
			}
			if msg.IsGroup {
				if !q.allowedGroup(msg.GroupID) || field(row, "message_type") == "private" {
					return nil
				}
			} else if field(row, "message_type") == "group" || (number(field(row, "user_id")) != msg.UserID && number(field(row, "peer_id", "target_id")) != msg.UserID) {
				return nil
			}
			return row
		case "forward":
			v, _ := requestAPI(ctx, lookup, "get_forward_msg", object{"id": arg})
			return dict(v)
		default:
			return lookup(ctx, kind, arg)
		}
	}}}
	out := q.messagePreview(ctx, p, target, filter)
	return object{"text": out.Reply, "images": out.Images[:min(4, len(out.Images))]}
}

func jobMessagePreview(ctx context.Context, msg Incoming, id int64, media bool) SessionResult {
	raw, _ := json.Marshal(object{"group_id": msg.GroupID, "message_id": id, "media": media})
	data := msg.lookup(ctx, "preview", string(raw))
	r := SessionResult{Reply: field(data, "text")}
	if r.Reply == "" {
		r.Reply = "无法核对这条消息或附件。"
	}
	images, _ := data["images"].([]any)
	for _, image := range images {
		if src, ok := image.(string); ok {
			r.Images = append(r.Images, src)
		}
	}
	return r
}

func (q *QQ) watchJobReads(ctx context.Context, lookup LookupFunc) {
	cfg := q.cfg
	if os.MkdirAll(cfg.jobRoot(), 0700) != nil {
		return
	}
	path := cfg.readSocket()
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket != 0 {
		_ = os.Remove(path)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return
	}
	if os.Chmod(path, 0600) != nil {
		ln.Close()
		return
	}
	context.AfterFunc(ctx, func() { ln.Close() })
	go func() {
		for {
			conn, e := ln.Accept()
			if e != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
				var r jobRead
				if json.NewDecoder(io.LimitReader(conn, 64<<10)).Decode(&r) != nil {
					return
				}
				msg, ok := q.jobReadScope(r)
				if !ok {
					return
				}
				timeout := 11 * time.Second
				if r.Action == "preview" {
					timeout = 9 * time.Minute
					_ = conn.SetDeadline(time.Now().Add(timeout))
				}
				readCtx, cancel := context.WithTimeout(ctx, timeout)
				defer cancel()
				var result object
				switch r.Action {
				case "preview":
					result = q.jobPreview(readCtx, msg, r, lookup)
				case "reply":
					v := lookup(readCtx, "get_msg", r.Args)
					row := dict(v["result"])
					var args object
					if v["ok"] != true || json.Unmarshal([]byte(r.Args), &args) != nil || field(args, "message_id") != field(row, "message_id") || number(field(row, "group_id")) != msg.GroupID {
						return
					}
					if !msg.IsGroup && (field(row, "message_type") == "group" || (number(field(row, "user_id")) != msg.UserID && number(field(row, "peer_id", "target_id")) != msg.UserID)) {
						return
					}
					result = row
				default:
					result = lookup(readCtx, r.Action, r.Args)
				}
				if current, allowed := q.jobReadScope(r); allowed && current.GroupID == msg.GroupID && current.UserID == msg.UserID {
					_ = json.NewEncoder(conn).Encode(result)
				}
			}()
		}
	}()
}

func (cfg *Config) jobLookup(id string, index int) LookupFunc {
	return func(ctx context.Context, action, args string) object {
		if action == "reply" {
			b, _ := json.Marshal(object{"message_id": number(args)})
			args = string(b)
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", cfg.readSocket())
		if err != nil {
			return nil
		}
		defer conn.Close()
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
		timeout, limit := 15*time.Second, int64(16<<20)
		if action == "preview" {
			timeout, limit = 9*time.Minute, 30<<20
		}
		_ = conn.SetDeadline(time.Now().Add(timeout))
		if json.NewEncoder(conn).Encode(jobRead{id, index, action, args}) != nil {
			return nil
		}
		var result object
		if json.NewDecoder(io.LimitReader(conn, limit)).Decode(&result) != nil {
			return nil
		}
		return result
	}
}
