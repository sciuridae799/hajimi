package core

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 频率和折叠阈值可显式设为 0，nil 表示跟随全局设置。
type groupProfile struct {
	Voice                                         string
	Ignore                                        bool
	PromptFile                                    string
	BanterFile                                    string
	ProactiveEnabled                              *bool
	ProactiveBanter                               *bool
	ProactiveModel                                string
	ProactiveContext, Stale, MaxChars             int
	TextMS, MediaMS, TypingMS, TypingMaxMS, MaxMS *int
	ImageCooldown, AsideCooldown, AsideChars      int
	// 旧档案没有继承标记，保留已存的显式偏好。
	InheritShort, InheritBanter, InheritVoice bool
	Short                                     bool
	Banter                                    bool
	Prompt                                    string
	Model                                     string
	Frequency                                 *int
	Fold                                      *int
	Context                                   int
	guestImageCooldown                        *int
	contextSet, peerProactive                 bool
}

func (p groupProfile) frequency(cfg *Config) int {
	if p.Frequency != nil {
		return *p.Frequency
	}
	return cfg.Proactive.Frequency
}
func (p groupProfile) fold(cfg *Config) int {
	if p.Fold != nil {
		return *p.Fold
	}
	return cfg.FoldThreshold
}

const profileHelp = "群设置 群号\n群设置 群号 人设 简明回答\n群设置 群号 短气泡 开\n群设置 群号 玩梗 开\n群设置 群号 模型 deepseek-flash\n群设置 群号 语音 转写\n群设置 群号 频率 200\n群设置 群号 上下文 15\n群设置 群号 折叠 200\n群设置 群号 插话 开\n群设置 群号 插话玩梗 关\n群设置 群号 插话模型 deepseek-flash\n群设置 群号 插话上下文 12\n群设置 群号 过期 10\n群设置 群号 插话冷却 60\n群设置 群号 插话字数 50\n群设置 群号 输入等待 5500\n群设置 群号 重置"

