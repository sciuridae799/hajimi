package core

import (
	"context"
	"regexp"
	"strings"
	"time"
)

// 管理员私聊内的短期文件选择。只保存最近一次群号与目录提示，不保存下载地址或文件正文。
type fileContextKey int64
type fileContext struct {
	session uint64
	group   int64
	until   time.Time
	hint    string
}

var namedGroup = regexp.MustCompile(`群(?:号)?[ ：:]*([0-9]+)|([0-9]+) *(?:号)?群`)
var multipleGroups = regexp.MustCompile(`(?:其他|其它|别的|另外?|所有|各|多个) *(?:一?个|一些|几个)?群|[0-9]+ *(?:和|与|及|、|,|，) *[0-9]+ *群|群(?:号)?[ ：:]*[0-9]+ *(?:和|与|及|、|,|，) *[0-9]+`)

func (q *QQ) setFileContext(m Incoming, session uint64, group int64, hint string) {
	if !q.cfg.privateOwner(m) {
		return
	}
	key := fileContextKey(m.UserID)
	if group <= 0 || !q.allowedGroup(group) {
		q.directory.Delete(key)
		return
	}
	q.directory.Store(key, fileContext{session: session, group: group, until: time.Now().Add(15 * time.Minute), hint: clip(actionTag.ReplaceAllString(hint, ""), 1200)})
}

func (q *QQ) noteDirectoryQuery(m Incoming, arg, reply string) {
	cmd, rest := splitWord(arg)
	if cmd != "下载" && cmd != "文件" && cmd != "群资料" && cmd != "成员" && cmd != "精华" {
		return
	}
	group, filter := splitWord(rest)
	key, _ := m.chatKey()
	hint := ""
	if cmd == "文件" {
		hint = reply
	} else if strings.Contains(reply, "同名") {
		hint = reply
	} else {
		hint = "上次指定的文件 " + filter
	}
	q.setFileContext(m, q.chat.sessions.currentID(key), number(group), hint)
}

func privateHistoryRequest(text string) bool {
	return !strings.Contains(text, "群") && (strings.Contains(text, "私聊") || strings.Contains(text, "聊天记录"))
}

func groupNumberInText(text string) (int64, bool) {
	if multipleGroups.MatchString(text) {
		return 0, true
	}
	groups := namedGroup.FindAllStringSubmatch(text, 2)
	if len(groups) != 1 {
		return 0, len(groups) > 1
	}
	id := number(groups[0][1] + groups[0][2])
	return id, id <= 0
}

// 群号或完整群名只从管理员自己的任务正文中取得。第二个返回值表示不得回落到旧群。
func (q *QQ) groupInQuestion(ctx context.Context, m Incoming, session uint64) (fileContext, bool) {
	if !q.cfg.privateOwner(m) {
		return fileContext{}, true
	}
	id, blocked := groupNumberInText(m.Text)
	if blocked {
		return fileContext{}, true
	}
	if m.jobGroup != nil {
		if id > 0 && id != *m.jobGroup {
			return fileContext{}, true
		}
		id := *m.jobGroup
		return fileContext{group: id}, id < 0 || id > 0 && !q.allowedGroup(id)
	}
	if id != 0 {
		return fileContext{group: id}, !q.allowedGroup(id)
	}
	if m.lookup == nil || len(m.refs)+len(m.media) > 0 || m.Card.URL != "" || m.recentNote.URL != "" || shareURL.MatchString(m.Text) {
		return fileContext{}, false
	}
	cfg := q.cfg.Live()
	if !cfg.ManagedGroups && len(cfg.AllowedGroups) == 0 {
		return fileContext{}, false
	}
	// 只让无工具的分类器看本轮原话，不发送群列表、目录或历史。模型不能给出群号。
	model := q.chat.model.classifier(&turn{ctx: ctx, msg: m})
	if model == nil {
		return fileContext{}, false
	}
	v, _ := q.directory.Load(fileContextKey(m.UserID))
	last, _ := v.(fileContext)
	follow := session != 0 && last.session == session && last.group > 0 && time.Now().Before(last.until) && q.allowedGroup(last.group)
	rules := "只有明确指定具体群名并要求查询该群时选 named。私聊、无关或不确定选 none。"
	options := []string{"named", "none"}
	if follow {
		rules += "刚查过群资料。明确接着上次群查询、继续同一群或引用上次文件时选 previous。出现新群名、切换目标或指代不清不能选 previous。"
		options = append(options, "previous")
	}
	switch model.classify(ctx, rules, m.Text, options...) {
	case "previous":
		if follow {
			return last, false
		}
		return fileContext{}, true
	case "named":
	default:
		return fileContext{}, false
	}
	result, ok := requestAPI(ctx, m.lookup, "get_group_list", object{})
	rows, valid := result.([]any)
	if !ok || !valid {
		return fileContext{}, true
	}
	var found int64
	for _, v := range rows {
		row := dict(v)
		name := strings.TrimSpace(field(row, "group_name"))
		id := number(field(row, "group_id"))
		if len([]rune(name)) < 2 || !strings.Contains(m.Text, name) {
			continue
		}
		if !q.allowedGroup(id) || found != 0 && found != id {
			return fileContext{}, true
		}
		found = id
	}
	return fileContext{group: found}, found == 0
}
