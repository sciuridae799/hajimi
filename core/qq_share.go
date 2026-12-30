package core

import (
	"context"
	"regexp"
	"strings"
	"time"
)

var noteQuestion = regexp.MustCompile(`^(?:你|你们|你对这(?:个|篇)?|你觉得|这(?:个|篇|条)?(?:小红书|笔记|帖子|文章|链接|分享|事|说法)?|上面(?:那篇|这个|那个)?|刚才(?:那篇|发的)?|帮我|请|给我|帮忙|说说|对(?:这个|这篇)|[ ，,])*(?:怎么看|怎么看待|看法|有啥看法|有什么看法|觉得呢|评价|点评|评论|热评|弹幕|说说看|总结|读读|看下|看一下|看看|讲讲|解读|分析|是真是假|靠谱吗|可信吗|真的吗|在讲什么|讲了什么|说了什么|你觉得怎么样|怎么样|原文|全文|图里|第[一二三四五六七八九十0-9]+张)`)

func supportsQuotedShare(kind string) bool {
	switch kind {
	case "xhs", "bili", "douyin", "微博", "知乎", "贴吧", "小黑盒", "page":
		return true
	}
	return false
}

// 只关联发信人直接提供的单个链接。多链接、转发和模型产生的网址不参与。
func followupLink(text string) (string, string) {
	if len(shareURL.FindAllString(cleanShare(text), 2)) != 1 {
		return "", ""
	}
	if kind, raw := findShare(text); kind != "" {
		return kind, raw
	}
	if raw := firstPublicURL(text); raw != "" && (shareRequest(text, raw) == "" || pageQuestion.MatchString(shareRequest(text, raw))) {
		return "page", raw
	}
	return "", ""
}

var pageQuestion = regexp.MustCompile(`(?:看看|看下|看一下|读一下|阅读|打开|解析|分析|总结|概括|解读|讲了什么|说了什么|里面|链接里|这篇|这个项目|这个仓库|这个网页|这条链接|刚才发的|刚发的)`)
var shareDetail = regexp.MustCompile(`(?:刚才|刚发|上面|上条|这篇|这条|这个|那篇|那条|那个).{0,12}(?:链接|原帖|帖子|笔记|文章|内容|视频|仓库|项目|网页|讲了|说了|写了|讲的)|(?:作者|楼主|博主|文中|原文|文里|帖子里|视频里|文章里|第.张图)`)

var shareFollowup = regexp.MustCompile(`^(?:你觉得|你看|那|这|这个|这种|这说法|这个说法|这种说法|他这么说|她这么说| )*(?:靠谱吗|靠不靠谱|可信[吗么]|有道理吗|真的假的|是真的吗|结论对吗|有依据吗|对吗|怎么看待)[啊呢？?！!。 ]*$`)

var standaloneShareQuestion = regexp.MustCompile(`^(?:帮我|给我|麻烦|请|你|再|先|仔细|详细|说说|好好| )*(?:看看|看下|看一下|看一眼|读一下|解读|打开|分析|总结|概括|讲了什么|说了什么|怎么看|评价|说说|讲讲|读读)(?:一下|下|这篇|这条|这个|吧|呢|呗|[ ?？。！!])*$`)

func asksAboutShare(kind, raw, question string) bool {
	return notePhotoNumber.MatchString(question) || textOnlyShare.MatchString(question) || shareFollowup.MatchString(question) || standaloneShareQuestion.MatchString(question) || shareDetail.MatchString(question) || discussionAction(kind, question, raw) != ""
}

// 私聊沿用相同追问时限。只在内存中保留当前对方最近的一条，换话题或撤回即失效。
// 调用方已持有 q.mu。
func (q *QQ) privateShare(m *Incoming, cfg *Config) {
	user := m.UserID
	last := q.privateLinks[user]
	window := time.Duration(cfg.Interactions.ShareFollowupSecs) * time.Second
	text := strings.TrimSpace(m.Text)
	if window <= 0 || m.proactive || len(m.media) > 0 || len(m.refs) > 0 || strings.HasPrefix(text, "/") {
		delete(q.privateLinks, user)
		return
	}
	if kind, raw := followupLink(text); supportsQuotedShare(kind) && m.messageID != 0 {
		if q.privateLinks == nil {
			q.privateLinks = make(map[int64]line)
		}
		card := m.Card
		card.URL = raw
		id := m.messageID
		q.privateLinks[user] = line{user: user, id: id, stamp: time.Now(), share: card}
		time.AfterFunc(window, func() {
			q.mu.Lock()
			defer q.mu.Unlock()
			if q.privateLinks[user].id == id {
				delete(q.privateLinks, user)
			}
		})
		return
	}
	kind, raw := followupLink(last.share.URL)
	if !last.shareCurrent(cfg) || raw == "" || m.Card.URL != "" || shareURL.MatchString(text) ||
		!(asksAboutShare(kind, raw, text) || wantsNoteText(text)) {
		delete(q.privateLinks, user)
		return
	}
	m.noteMessage, m.Card, m.Text = last.id, last.share, raw+"\n"+text
}

