// 兼容原版 hajimi-progress，文件名由当前运行时注入，命令行只接收进度文本。
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

func run() error {
	text := strings.TrimSpace(strings.Join(os.Args[1:], " "))
	if text == "" {
		return errors.New("用法：hajimi-progress 进度说明")
	}
	path := os.Getenv("HAJIMI_PROGRESS_FILE")
	if path == "" {
		return errors.New("当前没有启用进度的管理员私聊任务")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if e := json.NewEncoder(f).Encode(map[string]string{"text": text}); e != nil {
		return e
	}
	return f.Sync()
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
