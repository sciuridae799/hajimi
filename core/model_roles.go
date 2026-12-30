package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

func backendName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "agy", "agy_acp", "antigravity":
		return "agy_acp"
	case "codex", "codex_app_server", "codex-app-server", "codex_agent_server", "codex-agent-server", "codex_server":
		return "codex_app_server"
	case "claude_acp", "claude-acp", "claude_agent_acp", "claude-agent-acp", "claude_code_acp", "claude-code-acp", "acp":
		return "claude_acp"
	case "openai", "openai_api", "openai_http", "openai_compat", "http":
		return "openai_api"
	case "claude", "claude_api", "anthropic", "anthropic_api":
		return "claude_api"
	case "deepseek", "deepseek_api":
		return "deepseek_api"
	}
	return raw
}

type ModelChoice struct {
	Backend string
	Model   string
}

type RuntimeConfig struct {
	guestSkillsDir                               string
	Owner, Group, Guest, Side, Proactive, Router ModelChoice
	RouterTimeoutSecs                            int `toml:"router_timeout_secs"`
	Agy, Codex, ACP                              DriverConfig
	SkillsDir                                    string   `toml:"skills_dir"`
	OwnerSkills                                  []string `toml:"owner_skills"`
	GuestSkills                                  []string `toml:"guest_skills"`
}

func (r RuntimeConfig) skillSource(owner bool) string {
	if !owner && r.guestSkillsDir != "" {
		return r.guestSkillsDir
	}
	return r.SkillsDir
}

type DriverConfig struct {
	Args            []string `toml:"args"`
	IdleTimeoutSecs *int     `toml:"idle_timeout_secs"`
	SkillFiles      []string `toml:"skill_files"`
	OwnerCommands   []string `toml:"owner_commands"`
	GuestCommands   []string `toml:"guest_commands"`
	OwnerOutput     bool     `toml:"owner_output"`
	PassAPIKey      bool     `toml:"pass_api_key"`
	Enabled         bool
	Bin, Model      string
	TimeoutSecs     int `toml:"timeout_secs"`
	Guest           bool
	RecoveryBin     string `toml:"recovery_bin"`
}

// 先给目标后端填入明确指定的型号，再做后端校验。这样单独配置角色时不必重复填写默认型号。
func (cfg Config) choiceClient(c ModelChoice) (*modelClient, error) {
	if c.Backend != "" {
		cfg.ModelBackend = c.Backend
	}
	if c.Model != "" {
		switch cfg.ModelBackend {
		case "claude_api":
			cfg.Claude.Model = c.Model
		case "openai_api":
			cfg.OpenAI.Model = c.Model
		case "deepseek_api":
			cfg.DeepSeek.Model = c.Model
		}
	}
	return cfg.modelClient()
}

func (cfg Config) turnModel(base *modelClient, msg Incoming, kind CommandKind, key string, current uint64) (modelClient, error) {
	var selected ModelChoice
	switch {
	case msg.IsGroup:
		selected = cfg.Runtime.Group
	case cfg.privateOwner(msg):
		selected = cfg.Runtime.Owner
	default:
		selected = cfg.Runtime.Guest
	}
	if kind == ForkSide && cfg.Runtime.Side != (ModelChoice{}) {
		selected = cfg.Runtime.Side
	}
	if msg.proactive && cfg.Runtime.Proactive != (ModelChoice{}) {
		selected = cfg.Runtime.Proactive
	}
	if selected.Backend != "" && selected.Backend != cfg.ModelBackend {
		var err error
		base, err = cfg.choiceClient(selected)
		if err != nil {
			return modelClient{}, err
		}
	}
	m := *base
	if cfg.path != "" && m.driver == nil && (selected.Backend == "" || selected.Backend == cfg.ModelBackend) {
		var opts ModelConfig
		switch cfg.ModelBackend {
		case "deepseek_api":
			opts = cfg.DeepSeek
			opts.Model = envOr("DEEPSEEK_MODEL", opts.Model)
		case "openai_api":
			opts = cfg.OpenAI
			opts.Model = envOr("OPENAI_MODEL", opts.Model)
		case "claude_api":
			opts = cfg.Claude
			opts.Model = envOr("CLAUDE_MODEL", envOr("ANTHROPIC_MODEL", opts.Model))
		}
		if opts.Model != "" {
			m.config.Model, m.config.Stream, m.config.Temperature = opts.Model, opts.Stream, opts.Temperature
			m.config.MaxHistoryMessages, m.config.MaxTokens, m.config.TimeoutSecs = opts.MaxHistoryMessages, opts.MaxTokens, opts.TimeoutSecs
			if m.http != nil && base.config.TimeoutSecs != opts.TimeoutSecs {
				client := *m.http
				client.Timeout = time.Duration(opts.TimeoutSecs) * time.Second
				m.http = &client
			}
		}
	}
	if selected.Model != "" {
		m.config.Model = selected.Model
	}
	if !(kind == ForkSide && cfg.Runtime.Side != (ModelChoice{}) || msg.proactive && cfg.Runtime.Proactive != (ModelChoice{})) && msg.profile.Model != "" {
		m.config.Model = msg.profile.Model
	}
	if msg.proactive && msg.profile.ProactiveModel != "" {
		m.config.Model = msg.profile.ProactiveModel
	}
	err := cfg.scopeDriver(&m, msg, kind, key, current)
	return m, err
}

