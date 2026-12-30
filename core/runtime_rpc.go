package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type rpcSession struct {
	*driverProcess
	req            driverRequest
	serial         int
	session, turn  string
	done, denied   bool
	text           strings.Builder
	item, fallback string
}

var errAgentRPC = errors.New("外部运行时拒绝了请求")

func (s *rpcSession) send(v object) error {
	v["jsonrpc"] = "2.0"
	return json.NewEncoder(s.in).Encode(v)
}

func (s *rpcSession) answer(v object) error {
	params := dict(v["params"])
	id := v["id"]
	var result object
	switch field(v, "method") {
	case "session/request_permission":
		tool := dict(params["toolCall"])
		input := dict(tool["rawInput"])
		allow := field(tool, "kind") == "read" && s.req.canRead(field(input, "file_path", "path", "Path"))
		switch field(tool, "kind") {
		case "execute":
			allow = s.req.allowCommand(input)
		case "edit", "write":
			allow = s.req.allowChanges(input)
		}
		pick := "reject_once"
		if allow {
			pick = "allow_once"
		}
		choice := object{"outcome": "cancelled"}
		options, _ := params["options"].([]any)
		for _, o := range options {
			opt := dict(o)
			if field(opt, "kind") == pick {
				choice = object{"outcome": "selected", "optionId": opt["optionId"]}
				break
			}
		}
		s.denied = s.denied || !allow || choice["outcome"] == "cancelled"
		result = object{"outcome": choice}
	case "item/commandExecution/requestApproval", "execCommandApproval", "item/fileChange/requestApproval", "applyPatchApproval":
		command := field(v, "method") == "execCommandApproval" || field(v, "method") == "item/commandExecution/requestApproval"
		decision := "decline"
		if command && s.req.allowCommand(params) || !command && s.req.allowChanges(params) {
			decision = "accept"
		}
		s.denied = s.denied || decision == "decline"
		result = object{"decision": decision}
	case "item/tool/requestUserInput":
		result = object{"answers": object{}}
	default:
		return s.send(object{"id": id, "error": object{"code": -32601, "message": "Unavailable"}})
	}
	return s.send(object{"id": id, "result": result})
}

// 工具事件和新回复项结束当前草稿。只有后续没有正文时才使用上一段。
func (s *rpcSession) boundary() {
	if text := s.text.String(); strings.TrimSpace(text) != "" {
		s.fallback = text
	}
	s.text.Reset()
	s.item = ""
}
func rpcText(block object) string {
	if text := field(block, "text"); text != "" {
		return text
	}
	parts, ok := block["content"].([]any)
	if !ok {
		parts = []any{block["content"]}
	}
	var out strings.Builder
	for _, part := range parts {
		p := dict(part)
		if kind := field(p, "type"); kind == "" || kind == "text" || kind == "output_text" {
			out.WriteString(field(p, "text"))
		}
	}
	return out.String()
}
// Codex 协议同时使用 {thread:{id:...}} 和 {threadId:...}，turn 同理。
func rpcID(v object, key string) string {
	if id := strings.TrimSpace(field(dict(v[key]), "id")); id != "" {
		return id
	}
	return strings.TrimSpace(field(v, key+"Id"))
}

