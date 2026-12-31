// im-core 由 Rust 渠道进程启动。标准输入输出只传输进程间 JSON，日志走 stderr。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"hajimi-go/core"
)

func main() {
	if core.IsJobWorker() {
		if err := core.RunJobWorker(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	reader := bufio.NewReader(os.Stdin)
	// 仅在渠道进程创建的管道中传递启动配置。
	info, err := os.Stdout.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return errors.New("请通过 bin/hajimi 启动")
	}
	if hello, err := reader.ReadString('\n'); err != nil || hello != "hajimi-im/1\n" {
		return errors.New("渠道进程握手失败")
	}
	in, out := json.NewDecoder(reader), json.NewEncoder(os.Stdout)
	cfg, err := core.LoadConfig("")
	if err != nil {
		return err
	}
	testUser := os.Getenv("HAJIMI_TEST_QQ")
	if testUser != "" {
		id, err := strconv.ParseInt(testUser, 10, 64)
		if err != nil || id <= 0 {
			return errors.New("HAJIMI_TEST_QQ 应为测试发信人的 QQ 号")
		}
		cfg.OwnerQQ = nil
		cfg.FullAccessQQ = nil
		cfg.ManagedGroups = false
		cfg.AllowedGroups = []int64{0}
		cfg.AllowedUsers = []int64{id}
		cfg.StatePath = filepath.Join(filepath.Dir(cfg.StatePath), "qq-test-sessions.json")
		cfg.MemoryDir = ""
		cfg.SoulPath = ""
		cfg.Tools.Enabled = false
		log.Print("QQ 测试模式，仅允许指定发信人的私聊，已禁用工具、人设与记忆")
	}
	chat, err := cfg.OpenChat()
	if err != nil {
		return err
	}
	if err := out.Encode(map[string]bool{"ready": true}); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	qq := chat.QQ(ctx)
	defer qq.FlushLiveCache()
	var mu sync.Mutex
	write := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		if err := out.Encode(v); err != nil {
			log.Fatal(err)
		}
	}
	var pending, refs sync.Map
	var serial atomic.Uint64
	lookup := func(id uint64) core.LookupFunc {
		return func(ctx context.Context, kind, ref string) map[string]any {
			token := serial.Add(1)
			ch := make(chan map[string]any, 1)
			refs.Store(token, ch)
			defer refs.Delete(token)
			write(map[string]any{"lookup": id, "token": token, "kind": kind, "reference": ref})
			select {
			case data := <-ch:
				return data
			case <-ctx.Done():
				return nil
			}
		}
	}
	// 测试会话和正式会话的索引分开，但申请、后台任务等文件位于同一目录。
	if testUser == "" {
		go qq.Maintain(ctx, lookup(0))
	}
	busy := os.Getenv("MON3TR_BUSY_FILE")
	var busyMu sync.Mutex
	active := 0
	account := func(delta int) {
		if busy == "" {
			return
		}
		busyMu.Lock()
		defer busyMu.Unlock()
		active += delta
		if active == 0 {
			_ = os.Remove(busy)
		} else if active == 1 && delta > 0 {
			_ = os.WriteFile(busy, []byte("active\n"), 0600)
		}
	}
	in.UseNumber()
	for {
		var event struct {
			ID       uint64
			Fetched  uint64
			Resolved uint64
			Data     map[string]any
			Items    []core.Attachment
			core.QQEvent
		}
		if err := in.Decode(&event); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if event.Resolved != 0 {
			if ch, ok := refs.LoadAndDelete(event.Resolved); ok {
				ch.(chan map[string]any) <- event.Data
			}
			continue
		}
		if event.Fetched != 0 {
			if ch, ok := pending.LoadAndDelete(event.Fetched); ok {
				ch.(chan []core.Attachment) <- event.Items
			}
			continue
		}
		id := event.ID
		if testUser != "" && (event.Notice == "request" || event.Notice == "gray_tip") {
			continue
		}
		event.Lookup = lookup(id)
		if event.HasMedia {
			event.Fetch = func(ctx context.Context) ([]core.Attachment, error) {
				ch := make(chan []core.Attachment, 1)
				pending.Store(id, ch)
				defer pending.Delete(id)
				write(map[string]any{"fetch": id, "voice": core.VoiceMode(ctx)})
				select {
				case media := <-ch:
					return media, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(45 * time.Second):
					return nil, core.ErrMedia
				}
			}
		}
		if id != 0 {
			account(1)
		}
		done := qq.Submit(event.QQEvent)
		if id != 0 {
			go func() {
				defer account(-1)
				r := <-done
				write(map[string]any{"id": id, "text": render(r), "no_quote": r.NoQuote, "quote": r.Quote, "mention": r.Mention, "short": r.Short, "fold_at": r.FoldAt, "images": r.Images, "inline": r.Inline, "layout": r.Layout, "serial": r.DeliverySerial, "verbatim": r.Verbatim, "native": r.Native, "name": cfg.BotName})
			}()
		}
	}
}

func render(r core.TaskResult) string {
	switch {
	case errors.Is(r.Err, context.Canceled):
		return ""
	case errors.Is(r.Err, core.ErrRuntimeAuth):
		return "当前会话的模型尚未登录，请联系机器人管理员。"
	case errors.Is(r.Err, core.ErrMedia):
		return r.Err.Error()
	case errors.Is(r.Err, core.ErrSessionNotFound):
		return "当前聊天中找不到该会话。"
	case r.Err != nil:
		log.Printf("消息处理失败 (%T)", r.Err)
		return "消息处理失败，请稍后再试。"
	case r.Reply != "":
		if r.Background {
			return fmt.Sprintf("[后台 #%d] %s", r.TaskID, r.Reply)
		}
		return r.Reply
	case r.Command.Kind == core.List:
		return r.SessionList()
	case len(r.Images) > 0:
		return ""
	case r.Current.ID != 0:
		return fmt.Sprintf("当前会话 #%d", r.Current.ID)
	default:
		return ""
	}
}
