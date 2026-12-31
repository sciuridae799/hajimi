package core

import (
	_ "embed"
	"path/filepath"
	"slices"
	"strings"
)

// 公开版的默认群聊提示，可通过配置覆盖。
//
//go:embed banter.md
var defaultBanter string

func (cfg *Config) groupSettings(profiles map[int64]groupProfile, id int64) groupProfile {
	p, ok := profiles[id]
	if !ok {
		p.InheritShort, p.InheritBanter, p.InheritVoice = true, true, true
	}
	if p.InheritShort {
		p.Short = slices.Contains(cfg.ShortBubbleGroups, id)
	}
	if p.InheritBanter {
		p.Banter = cfg.ManagedGroups && cfg.ManagedDefaults.Banter || slices.Contains(cfg.BanterGroups, id)
	}
	if p.InheritVoice {
		p.Voice = ""
		if cfg.ManagedGroups && cfg.ManagedDefaults.DualAudio || slices.Contains(cfg.DualAudioGroups, id) {
			p.Voice = "both"
		}
	}
	// 只对聊天命令保存的选项复核名单。独立 TOML 指定的后端型号随后单独加载。
	if p.Model != "" && !slices.Contains(cfg.SelectableModels, p.Model) {
		p.Model = ""
	}
	if p.ProactiveModel != "" && !slices.Contains(cfg.SelectableModels, p.ProactiveModel) {
		p.ProactiveModel = ""
	}
	return p
}

func (cfg *Config) banterPrompt(m Incoming) string {
	if !m.IsGroup || !m.profile.Banter {
		return ""
	}
	body := strings.TrimSpace(m.profile.BanterFile)
	if body == "" && cfg.BanterPromptPath != "" {
		if path, err := resolvePath(filepath.Dir(cfg.path), cfg.BanterPromptPath); err == nil {
			b, _ := cachedMarkdown(path)
			body = strings.TrimSpace(string(b))
		}
	}
	if body == "" {
		body = strings.TrimSpace(defaultBanter)
	}
	if !(strings.HasPrefix(body, "[") && strings.HasSuffix(body, "]") || strings.HasPrefix(body, "<") && strings.HasSuffix(body, ">")) {
		body = "[群聊串子模式（白名单动态注入）：\n" + body + "\n]"
	}
	return "\n" + body + "\n"
}

// HTTP 模型也读取已授权的本地技能说明。群聊始终使用访客列表，不复制或执行包内脚本。
func (cfg *Config) chatSkills(m Incoming) string {
	skills := cfg.Runtime.GuestSkills
	owner := cfg.privateOwner(m)
	if owner {
		skills = cfg.Runtime.OwnerSkills
	}
	source := cfg.Runtime.skillSource(owner)
	if source == "" || len(skills) == 0 {
		return ""
	}
	dir, e := resolvePath(filepath.Dir(cfg.path), source)
	if e != nil {
		return ""
	}
	d := runtimeTurn{skillsDir: dir}
	for _, name := range skills {
		// HTTP 经原版 memescope 按需检索，不随每轮附加玩梗示例。
		if name == "chuanzi-banter" {
			continue
		}
		d.skills = append(d.skills, name)
	}
	text, _ := d.syncSkills("")
	return text
}
