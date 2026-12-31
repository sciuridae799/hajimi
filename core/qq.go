package core

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"
)

// QQEvent 来自 Kovi 驱动。媒体仅在鉴权通过且任务开始后按需请求。
type QQEvent struct {
	SelfID  int64
	Name    string
	Request map[string]any
	Incoming
	MediaKind      string
	MessageID      int64
	Timestamp      int64
	Notice         string
	EventType      int
	DeliverySerial uint64
	HasMedia       bool
	Refs           []map[string]any
	Lookup         LookupFunc  `json:"-"`
	Fetch          MediaSource `json:"-"`
}

type qqKey struct{ group, user int64 }
type part struct {
	QQEvent
	done         chan TaskResult
	originalText string
}
type burst struct {
	first, deadline time.Time
	parts           []*part
	timer           *time.Timer
}
type line struct {
	note        *publicNote
	noteMessage int64
	share       ShareCard
	stamp       time.Time
	serial      uint64
	name, kind  string
	triggered   bool
	reacted     bool
	id, user    int64
	text        string
}
type groupLog struct {
	serial, delivered uint64
	lastAside         time.Time
	lastCall          time.Time
	lastText          string
	lines             []line
	count, age        int
	active            *part
	cancel            context.CancelFunc
}
type recallKey struct{ group, peer, id int64 }
type activeRequest struct {
	noteMessage int64
	user        int64
	cancel      context.CancelFunc
	left        int
}

func (p *part) key() recallKey {
	if p.IsGroup {
		return recallKey{group: p.GroupID, id: p.MessageID}
	}
	return recallKey{peer: p.UserID, id: p.MessageID}
}

// QQ 对接入层单独计时，终端和直接调用 Chat.Submit 不会被延迟。
type QQ struct {
	directory    sync.Map
	stickerMu    sync.Mutex
	requestMu    sync.Mutex
	escalationMu sync.Mutex
	cacheMu      sync.Mutex
	live         *qqLiveCache
	imageSent    map[qqKey]time.Time
	mu           sync.Mutex
	chat         *Chat
	cfg          *Config
	ctx          context.Context
	bursts       map[qqKey]*burst
	groups       map[int64]*groupLog
	privateLinks map[int64]line
	running      map[recallKey]*activeRequest
	recalled     map[recallKey]time.Time
	loops        map[qqKey]*loopPeer
}

func (c *Chat) QQ(ctx context.Context) *QQ {
	q := &QQ{chat: c, cfg: c.sessions.config, ctx: ctx, bursts: make(map[qqKey]*burst), groups: make(map[int64]*groupLog),
		running: make(map[recallKey]*activeRequest), recalled: make(map[recallKey]time.Time)}
	q.initLiveCache()
	return q
}

// 与原版 proactive_trigger_probability 同一离散 Rayleigh 分布。
func triggerChance(n, frequency int) float64 {
	f := max(frequency, 2)
	x := n - f/4
	if x <= 0 {
		return 0
	}
	scale := (float64(f-f/4) - 0.5) * 2 / math.Sqrt(math.Pi)
	return min(0.999999, 1-math.Exp(-(2*float64(x)-1)/(scale*scale)))
}

