package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 只运行显式指定的离线包装器。握手及模型清单不提交 prompt。
func TestRuntimeOfflineCLI(t *testing.T) {
	dir := os.Getenv("MON3TR_OFFLINE_WRAPPERS")
	if !filepath.IsAbs(dir) {
		t.Skip("未设置隔离的 CLI 测试目录")
	}
	for name, backend := range map[string]string{"codex": "codex_app_server", "claude-agent-acp": "claude_acp", "agy": "agy_acp"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			if _, e := os.Stat(path); e != nil {
				t.Skip("未准备该运行时")
			}
			d := runtimeTurn{home: t.TempDir(), backend: backend, cfg: DriverConfig{Enabled: true, Bin: path}}
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			names, e := d.models(ctx)
			if errors.Is(e, ErrRuntimeAuth) {
				t.Skip("已确认 CLI 可启动，但获取模型清单需要登录")
			}
			if e != nil {
				t.Fatalf("获取清单失败 %v", e)
			}
			if names == "" {
				t.Fatal("运行时未返回模型清单")
			}
			t.Logf("返回 %d 行", len(strings.Split(names, "\n")))
		})
	}
}
