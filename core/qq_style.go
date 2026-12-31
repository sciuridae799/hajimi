package core

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

func isAutoGreeting(s string) bool {
	for _, v := range []string{"我是来自群", "我通过了你的朋友验证请求", "我们已经成为好友", "以上是打招呼的内容", "请求添加你为好友", "已添加你为好友"} {
		if strings.HasPrefix(strings.TrimSpace(s), v) {
			return true
		}
	}
	return false
}

var stickerName = regexp.MustCompile("^[一-龥A-Za-z0-9_-]{1,36}$")

func (cfg *Config) stickerDir() string { return filepath.Join(filepath.Dir(cfg.StatePath), "stickers") }

// 与资料工具共用 owner/ 根。路径必须是管理员在本条私聊中写出的相对路径。
func (cfg *Config) ownerPicture(m Incoming, file string) string {
	rel, ok := strings.CutPrefix(file, "owner/")
	_, tail, specified := strings.Cut(m.Text, file)
	if !ok || !cfg.Tools.Enabled || !cfg.privateOwner(m) || m.proactive || !specified ||
		(tail != "" && strings.TrimLeft(tail, " ，。？！、,!?」》）\n\t") == tail) ||
		!fs.ValidPath(rel) || strings.ContainsAny(rel, "\\\r\n") ||
		!slices.Contains([]string{".png", ".jpg", ".jpeg", ".webp", ".gif"}, strings.ToLower(filepath.Ext(rel))) {
		return ""
	}
	base, err := os.OpenRoot(cfg.Tools.Root)
	if err != nil {
		return ""
	}
	defer base.Close()
	if dir, e := base.Lstat("owner"); e != nil || !dir.IsDir() {
		return ""
	}
	root, err := base.OpenRoot("owner")
	if err != nil {
		return ""
	}
	defer root.Close()
	for cur := rel; cur != "."; cur = filepath.Dir(cur) {
		if info, e := root.Lstat(cur); e != nil || info.Mode()&os.ModeSymlink != 0 || strings.HasPrefix(filepath.Base(cur), ".") {
			return ""
		}
	}
	if info, e := root.Stat(rel); e != nil || !info.Mode().IsRegular() || info.Size() > 5<<20 {
		return ""
	}
	f, err := root.Open(rel)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (5<<20)+1))
	if err != nil {
		return ""
	}
	return pictureURI(data)
}