// 仅由已鉴权的主人调用，群内仅可设置当前群。q.mu 和 m.mu 均已持有。
func (q *QQ) editGroup(arg string) string {
	cfg := q.cfg.Live()
	raw, rest := splitWord(arg)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return profileHelp
	}
	m := q.chat.sessions
	if !cfg.ManagedGroups || !slices.Contains(m.state.Groups, id) {
		return "请先用「开启群 群号」启用这个群。"
	}
	p := cfg.groupSettings(m.state.Profiles, id)
	attr, value := splitWord(rest)
	switch attr {
	case "":
	case "玩梗", "短气泡", "插话", "插话玩梗":
		if value != "开" && value != "关" {
			return "请在设置项后填写 开 或 关。"
		}
		v := value == "开"
		if attr == "插话" {
			p.ProactiveEnabled = &v
		} else if attr == "插话玩梗" {
			p.ProactiveBanter = &v
		} else if attr == "玩梗" {
			p.Banter, p.InheritBanter = v, false
		} else {
			p.Short, p.InheritShort = v, false
		}
	case "人设":
		if value == "" || utf8.RuneCountInString(value) > 800 {
			return "请填写 1 至 800 字的群人设。"
		}
		p.Prompt = value
	case "模型", "插话模型":
		if reset := strings.ToLower(value); reset == "default" || reset == "默认" || reset == "reset" {
			value = ""
		} else if !slices.Contains(cfg.SelectableModels, value) {
			return "可选模型为 " + strings.Join(cfg.SelectableModels, "、") + "。"
		}
		if attr == "插话模型" {
			p.ProactiveModel = value
		} else {
			p.Model = value
		}
	case "语音":
		v := map[string]string{"转写": "transcript", "原声": "audio", "双轨": "both"}[value]
		if v == "" {
			return "请指定 转写、原声 或 双轨。"
		}
		p.Voice, p.InheritVoice = v, false
	case "频率", "折叠", "上下文", "插话上下文", "过期", "背景字数", "文字等待", "媒体等待", "输入等待", "最长等待", "图片冷却", "插话冷却", "插话字数":
		n, e := strconv.Atoi(value)
		if e != nil || n < 0 || (attr != "折叠" && n > 10000) {
			return profileHelp
		}
		switch attr {
		case "文字等待":
			p.TextMS = &n
		case "媒体等待":
			p.MediaMS = &n
		case "输入等待":
			p.TypingMS = &n
		case "最长等待":
			p.MaxMS = &n
		case "插话冷却":
			p.AsideCooldown = n
		case "插话字数":
			if n != 0 && (n < 8 || n > 300) {
				return "插话字数填 8 至 300，填 0 恢复默认。"
			}
			p.AsideChars = n
		case "图片冷却":
			p.ImageCooldown = n
		case "背景字数":
			p.MaxChars = n
		case "插话上下文", "过期":
			if n < 1 || n > 100 {
				return "请填 1 到 100 条。"
			}
			if attr == "过期" {
				p.Stale = n
			} else {
				p.ProactiveContext = n
			}
		case "频率":
			if n == 1 {
				return "插话频率填 2 至 10000，填 0 关闭主动插话。"
			}
			p.Frequency = &n
		case "折叠":
			p.Fold = &n
		case "上下文":
			if n < 1 || n > 100 {
				return "上下文条数应为 1 至 100。"
			}
			p.Context = n
		}
	case "重置":
		if value != "" {
			return profileHelp
		}
		p = cfg.groupSettings(nil, id)
	default:
		return profileHelp
	}
	if attr != "" {
		next := m.state
		next.Profiles = maps.Clone(next.Profiles)
		if next.Profiles == nil {
			next.Profiles = make(map[int64]groupProfile)
		}
		if attr == "重置" {
			delete(next.Profiles, id)
		} else {
			next.Profiles[id] = p
		}
		if saveJSON(m.path, next) != nil {
			return "保存失败，原设置未变。"
		}
		m.state = next
		if g := q.groups[id]; g != nil && g.active != nil {
			g.cancel()
		}
		delete(q.groups, id)
	}
	view := Incoming{Channel: "qq", IsGroup: true, GroupID: id, profile: p}
	if !cfg.loadPeer(&view) {
		return "群专属配置不可用。"
	}
	p = view.profile
	var transcribe bool
	p.Model, transcribe = q.displayGroupModel(view)
	view.proactive = true
	p.ProactiveModel, _ = q.displayGroupModel(view)
	if !p.contextSet && p.Context == 0 {
		p.Context = cfg.GroupContextDefaultLimit
	}
	if p.Prompt == "" {
		p.Prompt = "沿用默认人设"
	}
	if p.ProactiveContext == 0 {
		p.ProactiveContext = p.Context
	}
	if p.MaxChars == 0 {
		p.MaxChars = cfg.GroupContextMaxChars
	}
	if p.ProactiveModel == "" {
		p.ProactiveModel = p.Model
	}
	banter := p.Banter
	if p.ProactiveBanter != nil {
		banter = *p.ProactiveBanter
	}
	voice := map[string]string{"transcript": "转写", "audio": "原声", "both": "双轨", "": "自动"}[p.Voice]
	if (p.Voice == "audio" || p.Voice == "both") && transcribe {
		voice += "（当前模型回退转写）"
	}
	v := map[bool]string{true: "开", false: "关"}
	length := "随语境"
	if p.AsideChars > 0 {
		length = fmt.Sprintf("最多 %d 字", p.asideLimit())
	}
	text := fmt.Sprintf("群 %d\n模型 %s\n插话频率 %d（越大越少，0 关闭）\n上下文 %d 条\n折叠阈值 %d 字（0 关闭）\n短气泡 %s，玩梗 %s\n人设 %s\n插话 %s，过期 %d 条，图片冷却 %d 秒\n插话冷却 %d 秒，%s", id, p.Model, p.frequency(cfg), p.Context, p.fold(cfg), v[p.Short], v[p.Banter], p.Prompt, v[p.active(cfg) && p.frequency(cfg) > 0], p.staleness(cfg), p.ImageCooldown, p.AsideCooldown, length)
	return text + fmt.Sprintf("\n语音 %s，背景字数 %d\n插话模型 %s，插话上下文 %d 条，插话玩梗 %s\n等待（毫秒） 文字等待 %d，媒体等待 %d，分享等待 %d，输入等待 %d，最长等待 %d", voice, p.MaxChars, p.ProactiveModel, p.ProactiveContext, v[banter], override(min(1200, cfg.DebounceTextMS), p.TextMS), override(min(2500, cfg.DebounceMediaMS), p.MediaMS), override(cfg.DebounceMediaMS, p.MediaMS), override(cfg.DebounceTypingExtendMS, p.TypingMS), override(cfg.DebounceMaxMS, p.MaxMS))
}