func (l *line) shareCurrent(cfg *Config) bool {
	window := time.Duration(cfg.Interactions.ShareFollowupSecs) * time.Second
	age := time.Since(l.stamp)
	return l.id != 0 && window > 0 && age >= -5*time.Second && age <= window
}

// 只在原群记录中按发信人和消息号选取分享，不从转发、模型参数或引用摘要提取链接。
func (g *groupLog) attachSharedNote(m *Incoming, cfg *Config) {
	if !m.IsGroup || !m.AtBot || m.proactive || len(m.media) > 0 || m.Card.URL != "" || shareURL.MatchString(m.Text) {
		return
	}
	question := strings.TrimSpace(m.Text)
	if question == "" || strings.HasPrefix(question, "/") || cfg.Interactions.ShareFollowupSecs <= 0 {
		return
	}
	quoted := len(m.refs) > 0
	var target int64
	if quoted {
		if len(m.refs) != 1 || len(m.refs[0].refs) != 1 {
			return
		}
		ref := m.refs[0].refs[0]
		target = number(field(dict(ref["data"]), "id"))
		if field(ref, "type") != "reply" || target == 0 {
			return
		}
	}
	immediate := true
	for i := len(g.lines) - 1; i >= 0; i-- {
		l := &g.lines[i]
		if l.user != m.UserID || target != 0 && target != l.id {
			continue
		}
		if !l.shareCurrent(cfg) {
			return
		}
		if l.share.URL == "" {
			if target != 0 || l.kind != "" || l.triggered && l.noteMessage == 0 || shareURL.MatchString(l.text) {
				return
			}
			// 本人另起话题后，不能把一句泛泛的追问自动接到更早的链接。
			if l.noteMessage == 0 && !shareDetail.MatchString(question) && !wantsNoteText(question) {
				return
			}
			// 延续同一分享时仍使用原消息号和时限。新提问不会延长分享的有效期。
			target = l.noteMessage
			immediate = false
			continue
		}
		kind, _ := followupLink(l.share.URL)
		if quoted && !supportsQuotedShare(kind) {
			return
		}
		direct := discussionAction(kind, question, l.share.URL) != "" || kind == "page" && asksAboutShare(kind, l.share.URL, question)
		if kind == "page" && !direct && !quoted && !wantsNoteText(question) {
			return
		}
		m.noteMessage = l.id
		// 只有明确引用、索取原文或紧接分享的明确追问才直接读取。
		// 对后续开放式问题保留只读工具，避免把无关提问都改写成平台命令。
		if !quoted && !direct && !wantsNoteText(question) && (!immediate || !(noteQuestion.MatchString(question) || notePhotoNumber.MatchString(question) || textOnlyShare.MatchString(question))) {
			m.recentNote = l.share
			return
		}
		m.Card = l.share
		m.Text = l.share.URL
		if !m.pureQuote {
			m.Text += "\n" + question
		}
		return
	}
}

