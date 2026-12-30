package core

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed pretool_guard.py
var guardSource []byte

type runtimeImage struct{ path, mime, data string }
type driverRequest struct {
	scope                                *agyScopeServer
	commands                             []string
	output                               string
	work, system, prompt, history, model string
	images                               []runtimeImage
	env                                  []string
}

func (r *driverRequest) text(resume bool) string {
	if resume {
		return r.system + "\n" + r.prompt
	}
	return r.system + "\n" + r.history + r.prompt
}
func (r *driverRequest) prepare(messages []message) error {
	if len(messages) == 0 {
		return errors.New("外部任务缺少输入")
	}
	for i, v := range messages {
		if i < len(messages)-1 {
			if text, ok := v.Content.(string); ok {
				r.history += v.Role + " " + text + "\n"
			}
			continue
		}
		switch v := v.Content.(type) {
		case string:
			r.prompt = v
		case []object:
			for _, part := range v {
				switch part["type"] {
				case "text":
					r.prompt += field(part, "text") + "\n"
				case "image_url":
					uri := field(dict(part["image_url"]), "url")
					_, data, _ := strings.Cut(uri, ";base64,")
					b, e := base64.StdEncoding.DecodeString(data)
					if e != nil {
						return e
					}
					mime := http.DetectContentType(b)
					ext := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}[mime]
					if ext == "" {
						return errors.New("不支持该图片类型")
					}
					p := filepath.Join(r.work, "media", fmt.Sprintf("%d%s", len(r.images), ext))
					if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
						return err
					}
					if err := os.WriteFile(p, b, 0400); err != nil {
						return err
					}
					r.images = append(r.images, runtimeImage{p, mime, data})
				default:
					return errors.New("当前外部运行时只接收文本和图片，请先转写或提取内容")
				}
			}
		default:
			return errors.New("不支持的运行时输入")
		}
	}
	return nil
}

func (d *runtimeTurn) run(ctx context.Context, model, system string, messages []message, tools toolScope) (string, error) {
	if d.home == "" {
		return "", errors.New("运行时缺少聊天范围")
	}
	if e := os.MkdirAll(d.home, 0700); e != nil {
		return "", e
	}
	dir, e := os.MkdirTemp(d.home, "turn-")
	if e != nil {
		return "", e
	}
	defer removeMedia(dir)
	skills, e := d.syncSkills(dir)
	if e != nil {
		return "", e
	}
	req := driverRequest{work: dir, system: system + skills, model: model, env: d.environment(ctx, dir)}
	if d.interactive && d.mode == "" {
		req.commands = d.cfg.GuestCommands
		if d.owner {
			req.commands = d.cfg.OwnerCommands
		}
		if d.owner && d.cfg.OwnerOutput {
			req.output = filepath.Join(dir, "output")
			if e = os.Mkdir(req.output, 0700); e != nil {
				return "", e
			}
			req.system += "\n只允许在本轮 output 子目录生成文件。"
			req.env = append(req.env, "MON3TR_OUTPUT="+req.output)
		}
		if d.cwd != "" && (req.output != "" || len(req.commands) > 0) {
			req.system += "\n本轮仅在此临时目录下执行获准的命令或定位 output 子目录：" + dir
		}
		if len(req.commands) > 0 {
			raw, _ := json.Marshal(req.commands)
			req.env = append(req.env, "MON3TR_COMMANDS="+string(raw))
			req.system += "\n本轮仅允许以下完整命令：" + string(raw)
		}
	}
	if e = req.prepare(messages); e != nil {
		return "", e
	}
	if d.cfg.TimeoutSecs > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(d.cfg.TimeoutSecs)*time.Second)
		defer cancel()
	}
	var text string
	if d.backend == "agy_acp" {
		if tools.cfg.Enabled && !d.classifier && !d.groupOwner {
			stop, err := req.serveTools(ctx, tools)
			if err != nil {
				return "", err
			}
			text, e = d.agy(ctx, req)
			stop()
			if e == nil && req.scope != nil {
				text = req.scope.images(d, text)
			}
		} else {
			text, e = d.agy(ctx, req)
		}
	} else {
		text, e = d.rpc(ctx, req, false)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if e != nil {
		return "", e
	}
	if strings.TrimSpace(text) == "" && (tools.renderTurn == nil || len(tools.renderTurn.extraImages) == 0) {
		return "", errors.New("外部运行时未返回文本")
	}
	if req.output != "" {
		if entries, err := os.ReadDir(req.output); err == nil && len(entries) > 0 {
			dest := filepath.Join(d.home, "outputs", filepath.Base(dir))
			if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
				return "", err
			}
			if err := os.Rename(req.output, dest); err != nil {
				return "", err
			}
			text += "\n产物已保存在当前会话的 outputs/" + filepath.Base(dir) + "。"
		}
	}
	return strings.TrimSpace(text), nil
}