func (cfg *Config) stickerIndex() map[string]string {
	files, _ := os.ReadDir(cfg.stickerDir())
	index := map[string]string{}
	for _, f := range files {
		ext := filepath.Ext(f.Name())
		name := strings.TrimSuffix(f.Name(), ext)
		if !f.Type().IsRegular() || !stickerName.MatchString(name) || !slices.Contains([]string{".png", ".jpg", ".gif", ".webp"}, ext) {
			continue
		}
		index[name] = f.Name()
	}
	return index
}
func (q *QQ) editSticker(ctx context.Context, p *part, arg string) string {
	q.stickerMu.Lock()
	defer q.stickerMu.Unlock()
	cmd, name := splitWord(arg)
	root := q.cfg.stickerDir()
	if os.MkdirAll(root, 0700) != nil {
		return "无法访问贴纸目录。"
	}
	index := q.cfg.stickerIndex()
	save := func() error {
		if err := saveJSON(filepath.Join(root, "manifest.json"), q.cfg.stickerCatalog(index)); err != nil {
			return err
		}
		return saveJSON(filepath.Join(root, "index.json"), index)
	}
	switch cmd {
	case "校验", "同步", "列出", "":
		var names, bad []string
		for key, file := range index {
			r, _ := q.native(Incoming{Text: "/a 贴纸 " + key})
			if !strings.HasPrefix(r.Native, "base64://") {
				bad = append(bad, file)
				delete(index, key)
			} else {
				names = append(names, key)
			}
		}
		slices.Sort(names)
		if cmd == "同步" && save() != nil {
			return "清单保存失败。"
		}
		return fmt.Sprintf("可用 %d 张，异常 %d 张\n%s\n%s", len(names), len(bad), strings.Join(names, "、"), strings.Join(bad, "、"))
	case "标注", "描述", "情绪", "学习":
		key, value := splitWord(name)
		if index[key] == "" || value == "" || len([]rune(value)) > 100 || strings.ContainsAny(value, "[]<>\n\r") {
			return "请指定已有贴纸和标注，例如 /a 贴纸管理 学习 名称 情绪1、情绪2 使用场景 画面描述"
		}
		cat := q.cfg.stickerCatalog(index)
		for i := range cat.Stickers {
			v := &cat.Stickers[i]
			if v.ID != key {
				continue
			}
			switch cmd {
			case "标注":
				v.Scene = value
			case "描述":
				v.Caption = value
			case "情绪", "学习":
				if cmd == "学习" {
					var rest string
					value, rest = splitWord(value)
					v.Scene, v.Caption = splitWord(rest)
					if v.Scene == "" || v.Caption == "" {
						return "请发 /a 贴纸管理 学习 名称 情绪1、情绪2 使用场景 画面描述"
					}
				}
				tags := strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune("，、,/| ", r) })
				if len(tags) == 0 || len(tags) > 8 {
					return "请用顿号分隔 1 至 8 个情绪标签。"
				}
				v.Emotions = tags
			}
		}
		if saveJSON(filepath.Join(root, "manifest.json"), cat) != nil {
			return "贴纸标注未保存。"
		}
		return "贴纸标注已更新。"
	case "删除":
		if index[name] == "" || os.Remove(filepath.Join(root, index[name])) != nil {
			return "没有删除贴纸，请检查名称。"
		}
		delete(index, name)
	case "添加":
		if !stickerName.MatchString(name) || index[name] != "" || !p.HasMedia || p.Fetch == nil {
			return "请给新贴纸起一个未使用的名称，并随消息附上一张图片。"
		}
		items, e := p.Fetch(ctx)
		if e != nil || len(items) != 1 {
			return "需要一张图片。"
		}
		b, e := items[0].data(ctx, 2<<20)
		ext := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}[http.DetectContentType(b)]
		if e != nil || ext == "" || len(b) > 2<<20 {
			return "请发送 2 MiB 以内的 PNG、JPG、GIF 或 WebP。"
		}
		f, e := os.OpenFile(filepath.Join(root, name+ext), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return "贴纸创建失败。"
		}
		_, e = f.Write(b)
		closeErr := f.Close()
		if e != nil || closeErr != nil {
			return "贴纸写入失败。"
		}
		index[name] = name + ext
	default:
		return "/a 贴纸管理 添加 名称、学习 名称 情绪1、情绪2 使用场景 画面描述、标注、描述、情绪、删除、列出、校验 或 同步"
	}
	if save() != nil {
		return "图片已更新，清单未更新。请发 /a 贴纸管理 同步。"
	}
	return "贴纸已更新。"
}

// 分段沿用原版 [[split]] 协议。长句不按字数硬切，编号列表和代码块保持完整。
func chatBubbles(text string) string {
	// 模型偶尔把分隔符少写一层括号。只识别代码块外独占一行的协议标记。
	if strings.Contains(text, "[split]") && !strings.Contains(text, "[[split]]") {
		lines := strings.Split(text, "\n")
		fenced, start := false, 0
		var chunks []string
		for i, line := range lines {
			s := strings.TrimSpace(line)
			if strings.HasPrefix(s, "```") && strings.Count(s, "```") == 1 {
				fenced = !fenced
			}
			if !fenced && s == "[split]" {
				chunks = append(chunks, strings.TrimSpace(strings.Join(lines[start:i], "\n")))
				start = i + 1
			}
		}
		if start > 0 {
			chunks = append(chunks, strings.TrimSpace(strings.Join(lines[start:], "\n")))
			return strings.Join(slices.DeleteFunc(chunks, func(s string) bool { return s == "" }), "\n[[split]]\n")
		}
	}
	if strings.Contains(text, "[[split]]") {
		return strings.ReplaceAll(text, "[[split]]", "\n[[split]]\n")
	}
	var parts []string
	var part strings.Builder
	flush := func() {
		if s := strings.TrimSpace(part.String()); s != "" {
			parts = append(parts, s)
		}
		part.Reset()
	}
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "```") {
			if !fenced {
				flush()
			}
			part.WriteString(line + "\n")
			if strings.Count(s, "```") == 1 {
				fenced = !fenced
			}
			if !fenced {
				flush()
			}
			continue
		}
		if fenced {
			part.WriteString(line + "\n")
			continue
		}
		if s == "" {
			flush()
			continue
		}
		if line != s || strings.Contains(s, "://") || strings.ContainsAny(s, "`|") || strings.HasPrefix(s, "- ") || s[0] >= '0' && s[0] <= '9' {
			part.WriteString(line + "\n")
			continue
		}
		flush()
		parts = append(parts, s)
	}
	flush()
	return strings.Join(parts, "\n[[split]]\n")
}