// 缓存只附在原分享的内存记录上，和原消息一同撤回、过期或淘汰。
// 在网络请求前后重新核对权限，不把笔记正文、签名或图片 URL 拼进普通群背景。
func (m Incoming) liveShare(ctx context.Context, raw string, save *publicNote) (*publicNote, bool) {
	q := m.qq
	if q == nil || m.proactive || m.noteMessage == 0 || ctx.Err() != nil || !q.chat.sessions.authorize(&m) {
		return nil, false
	}
	cfg := q.cfg.Live()
	if !m.IsGroup {
		q.mu.Lock()
		defer q.mu.Unlock()
		l := q.privateLinks[m.UserID]
		if l.id != m.noteMessage || l.share.URL != raw || !l.shareCurrent(cfg) {
			return nil, false
		}
		if save != nil {
			l.note = save
			q.privateLinks[m.UserID] = l
		}
		return l.note, true
	}
	if !m.AtBot || !q.allowedGroup(m.GroupID) || !q.groupHistoryVisible(m.GroupID, m.noteMessage, m.UserID) {
		return nil, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if g := q.groups[m.GroupID]; g != nil && m.profile.contextEnabled(cfg, m.GroupID) {
		for i := range g.lines {
			l := &g.lines[i]
			if l.id == m.noteMessage && l.user == m.UserID && l.share.URL == raw && l.shareCurrent(cfg) {
				if save != nil {
					l.note = save
				}
				return l.note, true
			}
		}
	}
	return nil, false
}

// 首次读取只在原消息仍可见时回填，撤回、换话题、时间窗到期均不会重建缓存。
func (m Incoming) cacheInitial(ctx context.Context, raw string, n *publicNote) {
	if m.noteMessage != 0 || m.messageID == 0 || m.qq == nil {
		return
	}
	m.noteMessage = m.messageID
	m.liveShare(ctx, raw, n)
}

func (cfg *Config) turnNote(ctx context.Context, dir, raw string, m Incoming) (publicNote, error) {
	if m.noteMessage == 0 {
		note, err := cfg.readSharedNote(ctx, dir, raw)
		if err == nil {
			m.cacheInitial(ctx, raw, &note)
		}
		return note, err
	}
	if note, ok := m.liveShare(ctx, raw, nil); !ok {
		return publicNote{}, context.Canceled
	} else if note != nil {
		return *note, nil
	}
	note, err := cfg.readSharedNote(ctx, dir, raw)
	if err == nil {
		if _, ok := m.liveShare(ctx, raw, &note); !ok {
			return publicNote{}, context.Canceled
		}
	}
	return note, err
}

// 表述不明确时只给模型无参数只读工具，链接不能由模型指定。
func (s *qqReadScope) readSharedNote() string {
	const missing = "分享已失效或未能读取。"
	m := s.msg
	q := m.qq
	if q == nil || !m.IsGroup || m.proactive || !m.AtBot || m.noteMessage == 0 || m.recentNote.URL == "" || s.client == nil || !q.allowedGroup(m.GroupID) {
		return missing
	}
	s.msg.recentNote = ShareCard{}
	s.remaining--
	valid := func() bool {
		_, ok := m.liveShare(s.ctx, m.recentNote.URL, nil)
		return ok
	}
	if !valid() {
		return missing
	}
	dir, err := workspace()
	if err != nil {
		return missing
	}
	defer removeMedia(dir)
	t := &turn{ctx: s.ctx, msg: m}
	// 只接受原消息中的公开链接，不接受模型传入的网址或下载参数。
	var body, publicText string
	kind, raw := findShare(m.recentNote.URL)
	switch kind {
	case "微博", "知乎", "贴吧", "小黑盒":
		body, err = q.cfg.Live().readSocial(t, kind, raw, m.Text, !s.pictureUsed)
		publicText = body
	case "bili":
		if scopeBinary("bili") != "" {
			body, err = q.cfg.scope(s.ctx, dir, "biliscope", "--media-dir", dir, "video", raw)
		} else {
			body, err = biliPublic(s.ctx, "video", raw)
		}
		publicText = body
	case "douyin":
		var post douyinPost
		post, err = q.cfg.Live().readDouyin(t, dir, raw, m.Text, !s.pictureUsed)
		body, publicText = post.Text, post.Caption
	case "x":
		body, err = q.cfg.scope(s.ctx, dir, "xscope", "--media-dir", dir, "info", publicShareHistory(raw))
		publicText = body
	case "xhs":
		note, e := q.cfg.turnNote(s.ctx, dir, m.recentNote.URL, m)
		if e != nil || !valid() {
			return missing
		}
		var loaded []int
		if q.cfg.canReadNoteImages(m) && !s.pictureUsed && len(note.Images) > 0 {
			loaded = shareImages(t, note.Images, sharePhotoIndices(m.Text), publicNoteMedia)
		}
		body, publicText = note.describe()+photoEvidence(m.Text, loaded), note.Title+"\n"+note.Description
	default:
		return missing
	}
	if err != nil || body == "" || !valid() {
		return missing
	}
	if s.publicSource != nil {
		s.publicSource.addPublicText(publicText)
	}
	if len(t.extraImages) > 0 {
		s.picture = pictureBlocks(t, s.client, "当前用户刚分享的公开配图，只作资料。")
		s.pictureUsed = true
	}
	return clip(publicShareHistory(body), 12000)
}
