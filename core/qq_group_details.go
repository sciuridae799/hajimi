package core

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var groupDetailsRequest = regexp.MustCompile(`^(?:查看|查一下|看看|查询|查查)? *(?:本群的?|这个群的?)?(群?公告|群?荣誉|成员活跃|群活跃|活跃成员|龙王|谁是龙王)(?:列表|有哪些|情况|是谁)?$`)

func groupDirectoryAlias(cmd string) string {
	switch cmd {
	case "群公告":
		return "公告"
	case "群荣誉", "龙王", "谁是龙王":
		return "荣誉"
	case "成员活跃", "群活跃", "活跃成员":
		return "活跃"
	}
	return cmd
}

// SnowLuma _get_group_notice 和 OneBot v11 群荣誉、成员接口。
// 公告的 image、images 是同一组图片。仅返回数量，不传递临时地址或设置。
func (q *QQ) groupDetails(ctx context.Context, p *part, gid int64, cmd, filter string, export *directoryExport) string {
	if !slices.Contains(q.cfg.Live().OwnerQQ, p.UserID) || p.proactive {
		return "仅机器人管理员可查询。"
	}
	f, err := parseDirectoryFilter(cmd, filter)
	if err != "" {
		return err
	}
	args := object{"group_id": gid}
	action := "_get_group_notice"
	switch cmd {
	case "荣誉":
		action, args["type"] = "get_group_honor_info", "all"
	case "活跃":
		action, args["no_cache"] = "get_group_member_list", true
	}
	result, ok := requestAPI(ctx, p.Lookup, action, args)
	if !ok {
		return "QQ 未返回群" + cmd + "数据，请检查接口或权限。"
	}
	if !q.allowedGroup(gid) {
		return "该群未开启。"
	}
	type item struct {
		ts   int64
		line string
		data object
	}
	var items []item
	add := func(row object, ts int64, line string, data object) {
		if g := number(field(row, "group_id")); g != 0 && g != gid {
			return
		}
		if f.matches(line, field(row, "user_id", "sender_id"), field(row, "nickname"), field(row, "card"), field(row, "title")) {
			items = append(items, item{ts, line, data})
		}
	}
	rows, _ := result.([]any)
	switch cmd {
	case "公告":
		for _, row := range rows {
			m := dict(row)
			body := dict(m["message"])
			text := strings.TrimSpace(field(body, "text"))
			pics, _ := body["images"].([]any)
			if len(pics) == 0 {
				pics, _ = body["image"].([]any)
			}
			if text == "" && len(pics) == 0 {
				continue
			}
			ts := number(field(m, "publish_time"))
			line := essenceTime(ts)
			if number(field(m, "pinned")) > 0 || m["pinned"] == true {
				line += " [置顶]"
			}
			if m["send_to_new_members"] == true {
				line += " [新成员]"
			}
			if len(pics) > 0 {
				line += fmt.Sprintf(" [%d 张图]", len(pics))
			}
			add(m, ts, line+" "+text, object{
				"notice_id": field(m, "notice_id"), "publish_time": ts, "sender_id": field(m, "sender_id"),
				"text": publicShareHistory(text), "images": len(pics), "pinned": m["pinned"], "send_to_new_members": m["send_to_new_members"],
			})
		}
	case "荣誉":
		info := dict(result)
		if group := number(field(info, "group_id")); group != 0 && group != gid {
			return "QQ 返回的群号不符。"
		}
		for _, h := range [][2]string{
			{"current_talkative", "当前龙王"}, {"talkative_list", "历史龙王"},
			{"performer_list", "群聊之火"}, {"legend_list", "群聊炽焰"},
			{"strong_newbie_list", "冒尖小春笋"}, {"emotion_list", "快乐之源"},
		} {
			rows, _ := info[h[0]].([]any)
			if h[0] == "current_talkative" {
				rows = []any{info[h[0]]}
			}
			for _, v := range rows {
				m := dict(v)
				name := field(m, "nickname", "user_id")
				if name == "" || name == "0" {
					continue
				}
				line := h[1] + "  " + name
				if days := number(field(m, "day_count")); days > 0 {
					line += fmt.Sprintf("（%d 天）", days)
				}
				add(m, 0, line, object{"honor": h[1], "user_id": field(m, "user_id"), "nickname": field(m, "nickname"), "day_count": m["day_count"]})
			}
		}
	case "活跃":
		for _, v := range rows {
			m := dict(v)
			name := field(m, "card", "nickname", "user_id")
			if name == "" || number(field(m, "user_id")) <= 0 {
				continue
			}
			ts, joined := number(field(m, "last_sent_time")), number(field(m, "join_time"))
			level := field(m, "level")
			if level == "" {
				level = "--"
			}
			line := fmt.Sprintf("%s　等级 %s　入群 %s　最后发言 %s", name, level, essenceTime(joined), essenceTime(ts))
			add(m, ts, line, object{"user_id": field(m, "user_id"), "name": name, "level": level, "join_time": joined, "last_sent_time": ts})
		}
	}
	if cmd != "荣誉" {
		slices.SortStableFunc(items, func(a, b item) int {
			if a.ts == 0 || b.ts == 0 || !f.asc {
				return cmp.Compare(b.ts, a.ts)
			}
			return cmp.Compare(a.ts, b.ts)
		})
	}
	start := min(f.offset, len(items))
	if export != nil {
		export.limit = f.limit
		for _, it := range items[start:] {
			export.add(it.data)
		}
		return export.render()
	}
	if len(items) == 0 {
		if f.query != "" {
			return "没有匹配的群" + cmd + "记录。"
		}
		return "QQ 暂未返回可显示的群" + cmd + "记录。"
	}
	if start == len(items) {
		return "已到末尾，请减小 --offset。"
	}
	lines := []string{fmt.Sprintf("群%s共 %d 条", cmd, len(items))}
	size := 0
	for _, it := range items[start:] {
		line := clip(it.line, 3000)
		size += len([]rune(line)) + 1
		if size > 9000 || len(lines) > f.limit {
			break
		}
		lines = append(lines, line)
	}
	if next := start + len(lines) - 1; next < len(items) {
		lines[0] += fmt.Sprintf("，下一页用 --offset %d。", next)
	}
	return strings.Join(lines, "\n")
}
