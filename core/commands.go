// Package core 包含各聊天渠道共用的消息处理逻辑。
package core

import (
	"regexp"
	"strings"
	"unicode"
)

type ShareCard struct{ URL, Title, Description string }
type Incoming struct {
	FriendPrivate bool
	recentNote    ShareCard
	noteMessage   int64
	Card          ShareCard
	lookup        LookupFunc
	qq            *QQ
	groupName     string
	jobGroup      *int64 // 后台任务创建时绑定的群，本轮不可由模型指定
	messageID     int64
	selfID        int64 // QQ 事件中的当前登录账号，不依赖昵称或群名片
	pureQuote     bool
	groupContext  []line
	recentPictures []line // 本人追问用的图片编号，独立于普通群背景和消息读取权限。
	loopHint      string
	profile       groupProfile
	light         bool
	Channel       string
	UserID        int64
	GroupID       int64
	FullAccess    bool
	Text          string
	IsGroup       bool
	AtBot         bool
	ReplyToBot    bool
	media         []MediaSource
	refs          []referenceSource
	contextText   string
	proactive     bool
	loopWarning   bool
}

type CommandKind string

const (
	Remember     CommandKind = "Remember"
	Forget       CommandKind = "Forget"
	Help         CommandKind = "Help"
	New          CommandKind = "New"
	List         CommandKind = "List"
	Switch       CommandKind = "Switch"
	ModelInfo    CommandKind = "ModelInfo"
	ModelSwitch  CommandKind = "ModelSwitch"
	Stop         CommandKind = "Stop"
	Status       CommandKind = "Status"
	Jobs         CommandKind = "Jobs"
	ForkSide     CommandKind = "ForkSide"
	ForkTakeover CommandKind = "ForkTakeover"
	QueueAsk     CommandKind = "QueueAsk"
	Ask          CommandKind = "Ask"
	Search       CommandKind = "Search"
	ReadWeb      CommandKind = "ReadWeb"
	Research     CommandKind = "Research"
	Agent        CommandKind = "Agent"
	Platform     CommandKind = "Platform"
)

type Command struct {
	Kind     CommandKind
	Argument string
}

// 会话编号可以是纯数字，或包含至少一个十六进制字符的 8 至 36 位标识。
var sessionID = regexp.MustCompile(`^([0-9]+|[0-9a-fA-F-]{8,36}|(?:ds|deepseek|openai|claude|oai|oa|cl|anthropic)-[a-zA-Z0-9_-]{6,70})$`)

