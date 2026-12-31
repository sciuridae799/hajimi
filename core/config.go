package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

type ManagedGroupDefaults struct {
	MemberRead bool `toml:"member_read"`
	Banter     bool `toml:"banter"`
	DualAudio  bool `toml:"dual_audio"`
}

type Config struct {
	ManagedDefaults ManagedGroupDefaults `toml:"managed_group_defaults"`

	AGYConfig
	GuestImageCooldown int      `toml:"guest_image_gen_cooldown_secs"`
	OwnerName          string   `toml:"owner_name"`
	HeartbeatSecs      *int     `toml:"heartbeat_secs"`
	StreamIdleSecs     int      `toml:"stream_idle_timeout_secs"`
	TimeoutSecs        *int     `toml:"timeout_secs"`
	SelectableModels   []string `toml:"selectable_models"`
	live               *configFeed
	Interactions       InteractionConfig
	Runtime            RuntimeConfig
	Jobs               JobConfig
	JoinRules          []JoinRule `toml:"join_rules"`
	path               string
	Features           FeatureConfig
	Repositories       []RepoConfig `toml:"group_repos"`
	ProfilesPath       string       `toml:"peers_dir"`
	ShortBubbleGroups  []int64      `toml:"short_bubble_groups"`
	DualAudioGroups    []int64      `toml:"dual_audio_groups"`
	BanterGroups       []int64      `toml:"banter_groups"`
	BanterPromptPath   string       `toml:"banter_prompt_path"`
	ShortQQ            []int64      `toml:"short_bubble_qq"`

	FoldThreshold            int             `toml:"group_forward_default_threshold"`
	FoldThresholds           map[int64]int   `toml:"-"`
	BotName                  string          `toml:"bot_name"`
	RouterAPIURL             string          `toml:"router_api_url"`
	RouterAPIKey             string          `toml:"router_api_key"`
	RouterEnabled            bool            `toml:"router_enabled"`
	SoulLightPath            string          `toml:"soul_light_path"`
	SoulRefreshTurns         uint64          `toml:"soul_refresh_turns"`
	SoulPath                 string          `toml:"soul_path"`
	MemoryDir                string          `toml:"memory_dir"`
	ModelBackend             string          `toml:"model_backend"`
	OpenAI                   ModelConfig     `toml:"openai"`
	DeepSeek                 ModelConfig     `toml:"deepseek"`
	Claude                   ModelConfig     `toml:"claude"`
	ChannelBackend           string          `toml:"channel_backend"`
	StatePath                string          `toml:"state_path"`
	OwnerQQ                  []int64         `toml:"owner_qq"`
	FullAccessQQ             []int64         `toml:"full_access_qq"`
	AllowedUsers             []int64         `toml:"allowed_users"`
	AllowedGroups            []int64         `toml:"allowed_groups"`
	MemberReadGroups         []int64         `toml:"member_read_groups"`
	ManagedGroups            bool            `toml:"managed_groups"`
	IgnoredUsers             []int64         `toml:"ignored_users"`
	DebounceTextMS           int             `toml:"debounce_text_ms"`
	DebounceMediaMS          int             `toml:"debounce_media_ms"`
	DebounceMaxMS            int             `toml:"debounce_max_ms"`
	DebounceTypingExtendMS   int             `toml:"debounce_typing_extend_ms"`
	DebounceTypingMaxMS      int             `toml:"debounce_typing_max_ms"`
	GroupContextLimits       map[int64]int   `toml:"-"`
	GroupContextGroups       []int64         `toml:"group_context_groups"`
	GroupContextDefaultLimit int             `toml:"group_context_default_limit"`
	GroupContextMaxChars     int             `toml:"group_context_max_chars"`
	Proactive                ProactiveConfig `toml:"proactive_reply"`
	Tools                    ToolConfig      `toml:"tools"`
}

type ProactiveConfig struct {
	Enabled      bool
	Groups       []int64
	Frequency    int
	MaxStaleness int `toml:"max_staleness"`
}

type ToolConfig struct {
	OwnerDocuments  bool `toml:"owner_documents"`
	BackgroundTasks bool `toml:"background_tasks"`
	AGYImages       bool `toml:"agy_images"`
	Enabled         bool
	OwnerOnly       bool `toml:"owner_only"`
	Root            string
	MaxRounds       int `toml:"max_rounds"`
}