// 独立路由地址只能使用显式配置的路由凭据，绝不把对话凭据发往另一地址。
func (cfg Config) routeClient(role ModelChoice) (*modelClient, error) {
	if role.Backend != "" {
		cfg.ModelBackend = role.Backend
	}
	endpoint, key := strings.TrimSpace(cfg.RouterAPIURL), strings.TrimSpace(cfg.RouterAPIKey)
	if endpoint != "" || key != "" {
		var settings *ModelConfig
		switch cfg.ModelBackend {
		case "claude_api":
			settings = &cfg.Claude
		case "deepseek_api":
			settings = &cfg.DeepSeek
		case "openai_api":
			settings = &cfg.OpenAI
		default:
			return nil, fmt.Errorf("独立路由地址需要 HTTP 后端")
		}
		if endpoint != "" {
			u, e := url.Parse(endpoint)
			if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || key == "" {
				return nil, fmt.Errorf("独立路由地址或凭据无效")
			}
			settings.APIBase = endpoint
		}
		settings.APIKey = key
	}
	m, e := cfg.choiceClient(role)
	if e != nil {
		return nil, e
	}
	if endpoint != "" {
		m.endpoint = endpoint
	}
	if key != "" {
		m.config.APIKey = key
	}
	if role.Model != "" {
		m.config.Model = role.Model
	}
	if m.driver == nil {
		zero := 0.0
		m.config.Temperature = &zero
	}
	return m, nil
}

// 路由建议只供管理员查看，不执行停止、抢占、插话或任何工具。
func (cfg *Config) routeAdvice(ctx context.Context, msg Incoming, arg string) string {
	if !cfg.privateOwner(msg) {
		return "路由建议仅限管理员私聊。"
	}
	if arg == "" {
		return "请在 /a 路由建议 后填写要分析的话。"
	}
	r := cfg.Runtime.Router
	backend := r.Backend
	if backend == "" {
		backend = cfg.ModelBackend
	}
	switch backend {
	case "openai_api", "claude_api", "deepseek_api":
	default:
		return "路由建议需要 HTTP 模型。"
	}
	m, e := cfg.routeClient(r)
	if e != nil {
		return "路由模型未配置。"
	}
	secs := cfg.Runtime.RouterTimeoutSecs
	if secs <= 0 {
		secs = 8
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(secs)*time.Second)
	defer cancel()
	m.config.MaxTokens = min(m.config.MaxTokens, 512)
	reply, e := m.ask(ctx, "只对用户的话分类。仅返回 JSON 对象，字段 action 只可取 queue、side、correct、takeover、stop、status，分别代表排队、临时插问、纠正当前任务、接管、停止、查询进度。", []message{{"user", clip(arg, 2000)}}, toolScope{})
	var out struct{ Action string }
	options := map[string]string{"queue": "/a 排队", "side": "/a 插问", "correct": "更正一下，", "takeover": "/a 接管", "stop": "/a 停止", "status": "/a 状态"}
	if e != nil || json.Unmarshal([]byte(reply), &out) != nil || options[out.Action] == "" {
		return "没有取得有效建议，当前任务不变。"
	}
	return "建议使用「" + options[out.Action] + "」。当前任务不变。"
}

func (m *modelClient) listModels(ctx context.Context) string {
	current := m.config.Model
	if current == "" {
		current = "运行时默认"
	}
	fallback := "没有取得远端清单。当前模型为 " + current
	if m.driver != nil {
		ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		names, e := m.driver.models(ctx)
		if e == ErrRuntimeAuth {
			return "运行时尚未登录。当前模型为 " + current
		}
		if e != nil || names == "" {
			return fallback
		}
		return "当前模型 " + current + "\n" + clip(names, 3200)
	}
	if m.endpoint == "" {
		return fallback
	}
	u, err := url.Parse(m.endpoint)
	if err != nil {
		return fallback
	}
	u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/chat/completions"), "/messages") + "/models"
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return fallback
	}
	m.authorizeRequest(req)
	res, err := m.send(ctx, req)
	if err != nil {
		return fallback
	}
	defer res.Body.Close()
	var payload struct{ Data []struct{ ID string } }
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&payload) != nil {
		return fallback
	}
	var names []string
	for _, row := range payload.Data {
		if row.ID != "" {
			names = append(names, row.ID)
		}
	}
	if len(names) == 0 {
		return fallback
	}
	slices.Sort(names)
	names = slices.Compact(names)
	return fmt.Sprintf("当前模型 %s\n服务返回 %d 个模型，切换仍受会话权限限制。\n%s", m.config.Model, len(names), clip(strings.Join(names, "\n"), 3200))
}

// 管理员的私聊选择只适用于所在会话，不覆盖独立的旁支模型或群模型。
func (c *Chat) chatModel(cfg *Config, msg Incoming, kind CommandKind, key string, id uint64) (modelClient, error) {
	m, e := cfg.turnModel(c.model, msg, kind, key, id)
	if e == nil && cfg.privateOwner(msg) && !(kind == ForkSide && cfg.Runtime.Side != (ModelChoice{})) {
		if choice := c.sessions.boundModel(key); choice != "" {
			m.config.Model = choice
		}
	}
	return m, e
}

// 群设置的调用者可能持有会话写锁，这里只解析配置，不重复读取会话。
func (q *QQ) displayGroupModel(msg Incoming) (string, bool) {
	if q.chat.model == nil {
		if msg.proactive && msg.profile.ProactiveModel != "" {
			return msg.profile.ProactiveModel, false
		}
		return msg.profile.Model, false
	}
	key, _ := msg.chatKey()
	model, err := q.cfg.Live().turnModel(q.chat.model, msg, Ask, key, 0)
	if err != nil {
		return "配置不可用", false
	}
	return model.config.Model, model.claude || model.deepseek
}
