package core

import (
	"time"
	"unicode/utf8"
)

// 对应 上游 src/core/loop_guard.rs。只按发出回复后的往返计数，同一批连续消息算一次。
type loopPeer struct {
	lastID                            int64
	last, seen, quoteUntil, hardUntil time.Time
	quotes                            []time.Time
	turns, fast, consecutive          int
	interrupted, waiting, strip       bool
}

func (q *QQ) observePeer(m Incoming, now time.Time) {
	for k, p := range q.loops {
		if now.Sub(p.seen) > time.Hour {
			delete(q.loops, k)
			continue
		}
		if k.group == m.GroupID && k.user != m.UserID {
			p.interrupted = true
			p.consecutive = 0
		}
	}
}

func (q *QQ) checkLoop(m Incoming, now time.Time) (*loopPeer, bool) {
	if !m.IsGroup || m.FullAccess || m.proactive {
		return nil, false
	}
	if q.loops == nil {
		q.loops = make(map[qqKey]*loopPeer)
	}
	k := qqKey{m.GroupID, m.UserID}
	p := q.loops[k]
	if p == nil {
		p = &loopPeer{}
		q.loops[k] = p
	}
	if now.Sub(p.seen) > 15*time.Second {
		p.waiting = false
	}
	p.seen = now
	quote := m.ReplyToBot && !m.AtBot
	if now.Before(p.hardUntil) || (quote && now.Before(p.quoteUntil)) {
		return nil, true
	}
	if m.AtBot {
		p.quoteUntil = time.Time{}
	}
	if p.waiting {
		return p, false
	}
	for len(p.quotes) > 0 && now.Sub(p.quotes[0]) > 5*time.Minute {
		p.quotes = p.quotes[1:]
	}
	d := now.Sub(p.last)
	if d > 120*time.Second || p.last.IsZero() {
		p.turns, p.fast, p.consecutive = 0, 0, 0
	} else {
		n := utf8.RuneCountInString(m.Text)
		if d <= 2500*time.Millisecond && n >= 15 || d <= 6*time.Second && n >= 35 || d <= 12*time.Second && n >= 90 {
			p.fast++
		}
	}
	p.turns++
	if p.interrupted || !quote {
		p.consecutive = 0
	}
	if quote {
		p.consecutive++
		p.quotes = append(p.quotes, now)
		if len(p.quotes) >= 10 || len(p.quotes) >= 6 && p.fast >= 2 {
			p.quoteUntil = now.Add(180 * time.Second)
			return nil, true
		}
	}
	if p.turns >= 8 && p.fast >= 4 {
		p.hardUntil = now.Add(120 * time.Second)
		return nil, true
	}
	p.strip = quote && (p.consecutive >= 3 || len(p.quotes) >= 5) || p.fast >= 2 && p.turns >= 3
	p.waiting = true
	return p, false
}