// ParseIncoming 只解析消息。返回 false 表示没有直接触发机器人。
func ParseIncoming(msg Incoming) (Command, bool) {
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return Command{}, false
	}

	prefix, rest := splitWord(text)
	if prefix != "/a" {
		if msg.IsGroup && !msg.AtBot && !msg.ReplyToBot {
			return Command{}, false
		}
		switch strings.TrimRight(text, "？?！!。") {
		case "帮助", "菜单", "功能", "功能菜单", "使用说明", "你会什么", "你能做什么", "有哪些功能", "你有哪些功能", "你有什么功能":
			return Command{Kind: Help}, true
		}
		if prefix == "帮助" || prefix == "菜单" {
			switch rest {
			case "对话", "会话", "任务", "记忆", "模型", "群聊", "管理", "QQ", "平台", "资料", "联网", "互动", "群设置":
				return Command{Help, rest}, true
			}
		}
		if !msg.proactive && (!msg.IsGroup || msg.AtBot) && (len(msg.media) > 0 || len(msg.refs) > 0) {
			switch text {
			case "转文字", "转成文字", "帮我转文字", "导出文字", "语音转文字", "帮我把语音转成文字":
				return Command{Platform, "转文字"}, true
			}
		}
		if !msg.proactive && len(msg.media) == 0 {
			if source := detectShare(text); source != "" {
				return Command{Platform, source + " " + text}, true
			}
			if msg.noteMessage != 0 && msg.Card.URL != "" && firstPublicURL(text) == msg.Card.URL {
				return Command{Platform, "page " + text}, true
			}
			if id := videoInQuestion.FindString(text); id != "" && !shareURL.MatchString(text) && discussionAction("bili", text, "") != "" {
				return Command{Platform, "bili " + strings.Replace(text, id, "https://www.bilibili.com/video/"+id+" ", 1)}, true
			}
		}
		return Command{Ask, text}, true
	}
	// 群里的 /a 命令需要渠道设置提及标记，仅引用机器人不够。
	if msg.IsGroup && !msg.AtBot {
		return Command{}, false
	}

	word, arg := splitWord(rest)
	name := commandName(word)
	switch name {
	case "help", "帮助", "菜单", "功能":
		return Command{Help, arg}, true
	case "搜索", "search":
		return Command{Search, arg}, true
	case "阅读", "read":
		if source := detectShare(arg); source != "" {
			return Command{Platform, source + " " + arg}, true
		}
		return Command{ReadWeb, arg}, true
	case "微博", "知乎", "贴吧", "小黑盒", "转文字", "记忆管理", "关系", "模型列表", "路由建议", "小红书", "xhs", "B站", "bili", "抖音", "douyin", "推文", "x", "梗", "搜图", "网页", "绘图", "排版", "生活", "仓库":
		return Command{Platform, name + " " + arg}, true
	case "调研", "research":
		return Command{Research, arg}, true
	case "任务", "agent":
		return Command{Agent, arg}, true
	case "remember", "记住":
		return Command{Remember, arg}, true
	case "forget", "忘记":
		return Command{Forget, arg}, true
	case "new", "新会话":
		return Command{New, arg}, true
	case "stop", "cancel", "停止":
		return Command{Stop, arg}, true
	}

	if arg == "" {
		switch name {
		case "":
			return Command{Kind: Help}, true
		case "ls", "会话列表":
			return Command{Kind: List}, true
		case "status", "状态":
			return Command{Kind: Status}, true
		case "jobs", "bg", "后台":
			return Command{Kind: Jobs}, true
		case "model", "模型":
			return Command{Kind: ModelInfo}, true
		}
		if sessionID.MatchString(rest) && strings.Trim(rest, "-") != "" {
			return Command{Switch, rest}, true
		}
	} else {
		switch name {
		case "后台", "jobs":
			return Command{Jobs, arg}, true
		case "fork", "side", "插问":
			return Command{ForkSide, arg}, true
		case "takeover", "接管":
			return Command{ForkTakeover, arg}, true
		case "queue", "排队":
			return Command{QueueAsk, arg}, true
		case "model", "模型":
			sub, target := splitWord(arg)
			if commandName(sub) == "switch" || sub == "切换" {
				if target == "" {
					return Command{Kind: ModelInfo}, true
				}
				return Command{ModelSwitch, target}, true
			}
		}
	}
	return Command{Ask, rest}, true
}

// 只取出第一个词，保留参数内的换行和空格。
func splitWord(text string) (string, string) {
	i := strings.IndexFunc(text, unicode.IsSpace)
	if i < 0 {
		return text, ""
	}
	return text[:i], strings.TrimLeftFunc(text[i:], unicode.IsSpace)
}

// 与 Rust 的 eq_ignore_ascii_case 一致，只对 ASCII 命令名忽略大小写。
func commandName(word string) string {
	for _, r := range word {
		if r > unicode.MaxASCII {
			return word
		}
	}
	return strings.ToLower(word)
}

// 分享链接的查询串可能含临时授权信息，只供本次读取使用。
func publicShareHistory(s string) string {
	return shareURL.ReplaceAllStringFunc(s, func(raw string) string {
		if i := strings.IndexAny(raw, "?#"); i >= 0 {
			return raw[:i]
		}
		return raw
	})
}