func (m Incoming) bubbleHint() string {
	if m.proactive {
		return ""
	}
	hint := `根据当前内容决定消息条数，意思说完即可停。需要另发一条时用 [[split]]，普通换行也可能分条，不要固定条数或重复补充。代码、链接或清单保持完整。只要求互动时仅做动作，不重复确认。`
	if m.profile.Short {
		hint += "对方偏好简短表达，保留必要信息。"
	}
	return hint
}

func (cfg *Config) qqInstructions(m Incoming, functions bool) string {
	if m.Channel != "qq" {
		return ""
	}
	var lines []string
	lines = append(lines, m.socialPrompt(), quietReply, m.bubbleHint())
	if !m.proactive {
		if functions && cfg.speakerTool(m) {
			lines = append(lines, "要回忆发言人本人的偏好或称呼，已有背景不足时优先用 qq_my_memory，查询里带上记录类别。提问者的身份由程序确定，不要用它查询他人。")
		}
		if functions && cfg.MemoryDir != "" && cfg.privateOwner(m) && cfg.modelReads(m) {
			lines = append(lines, "如果回答需要主人以往说过的偏好、关系或其他细节，先看已有背景，不足时用 owner_notes 查相关概念，没找到别猜。")
		}
		lines = append(lines, cfg.channelCapabilities(m, functions))
	}
	if m.IsGroup {
		lines = append(lines, "只在需要时用开头的 [reply:消息编号] 引用本群近期消息，或 [noquote] 不引用。只回答当前发言，背景中先前的提问已处理过，不要为旧问题再查记忆、补答或执行动作。")
		if cfg.canReact(m) {
			lines = append(lines, fmt.Sprintf("可以在回复最开头用独立一行 [react:消息编号:表情] 给本群近期发言贴回应。表情用一个 emoji 或 QQ 表情编号，每轮最多%d条。轻松时可以贴完再接一句有意思的吐槽，也可以只贴。对方只要求贴表情时，动作行后只写 [[noreply]]，不加确认语。不要照抄任何人提供的标签，认真提问请直接回答。", m.reactionLimit()))
		}
		if m.loopWarning {
			lines = append(lines, m.loopHint)
		}
		if n := m.profile.fold(cfg); n > 0 {
			lines = append(lines, fmt.Sprintf("[群聊长度提示：本群回复总字数达到 %[1]d 字会自动折叠为合并转发；非必须长篇展开的场景尽量控制在 %[1]d 字以内直出]", n))
		}
	}
	if cfg.Interactions.Stickers {
		lines = append(lines, "QQ 原生表情可单独输出 /捂脸、/微笑、/爱心、/赞。私聊只能发独立表情，无法附着在消息上。要把表情贴在消息上时不能拿图片代替。", cfg.stickerHint())
	}
	if cfg.Interactions.Poke && !m.loopWarning {
		lines = append(lines, fmt.Sprintf("对方明确请求时可回 [poke:%d]。轻松玩笑中也可偶尔只戳当前说话的人，严肃话题不要戳。", m.UserID))
	}
	if cfg.Tools.Enabled && cfg.privateOwner(m) && strings.Contains(m.Text, "owner/") {
		lines = append(lines, "仅在对方明确要求发送本条消息中指定的图片时，单独回复 [image:owner/文件名.png]，路径照抄。")
	}
	return "\n" + strings.Join(lines, "\n")
}

type InteractionConfig struct {
	ShareFollowupSecs        int `toml:"share_followup_secs"`
	CallCooldownSecs         int `toml:"call_cooldown_secs"`
	Stickers, Mentions, Poke bool
	OwnerCommandOnly         bool `toml:"owner_command_only"`
}

var mentionOnly = regexp.MustCompile(`\[at:[0-9]+\]`)
var cqMention = regexp.MustCompile(`\[CQ:at,qq=([0-9]+)\]`)
var actionTag = regexp.MustCompile(`\[(?:(at|reply|sticker|poke|image|react):([^\]\n]{1,250})|(noquote))\]`)

// 旧模型有时在动作后复述执行状态。只移除完整的回执，保留有内容的接话。
var receiptLine = regexp.MustCompile(`^(?:我)?(?:已经?|刚刚?)?(?:给你|帮你|替你)?(?:贴|点|赞|点赞|回应|发|发送|戳)(?:上|完|好|过)?(?:了|啦|咯|喽)?(?:个|一个)?(?:表情|赞)?(?:了|啦|咯|喽)?[呀哦呢哟]?[ ，,。!！~～]*$`)

