package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
)

type peerCacheEntry struct {
	info    os.FileInfo
	profile peerProfile
}

var peerCache sync.Map

type peerProfile struct {
	GuestImageCooldown *int `toml:"guest_image_gen_cooldown_secs"`
	stale              bool
	Model              string
	Voice              string `toml:"voice_mode"`
	Prompt             string `toml:"system_prompt"`
	File               string `toml:"system_prompt_path"`
	Short              *bool  `toml:"short_bubble"`
	Ignored            bool
	Banter             *bool
	Context            *int       `toml:"group_context_limit"`
	MaxChars           int        `toml:"group_context_max_chars"`
	Fold               *int       `toml:"group_forward_threshold"`
	TextMS             *int       `toml:"debounce_text_ms"`
	MediaMS            *int       `toml:"debounce_media_ms"`
	MaxMS              *int       `toml:"debounce_max_ms"`
	TypingMS           *int       `toml:"debounce_typing_extend_ms"`
	TypingMaxMS        *int       `toml:"debounce_typing_max_ms"`
	Rules              []JoinRule `toml:"join_rules"`
	Proactive          *struct {
		Enabled   bool
		Frequency *int
		Stale     *int `toml:"max_staleness"`
		Context   *int `toml:"context_messages"`
		Model     string
	} `toml:"proactive_reply"`
}

func (cfg *Config) peer(kind string, id int64) (peerProfile, bool) {
	var v peerProfile
	if cfg.ProfilesPath == "" || id <= 0 {
		return v, true
	}
	path := filepath.Join(cfg.ProfilesPath, fmt.Sprintf("%s_%d.toml", kind, id))
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		peerCache.Delete(path)
		return v, true
	}
	prev, found := peerCache.Load(path)
	if found {
		item := prev.(peerCacheEntry)
		if err == nil && sameSnapshot(info, item.info) {
			return item.profile, true
		}
	}
	if err == nil {
		if raw, e := os.ReadFile(path); e == nil {
			if meta, decodeErr := toml.Decode(string(raw), &v); decodeErr == nil && (v.Voice == "" || v.Voice == "dual" || v.Voice == "text_only" || v.Voice == "native_only") {
				for _, key := range meta.Undecoded() {
					if len(key) > 0 && key[0] == "join_rules" {
						v.stale = true
					}
				}
				v.Rules = snapshotRules(v.Rules)
				peerCache.Store(path, peerCacheEntry{info, v})
				return v, true
			}
		}
	}
	// 编辑器写到一半时沿用上次有效的偏好，暂不执行旧审批规则。
	if found {
		v = prev.(peerCacheEntry).profile
		v.stale = true
	}
	return v, found
}

func (cfg *Config) ignoredPeer(id int64) bool {
	user, ok := cfg.peer("private", id)
	return !ok || user.Ignored
}

