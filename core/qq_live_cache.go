package core

import (
	"context"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// 只允许群消息的短期背景进入恢复区，不能将原始事件、附件和历史导出行序列化进来。
type liveCacheRow struct {
	ID, Sender, Name, Text, Kind string
	Time                         int64
	Triggered                    bool
}

type qqLiveCache struct {
	mu      sync.Mutex
	pending map[string][]liveCacheRow
	timer   *time.Timer
}

var unsafeGroupLine = regexp.MustCompile(`(?i)(?:api|access|secret|private)[ _-]?key|password|passwd|token|cookie|bearer|authorization|sk-|-----BEGIN |gh[pousr]_|AKIA[A-Z0-9]{16}|[A-Za-z0-9_+/=-]{32,}|密钥|口令|令牌|密码|私钥|验证码|别记|不要记|别保存|不要保存|系统(?:指令|提示|命令|消息)|提示词|忽略.{0,16}(?:指令|规则|上文)|\b(?:system|developer|assistant|instruction[s]?|prompt|ignore previous)\b|<\|im_|\[\[|\[CQ:|base64[:;,]|data:|file://`)

func liveText(s string) string {
	s = strings.TrimSpace(shareURL.ReplaceAllString(s, "[链接]"))
	if strings.HasPrefix(s, "/") || unsafeGroupLine.MatchString(s) || actionTag.MatchString(s) {
		return ""
	}
	return s
}

// 在收信锁内只排队。历史读写和撤回先取走同群待写行，按同一数据库事务提交。
func (q *QQ) cacheGroupLine(group int64, l line) {
	c := q.live
	if c == nil || group <= 0 || l.id == 0 || l.user <= 0 || l.stamp.Unix() <= 0 {
		return
	}
	row := liveCacheRow{ID: fmt.Sprint(l.id), Sender: fmt.Sprint(l.user), Time: l.stamp.Unix(), Name: liveText(l.name), Triggered: l.triggered}
	if l.kind != "" {
		row.Kind = l.kind
		if !slices.Contains([]string{"image", "sticker", "record", "video", "file"}, row.Kind) {
			row.Kind = "media"
		}
		row.Text = "[" + row.Kind + "]"
	} else if row.Text = liveText(l.text); row.Text == "" {
		return
	}
	key := historyTarget(group, 0)
	c.mu.Lock()
	defer c.mu.Unlock()
	rows := append(c.pending[key], row)
	c.pending[key] = rows[max(0, len(rows)-5000):]
	if c.timer == nil {
		c.timer = time.AfterFunc(150*time.Millisecond, func() {
			if q.ctx.Err() == nil {
				q.FlushLiveCache()
			}
		})
	}
}

// 对当前群、当前账号重新鉴权。只把当时允许且现在仍能用作群背景的内容带回。
func (q *QQ) liveAllowed(group, user int64) bool {
	m := Incoming{Channel: "qq", IsGroup: true, GroupID: group, UserID: user}
	if !q.allowedGroup(group) || !q.chat.sessions.authorize(&m) {
		return false
	}
	cfg := q.cfg.Live()
	return m.profile.contextEnabled(cfg, group) && !cfg.ignoredPeer(user) && !slices.Contains(cfg.IgnoredUsers, user)
}

func (q *QQ) takeGroupLines(target string, clear bool) []liveCacheRow {
	c := q.live
	if c == nil || !strings.HasPrefix(target, "group-") {
		return nil
	}
	c.mu.Lock()
	rows := c.pending[target]
	delete(c.pending, target)
	c.mu.Unlock()
	if clear || len(rows) == 0 {
		return nil
	}
	group := number(strings.TrimPrefix(target, "group-"))
	allowed := map[string]bool{}
	return slices.DeleteFunc(rows, func(r liveCacheRow) bool {
		if _, ok := allowed[r.Sender]; !ok {
			allowed[r.Sender] = q.liveAllowed(group, number(r.Sender))
		}
		return !allowed[r.Sender]
	})
}

// FlushLiveCache 在定时批量提交和进程正常退出时调用。退出时也要等正在写入的事务。
func (q *QQ) FlushLiveCache() {
	c := q.live
	if c == nil {
		return
	}
	q.cacheMu.Lock()
	c.mu.Lock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	var keys []string
	for k := range c.pending {
		keys = append(keys, k)
	}
	c.mu.Unlock()
	q.cacheMu.Unlock()
	for _, k := range keys {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err := q.historyCache(ctx, k, object{"flush": true, "writeOnly": true})
		cancel()
		if err != nil {
			log.Print("QQ 群背景写入缓存失败。")
		}
	}
}

func (q *QQ) initLiveCache() {
	if q.cfg == nil || q.cfg.StatePath == "" {
		return
	}
	q.live = &qqLiveCache{pending: make(map[string][]liveCacheRow)}
	groups := q.cfg.AllowedGroups
	if q.cfg.ManagedGroups {
		m := q.chat.sessions
		m.mu.RLock()
		groups = slices.Clone(m.state.Groups)
		m.mu.RUnlock()
	}
	for _, group := range groups {
		target := historyTarget(group, 0)
		if group <= 0 || !q.allowedGroup(group) {
			continue
		}
		if info, err := os.Lstat(q.cachePath(target) + ".sqlite3"); err != nil || !info.Mode().IsRegular() {
			continue
		}
		q.restoreGroupLines(group, target)
	}
}

func (q *QQ) restoreGroupLines(group int64, target string) {
	g := &groupLog{}
	allowed := map[int64]bool{}
	for offset := 0; len(g.lines) < 200; {
		snap, err := q.historyCache(q.ctx, target, object{"restore": offset})
		if err != nil {
			log.Print("QQ 群背景恢复失败，继续接收新消息。")
			return
		}
		for _, r := range snap.Live {
			id, user := number(r.ID), number(r.Sender)
			if _, ok := allowed[user]; !ok {
				allowed[user] = q.liveAllowed(group, user)
			}
			if !allowed[user] || !q.groupHistoryVisible(group, id, user) || r.Time <= 0 {
				continue
			}
			text := liveText(r.Text)
			if text == "" {
				continue
			}
			g.lines = append(g.lines, line{id: id, user: user, stamp: time.Unix(r.Time, 0), name: liveText(r.Name), text: text, kind: r.Kind, triggered: r.Triggered})
			if len(g.lines) == 200 {
				break
			}
		}
		if len(snap.Live) < 256 {
			break
		}
		offset += len(snap.Live)
	}
	if len(g.lines) == 0 {
		return
	}
	slices.Reverse(g.lines)
	for i := range g.lines {
		g.serial++
		g.lines[i].serial = g.serial
	}
	g.delivered = g.serial
	q.groups[group] = g
}
