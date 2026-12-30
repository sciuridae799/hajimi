package core

import (
	"context"
	"sync"
)

// Chat 复用会话管理器。不同聊天独立调度，不在模型请求期间持锁。
type Chat struct {
	sessions *SessionManager
	model    *modelClient
	chats    sync.Map // chatKey -> *scheduler
}

func (cfg Config) OpenChat() (*Chat, error) {
	model, err := cfg.modelClient()
	if err != nil {
		return nil, err
	}
	sessions, err := cfg.OpenSessionManager()
	if err != nil {
		return nil, err
	}
	return &Chat{sessions: sessions, model: model}, nil
}

type TaskResult struct {
	SessionResult
	Err error
}

// Submit 同步登记消息，返回只产生一个结果的通道。调用方可继续提交控制命令。
func (c *Chat) Submit(ctx context.Context, msg Incoming) <-chan TaskResult {
	done := make(chan TaskResult, 1)
	cmd, key, err := c.sessions.prepare(&msg)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil || key == "" {
		done <- TaskResult{SessionResult{Command: cmd}, err}
		close(done)
		return done
	}
	value, _ := c.chats.LoadOrStore(key, &scheduler{
		chat: c, key: key,
	})
	value.(*scheduler).submit(ctx, msg, cmd, done)
	return done
}

// Handle 等待本次消息的最终结果，保留原有同步接口。
func (c *Chat) Handle(ctx context.Context, msg Incoming) (SessionResult, error) {
	r := <-c.Submit(ctx, msg)
	return r.SessionResult, r.Err
}