func (q *QQ) Submit(e QQEvent) <-chan TaskResult {
	cfg := q.cfg.Live()
	if e.Notice == "recall" {
		// 释放 QQ 锁后再同步清理磁盘缓存。
		defer q.recallHistory(e.GroupID, e.UserID, e.MessageID)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	done := make(chan TaskResult, 1)
	p := &part{QQEvent: e, done: done, originalText: e.Text}
	key := qqKey{e.GroupID, e.UserID}
	if e.Notice == "delivery" {
		if g := q.groups[e.GroupID]; g != nil && e.EventType == 1 && e.DeliverySerial <= g.serial {
			g.delivered = max(g.delivered, e.DeliverySerial)
		}
		if peer := q.loops[key]; peer != nil && peer.lastID == p.MessageID {
			if p.EventType == 0 {
				peer.last = time.Time{}
				peer.waiting = false
			} else {
				peer.last = time.Now()
			}
		}
		close(done)
		return done
	}
	if e.Notice == "gray_tip" {
		go q.recordNotice(e.Request)
		close(done)
		return done
	}
	if e.Notice == "request" {
		go q.receiveRequest(e.Request, e.Lookup)
		close(done)
		return done
	}
	if e.Notice != "" {
		q.notice(key, p)
		close(done)
		return done
	}
	if !q.chat.sessions.authorize(&p.Incoming) || time.Since(q.recalled[p.key()]) < 5*time.Minute {
		close(done)
		return done
	}
	p.lookup, p.messageID, p.selfID, p.qq = p.Lookup, p.MessageID, p.SelfID, q
	if q.confirmAction(p) {
		return done
	}
	q.rememberName("user", p.UserID, p.Name)
	aside := p.IsGroup && p.profile.active(cfg) && p.profile.frequency(cfg) > 0 && (cfg.ManagedGroups || slices.Contains(cfg.Proactive.Groups, p.GroupID))
	keepContext := p.IsGroup && (p.profile.contextEnabled(cfg, p.GroupID) || aside && p.profile.peerProactive)
	if p.IsGroup && !keepContext {
		if old := q.groups[p.GroupID]; old != nil && old.active != nil {
			old.cancel()
		}
		delete(q.groups, p.GroupID)
	}
	if !p.IsGroup && !cfg.privateOwner(p.Incoming) && !p.HasMedia && len(e.Refs) == 0 && (isAutoGreeting(p.Text) || q.cachedName("greeting", p.UserID) == strings.TrimSpace(p.Text) && strings.TrimSpace(p.Text) != "") {
		q.directory.Delete(fmt.Sprint("greeting", p.UserID))
		close(done)
		return done
	}
	if p.IsGroup {
		p.groupName = q.cachedName("group", p.GroupID)
	}
	if q.qqCommand(p) {
		return done
	}
	if action, ok := q.native(p.Incoming); ok {
		done <- TaskResult{SessionResult: action}
		close(done)
		return done
	}
	if p.IsGroup {
		q.observePeer(p.Incoming, time.Now())
	}
	if reply, handled := q.adminCommand(p.Incoming); handled {
		done <- TaskResult{SessionResult: SessionResult{Reply: reply}}
		close(done)
		return done
	}
	if len(p.Refs) > 0 && p.Lookup != nil {
		p.pureQuote = p.IsGroup && !p.HasMedia && strings.TrimSpace(mentionOnly.ReplaceAllString(p.Text, "")) == ""
		p.refs = []referenceSource{{p.Refs, q.historyLookup(p.Lookup, p.GroupID, p.UserID), p.GroupID, p.UserID}}
		if strings.TrimSpace(p.Text) == "" && !p.HasMedia {
			p.Text = "结合上文回应这条引用。合并转发可以简短概括，内容不全时直说。"
		}
	}
	mediaOnly := p.HasMedia && strings.TrimSpace(p.Text) == ""
	if p.HasMedia {
		p.media = []MediaSource{p.Fetch}
		if strings.TrimSpace(p.Text) == "" {
			switch p.MediaKind {
			case "sticker":
				p.Text = "对方只发了表情包。结合画面和上文决定是否接话，不要逐项解说。"
			case "image":
				p.Text = "对方只发了图片。结合上文回应，意图不清时先说最值得注意的细节。"
			case "record":
				p.Text = "直接回应这段语音里的话。"
			default:
				p.Text = "请分析附件。"
			}
		}
	}
	if p.IsGroup && p.AtBot && strings.TrimSpace(p.Text) == "" {
		p.Text = "群友只提及了你。简单应一声，等对方接着说。"
	}
	cmd, direct := ParseIncoming(p.Incoming)
	b := q.bursts[key]
	// 同一人刚 @ 后的连续补充可省略重复 @，不吸收其他人的消息或命令。
	if !direct && b != nil && !strings.HasPrefix(strings.TrimSpace(p.Text), "/") {
		p.AtBot = true
		cmd, direct = ParseIncoming(p.Incoming)
	}
	var g *groupLog
	if keepContext {
		g = q.groups[p.GroupID]
		if g == nil {
			g = &groupLog{}
			q.groups[p.GroupID] = g
		}
		if g.active != nil {
			g.age++
			if direct || g.age > g.active.profile.staleness(cfg) {
				g.cancel()
			}
		}
		if !direct && strings.TrimSpace(p.Text) != "" && !strings.HasPrefix(strings.TrimSpace(p.Text), "/") {
			pc := cfg.Proactive
			pc.Frequency = p.profile.frequency(cfg)
			eligible := aside && g.canInterject(p) && g.active == nil
			// 主动插话单独计数，普通 @ 问答只取消正在生成的插话。
			called := eligible && namedQuestion(cfg.BotName, p.Text)
			if eligible && !called {
				g.count++
			}
			if called && time.Since(g.lastCall) >= time.Duration(max(max(1, cfg.Interactions.CallCooldownSecs), p.profile.AsideCooldown))*time.Second ||
				eligible && !called && rand.Float64() < triggerChance(g.count, pc.Frequency) {
				p.proactive, p.AtBot = true, true
				if p.HasMedia {
					p.media = []MediaSource{asidePicture(p.Fetch)}
					if mediaOnly {
						p.Text = "群友发来一张图或表情包，没有提问。"
					}
				}
				if called {
					g.lastCall = time.Now()
				} else {
					g.count = 0
				}
				q.start([]*part{p}, g)
			} else {
				close(done)
			}
			g.add(p, cfg)
			return done
		}
	}
	if !direct {
		close(done)
		return done
	}
	if cmd.Kind == Help {
		done <- TaskResult{SessionResult: SessionResult{Command: cmd, Reply: q.help(p.Incoming, cmd.Argument)}}
		close(done)
		return done
	}
	// 自然分享沿用同一发言人的防抖队列，给“评价一下”等补充留出时间。
	share := cmd.Kind == Platform && strings.HasPrefix(cmd.Argument, "xhs ")
	pendingShare := b != nil && slices.ContainsFunc(b.parts, func(v *part) bool { return detectShare(v.Text) == "xhs" })
	// 平台阅读只使用链接和文字，附件、引用仍单独走原来的处理流程。
	if b != nil && (share && slices.ContainsFunc(b.parts, func(v *part) bool { return v.HasMedia || len(v.Refs) > 0 }) ||
		pendingShare && (p.HasMedia || len(p.Refs) > 0)) {
		q.flush(key, b)
		b, pendingShare = nil, false
	}
	if (cmd.Kind != Ask && !share) || strings.HasPrefix(strings.TrimSpace(p.Text), "/a") || (!share && !pendingShare && q.busy(p.Incoming)) {
		if b != nil {
			if cmd.Kind == Stop {
				q.clear(key, b)
				if cmd.Argument == "" {
					done <- TaskResult{SessionResult: SessionResult{Command: cmd, Reply: "已停止待处理的消息。"}}
					close(done)
					return done
				}
			} else {
				q.flush(key, b)
			}
		}
		q.start([]*part{p}, g)
		return done
	}
	if b == nil {
		b = &burst{first: time.Now()}
		q.bursts[key] = b
	}
	b.parts = append(b.parts, p)
	wait := override(cfg.DebounceTextMS, p.profile.TextMS)
	if p.HasMedia || share {
		wait = override(cfg.DebounceMediaMS, p.profile.MediaMS)
		if p.IsGroup && p.profile.MediaMS == nil && !share {
			wait = min(wait, 2500)
		}
	} else if p.IsGroup && p.profile.TextMS == nil {
		wait = min(wait, 1200)
	}
	if wait <= 0 || len(b.parts) >= 16 {
		q.flush(key, b)
	} else {
		capMS := override(cfg.DebounceMaxMS, p.profile.MaxMS)
		if capMS > 0 {
			capMS = max(capMS, wait)
		}
		q.delay(key, b, wait, capMS)
	}
	return done
}

func (q *QQ) busy(msg Incoming) bool {
	key, _ := msg.chatKey()
	v, ok := q.chat.chats.Load(key)
	if !ok {
		return false
	}
	s := v.(*scheduler)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.front != nil
}

func (p groupProfile) contextEnabled(cfg *Config, id int64) bool {
	if p.contextSet || p.Context > 0 {
		return p.Context > 0
	}
	return cfg.GroupContextDefaultLimit > 0 && (cfg.ManagedGroups || slices.Contains(cfg.GroupContextGroups, id))
}

func (g *groupLog) add(p *part, cfg *Config) {
	// 重连后 OneBot 可能重发已经恢复的消息，不能重复入队或延长追问时限。
	if p.MessageID != 0 && slices.ContainsFunc(g.lines, func(l line) bool { return l.id == p.MessageID }) {
		return
	}
	stamp := time.Now()
	if p.Timestamp > 0 {
		stamp = time.Unix(p.Timestamp, 0)
	}
	text := strings.TrimSpace(p.Text)
	if p.qq != nil {
		text = strings.TrimSpace(p.originalText)
	}
	if strings.HasPrefix(text, "/") {
		return
	}
	if text == "" && p.Card.URL != "" {
		text = p.Card.URL
	}
	for _, ref := range p.Refs {
		if field(ref, "type") == "reply" {
			if id := number(field(dict(ref["data"]), "id")); id != 0 {
				text = fmt.Sprintf("[回复#%d] %s", id, text)
				break
			}
		}
	}
	body := []rune(publicShareHistory(text))
	g.serial++
	var card ShareCard
	if !p.HasMedia && len(p.Refs) == 0 {
		source := text
		if p.Card.URL != "" {
			source = p.Card.URL
		}
		if kind, raw := followupLink(source); kind != "" && len(raw) <= 4096 && (supportsQuotedShare(kind) || !p.AtBot && !p.ReplyToBot) {
			card = p.Card
			card.URL = raw
		}
	}
	g.lines = append(g.lines, line{share: card, noteMessage: p.noteMessage, id: p.MessageID, user: p.UserID, triggered: (p.AtBot || p.ReplyToBot) && !p.proactive, text: string(body[:min(len(body), 1000)]), name: clip(p.Name, 32), stamp: stamp, serial: g.serial, kind: p.MediaKind})
	if len(g.lines) > 200 {
		g.lines = g.lines[len(g.lines)-200:]
	}
	if p.qq != nil {
		entry := g.lines[len(g.lines)-1]
		if p.HasMedia && entry.kind == "" {
			entry.kind = "media"
		}
		p.qq.cacheGroupLine(p.GroupID, entry)
	}
}

// 热更新忽略名单后，过滤已缓存的消息再计算条数。同一发言人每次只读一次档案。
func (g *groupLog) pruneIgnored(cfg *Config) {
	if cfg.ProfilesPath == "" {
		return
	}
	ignored := make(map[int64]bool)
	g.lines = slices.DeleteFunc(g.lines, func(l line) bool {
		if _, seen := ignored[l.user]; !seen {
			ignored[l.user] = cfg.ignoredPeer(l.user)
		}
		return ignored[l.user]
	})
}

func (g *groupLog) context(cfg *Config, m *Incoming) {
	g.pruneIgnored(cfg)
	n := cfg.GroupContextDefaultLimit
	if m.profile.Context > 0 || m.profile.contextSet {
		n = m.profile.Context
	}
	if m.proactive && m.profile.ProactiveContext > 0 {
		n = m.profile.ProactiveContext
	}
	cap := cfg.GroupContextMaxChars
	if m.profile.MaxChars > 0 {
		cap = m.profile.MaxChars
	}
	if n <= 0 || cap <= 0 {
		return
	}
	cap = min(cap, 30000)
	// 普通背景最多按群配置展示，至少给最近十条留出份额。图片与分享另按原消息号定位。
	n = min(n, 200, (cap+1)/2)
	if !m.proactive {
		n = min(n, max(10, cap/80))
		g.attachRecentPictures(m)
	}
	var blocked []int64
	if m.qq != nil && m.qq.chat != nil {
		manager := m.qq.chat.sessions
		manager.mu.RLock()
		blocked = slices.Clone(manager.state.Blocked)
		manager.mu.RUnlock()
	}
	var rows [][]rune
	for i := len(g.lines) - 1; i >= 0 && len(rows) < n; i-- {
		l := g.lines[i]
		if l.id != 0 && l.id == m.messageID || l.text == "" && l.kind == "" ||
			slices.Contains(blocked, l.user) || slices.Contains(cfg.IgnoredUsers, l.user) {
			continue
		}
		age := len(g.lines) - 1 - i
		if m.proactive && !m.profile.peerProactive && age >= m.profile.staleness(cfg) {
			continue
		}
		tag := ""
		if l.serial > g.delivered {
			tag = "新增 "
		}
		if l.triggered {
			tag += "对我说 "
		}
		if l.kind != "" {
			tag += "[" + l.kind + "] "
		}
		if age < 3 {
			tag += "近期 "
		} else if m.proactive {
			tag += fmt.Sprintf("距今%d条 ", age+1)
		}
		row := fmt.Sprintf("%s%s #%d 用户%d %s: %s", tag, l.stamp.UTC().Add(8*time.Hour).Format("15:04:05"), l.id, l.user, l.name, l.text)
		rows = append(rows, []rune(row))
		l.share, l.note, l.noteMessage = ShareCard{}, nil, 0
		m.groupContext = append(m.groupContext, l)
	}
	// 先均分可用字数，短消息没用完的额度优先补给最近的长消息。
	if len(rows) == 0 {
		return
	}
	left := cap - (len(rows) - 1)
	quota := left / len(rows)
	for _, row := range rows {
		left -= min(len(row), quota)
	}
	formatted := make([]string, len(rows))
	for i, row := range rows {
		size := min(len(row), quota+left)
		left -= max(0, size-quota)
		formatted[len(rows)-1-i] = string(row[:size])
	}
	m.contextText = strings.Join(formatted, "\n")
}

func (q *QQ) delay(k qqKey, b *burst, wait, capMS int) {
	if b.timer != nil {
		b.timer.Stop()
	}
	d := time.Duration(wait) * time.Millisecond
	if capMS > 0 {
		d = min(d, time.Until(b.first.Add(time.Duration(capMS)*time.Millisecond)))
	}
	b.deadline = time.Now().Add(d)
	var timer *time.Timer
	timer = time.AfterFunc(d, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.bursts[k] == b && b.timer == timer {
			q.flush(k, b)
		}
	})
	b.timer = timer
}
func (q *QQ) clear(k qqKey, b *burst) {
	if b.timer != nil {
		b.timer.Stop()
	}
	delete(q.bursts, k)
	for _, p := range b.parts {
		close(p.done)
	}
}
func (q *QQ) flush(k qqKey, b *burst) {
	if b.timer != nil {
		b.timer.Stop()
	}
	delete(q.bursts, k)
	q.start(b.parts, q.groups[k.group])
}