// 外部进程只继承本轮明确提供的变量。终止时清理整组进程和输出管道。
func (req driverRequest) command(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = req.env
	cmd.Dir = req.work
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

var errDriverIdle = errors.New("外部运行时流式响应空闲超时")

type driverProcess struct {
	out   *os.File
	idle  time.Duration
	tools map[string]bool
	*exec.Cmd
	in    io.WriteCloser
	lines *bufio.Scanner
}

func (d *runtimeTurn) idleBudget(model string) int {
	secs := override(0, d.cfg.IdleTimeoutSecs)
	if d.backend == "agy_acp" && secs > 0 {
		for _, word := range []string{"high", "max", "opus"} {
			if strings.Contains(strings.ToLower(model), word) {
				return max(secs, 120)
			}
		}
	}
	return secs
}

// Scanner 一旦收到超时错误就不能再继续。先用本轮进度文件的更新时间
// 延展空闲期限，总超时和取消仍由进程上下文负责。
type progressPipe struct {
	*os.File
	path string
	idle time.Duration
}

func (p progressPipe) Read(buf []byte) (int, error) {
	prev, _ := os.Lstat(p.path)
	for {
		n, err := p.File.Read(buf)
		if n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
			return n, err
		}
		info, e := os.Lstat(p.path)
		if e != nil || !info.Mode().IsRegular() || (prev != nil && info.Size() == prev.Size() && info.ModTime().Equal(prev.ModTime())) {
			return 0, err
		}
		deadline := info.ModTime().Add(p.idle)
		if !deadline.After(time.Now()) || p.SetReadDeadline(deadline) != nil {
			return 0, err
		}
		prev = info
	}
}

func (d *runtimeTurn) openDriver(cmd *exec.Cmd, model string) (*driverProcess, error) {
	in, e := cmd.StdinPipe()
	if e != nil {
		return nil, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	idle := time.Duration(d.idleBudget(model)) * time.Second
	pipe, _ := out.(*os.File)
	var reader io.Reader = out
	if d.backend == "agy_acp" && d.owner && idle > 0 && pipe != nil {
		for _, env := range cmd.Env {
			if path, ok := strings.CutPrefix(env, "HAJIMI_PROGRESS_FILE="); ok && path != "" {
				reader = progressPipe{pipe, path, idle}
				break
			}
		}
	}
	scanner := bufio.NewScanner(io.LimitReader(reader, 32<<20))
	scanner.Buffer(nil, 8<<20)
	return &driverProcess{Cmd: cmd, in: in, lines: scanner, out: pipe, idle: idle, tools: map[string]bool{}}, nil
}
func (p *driverProcess) close() {
	_ = p.in.Close()
	_ = p.Cancel()
	_ = p.Wait()
}

func (p *driverProcess) read() (object, error) {
	// 工具执行期间只受总时限控制。无效输出不会刷新活动时间。
	if p.idle > 0 && p.out != nil {
		var deadline time.Time
		if len(p.tools) == 0 {
			deadline = time.Now().Add(p.idle)
		}
		if e := p.out.SetReadDeadline(deadline); e != nil {
			return nil, e
		}
	}
	for p.lines.Scan() {
		var v object
		if json.Unmarshal(p.lines.Bytes(), &v) == nil && v != nil {
			return v, nil
		}
	}
	if err := p.lines.Err(); err != nil {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return nil, errDriverIdle
		}
		return nil, err
	}
	return nil, io.ErrUnexpectedEOF
}

// 默认只读已复制的技能说明和图片。显式开放输出时可回读本轮产物。
func (r driverRequest) canRead(raw string) bool {
	if r.canWrite(raw) {
		return true
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(r.work, raw)
	}
	p, e := filepath.EvalSymlinks(raw)
	if e != nil {
		return false
	}
	dir, e := filepath.EvalSymlinks(r.work)
	if e != nil {
		return false
	}
	rel, e := filepath.Rel(dir, p)
	if e != nil || !filepath.IsLocal(rel) {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) >= 3 && parts[0] == "skills" && (strings.EqualFold(filepath.Ext(p), ".md") || strings.EqualFold(filepath.Ext(p), ".txt")) {
		return true
	}
	for _, im := range r.images {
		if img, e := filepath.EvalSymlinks(im.path); e == nil && p == img {
			return true
		}
	}
	return false
}

var ErrRuntimeAuth = errors.New("运行时需要登录，请在对应的运行环境中完成授权")

func (d *runtimeTurn) models(ctx context.Context) (string, error) {
	if d.home == "" {
		return "", errors.New("运行时缺少聊天范围")
	}
	if e := os.MkdirAll(d.home, 0700); e != nil {
		return "", e
	}
	dir, e := os.MkdirTemp(d.home, "list-")
	if e != nil {
		return "", e
	}
	defer removeMedia(dir)
	req := driverRequest{work: dir, env: d.environment(ctx, dir)}
	if d.backend == "agy_acp" {
		if e := d.prepareAGYHome(); e != nil {
			return "", e
		}
		args := []string{"models"}
		if d.noServer {
			args = []string{"--no-server", "models"}
		}
		cmd := req.command(ctx, d.cfg.Bin, args...)
		if d.cwd != "" {
			cmd.Dir = d.cwd
		}
		out, e := cmd.Output()
		var exit *exec.ExitError
		if errors.As(e, &exit) && strings.Contains(string(exit.Stderr), "Please sign in to view available models") {
			return "", ErrRuntimeAuth
		}
		return strings.TrimSpace(string(out)), e
	}
	return d.rpc(ctx, req, true)
}
