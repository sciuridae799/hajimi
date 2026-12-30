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

// 无明确指代时不推断沿用群。尤其不能把陌生群名后的“文件”当追问。
var fileFollowup = regexp.MustCompile(`^(?:看看|查一下|帮我看|读一下|打开|下载|读取|分析|总结|对比|再看一下|那|再)? *(?:(?:这|那|同一|前一|上一)(?:个群|一?份|一?张|一个)|该群|刚才(?:的群|那|的)|刚刚那|还有谁|第[一二三四五六七八九十0-9]+[个份张项]|(?:重新读|再读|再查|再找|再算|继续(?:看|读|查)) *(?:$|[。？！?!]|这|那|它|刚才|第|上|下|后面|文件|附件)|打开它|合计|总价)`)
var groupQuestion = regexp.MustCompile(`群|成员|精华|文件|附件|文档|报表|资料|名单|谁在|有谁|有哪些人|人数|多少人|管理员|聊了|讨论|聊天记录|消息记录`)
var namedGroup = regexp.MustCompile(`群(?:号)?[ ：:]*([0-9]+)|([0-9]+) *(?:号)?群`)
var multipleGroups = regexp.MustCompile(`(?:其他|其它|别的|另外?|所有|各|多个) *(?:一?个|一些|几个)?群|[0-9]+ *(?:和|与|及|、|,|，) *[0-9]+ *群|群(?:号)?[ ：:]*[0-9]+ *(?:和|与|及|、|,|，) *[0-9]+`)
var contextGroup = regexp.MustCompile(`(?:这|那)个群|该群|刚才的群`)
var differentScope = regexp.MustCompile("另一个群|其他群|别的群|换个群|换群|私聊|聊天记录|专用资料|本地目录|owner/")

func (q *QQ) fileFollowup(m Incoming, session uint64) fileContext {
	if !q.cfg.privateOwner(m) || len(m.refs) != 0 || len(m.media) != 0 || m.Card.URL != "" ||
		differentScope.MatchString(m.Text) || !fileFollowup.MatchString(strings.TrimSpace(polite.ReplaceAllString(m.Text, ""))) ||
		strings.Contains(contextGroup.ReplaceAllString(m.Text, ""), "群") {
		return fileContext{}
	}
	v, _ := q.directory.Load(fileContextKey(m.UserID))
	last, _ := v.(fileContext)
	if last.group > 0 && last.session == session && time.Now().Before(last.until) && q.allowedGroup(last.group) {
		return last
	}
	return fileContext{}
}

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
func (q *QQ) groupInQuestion(ctx context.Context, m Incoming) (int64, bool) {
	if !q.cfg.privateOwner(m) {
		return 0, true
	}
	id, blocked := groupNumberInText(m.Text)
	if blocked {
		return 0, true
	}
	if m.jobGroup != nil {
		if id > 0 && id != *m.jobGroup {
			return 0, true
		}
		id := *m.jobGroup
		return id, id < 0 || id > 0 && !q.allowedGroup(id)
	}
	if id != 0 {
		return id, !q.allowedGroup(id)
	}
	if !groupQuestion.MatchString(m.Text) || strings.Contains(m.Text, "私聊") {
		return 0, false
	}
	result, ok := requestAPI(ctx, m.lookup, "get_group_list", object{})
	rows, valid := result.([]any)
	if !ok || !valid {
		return 0, strings.Contains(m.Text, "群")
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
			return 0, true
		}
		found = id
	}
	return found, false
}
