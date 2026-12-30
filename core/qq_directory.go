package core

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed secret-guard.py
var guard string

func repoSafe(ctx context.Context, path string) error {
	for _, mode := range []string{"all", "worktree"} {
		c := exec.CommandContext(ctx, "python3", "-I", "-B", "-c", guard, "--repo", path, "--mode", mode)
		c.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8"}
		if c.Run() != nil {
			return errors.New("资料库未通过敏感内容检查")
		}
	}
	return nil
}

func requestAPI(ctx context.Context, lookup LookupFunc, action string, args object) (any, bool) {
	if lookup == nil {
		return nil, false
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()
	res := lookup(ctx, action, string(raw))
	return res["result"], res["ok"] == true
}
func number(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }

type cacheName struct {
	value string
	until time.Time
}

func (q *QQ) cachedName(kind string, id int64) string {
	if v, ok := q.directory.Load(fmt.Sprint(kind, id)); ok && time.Now().Before(v.(cacheName).until) {
		return v.(cacheName).value
	}
	return ""
}
func (q *QQ) rememberName(kind string, id int64, name string) {
	if id > 0 && name != "" {
		q.directory.Store(fmt.Sprint(kind, id), cacheName{clip(name, 80), time.Now().Add(30 * time.Minute)})
	}
}
func (q *QQ) allowedGroup(id int64) bool {
	m := q.chat.sessions
	cfg := q.cfg.Live()
	m.mu.RLock()
	defer m.mu.RUnlock()
	if cfg.ManagedGroups {
		return slices.Contains(m.state.Groups, id)
	}
	return id > 0 && slices.Contains(cfg.AllowedGroups, id)
}

// 只识别原始 QQ 事件里的显式命令，回复不写入模型历史。
func (q *QQ) qqCommand(p *part) bool {
	prefix, line := splitWord(strings.TrimSpace(p.Text))
	if prefix != "/a" || p.IsGroup && !p.AtBot {
		return false
	}
	name, arg := splitWord(line)
	switch name {
	case "私人资料", "QQ", "qq", "发布", "点名", "at", "@", "回应", "取消回应", "贴纸管理", "申请", "审批", "转交", "代发":
	default:
		return false
	}
	go func() {
		defer close(p.done)
		timeout := 50 * time.Second
		if name == "qq" || name == "QQ" {
			if op, _ := splitWord(arg); op == "下载" || op == "消息" || op == "转发" {
				timeout = 9 * time.Minute
			}
		}
		ctx, cancel := context.WithTimeout(q.ctx, timeout)
		defer cancel()
		r := SessionResult{NoQuote: true}
		if name == "QQ" || name == "qq" {
			if result, ok := q.groupAnalysis(ctx, p, arg); ok {
				if ctx.Err() == nil && q.chat.sessions.authorize(&p.Incoming) {
					r.Reply = result
					p.done <- TaskResult{SessionResult: r}
				}
				return
			}
		}
		switch {
		case name == "私人资料":
			r.Reply = q.privateLookup(ctx, p, arg)
		case name == "回应" || name == "取消回应":
			r.Reply = q.quotedReaction(ctx, p, arg, name == "回应")
		case name == "点名" || name == "at" || name == "@":
			r.Reply = q.mentionMember(ctx, p, arg)
		case name == "转交":
			r.Reply = q.escalate(ctx, p, arg)
		case (name == "QQ" || name == "qq") && (q.groupDirectoryOwner(p.Incoming) || q.groupDirectoryMember(p.Incoming)):
			cmd, filter := splitWord(arg)
			cmd = groupDirectoryAlias(cmd)
			if !q.groupDirectoryOwner(p.Incoming) && !q.memberCanRead(p.Incoming, cmd) {
				r.Reply = "群友可以查本群成员、文件和下载预览。"
				break
			}
			switch cmd {
			case "群资料", "成员", "精华", "公告", "荣誉", "活跃", "文件", "下载":
				// 兼容私聊帮助里的带群号写法，实际请求始终从本轮事件取群号。
				if first, rest := splitWord(filter); number(first) == p.GroupID {
					filter = rest
				} else if cmd == "文件" && first != "" && !strings.HasPrefix(first, "-") && !slices.Contains([]string{"递归", "目录", "关键词", "排序", "条数"}, first) {
					filter = "-- " + filter
				}
				r = q.currentGroupRead(ctx, p.Incoming, cmd, filter)
				if !q.groupDirectoryOwner(p.Incoming) && !q.memberCanRead(p.Incoming, cmd) {
					return
				}
			default:
				r.Reply = "群里可查本群的群资料、成员、精华、公告、荣誉、活跃、文件和下载。其他查询请私聊。"
			}
		case !q.cfg.privateOwner(p.Incoming):
			r.Reply = "请由管理员在私聊中使用。"
		case (name == "QQ" || name == "qq") && (arg == "前后" || strings.HasPrefix(arg, "前后 ")):
			_, raw := splitWord(arg)
			if id := number(strings.TrimSpace(raw)); id != 0 && q.cfg.Live().Tools.Enabled {
				r.Reply = q.aroundMessage(ctx, p.Incoming, id)
			} else {
				r.Reply = "用 /a QQ 前后 消息编号 查看当前私聊的上下文。"
			}
		case name == "发布":
			r.Reply = q.confirmRelease(ctx, p, arg)
		case name == "申请" || name == "审批":
			r.Reply = q.review(ctx, p.Lookup, name, arg)
		case name == "代发":
			if !q.cfg.Features.Outbound {
				r.Reply = "跨聊天发送未开启。"
				break
			}
			dest, s := splitWord(arg)
			idRaw, text := splitWord(s)
			id := number(idRaw)
			if id <= 0 || text == "" {
				r.Reply = "请指定 私聊 或 群、目标号码和正文。"
				break
			}
			if dest == "群" && q.allowedGroup(id) {
				r.Reply = dispatchText(ctx, p.Lookup, id, 0, text)
			} else if dest == "私聊" && q.chat.sessions.authorize(&Incoming{Channel: "qq", UserID: id}) {
				r.Reply = dispatchText(ctx, p.Lookup, 0, id, text)
			} else {
				r.Reply = "目标不在允许范围。"
			}
		case name == "贴纸管理":
			r.Reply = q.editSticker(ctx, p, arg)
		default:
			r = q.directoryTask(ctx, p, arg)
			if ctx.Err() == nil && !r.Verbatim {
				q.noteDirectoryQuery(p.Incoming, arg, r.Reply)
			}
		}
		if ctx.Err() == nil && q.chat.sessions.authorize(&p.Incoming) {
			p.done <- TaskResult{SessionResult: r}
		}
	}()
	return true
}

func dispatchText(ctx context.Context, lookup LookupFunc, group, peer int64, body string) string {
	args := object{"message": []object{{"type": "text", "data": object{"text": body}}}, "auto_escape": true}
	action := "send_private_msg"
	if group > 0 {
		action = "send_group_msg"
		args["group_id"] = group
	} else {
		args["user_id"] = peer
	}
	if _, ok := requestAPI(ctx, lookup, action, args); ok {
		return "QQ 已确认发送。"
	}
	return "QQ 未确认发送。"
}

// 只拼接经过校验的数字，不能让聊天内容指定下载主机。
func avatarURL(group bool, id int64, size int) string {
	if id <= 0 || !slices.Contains([]int{40, 100, 140, 640}, size) {
		return ""
	}
	if group {
		return fmt.Sprintf("https://p.qlogo.cn/gh/%d/%d/%d", id, id, size)
	}
	return fmt.Sprintf("https://q1.qlogo.cn/g?b=qq&nk=%d&s=%d", id, size)
}

func (q *QQ) directoryTask(ctx context.Context, p *part, arg string, record ...func(int64)) (resultMsg SessionResult) {
	rawJSON := hasJSONFlag(arg) || strings.HasPrefix(arg, "导出 ")
	defer func() {
		resultMsg.Verbatim = rawJSON && json.Valid([]byte(resultMsg.Reply)) && strings.HasPrefix(resultMsg.Reply, "{")
	}()
	say := func(s string) SessionResult { return SessionResult{Reply: clip(s, 9500), NoQuote: true} }
	cmd, arg := splitWord(arg)
	cmd = groupDirectoryAlias(cmd)
	var export *directoryExport
	if cmd != "历史" && cmd != "搜索" && cmd != "导出" && hasJSONFlag(arg) {
		if len(record) > 0 || !q.cfg.privateOwner(p.Incoming) || !q.chat.sessions.authorize(&p.Incoming) {
			return say("只允许管理员在私聊导出。")
		}
		if slices.Contains([]string{"同步", "清缓存"}, cmd) {
			return say("该操作不支持 JSON 导出。")
		}
		var err error
		arg, export, err = parseDirectoryExport(arg)
		if err != nil {
			return say(err.Error())
		}
	}
	raw, filter := splitWord(arg)
	id := number(raw)
	args := object{}
	var search directoryFilter
	if cmd == "成员" || cmd == "精华" {
		var problem string
		if search, problem = parseDirectoryFilter(cmd, filter); problem != "" {
			return say(problem)
		}
	}
	search.export = export
	endpoint := map[string]string{"群": "get_group_list", "好友": "get_friend_list", "用户": "get_stranger_info", "成员": "get_group_member_list", "精华": "get_essence_msg_list", "群资料": "get_group_info"}[cmd]
	switch cmd {
	case "群", "好友":
		filter = arg
		if option, word := splitWord(arg); option == "-q" || option == "--query" {
			filter = word
		}
	case "用户":
		if id <= 0 {
			return say("请附上 QQ 号。")
		}
		args["user_id"] = id
	case "头像":
		group := raw == "--group" || raw == "群"
		if group {
			raw, filter = splitWord(filter)
			id = number(raw)
			if !q.allowedGroup(id) {
				return say("请提供已开启的群号。")
			}
		}
		size := 640
		if filter != "" {
			key, val := splitWord(filter)
			if key != "--size" && key != "尺寸" {
				return say("头像尺寸请用 --size 指定。")
			}
			size = int(number(val))
		}
		url := avatarURL(group, id, size)
		if url == "" {
			return say("请提供有效的号码，头像尺寸可选 40、100、140、640。")
		}
		b, e := (Attachment{URL: url}).data(ctx, 2<<20)
		if e != nil || pictureURI(b) == "" {
			return say("无法获取头像。")
		}
		if export != nil {
			export.add(object{"kind": map[bool]string{true: "group", false: "user"}[group], "target_id": id, "size": size, "bytes": len(b), "mime": http.DetectContentType(b)})
			return say(export.render())
		}
		return SessionResult{Images: []string{pictureURI(b)}}
	case "公告", "荣誉", "活跃":
		if !q.allowedGroup(id) || (p.IsGroup && p.GroupID != id) {
			return say("请提供已开启的群号。")
		}
		return say(q.groupDetails(ctx, p, id, cmd, filter, export))
	case "成员", "精华", "群资料", "文件", "下载":
		if !q.allowedGroup(id) {
			return say("请提供已开启的群号。")
		}
		args["group_id"] = id
		if cmd == "成员" || cmd == "群资料" {
			args["no_cache"] = true
		}
		if cmd == "文件" || cmd == "下载" {
			return q.groupFiles(ctx, p.Lookup, id, cmd == "下载", filter, len(record) > 0, export)
		}
	case "消息", "转发":
		if export != nil && slices.Contains(strings.Fields(filter), "附件") {
			return say("JSON 导出不包含附件，请去掉附件参数。")
		}
		var details object
		if export != nil {
			details = object{}
		}
		r := q.previewMessage(ctx, p, raw, filter, details)
		if export != nil {
			mid, _ := splitWord(filter)
			if details["message_id"] == nil {
				details["message_id"] = mid
			}
			details["text"] = r.Reply
			export.add(details)
			return say(export.render())
		}
		return r
	case "历史", "搜索", "同步", "清缓存", "缓存", "导出":
		text := q.history(ctx, p, cmd, raw, filter, record...)
		if export != nil {
			export.add(object{"text": text})
			return say(export.render())
		}
		return say(text)
	default:
		return say("用 /a QQ 加 群、好友、用户、头像、群资料、成员、精华、公告、荣誉、活跃、历史、搜索、消息、转发、文件、下载、同步、清缓存、缓存 或 导出。")
	}
	result, ok := requestAPI(ctx, p.Lookup, endpoint, args)
	if !ok {
		return say("QQ 未返回结果，可能没有对应权限。")
	}
	rows, _ := result.([]any)
	if cmd == "用户" || cmd == "群资料" {
		rows = []any{result}
	}
	if cmd == "精华" {
		if q.cfg.StatePath != "" {
			var ids []string
			for _, v := range rows {
				ids = append(ids, field(dict(v), "message_id"))
			}
			snap, err := q.historyCache(ctx, historyTarget(id, 0), object{"check": ids})
			if err != nil {
				return say("无法核对撤回状态。")
			}
			rows = slices.DeleteFunc(slices.Clone(rows), func(v any) bool {
				row := dict(v)
				mid := field(row, "message_id")
				return slices.Contains(snap.Recalled, mid) || !q.groupHistoryVisible(id, number(mid), number(field(row, "sender_id", "user_id")))
			})
		}
		return say(search.essence(rows, id, record...))
	}
	if cmd == "成员" {
		return say(q.members(rows, id, search, p.Incoming))
	}
	var lines []string
	for _, row := range rows {
		data := dict(row)
		key, name := field(data, "user_id", "group_id"), field(data, "card", "nickname", "group_name", "remark")
		switch cmd {
		case "群", "群资料":
			if cmd == "群资料" && number(key) != id {
				continue
			}
			q.rememberName("group", number(key), name)
		default:
			q.rememberName("user", number(key), name)
		}
		line := strings.TrimSpace(key + " " + name)
		if cmd == "群资料" {
			if count := field(data, "member_count"); count != "" {
				line += "　成员 " + count
				if capacity := field(data, "max_member_count"); capacity != "" {
					line += "/" + capacity
				}
			}
			if ts := number(field(data, "group_create_time")); ts > 0 {
				line += "　建群 " + essenceTime(ts)
			}
		}
		if remark := field(data, "remark"); cmd == "好友" && remark != "" && remark != name {
			line += "　备注 " + remark
		}
		if strings.Contains(strings.ToLower(line), strings.ToLower(filter)) && line != "" {
			export.pick(data, "user_id", "nickname", "remark", "group_id", "group_name", "member_count", "max_member_count", "group_create_time")
			lines = append(lines, line)
		}
	}
	if export != nil {
		return say(export.render())
	}
	if len(lines) == 0 {
		return say("没有匹配的记录。")
	}
	return say(strings.Join(lines, "\n"))
}

type historyRow struct {
	ID, Sender, Text, Name string
	Time, Seq              int64
	Segments               []object `json:"Segments,omitempty"`
}

func (q *QQ) noticeVisible(gid int64, r historyRow) bool {
	return isNoticeID(r.ID) && q.allowedGroup(gid) && (r.Sender == "0" || q.chat.sessions.authorize(&Incoming{Channel: "qq", IsGroup: true, GroupID: gid, UserID: number(r.Sender)}))
}

func messageText(row object) string {
	segments, _ := row["message"].([]any)
	if len(segments) == 0 {
		segments, _ = row["content"].([]any)
	}
	if len(segments) == 0 {
		return clip(field(row, "raw_message", "content", "message"), 16000)
	}
	var parts []string
	for _, v := range segments {
		seg := dict(v)
		data := dict(seg["data"])
		if field(seg, "type") == "text" {
			parts = append(parts, field(data, "text"))
		} else if field(seg, "type") == "reply" {
			parts = append(parts, "[回复#"+field(data, "id")+"]")
		} else if field(seg, "type") == "file" {
			// 与 qq.py 一样索引文件名，避免把附件地址或内联数据写入历史。
			name := strings.TrimSpace(field(data, "name", "file_name", "file"))
			if name == "" || strings.Contains(name, "://") {
				parts = append(parts, "[文件]")
			} else {
				parts = append(parts, "[文件:"+clip(name, 255)+"]")
			}
		} else {
			parts = append(parts, "["+field(seg, "type")+"]")
		}
	}
	return clip(strings.Join(parts, ""), 16000)
}
func (q *QQ) history(ctx context.Context, p *part, cmd, raw, filter string, record ...func(int64)) string {
	gid := number(raw)
	target, endpoint := historyTarget(gid, p.UserID), "get_friend_msg_history"
	args := object{"count": 50, "reverse_order": true}
	if raw == "私聊" || raw == "" {
		args["user_id"] = p.UserID
	} else if gid > 0 && q.allowedGroup(gid) {
		endpoint = "get_group_msg_history"
		args["group_id"] = gid
	} else {
		return "仅能查看当前管理员私聊或已开启群的记录。"
	}
	if cmd == "消息" || cmd == "转发" {
		return q.messagePreview(ctx, p, raw, filter).Reply
	}
	if cmd == "清缓存" {
		if _, err := q.historyCache(ctx, target, object{"clear": true}); err != nil {
			return "未能清空缓存。"
		}
		return "已清空指定聊天的本地缓存。"
	}
	if cmd == "同步" && (filter == "--status" || filter == "状态") {
		cmd, filter = "缓存", ""
	}
	h, problem := parseHistory(cmd, filter)
	if problem != "" {
		return problem
	}
	if h.export && (len(record) > 0 || !q.cfg.Live().privateOwner(p.Incoming) || !q.chat.sessions.authorize(&p.Incoming)) {
		return "只允许管理员在私聊导出。"
	}
	if (h.expandReply || h.expandForward) && h.only {
		return "展开引用或转发需要从 QQ 读取原消息，不能和仅缓存同时使用。"
	}
	if len(record) > 0 {
		h.record = record[0]
	}
	visible := func(r historyRow) bool {
		if (h.record != nil || h.export) && gid > 0 {
			if isNoticeID(r.ID) {
				return q.noticeVisible(gid, r)
			}
			return q.groupHistoryVisible(gid, number(r.ID), number(r.Sender))
		}
		return true
	}
	render := func(rs []historyRow) string {
		// 读取快照后若同时收到了撤回通知，也滤掉该行（私聊与群分开）。
		q.mu.Lock()
		rs = slices.DeleteFunc(rs, func(r historyRow) bool {
			key := recallKey{group: gid, id: number(r.ID)}
			if gid == 0 {
				key.peer = p.UserID
			}
			_, removed := q.recalled[key]
			return removed
		})
		q.mu.Unlock()
		if h.export && (!q.cfg.Live().privateOwner(p.Incoming) || !q.chat.sessions.authorize(&p.Incoming) || gid > 0 && !q.allowedGroup(gid)) {
			return "导出权限已失效。"
		}
		if (h.record != nil || h.export) && gid > 0 {
			rs = slices.DeleteFunc(rs, func(r historyRow) bool { return !visible(r) })
		}
		return h.render(rs)
	}
	direct := h.expandReply || h.expandForward || h.before != "" && !h.only
	var rows []historyRow
	var snap cacheSnapshot
	if !direct {
		var err error
		op := object{"term": h.term, "progress": !h.only, "segments": h.export}
		snap, err = q.historyCache(ctx, target, op)
		if err != nil {
			return "历史缓存不可读。"
		}
		if cmd == "缓存" {
			if len(snap.Rows) == 0 {
				return "本地缓存 0 条。"
			}
			state := "尚未确认最早记录"
			if snap.Reached {
				state = "已查到最早记录"
			}
			if snap.Synced > 0 {
				state += "，上次同步 " + time.Unix(snap.Synced, 0).In(qqZone).Format(time.DateTime)
			}
			first, last := snap.Rows[0], snap.Rows[len(snap.Rows)-1]
			return fmt.Sprintf("本地缓存 %d 条，含通知 %d 条。%s #%s 至 %s #%s，%s。", len(snap.Rows), len(snap.Rows)-snap.Count, time.Unix(first.Time, 0).In(qqZone).Format(time.DateTime), first.ID, time.Unix(last.Time, 0).In(qqZone).Format(time.DateTime), last.ID, state)
		}
		if h.only {
			return render(snap.Rows)
		}
	} else {
		h.cache = false
	}
	keepSegments := len(record) == 0 && (q.cfg.privateOwner(p.Incoming) || cmd == "同步" && gid == p.GroupID && q.groupDirectoryOwner(p.Incoming))
	expanded := 0
	reached := false
	seen := map[string]bool{}
	previous := map[string]bool{}
	for _, id := range snap.Covered {
		previous[id] = true
	}
	removed := map[string]bool{}
	for _, id := range snap.Recalled {
		removed[id] = true
	}
	cursor := number(h.before)
	bridged, partial, added := false, false, 0
	for i := 0; i < h.pages; i++ {
		if cmd == "同步" {
			remaining := h.limit - added
			if cursor != 0 && remaining == 1 {
				remaining++
			}
			args["count"] = min(50, remaining)
		}
		if cursor != 0 {
			args["message_id"] = cursor
		}
		res, ok := requestAPI(ctx, p.Lookup, endpoint, args)
		if !ok {
			if len(rows) > 0 || len(snap.Rows) > 0 {
				partial = true
				break
			}
			return "QQ 历史查询失败，原缓存未变。"
		}
		items, ok := dict(res)["messages"].([]any)
		if !ok {
			return "未收到 QQ 历史记录，原缓存未变。"
		}
		var oldest, anchor int64
		overlap, cut := false, false
		// OneBot 的每一页按先后排列。倒序收集后整体翻转，保证同秒跨页也保持先后。
		slices.SortStableFunc(items, func(a, b any) int {
			x, y := dict(a), dict(b)
			if d := number(field(x, "time")) - number(field(y, "time")); d != 0 {
				return int(d)
			}
			if gid > 0 {
				return int(number(field(x, "message_seq")) - number(field(y, "message_seq")))
			}
			return 0
		})
		slices.Reverse(items)
		for _, v := range items {
			d := dict(v)
			key, stamp := field(d, "message_id"), number(field(d, "time"))
			if number(key) == 0 || stamp <= 0 || number(field(d, "group_id")) != gid {
				continue
			}
			user := field(dict(d["sender"]), "user_id")
			if user == "" {
				user = field(d, "user_id")
			}
			if gid == 0 && (field(d, "message_type") == "group" || number(user) != p.UserID && number(field(d, "target_id")) != p.UserID && number(field(d, "peer_id")) != p.UserID) {
				continue
			}
			key = fmt.Sprint(number(key))
			if previous[key] {
				overlap = true
			}
			if cmd == "同步" && added >= h.limit && !seen[key] && !previous[key] {
				cut = true
				break
			}
			if !seen[key] && number(key) != cursor && (oldest == 0 || stamp <= oldest) {
				oldest, anchor = stamp, number(key)
			}
			if seen[key] || key == h.before || removed[key] {
				continue
			}
			seen[key] = true
			text := messageText(d)
			if (h.expandForward || h.expandReply) && expanded < 12 {
				segments, _ := d["message"].([]any)
				for _, segment := range segments {
					ref := dict(segment)
					kind := field(ref, "type")
					if !(kind == "reply" && h.expandReply || h.expandForward && (kind == "forward" || kind == "json" || kind == "xml")) {
						continue
					}
					r := resolver{ctx: ctx, src: referenceSource{lookup: q.historyLookup(p.Lookup, gid, p.UserID), group: gid, user: p.UserID}, seen: map[string]bool{}, remaining: 1200, textOnly: true, maxForward: h.depth}
					r.walk(ref, 0)
					if len(r.lines) > 0 {
						text = strings.Join(r.lines, " / ") + " | " + text
					}
					expanded++
					if expanded >= 12 {
						break
					}
				}
			}
			sender := dict(d["sender"])
			name := field(sender, "card", "nickname")
			if nick := field(sender, "nickname"); nick != "" && nick != name {
				name += " / " + nick
			}
			row := historyRow{ID: key, Sender: user, Text: publicShareHistory(text), Name: clip(strings.Join(strings.Fields(name), " "), 100), Time: stamp}
			if keepSegments {
				row.Segments = archivedSegments(d)
			}
			if gid > 0 {
				row.Seq = number(field(d, "message_seq"))
			}
			rows = append(rows, row)
			// 历史/搜索计命中数；同步只计未覆盖的新行，重叠页不能耗尽小批次。
			if h.matches(row) && visible(row) && (cmd != "同步" || !previous[key]) {
				added++
			}
		}
		if overlap && !bridged {
			bridged = true
			if cmd != "同步" {
				for _, r := range snap.Rows {
					if previous[r.ID] && !seen[r.ID] && h.matches(r) && visible(r) {
						added++
					}
				}
			}
			if snap.Oldest < oldest || anchor == 0 || snap.Oldest == oldest && previous[fmt.Sprint(anchor)] {
				oldest, anchor = snap.Oldest, number(snap.Anchor)
			}
			if snap.Reached {
				reached = true
			}
		}
		if len(items) == 0 || !cut && len(items) < args["count"].(int) && anchor != 0 {
			reached = true
		}
		if anchor != 0 {
			cursor = anchor
		}
		// 普通查询查够即止；--sync/--refresh 继续向前填充时间窗或页数预算。
		enough := added >= h.limit && (cmd == "同步" || !h.refresh && h.after == "")
		if reached || oldest < h.since && oldest != 0 || seen[h.after] {
			break
		}
		if enough {
			// OneBot 的整页刚好够数时，仍可能有更早的匹配项。
			if h.export {
				h.more = true
			}
			break
		}
		if anchor == 0 || i+1 == h.pages {
			partial = true
			break
		}
		if i+1 < h.pages {
			select {
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
				return "查询已停止。"
			}
		}
	}
	slices.Reverse(rows)
	if !direct {
		if gid > 0 && !q.allowedGroup(gid) {
			return "群已关闭。"
		}
		if len(rows) > 0 {
			op := object{"rows": rows, "term": h.term, "reached": reached, "anchor": fmt.Sprint(cursor), "synced": time.Now().Unix(), "segments": h.export}
			next, err := q.historyCache(ctx, target, op)
			if err != nil {
				return "缓存保存失败。"
			}
			snap = next
		}
		rows = snap.Rows
	} else if len(rows) > 0 {
		ids := make([]string, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		check, err := q.historyCache(ctx, target, object{"check": ids})
		if err != nil {
			return "历史缓存不可读。"
		}
		for _, id := range check.Recalled {
			removed[id] = true
		}
		rows = slices.DeleteFunc(rows, func(r historyRow) bool { return removed[r.ID] })
	}
	hint := ""
	if h.export {
		h.partial = partial
		if partial && cursor != 0 && fmt.Sprint(cursor) != h.before {
			h.resumeBefore = fmt.Sprint(cursor)
		}
		return render(rows)
	}
	if partial {
		hint = "本次只查到部分记录，可继续同步或调整页数。\n"
	}
	if cmd == "同步" {
		return hint + fmt.Sprintf("同步后缓存 %d 条，本次读取 %d 条。", len(rows), added)
	}
	return hint + render(rows)
}
