package core

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// 仅由现有私聊命令入口调用，不向模型暴露发布权限。
func (q *QQ) confirmRelease(ctx context.Context, p *part, arg string) string {
	if !q.cfg.Features.Publish || len(q.cfg.OwnerQQ) != 1 || !q.cfg.privateOwner(p.Incoming) || p.HasMedia || len(p.Refs) > 0 || p.Card.URL != "" || p.MessageID == 0 {
		return "发布未授权。"
	}
	dir := filepath.Dir(q.cfg.path)
	op, id := splitWord(arg)
	args := []string{"scripts/server/release.py", "status"}
	if arg != "" && arg != "查看" {
		if op != "确认" || id == "" {
			return "发 /a 发布 查看当前候选版本。"
		}
		args = []string{"scripts/server/release.py", "confirm", id}
	}
	cmd := exec.CommandContext(ctx, "python3", args...)
	cmd.Dir = dir
	for _, k := range []string{"HOME", "USER", "PATH", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		cmd.Env = append(cmd.Env, k+"="+os.Getenv(k))
	}
	out, err := cmd.Output()
	if err != nil {
		return "版本不匹配或发布未就绪，请重新查看。"
	}
	return strings.TrimSpace(string(out))
}