// 私聊只有忽略和短气泡偏好参与群消息。兼容平铺档案，已有分目录配置最后覆盖。
func (cfg *Config) loadPeer(m *Incoming) bool {
	p := m.profile
	kind, id := "private", m.UserID
	v, ok := cfg.peer(kind, id)
	if !ok || v.Ignored && !m.FullAccess {
		return false
	}
	if v.Short != nil {
		p.Short = *v.Short
	}
	if m.IsGroup {
		kind, id = "group", m.GroupID
		v, ok = cfg.peer(kind, id)
		if !ok {
			return false
		}
		if p.Fold == nil {
			if n, found := cfg.FoldThresholds[id]; found {
				p.Fold = &n
			}
		}
		if p.Context == 0 {
			p.Context, p.contextSet = cfg.GroupContextLimits[id]
		}
		if v.Context != nil {
			p.Context, p.contextSet = *v.Context, true
		}
		if v.MaxChars > 0 {
			p.MaxChars = v.MaxChars
		}
		if v.Short != nil {
			p.Short = *v.Short
		}
		if v.Banter != nil {
			p.Banter = *v.Banter
		}
		if a := v.Proactive; a != nil {
			p.peerProactive = true
			p.ProactiveEnabled = &a.Enabled
			frequency := override(200, a.Frequency)
			p.Frequency = &frequency
			p.Stale = override(20, a.Stale)
			p.ProactiveContext = min(200, max(1, override(50, a.Context)))
			p.ProactiveModel = strings.TrimSpace(a.Model)
		}
	}
	if model := strings.TrimSpace(v.Model); model != "" && p.Model == "" {
		p.Model = model
	}
	p.guestImageCooldown = v.GuestImageCooldown
	if v.Voice != "" {
		p.Voice = map[string]string{"dual": "both", "native_only": "audio", "text_only": "transcript"}[v.Voice]
		if p.Voice == "" {
			return false
		}
	}
	if v.Fold != nil {
		p.Fold = v.Fold
	}
	if v.TextMS != nil {
		p.TextMS = v.TextMS
	}
	if v.MediaMS != nil {
		p.MediaMS = v.MediaMS
	}
	if v.MaxMS != nil {
		p.MaxMS = v.MaxMS
	}
	if v.TypingMS != nil {
		p.TypingMS = v.TypingMS
	}
	if v.TypingMaxMS != nil {
		p.TypingMaxMS = v.TypingMaxMS
	}
	inline := strings.TrimSpace(v.Prompt)
	if path := strings.TrimSpace(v.File); path != "" {
		if filepath.IsAbs(path) {
			rel, e := filepath.Rel(cfg.ProfilesPath, path)
			if e != nil {
				return false
			}
			path = rel
		}
		root, e := os.OpenRoot(cfg.ProfilesPath)
		if e != nil {
			return false
		}
		body, e := root.ReadFile(path)
		root.Close()
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return false
		}
		inline = strings.TrimSpace(strings.TrimSpace(string(body)) + "\n\n" + inline)
	}
	if inline != "" {
		p.Prompt = clip(inline, 3000)
	}
	if cfg.ProfilesPath != "" {
		path := filepath.Join(cfg.ProfilesPath, kind, fmt.Sprintf("%d.toml", id))
		raw, err := cachedMarkdown(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
		if err == nil {
			// 不让 TOML 解码器原地改动共享的群设置指针。
			for _, value := range []**int{&p.Frequency, &p.Fold, &p.TextMS, &p.MediaMS, &p.TypingMS, &p.TypingMaxMS, &p.MaxMS} {
				if *value != nil {
					v := **value
					*value = &v
				}
			}
			for _, value := range []**bool{&p.ProactiveEnabled, &p.ProactiveBanter} {
				if *value != nil {
					v := **value
					*value = &v
				}
			}
			file := struct {
				*groupProfile
				Threshold *int `toml:"group_forward_threshold"`
			}{groupProfile: &p}
			if _, err := toml.Decode(string(raw), &file); err != nil {
				return false
			}
			if file.Threshold != nil {
				p.Fold = file.Threshold
			}
		}
	}
	if p.Context < 0 || p.Stale < 0 || p.Frequency != nil && *p.Frequency < 0 || p.Ignore || (p.Fold != nil && *p.Fold < 0) {
		return false
	}
	for _, v := range []*int{p.TextMS, p.MediaMS, p.TypingMS, p.TypingMaxMS, p.MaxMS} {
		if v != nil && (*v < 0 || *v > 60000) {
			return false
		}
	}
	if p.PromptFile != "" || p.BanterFile != "" {
		root, e := os.OpenRoot(cfg.ProfilesPath)
		if e != nil {
			return false
		}
		defer root.Close()
		for _, v := range []*string{&p.PromptFile, &p.BanterFile} {
			if *v == "" {
				continue
			}
			body, e := root.ReadFile(*v)
			if e != nil {
				return false
			}
			*v = clip(string(body), 3000)
		}
		if p.PromptFile != "" {
			p.Prompt = p.PromptFile
		}
	}
	m.profile = p
	return true
}