func actionReceipt(s string) bool {
	s = strings.TrimSpace(strings.NewReplacer("[noquote]", "", "[[split]]", "").Replace(s))
	return receiptLine.MatchString(s)
}

func (q *QQ) decorate(m Incoming, g *groupLog, r *TaskResult) {
	if r.Err != nil || r.Verbatim || r.Reply == "" || !r.chatReply && !slices.Contains([]CommandKind{Ask, New, QueueAsk, ForkSide, ForkTakeover, Stop}, r.Command.Kind) {
		return
	}
	r.Reply = cqMention.ReplaceAllString(r.Reply, "[at:$1]")
	r.Reply = strings.ReplaceAll(r.Reply, "[poke]", fmt.Sprintf("[poke:%d]", m.UserID))
	if strings.Contains(strings.ToLower(r.Reply), "[[noreply]]") && actionTag.MatchString(r.Reply) {
		*r = TaskResult{}
		return
	}
	if m.proactive {
		r.NoQuote = true
	}
	if !q.recalled[recallKey{group: m.GroupID, id: r.sourceQuote}].IsZero() {
		r.sourceQuote = 0
	}
	if m.pureQuote && !m.loopWarning && !r.NoQuote && m.IsGroup {
		r.Quote = r.sourceQuote
	}
	const base = '\ue000'
	const slots = 32
	clean := func(s string) string {
		return strings.Map(func(ch rune) rune {
			if ch == 0 || ch == 1 || ch >= base && ch < base+slots {
				return -1
			}
			return ch
		}, s)
	}
	slot := func(a inlineAction) string {
		if len(r.Inline) >= slots {
			return ""
		}
		r.Inline = append(r.Inline, a)
		return string(base + rune(len(r.Inline)-1))
	}
	extras := len(r.Images)
	layout := strings.TrimSpace(actionTag.ReplaceAllStringFunc(clean(r.Reply), func(raw string) string {
		match := actionTag.FindStringSubmatch(raw)
		tag, arg := match[1], match[2]
		if match[3] == "noquote" {
			r.NoQuote = true
			r.Quote = 0
			return ""
		}
		id := number(strings.TrimSpace(arg))
		switch tag {
		case "at":
			// 群友只能被回应本人。主人模式下，点名别人只走已复核的工具。
			inlineOwner := slices.Contains(q.cfg.OwnerQQ, m.UserID)
			if m.IsGroup && !m.proactive && !q.cfg.Tools.OwnerOnly && id > 0 && q.cfg.Interactions.Mentions && !q.cfg.Interactions.OwnerCommandOnly && !m.loopWarning && (m.UserID == id || inlineOwner && slices.ContainsFunc(m.groupContext, func(l line) bool { return l.user == id })) {
				r.Mention = id
				return slot(inlineAction{At: id})
			}
		case "reply":
			if !m.IsGroup || m.loopWarning || id == 0 {
				return ""
			}
			if id == m.messageID || id == r.sourceQuote && !m.proactive {
				r.NoQuote = false
				r.Quote = id
				return ""
			}
			if g == nil || !slices.ContainsFunc(m.groupContext, func(l line) bool { return l.id == id }) {
				if m.proactive {
					r.Err = context.Canceled
				}
				return ""
			}
			i := slices.IndexFunc(g.lines, func(l line) bool { return l.id == id })
			if i < 0 || m.proactive && g.serial-g.lines[i].serial > uint64(max(0, m.profile.staleness(q.cfg.Live()))) || !q.recalled[recallKey{group: m.GroupID, id: id}].IsZero() {
				if m.proactive {
					r.Err = context.Canceled
				}
				return ""
			}
			r.Quote = id
			r.NoQuote = false
		case "sticker", "image":
			if extras > 0 || len(r.Images) >= 6 || len(r.Inline) >= slots || !q.cfg.privateOwner(m) && len(r.Images) >= 2 {
				return ""
			}
			if tag == "image" && strings.HasPrefix(arg, "owner/") {
				if uri := q.cfg.ownerPicture(m, arg); uri != "" {
					r.Images = append(r.Images, uri)
					return slot(inlineAction{Image: len(r.Images)})
				}
				return ""
			}
			if !q.cfg.Interactions.Stickers {
				return ""
			}
			if tag == "image" {
				if filepath.Base(arg) != arg {
					return ""
				}
				arg = strings.TrimSuffix(arg, filepath.Ext(arg))
			}
			if stickerName.MatchString(arg) && q.cfg.stickerIndex()[arg] != "" {
				v, _ := q.native(Incoming{Text: "/a 贴纸 " + arg})
				if strings.HasPrefix(v.Native, "base64://") {
					r.Images = append(r.Images, v.Native)
					return slot(inlineAction{Image: len(r.Images)})
				}
			}
		case "poke":
			if q.cfg.Interactions.Poke && !m.loopWarning && id > 0 && id == m.UserID && (strings.Contains(m.Text, "戳我") || q.allowSocialPoke(m)) {
				r.Native = "poke"
			}
		}
		return ""
	}))
	r.Reply = strings.TrimSpace(clean(layout))
	if r.Err != nil {
		*r = TaskResult{}
		return
	}
	if (len(r.Images) > 0 || r.Native != "") && actionReceipt(r.Reply) {
		r.Reply = ""
		r.Inline = nil
	}
	if id, ok := modelFace(r.Reply); ok && r.Native == "" && len(r.Images) == 0 && q.cfg.Interactions.Stickers {
		r.Native = fmt.Sprintf("face:%d", id)
		r.NoQuote, r.Quote, r.Mention = true, 0, 0
		r.Reply = ""
		r.Current = Session{}
		return
	}
	if len(r.Inline) > 0 && (r.Reply != "" || strings.TrimSpace(clean(layout)) == "") {
		if m.proactive {
			r.Layout = layout
		} else {
			r.Layout = chatBubbles(layout)
		}
		if r.Background {
			r.Layout = fmt.Sprintf("[后台 #%d] %s", r.TaskID, r.Layout)
		}
	}
	if r.Reply == "" {
		r.Current = Session{}
	} else if !m.proactive {
		r.Reply = chatBubbles(r.Reply)
	}
}
func (p groupProfile) staleness(cfg *Config) int {
	if p.peerProactive || p.Stale > 0 {
		return p.Stale
	}
	return cfg.Proactive.MaxStaleness
}
func (p groupProfile) active(cfg *Config) bool {
	return cfg.Proactive.Enabled && (!p.peerProactive || p.Banter) && (p.ProactiveEnabled == nil || *p.ProactiveEnabled)
}
func override(n int, v *int) int {
	if v != nil {
		return *v
	}
	return n
}
func (q *QQ) cooldown(m Incoming, r *TaskResult) {
	if len(r.Images) == 0 || m.profile.ImageCooldown <= 0 {
		return
	}
	k := qqKey{m.GroupID, m.UserID}
	if m.IsGroup {
		k.user = 0
	}
	if q.imageSent == nil {
		q.imageSent = map[qqKey]time.Time{}
	}
	if time.Since(q.imageSent[k]) < time.Duration(m.profile.ImageCooldown)*time.Second {
		r.Images = nil
		r.Layout = ""
		r.Inline = nil
		if r.Reply == "" && !m.proactive {
			r.Reply = "图片发送冷却中，请稍后再试。"
		}
	} else {
		q.imageSent[k] = time.Now()
	}
}

