package core

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

func isNoticeID(id string) bool {
	h, ok := strings.CutPrefix(id, "tip-")
	_, e := strconv.ParseUint(h, 16, 64)
	return ok && e == nil
}

// 消息编号只在指定会话中有效。兜底仍通过 historyLookup 检查持久化和刚发生的撤回。
func (q *QQ) messagePreview(ctx context.Context, p *part, raw, filter string) SessionResult {
	return q.previewMessage(ctx, p, raw, filter, nil)
}

func (q *QQ) previewMessage(ctx context.Context, p *part, raw, filter string, details object) SessionResult {
	say := func(text string) SessionResult { return SessionResult{Reply: text, NoQuote: true} }
	gid := number(raw)
	if raw != "私聊" && (gid <= 0 || !q.allowedGroup(gid)) {
		return say("请提供已开启的群号或「私聊」。")
	}
	id, opts := splitWord(filter)
	if isNoticeID(id) {
		if !q.cfg.privateOwner(p.Incoming) || !q.chat.sessions.authorize(&p.Incoming) {
			return say("仅管理员私聊可查通知。")
		}
		if opts != "" && opts != "--cache-only" && opts != "仅缓存" && opts != "--no-refresh" {
			return say("通知只支持缓存文字。")
		}
		snap, err := q.historyCache(ctx, historyTarget(gid, p.UserID), object{"id": id})
		if err != nil || len(snap.Rows) != 1 || gid > 0 && !q.noticeVisible(gid, snap.Rows[0]) {
			return say("缓存中没有这条通知。")
		}
		if details != nil {
			details["user_id"], details["time"], details["notice"] = snap.Rows[0].Sender, snap.Rows[0].Time, true
		}
		return say(snap.Rows[0].Text)
	}
	if strings.HasPrefix(id, "res:") {
		// 转发资源没有可靠的归属字段，必须先在指定聊天的有效缓存中找到来源消息。
		if !q.cfg.privateOwner(p.Incoming) || !q.chat.sessions.authorize(&p.Incoming) {
			return say("仅限管理员私聊。")
		}
		resource := strings.TrimPrefix(id, "res:")
		snap, err := q.historyCache(ctx, historyTarget(gid, p.UserID), object{"segments": true})
		if err != nil || resource == "" {
			return say("未找到转发来源。")
		}
		id = ""
		for _, r := range snap.Rows {
			if gid > 0 && !q.groupHistoryVisible(gid, number(r.ID), number(r.Sender)) {
				continue
			}
			for _, seg := range r.Segments {
				if field(seg, "type") == "forward" && field(dict(seg["data"]), "id") == resource {
					id = r.ID
					break
				}
			}
			if id != "" {
				break
			}
		}
		if id == "" {
			return say("请先同步此聊天记录，或使用来源消息编号。")
		}
	}
	if number(id) == 0 {
		return say("请指定所属聊天和消息编号。")
	}
	id = fmt.Sprint(number(id))
	depth := 3
	var cacheOnly, media bool
	for opts != "" {
		k, rest := splitWord(opts)
		opts = rest
		switch k {
		case "附件":
			media = true
		case "--no-refresh", "--cache-only", "仅缓存":
			cacheOnly = true
		case "--depth", "深度":
			v, next := splitWord(opts)
			depth, opts = int(number(v)), next
			if depth < 1 || depth > 3 {
				return say("转发深度请填 1 到 3。")
			}
		default:
			return say("可在消息编号后加 附件、--depth 1 至 3 或 --cache-only。")
		}
	}
	if cacheOnly && media {
		return say("缓存只保存文字，附件需要从 QQ 获取。")
	}
	var source object
	lookup := func(ctx context.Context, kind, arg string) (row object) {
		if details != nil && kind == "reply" && arg == id {
			defer func() { source = row }()
		}
		if !media && kind != "reply" && kind != "forward" {
			return nil
		}
		var live object
		if !cacheOnly && p.Lookup != nil {
			live = p.Lookup(ctx, kind, arg)
		}
		if kind != "reply" || arg != id {
			return live
		}
		if live != nil {
			if mid := field(live, "message_id"); mid != "" && mid != id {
				return nil
			}
			if details != nil && gid > 0 {
				user := field(dict(live["sender"]), "user_id")
				if user == "" {
					user = field(live, "user_id", "sender_id")
				}
				if !q.groupHistoryVisible(gid, number(id), number(user)) {
					return nil
				}
			}
			if !media || gid == 0 || number(field(live, "group_id")) != gid || hasMessageMedia(live) {
				return live
			}
		}
		if gid > 0 && !q.allowedGroup(gid) {
			return nil
		}
		if media && gid > 0 {
			result, ok := requestAPI(ctx, p.Lookup, "get_essence_msg_list", object{"group_id": gid})
			if ok {
				rows, _ := result.([]any)
				for _, row := range rows {
					d := dict(row)
					if field(d, "message_id") != id || field(d, "group_id") != "" && number(field(d, "group_id")) != gid {
						continue
					}
					sender := field(d, "sender_id", "user_id")
					if !q.groupHistoryVisible(gid, number(id), number(sender)) {
						return nil
					}
					return object{"group_id": gid, "user_id": sender, "nickname": field(d, "sender_nick"), "content": d["content"], "message": d["message"]}
				}
			}
		}
		if live != nil || q.cfg.StatePath == "" {
			return live
		}
		snap, err := q.historyCache(ctx, historyTarget(gid, p.UserID), object{"id": id, "segments": details != nil})
		if err != nil || len(snap.Rows) != 1 {
			return nil
		}
		r := snap.Rows[0]
		if gid > 0 && !q.groupHistoryVisible(gid, number(id), number(r.Sender)) {
			return nil
		}
		return object{"group_id": gid, "peer_id": p.UserID, "user_id": r.Sender, "nickname": r.Name, "time": r.Time, "archived": r.Segments, "message": "[本地缓存] " + r.Text}
	}
	refs := []object{{"type": "reply", "data": object{"id": id}}}
	src := referenceSource{refs, q.historyLookup(lookup, gid, p.UserID), gid, p.UserID}
	var sources []MediaSource
	expanded, verified := resolvedReferences(ctx, []referenceSource{src}, depth, &sources)
	text := publicShareHistory(expanded)
	if details != nil && source != nil && verified == number(id) {
		user := field(dict(source["sender"]), "user_id")
		if user == "" {
			user = field(source, "user_id", "sender_id")
		}
		details["message_id"], details["user_id"], details["time"] = id, user, number(field(source, "time"))
		segments, ok := source["archived"].([]object)
		if !ok {
			segments = archivedSegments(source)
		}
		if len(segments) > 0 {
			details["message"] = segments
		}
	}
	if !media {
		return say(text)
	}
	var items []Attachment
	for _, fetch := range sources {
		attachments, _ := fetch(ctx)
		items = append(items, attachments...)
	}
	return q.localPreview(ctx, text, items)
}

func hasMessageMedia(row object) bool {
	for _, key := range []string{"message", "content"} {
		segments, _ := row[key].([]any)
		for _, segment := range segments {
			switch field(dict(segment), "type") {
			case "image", "video", "file", "record", "forward", "mface", "json", "xml":
				return true
			}
		}
	}
	return false
}
