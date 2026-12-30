package core

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed history_cache.py
var historyCacheScript string

type cacheSnapshot struct {
	Covered          []string
	Recalled         []string
	Rows             []historyRow
	Live             []liveCacheRow
	Count            int
	Synced           int64
	Anchor           string
	Oldest           int64
	Reached, Indexed bool
}

func (q *QQ) cachePath(target string) string {
	return filepath.Join(filepath.Dir(q.cfg.StatePath), "qq-cache", target)
}

// SQLite 和 FTS5 使用系统自带的 Python。聊天内容只通过标准输入输出传递。
func (q *QQ) historyCache(ctx context.Context, target string, op object) (cacheSnapshot, error) {
	q.cacheMu.Lock()
	defer q.cacheMu.Unlock()
	var result cacheSnapshot
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	committed := false
	if rows := q.takeGroupLines(target, op["clear"] == true); len(rows) != 0 {
		if op == nil {
			op = object{}
		}
		op["live"] = rows
		defer func() {
			delete(op, "live")
			// 查询取消或 SQLite 暂时不可写时保留批次，下一次读写重试。重复提交按 ID 幂等。
			if !committed {
				q.live.mu.Lock()
				pending := append(rows, q.live.pending[target]...)
				q.live.pending[target] = pending[max(0, len(pending)-5000):]
				q.live.mu.Unlock()
			}
		}()
	} else if op["flush"] == true {
		return result, nil
	}
	path := q.cachePath(target)
	if op["clear"] == true {
		for _, ext := range []string{".json", ".json.migrated"} {
			if err := os.Remove(path + ext); err != nil && !os.IsNotExist(err) {
				return result, err
			}
		}
		op["writeOnly"] = true
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return result, err
	}
	data, err := json.Marshal(op)
	if err != nil {
		return result, err
	}
	cmd := exec.CommandContext(ctx, "python3", "-I", "-B", "-c", historyCacheScript, path+".sqlite3")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8"}
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	committed = err == nil
	if err != nil || op["writeOnly"] == true {
		return result, err
	}
	err = json.Unmarshal(out, &result)
	return result, err
}

func historyTarget(group, user int64) string {
	if group > 0 {
		return fmt.Sprintf("group-%d", group)
	}
	return fmt.Sprintf("private-%d", user)
}

// 撤回和同步在同一数据库事务中检查编号。旧请求晚于撤回返回时，也不能把正文重新写回。
func (q *QQ) recallHistory(group, user, id int64) {
	if id == 0 || group < 0 || q.cfg.StatePath == "" {
		return
	}
	if group == 0 && !q.cfg.privateOwner(Incoming{Channel: "qq", UserID: user}) || group > 0 && !q.allowedGroup(group) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(q.ctx), 10*time.Second)
	defer cancel()
	if _, err := q.historyCache(ctx, historyTarget(group, user), object{"recall": fmt.Sprint(id), "writeOnly": true}); err != nil {
		log.Print("QQ 撤回记录未能写入本地历史缓存。")
	}
}

// 直接展开引用时也检查持久撤回记录，不依赖五分钟的进程内去重表。
func (q *QQ) historyLookup(lookup LookupFunc, group, user int64) LookupFunc {
	if lookup == nil {
		return nil
	}
	return func(ctx context.Context, kind, arg string) object {
		if kind != "reply" {
			return lookup(ctx, kind, arg)
		}
		id := number(arg)
		if q.cfg.StatePath != "" && (group > 0 || q.cfg.privateOwner(Incoming{Channel: "qq", UserID: user})) {
			snap, err := q.historyCache(ctx, historyTarget(group, user), object{"check": []string{fmt.Sprint(id)}})
			if err != nil || len(snap.Recalled) > 0 {
				return nil
			}
		}
		quoted := lookup(ctx, kind, arg)
		if group > 0 {
			sender := number(field(dict(quoted["sender"]), "user_id"))
			if sender == 0 {
				sender = number(field(quoted, "user_id", "sender_id"))
			}
			if sender > 0 && !q.groupHistoryVisible(group, id, sender) {
				return nil
			}
		}
		// OneBot 等待期间刚撤回时，不能继续展开引用或取得附件。
		key := recallKey{group: group, id: id}
		if group == 0 {
			key.peer = user
		}
		q.mu.Lock()
		_, removed := q.recalled[key]
		q.mu.Unlock()
		if removed {
			return nil
		}
		return quoted
	}
}