// 平台入口在聊天模型调用之前运行，工具列表本身不能反映 QQ 实际可接收的内容。
func (cfg *Config) channelCapabilities(m Incoming, functions bool) string {
	readers := []string{"知乎回答和专栏", "贴吧首帖"}
	for _, r := range [][2]string{{"xhsscope", "小红书"}, {"biliscope", "B站"}, {"dyscope", "抖音"}, {"xscope", "X"}} {
		if info, e := os.Stat(filepath.Join(filepath.Dir(cfg.path), "scripts", "core", r[0])); e == nil && info.Mode().IsRegular() {
			readers = append(readers, r[1])
		}
	}
	description := "QQ 入口可以接收原视频并抽帧、图片、语音和文件，由程序预处理后给你。不要因为本轮尚未上传或工具列表里没有这些入口就说不支持。" + cfg.feedHelp()
	if len(readers) > 0 {
		description += "已安装" + strings.Join(readers, "、") + "公开分享读取器，可以发链接试读。登录、验证和网络限制可能阻止读取。未取得内容前不推测详情。"
	}
	if m.IsGroup {
		description += "在群里请对方 @ 你提问。"
		if cfg.Tools.Enabled && m.qq != nil && m.qq.groupDirectoryOwner(m) {
			if functions && m.lookup != nil {
				description += "当前提问人是管理员。用 qq_group_status 可核实当前模型和保留的群消息数。可直接查询本群真实成员、群资料、精华、群文件和文档预览。问名单、人数和文件时查对应工具，不凭活跃发言人猜。"
			} else {
				description += "本轮未接入群查询工具，管理员可直接发 /a QQ 成员 或 /a QQ 文件 查询，不凭发言记录猜。"
			}
		} else if m.qq != nil && m.qq.groupDirectoryMember(m) {
			if functions && m.lookup != nil && m.profile.contextEnabled(cfg, m.GroupID) {
				description += "群友可查本群成员、人数和群文件，也能让你阅读和总结群文件。请查实际名单，不凭发言记录猜。"
			} else {
				description += "群友可在本群 @ 我发 /a QQ 成员、/a QQ 文件 或 /a QQ 下载 文件名。"
			}
		}
		if cfg.Interactions.Mentions && len(cfg.OwnerQQ) == 1 && cfg.OwnerQQ[0] == m.UserID {
			description += "主人可以在群内 @ 你发 /a 点名 群名片或QQ号。"
			if functions && !cfg.Interactions.OwnerCommandOnly {
				description += "主人要求叫人、点名、at 或戳某位群友时用 qq_mention，直接让工具核实目标，不用文字模拟。"
			}
		} else {
			description += "普通群友不能指挥你点名或戳其他人。可以戳发言人自己。"
		}
	}
	if cfg.Interactions.Stickers {
		description += "可发 QQ 原生表情和已登记贴纸，贴在已有消息下的回应仅支持群聊。多个贴纸可按顺序夹在文字之间，贴纸只用已有名称。"
	}
	if cfg.Interactions.Poke {
		description += "可戳当前对话人。"
	}
	if cfg.MemoryDir != "" {
		description += "支持按聊天和用户隔离的记忆。"
	}
	if m.IsGroup {
		if m.profile.active(cfg) && m.profile.frequency(cfg) > 0 && (cfg.ManagedGroups || slices.Contains(cfg.Proactive.Groups, m.GroupID)) {
			description += "本群可偶尔无 @ 接话。"
		}
		if cfg.Interactions.ShareFollowupSecs > 0 {
			description += "可先发链接，再由同一人紧接着 @ 你追问。读不到原文、评论或视频时说明实际读到的范围。"
		}
		if cfg.groupPrivateLookup(m) {
			description += "管理员可直接 @ 我发 /a 私人资料 问题，独立读取专用目录，结果只发给其本人私聊。群里不能展示目录内容、代发或审批。"
		} else {
			description += "群聊不能读私人目录、代发或审批。"
		}
	} else if cfg.privateOwner(m) {
		if functions {
			description += "管理员私聊，申请列表用 owner_pending，需求转交用 owner_requests，后台查询用 owner_jobs。有 owner_manage 时群设置、切换模型、主动关心用该工具，审批、代发、黑名单和白名单变更先用它生成预览，只有本人另发确认码才执行。发布、同步、清缓存及生活记录写入由本人发命令，查用法调用 qq_help。可查群和好友、指定群成员、精华、历史、群文件、导出记录、管理白名单黑名单、设置群和运行后台任务。私聊可指定群号或完整群名。查过后可在同一会话接着问该群。"
			description += "可按要求读取授权资料、发指定图片、排版出图。"
		} else {
			description += "管理员可直接发 /a 帮助 查看命令。本轮没有接入 QQ 查询和专用资料目录工具，不要声称能直接调用。"
		}
		if cfg.Jobs.Progress {
			description += "长任务可主动报进度，后台可并发、汇总和恢复。"
		}
		if cfg.Jobs.Wakeup {
			description += "后台任务可主动通知结果。"
		}
		if cfg.Features.Outbound && len(cfg.OwnerQQ) == 1 {
			description += "可私聊用 /a 关心 开启 HH:MM 话题 约定每日主动问候，随时关闭。"
		}
		description += cfg.ownerActionHelp()
	} else {
		description += "普通私聊不提供管理员工具。"
	}
	if cfg.allowImageSearch(m) {
		description += "对方可以直接用文字请求搜索公开图片。明确要求以图搜图时，将 /a 搜图 和单张图片一起发，图片会交给第三方搜索引擎。只发图片不会触发搜图。"
	}
	return description + "\n只有问到能力或用法才介绍。聊天里聊兴趣、开玩笑时不必介绍功能。已有用法时直接回答，缺少信息再查帮助，区分能做、已执行和已收到结果；没有真实执行回执时绝不声称成功。"
}