func (q *QQ) start(parts []*part, g *groupLog) {
	cfg := q.cfg.Live()
	first := parts[0]
	msg := first.Incoming
	for _, p := range parts[1:] {
		msg.pureQuote = false
		msg.Text += "\n" + p.Text
		msg.media = append(msg.media, p.media...)
		msg.refs = append(msg.refs, p.refs...)
	}
	peer, drop := q.checkLoop(msg, time.Now())
	if drop {
		for _, p := range parts {
			close(p.done)
		}
		return
	}
	strip := peer != nil && peer.strip
	msg.loopWarning = strip
	if strip {
		msg.loopHint = fmt.Sprintf("对方连续引用 %d 次，快速回复 %d 次。别再点名、引用或追问。", peer.consecutive, peer.fast)
	}
	var serial uint64
	if !msg.IsGroup {
		q.privateShare(&msg, cfg)
	}
	if g != nil {
		if msg.proactive || msg.profile.contextEnabled(cfg, msg.GroupID) {
			g.attachSharedNote(&msg, cfg)
			g.context(cfg, &msg)
		}
		if !msg.proactive {
			for _, p := range parts {
				if !strings.HasPrefix(strings.TrimSpace(p.Text), "/") {
					p.noteMessage = msg.noteMessage
					g.add(p, cfg)
				}
			}
		}
		serial = g.serial
	}
	ctx, cancel := context.WithCancel(q.ctx)
	if msg.proactive {
		g.active, g.age, g.cancel = first, 0, cancel
	}
	job := &activeRequest{user: first.UserID, cancel: cancel, noteMessage: msg.noteMessage}
	for _, p := range parts {
		if q.running[p.key()] != job {
			q.running[p.key()] = job
			job.left++
		}
	}
	result := q.chat.Submit(ctx, msg)
	go func() {
		r := <-result
		// QQ 主会话分叉后旧任务只存入原会话，避免迟到的结果抢话或执行动作。
		if r.Background {
			r = TaskResult{}
		}
		reacted := q.modelReaction(ctx, msg, &r)
		q.mu.Lock()
		defer q.mu.Unlock()
		if msg.recentNote.URL != "" && !r.shareRead {
			if g == nil {
				if q.privateLinks[msg.UserID].id == msg.noteMessage {
					delete(q.privateLinks, msg.UserID)
				}
			} else {
				for i := range g.lines {
					l := &g.lines[i]
					if l.user == msg.UserID && l.noteMessage == msg.noteMessage {
						for _, p := range parts {
							if l.id == p.MessageID {
								l.noteMessage = 0
								break
							}
						}
					}
				}
			}
		}
		// 撤回首条时，把回复交给本批仍然存在的第一条，避免引用已撤回消息。
		var recipient *part
		for _, p := range parts {
			if q.running[p.key()] == job {
				if recipient == nil {
					recipient = p
					msg.messageID = p.MessageID
				}
				delete(q.running, p.key())
			}
		}
		if ctx.Err() != nil || (msg.proactive && r.Err != nil) {
			r = TaskResult{}
		} else if r.Err == nil && silentReply(r.Reply) {
			r = TaskResult{SessionResult: SessionResult{Images: r.Images, NoQuote: true}}
		}
		cancel()
		if peer != nil {
			peer.waiting = false
			if r.Err == nil && r.Reply != "" {
				peer.lastID = msg.messageID
				peer.last = time.Now()
				peer.seen = peer.last
				peer.interrupted = false
			}
		}
		r.Short = msg.profile.Short
		r.NoQuote = strip || r.NoQuote
		q.decorate(msg, g, &r)
		if msg.proactive {
			g.filterAside(msg, &r)
			if reacted {
				g.lastAside = time.Now()
			}
		}
		q.cooldown(msg, &r)
		if g != nil && r.Err == nil && (r.Reply != "" || len(r.Images) > 0 || r.Native != "") {
			r.DeliverySerial = serial
		}
		if msg.IsGroup {
			r.FoldAt = msg.profile.fold(cfg)
		}
		if msg.proactive {
			g.active = nil
		}
		for _, p := range parts {
			if p == recipient {
				p.done <- r
			}
			close(p.done)
		}
	}()
}