// LoadConfig 优先使用显式路径，其次是 HAJIMI_CONFIG，最后查找当前目录的 hajimi.toml。
func LoadConfig(path string) (Config, error) {
	if path == "" {
		path = strings.TrimSpace(os.Getenv("HAJIMI_CONFIG"))
	}
	optional := path == ""
	if optional {
		path = "hajimi.toml"
	}
	path, err := resolvePath(".", path)
	if err != nil {
		return Config{}, err
	}

	cfg := Config{path: path, GuestImageCooldown: 600, SelectableModels: []string{"deepseek-flash", "deepseek-v4-pro"}, Interactions: InteractionConfig{ShareFollowupSecs: 3600, CallCooldownSecs: 60},
		ProfilesPath: "data/peers", RouterEnabled: true,
		DebounceTextMS: 2000, DebounceMediaMS: 4500, DebounceMaxMS: 7000,
		DebounceTypingExtendMS: 5500, DebounceTypingMaxMS: 20000,
		GroupContextDefaultLimit: 30, GroupContextMaxChars: 8000,
		Proactive: ProactiveConfig{Frequency: 200, MaxStaleness: 20},
		Tools:     ToolConfig{Root: "data/tools", MaxRounds: 3},
		SoulPath:  "data/SOUL.md", MemoryDir: "data/memory",
		ChannelBackend: "qq_onebot", StatePath: "data/sessions.json",
		ModelBackend: "openai_api",
		OpenAI:       ModelConfig{APIBase: "https://api.openai.com/v1", Model: "gpt-4o-mini", MaxTokens: 4096, MaxHistoryMessages: 60, TimeoutSecs: 120},
		DeepSeek:     ModelConfig{APIBase: "https://api.deepseek.com/v1", Model: "deepseek-flash", MaxHistoryMessages: 60, TimeoutSecs: 120},
		Claude:       ModelConfig{APIBase: "https://api.anthropic.com", MaxTokens: 4096, MaxHistoryMessages: 60, TimeoutSecs: 120},
	}
	// 旧配置仅迁移模型及等待时间。进程、命令及权限必须由 runtime 显式指定。
	type snapshotDriver struct {
		Model           string
		TimeoutSecs     int  `toml:"timeout_secs"`
		IdleTimeoutSecs *int `toml:"idle_timeout_secs"`
	}
	file := struct {
		*Config
		Codex         snapshotDriver `toml:"codex"`
		ACP           snapshotDriver `toml:"claude_acp"`
		SideModel     string         `toml:"side_model"`
		DefaultModel  string         `toml:"default_model"`
		GuestSkills   []string       `toml:"guest_allowed_skills"`
		SkillsDir     string         `toml:"guest_skills_source_dir"`
		GroupModel    string         `toml:"group_default_model"`
		GuestModel    string         `toml:"guest_default_model"`
		RouterBackend string         `toml:"router_backend"`
		RouterModel   string         `toml:"router_model"`
		RouterTimeout int            `toml:"router_timeout_secs"`
		LegacyFold    int            `toml:"group_forward_threshold"`
		ContextLimits map[string]int `toml:"group_context_limits"`
		HajimiRules   []JoinRule     `toml:"group_join_rules"`
		GroupFolds    map[string]int `toml:"group_forward_thresholds"`
	}{Config: &cfg}
	meta, err := toml.DecodeFile(path, &file)
	if err != nil && !(optional && errors.Is(err, os.ErrNotExist)) {
		return Config{}, fmt.Errorf("读取配置 %s: %w", path, err)
	}
	// 未识别的名单字段可能导致访问范围意外扩大。
	if unknown := meta.Undecoded(); len(unknown) != 0 {
		return Config{}, fmt.Errorf("配置 %s 包含未知字段 %s", path, unknown[0])
	}
	if !meta.IsDefined("group_forward_default_threshold") {
		cfg.FoldThreshold = file.LegacyFold
	}
	if n, e := strconv.Atoi(strings.TrimSpace(os.Getenv("HAJIMI_GROUP_FORWARD_DEFAULT_THRESHOLD"))); e == nil && n >= 0 {
		cfg.FoldThreshold = n
	}
	if cfg.FoldThreshold < 0 {
		return Config{}, errors.New("群聊折叠阈值不能为负数")
	}
	if len(file.ContextLimits) > 0 {
		cfg.GroupContextLimits = make(map[int64]int, len(file.ContextLimits))
		for key, n := range file.ContextLimits {
			id, e := strconv.ParseInt(strings.TrimSpace(key), 10, 64)
			if e != nil || id <= 0 || n < 0 {
				return Config{}, errors.New("group_context_limits 群号或条数无效")
			}
			cfg.GroupContextLimits[id] = n
		}
	}
	cfg.JoinRules = append(cfg.JoinRules, snapshotRules(file.HajimiRules)...)
	if len(file.GroupFolds) > 0 {
		cfg.FoldThresholds = make(map[int64]int, len(file.GroupFolds))
		for key, n := range file.GroupFolds {
			id, e := strconv.ParseInt(strings.TrimSpace(key), 10, 64)
			if e != nil || n < 0 {
				return Config{}, errors.New("group_forward_thresholds 群号或折叠阈值无效")
			}
			cfg.FoldThresholds[id] = n
		}
	}
	if backend := strings.TrimSpace(os.Getenv("HAJIMI_CHANNEL_BACKEND")); backend != "" {
		cfg.ChannelBackend = backend
	}
	switch strings.ToLower(strings.TrimSpace(cfg.ChannelBackend)) {
	case "qq", "onebot", "qq_onebot":
		cfg.ChannelBackend = "qq_onebot"
	default:
		return Config{}, fmt.Errorf("不支持的 channel_backend %q", cfg.ChannelBackend)
	}

	if cfg.Tools.Enabled {
		cfg.Tools.Root, err = resolvePath(filepath.Dir(path), cfg.Tools.Root)
		if err != nil {
			return Config{}, fmt.Errorf("tools.root: %w", err)
		}
		if cfg.Tools.MaxRounds < 1 || cfg.Tools.MaxRounds > 8 {
			return Config{}, errors.New("tools.max_rounds 必须在 1 到 8 之间")
		}
	}
	if cfg.Proactive.Enabled && cfg.Proactive.Frequency < 2 {
		return Config{}, errors.New("主动回复 frequency 至少为 2")
	}
	if backend := strings.TrimSpace(os.Getenv("HAJIMI_MODEL_BACKEND")); backend != "" {
		cfg.ModelBackend = backend
	}
	cfg.ModelBackend = backendName(cfg.ModelBackend)
	r := &cfg.Runtime
	// 兼容原版顶层代理。服务单独配置时优先使用自己的值，包括显式留空。
	for section, provider := range map[string]*ModelConfig{"openai": &cfg.OpenAI, "deepseek": &cfg.DeepSeek, "claude": &cfg.Claude} {
		if !meta.IsDefined(section, "proxy_url") {
			provider.ProxyURL = cfg.ProxyURL
		}
	}
	if err := cfg.configureAGY(filepath.Dir(path)); err != nil {
		return Config{}, err
	}
	cfg.OwnerName = envOr("HAJIMI_OWNER_NAME", cfg.OwnerName)
	if cfg.GuestImageCooldown < 0 {
		return Config{}, errors.New("访客绘图冷却时间不能为负数")
	}
	if r.GuestSkills == nil {
		r.GuestSkills = file.GuestSkills
	}
	if file.SkillsDir != "" {
		r.guestSkillsDir, err = resolvePath(filepath.Dir(path), file.SkillsDir)
		if err != nil {
			return Config{}, err
		}
	}
	for name, dst := range map[string]**int{"AGY_TIMEOUT_SECS": &cfg.TimeoutSecs, "AGY_HEARTBEAT_SECS": &cfg.HeartbeatSecs} {
		if n, e := strconv.Atoi(os.Getenv(name)); e == nil && n >= 0 {
			*dst = &n
		}
	}
	if n, e := strconv.Atoi(envOr("HAJIMI_STREAM_IDLE_TIMEOUT_SECS", os.Getenv("AGY_STREAM_IDLE_TIMEOUT_SECS"))); e == nil && n >= 0 {
		cfg.StreamIdleSecs = n
	}
	if cfg.StreamIdleSecs < 0 || cfg.HeartbeatSecs != nil && *cfg.HeartbeatSecs < 0 || cfg.TimeoutSecs != nil && *cfg.TimeoutSecs < 0 {
		return Config{}, errors.New("运行时等待秒数不能为负")
	}

	if r.Group.Model == "" {
		r.Group.Model = envOr("HAJIMI_GROUP_DEFAULT_MODEL", file.GroupModel)
	}
	if r.Guest.Model == "" {
		r.Guest.Model = envOr("HAJIMI_GUEST_DEFAULT_MODEL", file.GuestModel)
	}
	if r.Side.Model == "" {
		r.Side.Model = envOr("HAJIMI_SIDE_MODEL", file.SideModel)
	}
	for _, item := range []struct {
		key string
		src snapshotDriver
		dst *DriverConfig
	}{{"codex", file.Codex, &r.Codex}, {"acp", file.ACP, &r.ACP}} {
		if item.src.TimeoutSecs < 0 || item.src.IdleTimeoutSecs != nil && *item.src.IdleTimeoutSecs < 0 {
			return Config{}, fmt.Errorf("%s 等待秒数不能为负", item.key)
		}
		if !meta.IsDefined("runtime", item.key, "model") {
			item.dst.Model = strings.TrimSpace(item.src.Model)
		}
		if !meta.IsDefined("runtime", item.key, "timeout_secs") {
			item.dst.TimeoutSecs = item.src.TimeoutSecs
		}
		if !meta.IsDefined("runtime", item.key, "idle_timeout_secs") {
			item.dst.IdleTimeoutSecs = item.src.IdleTimeoutSecs
		}
	}
	if r.Router.Backend == "" {
		r.Router.Backend = file.RouterBackend
	}
	if r.Router.Model == "" {
		r.Router.Model = strings.TrimSpace(file.RouterModel)
	}
	if !meta.IsDefined("runtime", "router_timeout_secs") {
		r.RouterTimeoutSecs = file.RouterTimeout
	}
	for _, role := range []*ModelChoice{&r.Group, &r.Owner, &r.Guest, &r.Side, &r.Router, &r.Proactive} {
		role.Backend = backendName(role.Backend)
	}
	if model := envOr("AGY_DEFAULT_MODEL", file.DefaultModel); model != "" {
		switch cfg.ModelBackend {
		case "openai_api":
			cfg.OpenAI.Model = model
		case "claude_api":
			cfg.Claude.Model = model
		case "deepseek_api":
			cfg.DeepSeek.Model = model
		}
		for _, driver := range []*DriverConfig{&r.Agy, &r.Codex, &r.ACP} {
			if driver.Model == "" {
				driver.Model = model
			}
		}
	}
	if state := strings.TrimSpace(os.Getenv("HAJIMI_STATE_PATH")); state != "" {
		cfg.StatePath = state
	}
	cfg.StatePath, err = resolvePath(filepath.Dir(path), cfg.StatePath)
	if err != nil {
		return Config{}, fmt.Errorf("state_path: %w", err)
	}
	if cfg.StatePath == path {
		return Config{}, errors.New("state_path 不能与配置文件相同")
	}
	cfg.ProfilesPath, err = optionalPath(filepath.Dir(path), "HAJIMI_PEERS_DIR", cfg.ProfilesPath)
	if err != nil {
		return Config{}, err
	}
	cfg.SoulPath, err = optionalPath(filepath.Dir(path), "HAJIMI_SOUL_PATH", cfg.SoulPath)
	if err != nil {
		return Config{}, err
	}
	cfg.SoulLightPath, err = optionalPath(filepath.Dir(path), "HAJIMI_SOUL_LIGHT_PATH", cfg.SoulLightPath)
	if err != nil {
		return Config{}, err
	}
	if v := os.Getenv("HAJIMI_SOUL_REFRESH_TURNS"); v != "" {
		cfg.SoulRefreshTurns, err = strconv.ParseUint(v, 10, 64)
		if err != nil {
			return Config{}, err
		}
	}
	cfg.MemoryDir, err = optionalPath(filepath.Dir(path), "HAJIMI_MEMORY_DIR", cfg.MemoryDir)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// 空路径显式关闭该模块，不读取工作目录。
func optionalPath(base, env, path string) (string, error) {
	if v, ok := os.LookupEnv(env); ok {
		path = v
	}
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	return resolvePath(base, path)
}

func resolvePath(base, path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("路径不能为空")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	return filepath.Abs(path)
}

// OpenSessionManager 将同一份渠道策略应用到共享的会话文件。
func (cfg Config) OpenSessionManager() (*SessionManager, error) {
	m, err := OpenSessionManager(cfg.StatePath)
	if err != nil {
		return nil, err
	}
	if cfg.path != "" && cfg.live == nil {
		cfg.live = newConfigFeed(cfg)
	}
	m.config = &cfg
	return m, nil
}

// 按可信配置重算权限，不采信消息自带的 FullAccess。
func (m *SessionManager) authorize(msg *Incoming) bool {
	cfg := m.config.Live()
	id := msg.UserID
	if (msg.Channel != "qq" && msg.Channel != "qq_onebot") || cfg.ChannelBackend != "qq_onebot" || id <= 0 || (msg.IsGroup && msg.GroupID <= 0) {
		return false
	}
	msg.profile = groupProfile{}
	msg.Channel = "qq"
	msg.FullAccess = slices.Contains(cfg.OwnerQQ, id) || slices.Contains(cfg.FullAccessQQ, id)
	m.mu.RLock()
	defer m.mu.RUnlock()
	if msg.IsGroup {
		msg.profile = cfg.groupSettings(m.state.Profiles, msg.GroupID)
	}
	if slices.Contains(cfg.ShortQQ, id) && (!msg.IsGroup || msg.profile.InheritShort) {
		msg.profile.Short = true
	}
	if !cfg.loadPeer(msg) {
		return false
	}
	if msg.IsGroup && cfg.ManagedGroups && !slices.Contains(m.state.Groups, msg.GroupID) {
		return false
	}
	if msg.FullAccess {
		return true
	}
	if slices.Contains(cfg.IgnoredUsers, id) || slices.Contains(m.state.Blocked, id) {
		return false
	}
	if msg.IsGroup {
		return cfg.ManagedGroups || len(cfg.AllowedGroups) == 0 || slices.Contains(cfg.AllowedGroups, msg.GroupID)
	}
	return len(cfg.AllowedUsers) == 0 || slices.Contains(cfg.AllowedUsers, id)
}