// 灰字事件不触发会话、发言或模型调用。只保存有查询权限的聊天。
func (q *QQ) recordNotice(d object) {
	kind := field(d, "sub_type")
	if kind == "input_status" {
		return
	}
	gid := number(field(d, "group_id"))
	actor := number(field(d, "user_id", "sender_id"))
	target := number(field(d, "target_id"))
	self := number(field(d, "self_id"))
	peer := actor
	if gid == 0 {
		if sender := number(field(d, "sender_id")); sender > 0 {
			actor = sender
		}
		for _, candidate := range []int64{number(field(d, "user_id")), actor, target} {
			if candidate > 0 && candidate != self {
				peer = candidate
				break
			}
		}
	}
	chat := fmt.Sprintf("group-%d", gid)
	if gid == 0 {
		if !q.cfg.privateOwner(Incoming{Channel: "qq", UserID: peer}) {
			return
		}
		chat = fmt.Sprintf("private-%d", peer)
	} else if !q.allowedGroup(gid) {
		return
	}
	for _, id := range []int64{actor, target} {
		if id > 0 && id != self && !q.chat.sessions.authorize(&Incoming{Channel: "qq", UserID: id, GroupID: gid, IsGroup: gid > 0}) {
			return
		}
	}
	label := func(id int64) string {
		if id <= 0 {
			return "成员"
		}
		if name := q.cachedName("user", id); name != "" {
			return name
		}
		return fmt.Sprint(id)
	}
	var parts []string
	raw, _ := d["raw_info"].([]any)
	hasText := false
	fallback := []int64{actor, target}
	for _, v := range raw {
		s := dict(v)
		if field(s, "type") == "qq" {
			id := number(field(s, "uin", "qq"))
			if len(fallback) > 0 {
				if id <= 0 {
					id = fallback[0]
				}
				fallback = fallback[1:]
			}
			name := field(s, "nm", "name")
			if name == "" {
				name = label(id)
			} else if id > 0 && name != fmt.Sprint(id) {
				name += fmt.Sprintf("(%d)", id)
			}
			parts = append(parts, name)
		} else if value := field(s, "txt", "text"); strings.TrimSpace(value) != "" {
			parts = append(parts, value)
			hasText = true
		}
	}
	text := strings.TrimSpace(strings.Join(parts, ""))
	if !hasText {
		switch kind {
		case "poke":
			action := strings.TrimSpace(field(d, "action"))
			if action == "" {
				action = "戳了戳"
			}
			suffix := strings.TrimSpace(field(d, "suffix"))
			if suffix != "" && !strings.ContainsRune("的，,。.!！~～？?、：:", []rune(suffix)[0]) {
				suffix = " " + suffix
			}
			text = label(actor) + " " + action + " " + label(target) + suffix
		case "title":
			text = label(actor) + " 群头衔变更 " + field(d, "title")
		case "honor":
			honor := field(d, "honor_type")
			if name := map[string]string{"talkative": "龙王", "performer": "群聊之火", "emotion": "快乐源泉"}[honor]; name != "" {
				honor = name
			}
			text = label(actor) + " 获得群荣誉 " + honor
		case "lucky_king":
			text = label(target) + " 成为红包运气王"
		default:
			if field(d, "notice_type") != "gray_tip" && kind != "gray_tip" {
				return
			}
			text = field(d, "text", "content", "raw_message", "message")
		}
	}
	if text == "" {
		return
	}
	stamp := number(field(d, "time"))
	if stamp <= 0 {
		stamp = time.Now().Unix()
	}
	key := fnv.New64a()
	fmt.Fprint(key, chat, "/", stamp, "/", kind, "/", actor, "/", target, "/", field(d, "notice_type"), "/", text)
	row := historyRow{ID: fmt.Sprintf("tip-%x", key.Sum64()), Sender: fmt.Sprint(actor), Text: "[通知] " + clip(publicShareHistory(text), 500), Time: stamp}
	_, _ = q.historyCache(q.ctx, chat, object{"rows": []historyRow{row}, "writeOnly": true})
}
