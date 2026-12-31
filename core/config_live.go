package core

import (
	"errors"
	"log"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
)

// 热更新只替换下面明确列出的模型参数、显示和节奏设置。启动配置仍是唯一的权限来源。
// 名单、管理员和审批策略固定为启动值。后端、密钥或其他非白名单项混改时仍拒绝整批。
type configFeed struct {
	base    Config
	current atomic.Pointer[Config]
	mu      sync.Mutex
	seen    os.FileInfo
}

func newConfigFeed(base Config) *configFeed {
	f := &configFeed{base: base}
	f.current.Store(&f.base)
	return f
}

// Live 返回只读快照。在途请求可以一直持有原快照，不需要持锁跨越网络调用。
func (c *Config) Live() *Config {
	if c.live == nil {
		return c
	}
	f := c.live
	if f.mu.TryLock() {
		f.refresh()
		f.mu.Unlock()
	}
	return f.current.Load()
}

func sameSnapshot(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Size() == b.Size() && a.ModTime() == b.ModTime() && os.SameFile(a, b)
}

func (f *configFeed) refresh() {
	path := f.base.path
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || sameSnapshot(before, f.seen) {
		return
	}
	decoded, parseErr := LoadConfig(path)
	after, err := os.Lstat(path)
	if err != nil || !sameSnapshot(before, after) {
		return
	}
	f.seen = after
	if parseErr != nil {
		// TOML 错误可能包含值，日志中不记录路径、字段值或解析器原文。
		log.Print("主配置解析失败，保留上次有效版本。")
		return
	}
	next, e := f.base.liveFields(decoded)
	if e != nil {
		log.Print(e)
		return
	}
	if !reflect.DeepEqual(next, decoded) {
		log.Print("名单、管理员或审批策略有变更，保留启动时的权限，需重启生效。其他可热更新项已应用。")
	}
	f.current.Store(&next)
}

func (c Config) liveFields(v Config) (Config, error) {
	// 模型名称、生成参数和流式传输随下一轮生效。端点、密钥和执行器仍需重新启动。
	for dst, src := range map[*ModelConfig]ModelConfig{&c.OpenAI: v.OpenAI, &c.DeepSeek: v.DeepSeek, &c.Claude: v.Claude} {
		if (src.Model == "" && dst.Model != "") || src.MaxTokens < 0 || (src.MaxTokens == 0 && dst != &c.DeepSeek) || src.MaxHistoryMessages < 2 || src.TimeoutSecs <= 0 || src.TimeoutSecs > 3600 || src.Temperature != nil && (*src.Temperature < 0 || *src.Temperature > 2) {
			return Config{}, errors.New("模型参数超出范围，保留上次有效版本。")
		}
		dst.Model, dst.MaxTokens, dst.MaxHistoryMessages, dst.Temperature, dst.Stream, dst.TimeoutSecs = src.Model, src.MaxTokens, src.MaxHistoryMessages, src.Temperature, src.Stream, src.TimeoutSecs
	}
	c.Runtime.Group.Model = v.Runtime.Group.Model
	c.Runtime.Owner.Model = v.Runtime.Owner.Model
	c.Runtime.Guest.Model = v.Runtime.Guest.Model
	c.Runtime.Side.Model = v.Runtime.Side.Model
	c.Runtime.Proactive.Model = v.Runtime.Proactive.Model
	c.Runtime.Router.Model = v.Runtime.Router.Model
	c.Runtime.RouterTimeoutSecs = v.Runtime.RouterTimeoutSecs
	if v.Interactions.ShareFollowupSecs < 0 || v.Interactions.ShareFollowupSecs > 3600 || v.Interactions.CallCooldownSecs < 0 || v.Interactions.CallCooldownSecs > 86400 {
		return Config{}, errors.New("互动时间配置超出范围。")
	}
	c.Interactions.ShareFollowupSecs = v.Interactions.ShareFollowupSecs
	c.Interactions.CallCooldownSecs = v.Interactions.CallCooldownSecs
	// AGY 仅热更新白名单中的技能名，来源目录、主人身份和执行权限仍需重启。
	if c.Runtime.Agy.Enabled {
		for _, name := range v.Runtime.GuestSkills {
			if !skillName.MatchString(name) {
				return Config{}, errors.New("访客技能名称无效，保留上次有效版本。")
			}
		}
		c.Runtime.GuestSkills = v.Runtime.GuestSkills
	}
	c.GuestImageCooldown = v.GuestImageCooldown
	c.FoldThreshold = v.FoldThreshold
	c.FoldThresholds = v.FoldThresholds
	c.ShortQQ = v.ShortQQ
	c.SoulRefreshTurns = v.SoulRefreshTurns
	c.ShortBubbleGroups, c.DualAudioGroups = v.ShortBubbleGroups, v.DualAudioGroups
	c.BanterGroups, c.BanterPromptPath = v.BanterGroups, v.BanterPromptPath
	c.ManagedDefaults.Banter, c.ManagedDefaults.DualAudio = v.ManagedDefaults.Banter, v.ManagedDefaults.DualAudio
	c.RouterEnabled = v.RouterEnabled
	c.DebounceTextMS = v.DebounceTextMS
	c.DebounceMediaMS = v.DebounceMediaMS
	c.DebounceMaxMS = v.DebounceMaxMS
	c.DebounceTypingExtendMS = v.DebounceTypingExtendMS
	c.DebounceTypingMaxMS = v.DebounceTypingMaxMS
	c.GroupContextGroups, c.GroupContextLimits = v.GroupContextGroups, v.GroupContextLimits
	c.GroupContextDefaultLimit = v.GroupContextDefaultLimit
	c.GroupContextMaxChars = v.GroupContextMaxChars
	c.Proactive.Frequency = v.Proactive.Frequency
	c.Proactive.MaxStaleness = v.Proactive.MaxStaleness
	// 只在本地比较副本上排除名单和审批的差异。实际快照 c 始终来自启动配置。
	v.OwnerQQ, v.FullAccessQQ = c.OwnerQQ, c.FullAccessQQ
	v.AllowedUsers, v.AllowedGroups, v.IgnoredUsers = c.AllowedUsers, c.AllowedGroups, c.IgnoredUsers
	v.MemberReadGroups = c.MemberReadGroups
	v.ManagedDefaults.MemberRead = c.ManagedDefaults.MemberRead
	v.JoinRules = c.JoinRules
	v.Features.Approvals, v.Features.OwnerInvites = c.Features.Approvals, c.Features.OwnerInvites
	if !reflect.DeepEqual(c, v) {
		return Config{}, errors.New("主配置包含需要重启的变更，本次不热更新。")
	}
	invalid := errors.New("主配置等待时间、上下文或频率超出范围，保留上次有效版本。")
	for _, n := range []int{c.DebounceTextMS, c.DebounceMediaMS, c.DebounceMaxMS, c.DebounceTypingExtendMS, c.DebounceTypingMaxMS} {
		if n < 0 || n > 60000 {
			return Config{}, invalid
		}
	}
	if c.GroupContextDefaultLimit < 0 || c.GroupContextDefaultLimit > 200 || c.GroupContextMaxChars < 1 || c.GroupContextMaxChars > 30000 || c.Proactive.Frequency < 0 || c.Proactive.Frequency > 10000 || c.Proactive.MaxStaleness < 0 || c.Proactive.MaxStaleness > 10000 {
		return Config{}, invalid
	}
	return c, nil
}