func (s *rpcSession) event(v object) error {
	p := dict(v["params"])
	if id := rpcID(p, "thread"); id != "" && id != s.session {
		return nil
	}
	if id := field(p, "sessionId"); id != "" && id != s.session {
		return nil
	}
	turnID := rpcID(p, "turn")
	if s.turn != "" && turnID != "" && turnID != s.turn {
		return nil
	}
	switch field(v, "method") {
	case "turn/started":
		if s.turn == "" {
			s.turn = turnID
		}
	case "session/update":
		u := dict(p["update"])
		switch field(u, "sessionUpdate") {
		case "agent_message_chunk", "agent_output":
			s.text.WriteString(rpcText(u))
		case "tool_call", "tool_call_update":
			s.boundary()
			if id := field(u, "toolCallId"); id != "" {
				switch strings.ToLower(field(u, "status")) {
				case "completed", "failed", "cancelled", "canceled", "error":
					delete(s.tools, id)
				default:
					s.tools[id] = true
				}
			}
		}
	case "item/agentMessage/delta", "item/delta":
		delta := field(p, "delta")
		if delta == "" {
			delta = field(dict(p["delta"]), "text")
		}
		if delta != "" {
			if id := field(p, "itemId"); id != "" {
				if s.item != "" && s.item != id {
					s.boundary()
				}
				s.item = id
			}
			s.text.WriteString(delta)
		}
	case "item/started", "item/completed":
		item := dict(p["item"])
		id := field(item, "id")
		done := field(v, "method") == "item/completed"
		switch field(item, "type") {
		case "agentMessage", "agent_message":
			if text := rpcText(item); done && strings.TrimSpace(text) != "" {
				s.text.Reset()
				s.text.WriteString(text)
				s.item = id
			}
		case "", "userMessage", "user_message", "reasoning":
		default:
			if done {
				delete(s.tools, id)
			} else {
				if id != "" {
					s.tools[id] = true
				}
				s.boundary()
			}
		}
	case "turn/completed":
		turn := dict(p["turn"])
		status := field(turn, "status")
		if status == "" {
			status = field(p, "status")
		}
		if status != "" && status != "completed" {
			return errors.New("外部任务未完成")
		}
		s.done = true
	}
	return nil
}

// 加载旧会话期间忽略重放事件，只拼接本次 prompt 或 turn 的回复。
func (s *rpcSession) next(stream bool) (object, error) {
	v, e := s.read()
	if e != nil {
		return nil, e
	}
	if field(v, "method") == "" {
		return v, nil
	}
	if v["id"] != nil {
		return nil, s.answer(v)
	}
	if stream {
		return nil, s.event(v)
	}
	return nil, nil
}

func (s *rpcSession) call(name string, p object) (object, error) {
	s.serial++
	if e := s.send(object{"method": name, "params": p, "id": s.serial}); e != nil {
		return nil, e
	}
	for {
		v, e := s.next(name == "turn/start" || name == "session/prompt")
		if e != nil {
			return nil, e
		}
		if field(v, "id") != fmt.Sprint(s.serial) {
			continue
		}
		if v["error"] != nil {
			return nil, errAgentRPC
		}
		return dict(v["result"]), nil
	}
}

func (d *runtimeTurn) rpc(ctx context.Context, r driverRequest, list bool) (string, error) {
	args := d.cfg.Args
	codex := d.backend == "codex_app_server"
	if codex && args == nil {
		args = []string{"app-server"}
	}
	p, e := d.openDriver(r.command(ctx, d.cfg.Bin, args...), r.model)
	if e != nil {
		return "", e
	}
	defer p.close()
	s := rpcSession{driverProcess: p, req: r}
	info := object{"name": "mon3tr", "version": "1.0"}
	if codex {
		if _, e = s.call("initialize", object{"clientInfo": info, "capabilities": object{"experimentalApi": true}}); e != nil {
			return "", e
		}
		if e = s.send(object{"method": "initialized", "params": object{}}); e != nil {
			return "", e
		}
		if list {
			v, e := s.call("model/list", object{})
			if e != nil {
				return "", e
			}
			return rpcModels(v["data"]), nil
		}
		if e = s.codex(d); e != nil {
			return "", e
		}
	} else {
		v, e := s.call("initialize", object{"protocolVersion": 1, "clientCapabilities": object{}, "clientInfo": info})
		if e != nil {
			return "", e
		}
		if list {
			info, e := s.call("session/new", object{"cwd": r.work, "mcpServers": []any{}})
			if e != nil {
				return "", e
			}
			names := rpcModels(dict(info["models"])["availableModels"])
			if names == "" {
				options, _ := info["configOptions"].([]any)
				for _, v := range options {
					opt := dict(v)
					if field(opt, "category") == "model" || field(opt, "id") == "model" {
						names = rpcModels(opt["options"])
						break
					}
				}
			}
			return names, nil
		}
		caps := dict(v["agentCapabilities"])
		if caps == nil {
			caps = dict(v["capabilities"])
		}
		if e = s.claude(d, caps); e != nil {
			return "", e
		}
	}
	d.thread = s.session
	if strings.TrimSpace(s.text.String()) == "" {
		if s.denied {
			return "这项操作超出当前会话的权限，未执行。", nil
		}
		return s.fallback, nil
	}
	return s.text.String(), nil
}

