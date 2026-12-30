// 本地交互入口，使用指定渠道和用户 ID 模拟私聊，不连接聊天平台。
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"

	"hajimi-go/core"
)

func main() {
	channel := flag.String("channel", "qq", "模拟渠道 qq")
	user := flag.Int64("user", 1, "模拟私聊用户 ID")
	flag.Parse()
	cfg, err := core.LoadConfig("")
	if err != nil {
		log.Fatal(err)
	}
	chat, err := cfg.OpenChat()
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("输入问题或 /a new、/a ls、/a 编号。私聊可用 /a remember 名称 内容、/a forget 名称。")
	fmt.Println("任务命令：/a status、/a stop、/a queue、/a fork、/a takeover、/a jobs。输入 /exit 退出。")
	if cfg.RouterEnabled {
		fmt.Println("忙时可直接说「做到哪了」「先停一下」或「这个先放后台，帮我写提纲」。")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)

	var pending sync.WaitGroup
	var output sync.Mutex
	show := func(result core.TaskResult) {
		output.Lock()
		defer output.Unlock()
		printResult(result)
		fmt.Print("> ")
	}
	submit := func(text string) {
		done := chat.Submit(ctx, core.Incoming{Channel: *channel, UserID: *user, Text: text})
		select {
		case result := <-done:
			show(result)
		default:
			pending.Go(func() { show(<-done) })
		}
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-interrupt:
				r, err := chat.Handle(ctx, core.Incoming{Channel: *channel, UserID: *user, Text: "/a stop"})
				show(core.TaskResult{SessionResult: r, Err: err})
			}
		}
	}()

	fmt.Print("> ")
	// 管道输入按顺序处理完已提交的消息，交互退出则立即取消。
	info, err := os.Stdin.Stat()
	interactive := err == nil && info.Mode()&os.ModeCharDevice != 0
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		switch scanner.Text() {
		case "/exit":
			if interactive {
				cancel()
			}
			pending.Wait()
			return
		case "":
			continue
		default:
			submit(scanner.Text())
		}
	}
	pending.Wait()
	if err := scanner.Err(); err != nil {
		log.Print(err)
	}
}

func printResult(result core.TaskResult) {
	if result.TaskID != 0 {
		label := "任务"
		if result.Background {
			label = "后台"
		} else if result.Command.Kind == core.ForkSide {
			label = "旁支"
		}
		fmt.Printf("[%s #%d] ", label, result.TaskID)
	}
	switch {
	case errors.Is(result.Err, context.Canceled):
		fmt.Println("已取消")
	case result.Err != nil:
		fmt.Fprintln(os.Stderr, result.Err)
	case result.Reply != "":
		fmt.Println(result.Reply)
	case result.Command.Kind == core.List:
		fmt.Println(result.SessionList())
	case result.Current.ID != 0:
		fmt.Printf("当前会话 #%d\n", result.Current.ID)
	case result.Command.Kind == "":
		fmt.Println("未触发，请检查渠道和用户权限。")
	default:
		fmt.Println("当前未实现此命令。")
	}
}
