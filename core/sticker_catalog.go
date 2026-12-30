package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type stickerEntry struct {
	ID       string   `json:"id"`
	File     string   `json:"file"`
	Caption  string   `json:"caption"`
	Scene    string   `json:"scene"`
	Source   string   `json:"source,omitempty"`
	Emotions []string `json:"emotions"`
}
type stickerCatalog struct {
	Version  int            `json:"version"`
	Stickers []stickerEntry `json:"stickers"`
}

var stickerScenes = map[string]string{
	"开心": "庆祝、好消息", "收到": "确认、明白", "疑惑": "不解、好奇",
	"你好": "挥爪打招呼、欢迎", "比心": "抱心、感谢、喜欢", "晚安": "抱枕睡觉、困了",
	"大哭": "流泪、委屈", "生气": "冒气、气鼓鼓", "震惊": "瞪眼、惊讶",
	"捂脸": "害羞、尴尬", "吃瓜": "吃饼干、围观", "加油": "挥花球、鼓励",
}

var stickerKeywords = map[string][]string{
	"开心": {"通过了", "成功", "太棒", "好消息", "上岸", "考过", "恭喜", "庆祝", "开心", "哈哈"},
	"疑惑": {"看不懂", "不明白", "问号", "疑惑"}, "捂脸": {"社死", "尴尬", "害羞", "丢人"},
	"吃瓜": {"八卦", "围观", "吃瓜"}, "震惊": {"离谱", "惊讶", "震惊", "天啊"},
	"加油": {"鼓励", "加油", "打气", "考试", "面试"}, "大哭": {"难过", "伤心", "大哭", "委屈", "没过"},
	"生气": {"生气", "气死", "愤怒"}, "晚安": {"晚安", "困了", "睡觉"},
	"你好": {"你好", "早安", "打招呼"}, "比心": {"比心", "谢谢", "爱你", "喜欢"},
}

// 明确点名的贴纸由 native 直接读取。模糊请求按本会话近况和自定义标注挑选，避免连发同一张。
func (q *QQ) pickSticker(m Incoming, request string) string {
	key, _ := m.chatKey()
	var last string
	if !m.IsGroup && q.chat != nil && q.chat.sessions != nil {
		s := q.chat.sessions
		h, _ := s.recent(s.currentID(key), 2)
		if len(h) > 0 {
			last, _ = h[0].Content.(string)
		}
	}
	if m.IsGroup {
		last = ""
		if g := q.groups[m.GroupID]; g != nil {
			for i := len(g.lines) - 1; i >= 0; i-- {
				if l := g.lines[i]; l.user == m.UserID && time.Since(l.stamp) < 5*time.Minute {
					last = l.text
					break
				}
			}
		}
	}
	cache := "sticker:" + key + ":"
	prev := q.cachedName(cache, m.UserID)
	best, choice := 0, ""
	generic := slices.Contains([]string{"有趣", "搞笑", "好玩", "好笑", "可爱", "随机", "随便", "来个", "应景"}, request)
	catalog := q.cfg.stickerCatalog(q.cfg.stickerIndex()).Stickers
	if len(catalog) == 0 {
		return ""
	}
	offset := int(uint64(m.messageID) % uint64(len(catalog)))
	for i := range catalog {
		v := catalog[(i+offset)%len(catalog)]
		score := 0
		if generic {
			score++
			if slices.Contains([]string{"吃瓜", "捂脸", "震惊", "疑惑", "开心"}, v.ID) {
				score += 2
			}
		}
		if strings.Contains(v.Scene+" "+v.Caption+" "+strings.Join(v.Emotions, " "), request) {
			score += 20
		}
		if generic && (strings.Contains(last, v.ID) || slices.ContainsFunc(v.Emotions, func(s string) bool { return s != "" && strings.Contains(last, s) })) {
			score += 6
		}
		// 自定义贴纸与同类情绪共享已有的匹配规则，不要求名称命中特定词。
		words := slices.Clone(stickerKeywords[v.ID])
		for _, tag := range v.Emotions {
			words = append(words, tag)
			words = append(words, stickerKeywords[tag]...)
		}
		for _, word := range words {
			if word == "" {
				continue
			}
			switch {
			case strings.Contains(request, word):
				score += 20
			case generic && strings.Contains(last, word):
				score += 6
			}
		}
		if generic && prev == v.ID && score > 0 {
			score = 1
		}
		if score > best {
			best, choice = score, v.ID
		}
	}
	if choice != "" {
		q.rememberName(cache, m.UserID, choice)
	}
	return choice
}

// 沿用原版 manifest 的标注字段。路径仅从已验证的本地图片清单取得。
func (cfg *Config) stickerCatalog(index map[string]string) stickerCatalog {
	var original stickerCatalog
	b, _ := os.ReadFile(filepath.Join(cfg.stickerDir(), "manifest.json"))
	_ = json.Unmarshal(b, &original)
	known := map[string]stickerEntry{}
	for _, v := range original.Stickers {
		if index[v.ID] != "" && index[v.ID] == v.File {
			known[v.ID] = v
		}
	}
	out := stickerCatalog{Version: 1}
	for name, file := range index {
		v, ok := known[name]
		if !ok {
			v = stickerEntry{ID: name, File: file, Scene: stickerScenes[name], Caption: name}
		}
		out.Stickers = append(out.Stickers, v)
	}
	slices.SortFunc(out.Stickers, func(a, b stickerEntry) int { return strings.Compare(a.ID, b.ID) })
	return out
}
func (cfg *Config) stickerHint() string {
	cat := cfg.stickerCatalog(cfg.stickerIndex())
	var rows []string
	for _, v := range cat.Stickers[:min(len(cat.Stickers), 50)] {
		desc := strings.TrimSpace(strings.Join(v.Emotions, "、") + " " + v.Scene)
		if v.Caption != "" && v.Caption != v.ID {
			desc = strings.TrimSpace(desc + " " + v.Caption)
		}
		if desc != "" {
			desc = "（" + clip(desc, 35) + "）"
		}
		rows = append(rows, v.ID+desc)
	}
	if len(rows) == 0 {
		return ""
	}
	return "贴纸清单只说明情绪和使用场景。大多数时候用文字，刚发过就不再发。情绪很贴切时可单独用一个 [sticker:名称]。可用 " + strings.Join(rows, "、") + "。"
}