func (s *rpcSession) codex(d *runtimeTurn) error {
	r := s.req
	params := object{"cwd": r.work, "approvalPolicy": "on-request", "sandbox": "read-only"}

	if r.model != "" {
		params["model"] = r.model
	}
	var v object
	var e error
	resume := false
	if d.thread != "" {
		params["threadId"] = d.thread
		v, e = s.call("thread/resume", params)
		if e != nil && !errors.Is(e, errAgentRPC) {
			return e
		}
		resume = e == nil
	}
	if !resume {
		delete(params, "threadId")
		v, e = s.call("thread/start", params)
		if e != nil {
			return e
		}
	}
	s.session = rpcID(v, "thread")
	if s.session == "" && resume {
		s.session = d.thread
	}
	if s.session == "" {
		return errors.New("缺少 Codex 线程编号")
	}
	inputs := []object{{"type": "text", "text": r.text(resume)}}
	for _, img := range r.images {
		inputs = append(inputs, object{"type": "localImage", "path": img.path})
	}
	delete(params, "sandbox")
	params["threadId"] = s.session
	params["input"] = inputs
	v, e = s.call("turn/start", params)
	if e != nil {
		return e
	}
	if id := rpcID(v, "turn"); id != "" {
		s.turn = id
	}
	for !s.done {
		if _, e = s.next(true); e != nil {
			return e
		}
	}
	return nil
}

func (s *rpcSession) claude(d *runtimeTurn, caps object) error {
	r := s.req
	params := object{"cwd": r.work, "mcpServers": []any{}}
	var v object
	var e error
	resume := false
	if d.thread != "" && caps["loadSession"] == true {
		params["sessionId"] = d.thread
		v, e = s.call("session/load", params)
		if e != nil && !errors.Is(e, errAgentRPC) {
			return e
		}
		if e == nil {
			resume = true
			s.session = strings.TrimSpace(field(v, "sessionId"))
			if s.session == "" {
				s.session = d.thread
			}
		}
	}
	if !resume {
		delete(params, "sessionId")
		v, e = s.call("session/new", params)
		if e != nil {
			return e
		}
		s.session = strings.TrimSpace(field(v, "sessionId"))
	}
	if s.session == "" {
		return errors.New("缺少 ACP 会话编号")
	}
	modes, _ := dict(v["modes"])["availableModes"].([]any)
	for _, mode := range modes {
		if r.output == "" && len(r.commands) == 0 && field(dict(mode), "id") == "plan" {
			if _, e = s.call("session/set_mode", object{"sessionId": s.session, "modeId": "plan"}); e != nil {
				return e
			}
			break
		}
	}
	if r.model != "" && field(dict(v["models"]), "currentModelId") != r.model {
		_, e = s.call("session/set_model", object{"sessionId": s.session, "modelId": r.model})
		if errors.Is(e, errAgentRPC) {
			options, _ := v["configOptions"].([]any)
			for _, option := range options {
				o := dict(option)
				if field(o, "category") == "model" || field(o, "id") == "model" {
					_, e = s.call("session/set_config_option", object{"sessionId": s.session, "configId": o["id"], "value": r.model})
					break
				}
			}
		}
		if e != nil {
			return e
		}
	}
	inputs := []object{{"type": "text", "text": r.text(resume)}}
	if len(r.images) > 0 && dict(caps["promptCapabilities"])["image"] != true {
		return errors.New("当前 ACP 模型没有公布图片支持")
	}
	for _, img := range r.images {
		inputs = append(inputs, object{"type": "image", "mimeType": img.mime, "data": img.data})
	}
	out, e := s.call("session/prompt", object{"sessionId": s.session, "prompt": inputs})
	if e != nil {
		return e
	}
	if out["stopReason"] == "cancelled" || out["stopReason"] == "refusal" {
		return errors.New("ACP 任务已取消或被拒绝")
	}
	return nil
}

func rpcModels(rows any) string {
	items, _ := rows.([]any)
	var names []string
	for _, item := range items {
		if id := field(dict(item), "modelId", "id", "model", "value"); id != "" {
			names = append(names, id)
		}
	}
	return strings.Join(names, "\n")
}
