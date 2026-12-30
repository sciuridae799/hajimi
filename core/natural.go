package core

import (
	"regexp"
	"strings"
)

// 只翻译已鉴权的原始短句。模型回复、聊天背景、引用正文、合并消息都不经过这里。
// 不接受审批、代发、删改权限等近似表达。翻译后仍使用原命令的权限检查。
var polite = regexp.MustCompile(`^(?:麻烦你?|请你?)? *(?:能不能|能否|可以)? *(?:帮我|给我|替我|帮忙)? *`)
var privateLookupRequest = regexp.MustCompile(`^(?:查一下|查查|查|看看|找一下|找找|搜索|读取|读一下|翻翻)?(?:我(?:的)?)?(?:私人|专用|个人)资料(?:目录|夹)?(?:里|中|的|下| )*(.*)$`)
var naturalQueries = []struct {
	pattern *regexp.Regexp
	command string
}{
	{regexp.MustCompile(`^(?:在)?(?:小红书|(?i:xhs))(?:上)? *(?:搜一下|搜搜|搜索|搜|找一下|找找|找) *(.+)$`), "小红书 搜索 $1"},
	{regexp.MustCompile(`^(?:搜一下|搜索|搜搜|查一下|找找) *小红书(?:上)?的? *(.+)$`), "小红书 搜索 $1"},
	{regexp.MustCompile(`^(?:查一下|看看|查)?(?i:B站|哔哩哔哩) *(评论区|评论|热评|弹幕|动态) *([A-Za-z0-9]+)$`), "B站 $1 $2"},
	{regexp.MustCompile(`^(?i:在?B站|在?哔哩哔哩)(?:上)? *(?:搜一下|搜搜|搜索|搜|找一下|找找|找) *(.+)$`), "B站 搜索 $1"},
	{regexp.MustCompile(`^(?:搜一下|搜索|搜搜|查一下|查查|找找) *(?i:B站|哔哩哔哩)(?:上)?的? *(.+)$`), "B站 搜索 $1"},
	{regexp.MustCompile(`^(?:查一?下?|搜一?下?)?(.{1,35}?)(?:是个?什么梗|是啥梗|这个梗什么意思)$`), "梗 搜索 $1"},
	{regexp.MustCompile(`^(?:查梗|搜梗|查一下这个梗) *(.+)$`), "梗 搜索 $1"},
	{regexp.MustCompile(`^(?:上网|网上|联网|全网) *(?:搜一下|搜一搜|搜搜|搜索一下|搜索|搜|查一查|查一下|查查|查|找找|查询) *(.+)$`), "搜索 $1"},
	{regexp.MustCompile(`^(?:深入|联网|上网)?调研(?:一下|下)? *(.+)$`), "调研 $1"},
	{regexp.MustCompile(`^(?:查查|搜索|查一下|查找)(?:我的)?(?:个人)?记忆(?:里|中)?(?:的|有没有)? *(.+)$`), "记忆搜索 $1"},
	{regexp.MustCompile(`^(?:查查|查一下|查看)(?:我和)? *(.{1,30}?) *的关系$`), "关系 $1"},
	{regexp.MustCompile(`^(?:在)?(?:专用)?资料(?:目录|库|夹)?(?:里|中)? *(?:搜一下|搜索|查找|找找|查查) *(.+)$`), "任务 在 owner/ 中检索 $1，列出命中片段和文件名"},
	{regexp.MustCompile(`^(?:在)?仓库 *([A-Za-z0-9_-]+) *(?:里|中)? *(搜索|找文件|目录|日志|读取|状态) *(.*)$`), "仓库 $1 $2 $3"},
	{regexp.MustCompile(`^(?:查看|查一下|看看|查询)?(?:QQ)?群 *(\d+) *的?(成员|精华|文件|群资料|历史|群?公告|群?荣誉|成员活跃|活跃)(?:列表|消息|记录)?(?: (.+))?$`), "QQ $2 $1 $3"},
	{regexp.MustCompile(`^(?:搜索|查找|搜一下|搜搜) *群 *(\d+) *(?:里|中|的)?(?:聊天记录|消息)? *(.+)$`), "QQ 搜索 $1 $2"},
	{regexp.MustCompile(`^(?:查一下|看看|查看|查查) *(?:QQ)?(用户|头像|成员|群资料|群文件|群成员|群精华|好友|群公告|群荣誉|成员活跃) *(\d+)$`), "QQ $1 $2"},
	{regexp.MustCompile(`^(?:看看|查查|查一下|查询)(?:我的)?生活记录 *(.+)$`), "生活 查询 $1"},
	{regexp.MustCompile(`^(?:来|发|给我)(?:一张|一个|个|张)? *([一-龥A-Za-z0-9_-]{1,36}?)的?(?:表情包|贴纸)$`), "贴纸 $1"},
	{regexp.MustCompile(`^(?:来|发)(?:一张|一个|个|张)?(?:表情包|贴纸) *([一-龥A-Za-z0-9_-]{1,36})$`), "贴纸 $1"},
	{regexp.MustCompile(`^(?:搜索一下|搜索|搜一下|搜一搜|搜搜) *(.+)$`), "搜索 $1"},
}
var shortQueries = map[string]string{
	"有哪些贴纸": "贴纸", "有哪些表情包": "贴纸", "贴纸列表": "贴纸", "表情包列表": "贴纸",
	"今天的热门梗": "梗 热门", "热门梗": "梗 热门", "最近有什么梗": "梗 最近",
	"B站热门": "B站 热门", "b站热门": "B站 热门", "看看B站热门": "B站 热门", "B站排行榜": "B站 排行",
	"你记住了什么": "记忆管理 列表", "查看自动记忆": "记忆管理 列表", "关闭自动记忆": "记忆管理 关闭", "开启自动记忆": "记忆管理 开启",
	"最近的生活记录": "生活 最近", "最近有什么热词": "热词", "本群热词": "热词", "本群状态": "群状态",
	"看看好友列表": "QQ 好友", "查看好友列表": "QQ 好友", "查看QQ群列表": "QQ 群", "查看我的仓库": "仓库",
	"现在用的什么模型": "模型", "查看模型列表": "模型列表", "现在是什么模型": "模型", "有哪些模型": "模型列表",
	"查看后台任务": "后台", "看看任务进度": "状态", "查看会话列表": "会话列表",
}

