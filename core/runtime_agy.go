package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type agyIdle struct {
	thread            string
	persisted, worked bool
}

func (e *agyIdle) Error() string { return errDriverIdle.Error() }
func (e *agyIdle) Unwrap() error { return errDriverIdle }

var errAgyNetwork = errors.New("agy 建立连接失败")

var errAgyDenied = errors.New("AGY 工具未获授权")

const deniedReply = "这项操作超出当前会话的权限，未执行。"

// 桌面配置由 AGY 自己管理，不写入真实 HOME 的钩子或技能清单。
func (d *runtimeTurn) agyFlags(r driverRequest) ([]string, error) {
	if err := d.prepareAGYHome(); err != nil {
		return nil, err
	}
	switch d.mode {
	case "bypass", "dangerously-skip-permissions":
		return []string{"--dangerously-skip-permissions"}, nil
	case "default":
		return nil, nil
	case "plan", "auto", "accept-edits":
		return []string{"--mode", d.mode}, nil
	case "":
	default:
		return nil, errors.New("无法确定 AGY 权限模式")
	}
	configDir := filepath.Join(d.home, ".gemini", "config")
	entries := []object{}
	if len(d.skills) > 0 {
		entries = append(entries, object{"path": filepath.Join(r.work, "skills"), "include_only": d.skills})
	}
	if err := saveJSON(filepath.Join(configDir, "skills.json"), object{"entries": entries}); err != nil {
		return nil, err
	}
	guard := filepath.Join(d.home, "pretool_guard.py")
	// 同一聊天可能同时处理旁支，原子替换避免子进程读到未写完的守卫。
	tmp, e := os.CreateTemp(d.home, ".pretool-*")
	if e != nil {
		return nil, e
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(guardSource)
	closeErr := tmp.Close()
	if e = errors.Join(writeErr, closeErr); e != nil {
		return nil, e
	}
	if e = os.Rename(tmp.Name(), guard); e != nil {
		return nil, e
	}
	command := "python3 -I '" + strings.ReplaceAll(guard, "'", "'\"'\"'") + "'"
	hook := object{"matcher": ".*", "hooks": []object{{"type": "command", "command": command}}}
	if e := saveJSON(filepath.Join(configDir, "hooks.json"), object{"hooks": object{"PreToolUse": []object{hook}}}); e != nil {
		return nil, e
	}
	allow := []string{"read_file(" + filepath.Join(r.work, "media") + ")", "read_file(" + filepath.Join(r.work, "skills") + ")"}
	deny := []string{"command(*)", "write_file(*)", "edit_file(*)", "execute_url(*)", "download_url(*)", "read_url(*)", "mcp(*)"}
	if r.output != "" {
		deny = removeRules(deny, "write_file(*)", "edit_file(*)")
	}
	if r.scope != nil {
		allow = append(allow, r.scope.commandRule())
	}
	if len(r.commands) > 0 || r.scope != nil {
		deny = removeRules(deny, "command(*)")
	}
	if d.classifier {
		allow = []string{}
		deny = append(deny, "read_file(*)")
	}
	settings, _ := json.Marshal(object{"agentMode": "", "toolPermission": "request-review", "permissions": object{"allow": allow, "deny": deny}})
	return []string{"--disable-slash-commands", "--settings", string(settings)}, nil
}

func agyArgs(prompt, thread, model, format string, flags []string) []string {
	args := append([]string{"-p", prompt, "--output-format", format}, flags...)
	if thread != "" {
		args = append(args, "--conversation", thread)
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

func (d *runtimeTurn) agy(ctx context.Context, r driverRequest) (string, error) {
	flags, err := d.agyFlags(r)
	if err != nil {
		return "", err
	}
	if d.noServer {
		flags = append(flags, "--no-server")
	}
	prompt := r.text(d.thread != "")
	for _, img := range r.images {
		prompt += "\n本轮图片 " + img.path
	}
	thread := d.thread
	current := *d
	if d.classifier {
		args := agyArgs(prompt, "", r.model, "json", flags)
		cmd := r.command(ctx, d.cfg.Bin, args...)
		if d.cwd != "" {
			cmd.Dir = d.cwd
		}
		out, err := cmd.Output()
		if err != nil {
			return "", err
		}
		var result struct {
			Status, Response string
			Structured       json.RawMessage `json:"structured_output"`
		}
		if json.Unmarshal(out, &result) != nil || result.Status != "" && result.Status != "SUCCESS" {
			return "", errors.New("AGY 路由未返回有效结果")
		}
		if len(result.Structured) > 0 && string(result.Structured) != "null" {
			return string(result.Structured), nil
		}
		return result.Response, nil
	}
	for attempt := 0; ; attempt++ {
		args := agyArgs(prompt, thread, r.model, "stream-json", flags)
		reply, err := current.agyStream(ctx, r, args)
		if err == nil {
			d.thread = current.thread
			return reply, nil
		}
		if errors.Is(err, errAgyDenied) {
			d.thread = current.thread
			if d.owner || current.thread == "" || ctx.Err() != nil {
				return deniedReply, nil
			}
			// 仅接续一次，不重发原请求，不拼入被拒绝的命令或工具参数。
			prompt = "工具权限受限。请基于已有信息和允许的只读操作回答。如果必须写入或越权，请说明限制。不要重复此前操作。"
			if len(r.commands) > 0 || r.scope != nil {
				r.scope = nil
				r.commands = nil
				r.env = slices.DeleteFunc(r.env, func(s string) bool {
					return strings.HasPrefix(s, "MON3TR_COMMANDS=") || strings.HasPrefix(s, "MON3TR_SCOPE=")
				})
				flags, err = d.agyFlags(r)
				if d.noServer {
					flags = append(flags, "--no-server")
				}
				if err != nil {
					return deniedReply, nil
				}
			}
			args = agyArgs(prompt, current.thread, r.model, "stream-json", flags)
			retry, err := current.agyStream(ctx, r, args)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if err != nil || strings.TrimSpace(retry) == "" {
				return deniedReply, nil
			}
			d.thread = current.thread
			return retry, nil
		}
		if ctx.Err() != nil || attempt >= 2 || d.mode != "" || r.scope != nil && r.scope.effects {
			return "", err
		}
		var idle *agyIdle
		if errors.As(err, &idle) {
			// 开过写入或命令权限的轮次不能自动重放。只读轮次优先接续已保存的输入。
			if len(r.commands) > 0 || r.output != "" || idle.worked && !idle.persisted {
				return "", err
			}
			if idle.persisted && (thread != "" || idle.worked) {
				if idle.thread != "" {
					thread = idle.thread
				}
				if thread == "" {
					return "", err
				}
				prompt = "上次连接空闲超时。请接着本轮已保存的问题和步骤完成回答，不要重复执行已完成的操作。"
			}
			seconds := max(120, current.idleBudget(r.model)*2)
			if attempt == 1 && d.cfg.TimeoutSecs > 0 {
				seconds = 0
			}
			current.cfg.IdleTimeoutSecs = &seconds
			continue
		}
		if attempt != 0 || !errors.Is(err, errAgyNetwork) || !d.owner || !filepath.IsAbs(d.cfg.RecoveryBin) {
			return "", err
		}
		recoverCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		cmd := r.command(recoverCtx, d.cfg.RecoveryBin, "--reason", "network-failure")
		cmd.Env = append(cmd.Env, "AGY_BIN="+d.cfg.Bin, "AGY_GUEST_HOME="+d.home)
		recoveryErr := cmd.Run()
		cancel()
		if recoveryErr != nil {
			return "", err
		}
	}
}

func (d *runtimeTurn) agyStream(ctx context.Context, r driverRequest, args []string) (string, error) {
	started := time.Now()
	cmd := r.command(ctx, d.cfg.Bin, args...)
	if d.cwd != "" {
		cmd.Dir = d.cwd
	}
	p, e := d.openDriver(cmd, r.model)
	if e != nil {
		return "", e
	}
	defer p.close()
	_ = p.in.Close()
	var text strings.Builder
	var thread, lastStep string
	worked, persisted := false, false
	for {
		v, e := p.read()
		if errors.Is(e, errDriverIdle) {
			return "", &agyIdle{thread, persisted, worked}
		}
		if e != nil {
			return "", e
		}
		if id := field(v, "conversation_id"); id != "" {
			thread = id
		}
		switch field(v, "event") {
		case "init":
			continue
		case "step_update":
			step := dict(v["step_update"])
			if id := field(step, "conversation_id"); id != "" {
				thread = id
			}
			id := field(step, "step_index")
			switch strings.ToLower(field(step, "step_type")) {
			case "system_message", "":
			case "user_input":
				if state := strings.ToUpper(field(step, "state")); state == "COMPLETED" || state == "DONE" {
					persisted = true
				}
			case "agent_response":
				worked = true
				if id != "" && id != lastStep {
					text.Reset()
					lastStep = id
				}
				text.WriteString(field(step, "text_delta"))
			default:
				worked = true
				if id != "" {
					switch strings.ToUpper(field(step, "state")) {
					case "ACTIVE", "RUNNING", "WAITING", "PENDING", "IN_PROGRESS":
						p.tools[id] = true
					case "DONE", "COMPLETED", "ERROR", "FAILED", "CANCELLED", "CANCELED", "DENIED", "SKIPPED":
						delete(p.tools, id)
					}
				}
			}
			continue
		case "result":
			v = dict(v["result"])
		case "":
			if field(v, "status") == "" {
				continue
			}
		default:
			continue
		}
		if field(v, "status") != "SUCCESS" {
			problem := strings.ToLower(field(v, "error"))
			if strings.Contains(problem, "authentication failed") || strings.Contains(problem, "authentication required") {
				return "", ErrRuntimeAuth
			}
			if !worked && (strings.Contains(problem, "connection refused") || strings.Contains(problem, "network is unreachable") || strings.Contains(problem, "dns lookup failed")) {
				return "", errAgyNetwork
			}
			return "", errors.New("agy 任务未完成")
		}
		if id := field(v, "conversation_id"); id != "" {
			thread = id
		}
		if thread != "" {
			d.thread = thread
		}
		if refined := d.finalTranscript(started); refined != "" {
			return refined, nil
		}
		if reply := strings.TrimSpace(field(v, "response")); reply != "" {
			return reply, nil
		}
		if denied, _ := v["denied_actions"].([]any); len(denied) > 0 && strings.TrimSpace(text.String()) == "" {
			return "", errAgyDenied
		}
		return text.String(), nil
	}
}
