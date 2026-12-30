package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

type JobConfig struct {
	Progress bool
	Wakeup   bool
}

type progressKey struct{}

func progressPath(ctx context.Context) string {
	path, _ := ctx.Value(progressKey{}).(string)
	return path
}

type milestones struct {
	detached  atomic.Bool
	step      atomic.Pointer[string]
	announced atomic.Bool
}

func (m *milestones) update(step string) { m.step.Store(&step) }
func (m *milestones) latest() string {
	if p := m.step.Load(); p != nil {
		return *p
	}
	return ""
}

// 只有本次任务可追加里程碑，完成或取消后立即撤销。
func (t *turn) watchProgress(cfg *Config) {
	if !cfg.Jobs.Progress || !cfg.privateOwner(t.msg) || t.msg.lookup == nil || t.msg.proactive || t.cmd.Kind == ForkSide {
		return
	}
	if os.MkdirAll(filepath.Dir(cfg.StatePath), 0700) != nil {
		return
	}
	dir, err := os.MkdirTemp(filepath.Dir(cfg.StatePath), ".progress-")
	if err != nil {
		return
	}
	path := filepath.Join(dir, "events.jsonl")
	t.ctx = context.WithValue(t.ctx, progressKey{}, path)
	go func() {
		defer os.RemoveAll(dir)
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		interval := time.Duration(override(300, cfg.HeartbeatSecs)) * time.Second
		next := time.Now().Add(time.Duration(override(45, cfg.HeartbeatSecs)) * time.Second)
		offset := 0
		var event struct{ Text string }
		for {
			select {
			case <-t.ctx.Done():
				return
			case now := <-ticker.C:
				if t.detached.Load() {
					return
				}
				milestone := false
				if f, err := os.Lstat(path); err == nil && f.Mode().IsRegular() && f.Size() <= 1<<20 && int64(offset) < f.Size() {
					data, _ := os.ReadFile(path)
					if len(data) > offset {
						for _, line := range strings.SplitAfter(string(data[offset:]), "\n") {
							if !strings.HasSuffix(line, "\n") {
								break
							}
							offset += len(line)
							event.Text = ""
							if json.Unmarshal([]byte(line), &event) == nil && strings.TrimSpace(event.Text) != "" {
								t.update(clip(event.Text, 300))
								milestone = true
							}
						}
					}
				}
				if !milestone && (interval <= 0 || now.Before(next)) || t.ctx.Err() != nil {
					continue
				}
				t.announced.Store(true)
				note := fmt.Sprintf("任务 #%d 仍在进行，已用时 %d 秒。%s", t.id, int(now.Sub(t.started).Seconds()), t.latest())
				sendJobMessage(t.ctx, t.msg.lookup, t.msg.UserID, note)
				next = now.Add(interval)
			}
		}
	}()
}

// 只给已通过验证的好友私聊显示输入状态，前台结束即停止续期。
func (t *turn) watchTyping() {
	m := t.msg
	if m.Channel != "qq" || m.IsGroup || !m.FriendPrivate || m.lookup == nil || m.proactive || t.cmd.Kind == ForkSide {
		return
	}
	go func() {
		timer := time.NewTicker(6 * time.Second)
		defer timer.Stop()
		for t.ctx.Err() == nil && !t.detached.Load() {
			ctx, cancel := context.WithTimeout(t.ctx, 3*time.Second)
			_, ok := requestAPI(ctx, m.lookup, "set_input_status", object{"user_id": m.UserID, "event_type": 1})
			cancel()
			if !ok {
				return
			}
			select {
			case <-t.ctx.Done():
				return
			case <-timer.C:
			}
		}
	}()
}

func sendJobMessage(ctx context.Context, lookup LookupFunc, uid int64, text string) bool {
	if lookup == nil || ctx.Err() != nil {
		return false
	}
	data, _ := json.Marshal(object{"user_id": uid, "message": []object{{"type": "text", "data": object{"text": text}}}, "auto_escape": true})
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return lookup(ctx, "send_private_msg", string(data))["ok"] == true
}