func naturalCommand(p *part) string {
	text := strings.TrimSpace(p.Text)
	if text == "" || p.IsGroup && !p.AtBot || p.proactive || p.Card.URL != "" || strings.HasPrefix(text, "/") || strings.ContainsAny(text, "\r\n") || len(text) > 1800 {
		return ""
	}
	if p.qq != nil {
		name := strings.TrimSpace(p.qq.cfg.Live().BotName)
		if name != "" && len(text) > len(name) && strings.EqualFold(text[:len(name)], name) {
			text = strings.TrimLeft(text[len(name):], "，, ")
		}
	}
	clean := strings.TrimRight(polite.ReplaceAllString(text, ""), "。?!？！ ")
	if !p.HasMedia {
		if line := naturalFace(p, clean); line != "" {
			return line
		}
	}
	if len(p.Refs) > 0 {
		return ""
	}
	if p.HasMedia {
		if clean == "以图搜图" || clean == "搜图" || clean == "搜一下这张图的出处" {
			return "/a 搜图"
		}
		return ""
	}
	if raw := firstPublicURL(text); raw != "" {
		if detectShare(text) == "" && regexpRead.MatchString(clean) {
			return "/a 阅读 " + raw + " " + shareRequest(text, raw)
		}
		return ""
	}
	if line := naturalGroupAnalysis(clean); line != "" {
		return line
	}
	if p.IsGroup {
		if hit := groupDetailsRequest.FindStringSubmatch(clean); hit != nil {
			return "/a QQ " + groupDirectoryAlias(hit[1])
		}
		if p.qq != nil && p.qq.cfg.Features.GroupPrivateLookup && len(p.qq.cfg.OwnerQQ) == 1 && p.UserID == p.qq.cfg.OwnerQQ[0] {
			if match := privateLookupRequest.FindStringSubmatch(clean); match != nil {
				return "/a 私人资料 " + match[1]
			}
		}
		if match := remainingRequest.FindStringSubmatch(strings.Join(strings.Fields(clean), "")); match != nil {
			return "/a 点名 " + match[1]
		}
		if match := mentionRequest.FindStringSubmatch(clean); match != nil {
			return "/a 点名 " + strings.TrimSpace(match[1])
		}
		if mentionVerb.MatchString(clean) && !mentionExcluded.MatchString(clean) && len([]rune(clean)) <= 90 {
			return "/a 点名 " + clean
		}
	}
	// 私聊和串子群的自然提问交给有查询工具的模型，显式 /a 梗仍直接执行。
	modelMeme := func(command string) bool {
		return strings.HasPrefix(command, "梗 ") && p.qq != nil && p.qq.cfg.Live().memeAvailable(p.Incoming)
	}
	if v := shortQueries[clean]; v != "" {
		if modelMeme(v) {
			return ""
		}
		return "/a " + v
	}
	if _, ambiguous := groupNumberInText(clean); ambiguous {
		// 不能把第二个群误当成第一个群里的搜索词。
		return ""
	}
	for _, q := range naturalQueries {
		if ids := q.pattern.FindStringSubmatchIndex(clean); ids != nil {
			// 支持工具的聊天由模型选择网页或图片检索。显式 /a 搜索仍直接列结果。
			if q.command == "搜索 $1" && p.qq != nil && p.lookup != nil {
				cfg := p.qq.cfg.Live()
				if cfg.Tools.Enabled && cfg.ModelBackend == "deepseek_api" {
					return ""
				}
			}
			if modelMeme(q.command) {
				return ""
			}
			cmd := string(q.pattern.ExpandString(nil, q.command, clean, ids))
			cmd = strings.NewReplacer("QQ 群文件 ", "QQ 文件 ", "QQ 群成员 ", "QQ 成员 ", "QQ 群精华 ", "QQ 精华 ").Replace(cmd)
			if rest, ok := strings.CutPrefix(cmd, "QQ 文件 "); ok {
				group, query := splitWord(rest)
				if query != "" && !strings.HasPrefix(query, "--") && !strings.HasPrefix(query, "目录 ") && !strings.HasPrefix(query, "关键词 ") {
					cmd = "QQ 文件 " + group + " -- " + query
				}
			}
			return "/a " + strings.TrimSpace(cmd)
		}
	}
	return ""
}

var regexpRead = regexp.MustCompile(`^(?:读读|读一读|读下|看看|看一下|分析|解读|打开|提取|翻译|概括|这篇|这个链接|这网页)`)