func (q *QQ) notice(k qqKey, p *part) {
	cfg := q.cfg.Live()
	b := q.bursts[k]
	if p.Notice == "typing" {
		if b == nil || k.group != 0 {
			return
		}
		typingMax := override(cfg.DebounceTypingMaxMS, b.parts[0].profile.TypingMaxMS)
		typing := override(cfg.DebounceTypingExtendMS, b.parts[0].profile.TypingMS)
		if typing <= 0 {
			return
		}
		switch p.EventType {
		case 1, 3:
			if time.Until(b.deadline) < time.Duration(typing)*time.Millisecond {
				q.delay(k, b, typing, typingMax)
			}
		case 0, 2:
			if detectShare(b.parts[len(b.parts)-1].Text) == "xhs" {
				return
			}
			floor := 1600
			if b.parts[len(b.parts)-1].HasMedia {
				floor = 2500
			}
			if time.Until(b.deadline) > time.Duration(floor)*time.Millisecond {
				q.delay(k, b, floor, typingMax)
			}
		}
		return
	}
	if p.Notice != "recall" {
		return
	}
	for id, t := range q.recalled {
		if time.Since(t) > 5*time.Minute {
			delete(q.recalled, id)
		}
	}
	id := p.key()
	q.recalled[id] = time.Now()
	if id.peer != 0 && q.privateLinks[id.peer].id == id.id {
		delete(q.privateLinks, id.peer)
		for key, pending := range q.running {
			if key.peer == id.peer && pending.noteMessage == id.id {
				pending.cancel()
			}
		}
	}
	if job, ok := q.running[id]; ok {
		// 只有全部撤回才取消合并请求。先移除键，重复通知不会重复扣减。
		delete(q.running, id)
		job.left--
		if job.left == 0 {
			job.cancel()
		}
	}
	if g := q.groups[k.group]; g != nil {
		g.lines = slices.DeleteFunc(g.lines, func(l line) bool { return l.id == id.id })
		for key, pending := range q.running {
			if key.group == k.group && pending.noteMessage != 0 && pending.noteMessage == id.id {
				pending.cancel()
			}
		}
	}
	if b != nil {
		b.parts = slices.DeleteFunc(b.parts, func(old *part) bool {
			if old.key() != id {
				return false
			}
			close(old.done)
			return true
		})
		if len(b.parts) == 0 {
			q.clear(k, b)
		}
	}
}
