package core

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// QQ 动作只接受用户明确发出的命令。模型输出和转发正文都不能触发它们。
func (q *QQ) native(msg Incoming) (SessionResult, bool) {
	if (!msg.IsGroup || msg.AtBot) && strings.HasPrefix(strings.TrimSpace(msg.Text), "/") {
		if id, ok := modelFace(msg.Text); ok {
			return SessionResult{Native: fmt.Sprintf("face:%d", id), NoQuote: true}, true
		}
	}
	prefix, rest := splitWord(strings.TrimSpace(msg.Text))
	if prefix != "/a" || msg.IsGroup && !msg.AtBot {
		return SessionResult{}, false
	}
	cmd, arg := splitWord(rest)
	text := func(s string) (SessionResult, bool) { return SessionResult{Reply: s}, true }
	send := func(s string) (SessionResult, bool) { return SessionResult{Native: s, NoQuote: true}, true }
	switch cmd {
	case "发图":
		if uri := q.cfg.ownerPicture(msg, arg); uri != "" {
			return SessionResult{Images: []string{uri}, NoQuote: true}, true
		}
		return text("仅管理员私聊可发 owner/ 下 5 MiB 以内的图片。")
	case "记忆搜索":
		return text(q.cfg.searchNotes(msg, arg))
	case "群状态", "热词":
		return text(q.groupQuery(msg, cmd))
	case "poke", "戳我":
		if arg != "" {
			return text("请发 /a 戳我，只能戳发起人。")
		}
		return send("poke")
	case "表情", "face", "原生表情":
		id, ok := faceID(arg)
		if !ok {
			return text("发 /a 表情 捂脸，也支持微笑、大笑、爱心、可爱、赞、握手、抱拳和 QQ 表情编号。")
		}
		return send(fmt.Sprintf("face:%d", id))
	case "表情包", "贴纸", "sticker":
		if arg != "" && q.cfg.stickerIndex()[arg] == "" && stickerName.MatchString(arg) {
			arg = q.pickSticker(msg, arg)
		}
		root, err := os.OpenRoot(q.cfg.stickerDir())
		if err != nil {
			return text("贴纸目录尚未准备好。")
		}
		defer root.Close()
		dir, err := root.Open(".")
		if err != nil {
			return text("贴纸目录暂不可用。")
		}
		defer dir.Close()
		entries, _ := dir.ReadDir(200)
		var names []string
		for _, e := range entries {
			name := e.Name()
			if !e.Type().IsRegular() || strings.HasPrefix(name, ".") {
				continue
			}
			ext := filepath.Ext(name)
			if !slices.Contains([]string{".png", ".jpg", ".gif", ".webp"}, strings.ToLower(ext)) {
				continue
			}
			key := strings.TrimSuffix(name, ext)
			names = append(names, key)
			if key != arg {
				continue
			}
			info, err := e.Info()
			if err != nil || info.Size() > 2<<20 {
				return text("图片超过 2 MiB 或不可读取。")
			}
			data, err := root.ReadFile(name)
			if err != nil || !strings.HasPrefix(http.DetectContentType(data), "image/") {
				return text("贴纸格式无效。")
			}
			return send("base64://" + base64.StdEncoding.EncodeToString(data))
		}
		slices.Sort(names)
		return text("发 /a 贴纸 名称\n可选贴纸：" + strings.Join(names, "、"))
	}
	return SessionResult{}, false
}

// QQ 客户端 default-emojis/default_config.json 中的常用编号。保留旧别名“大笑”。
var faceNames = map[string]int{
	"微笑": 14, "大笑": 13, "呲牙": 13, "赞": 76, "爱心": 66, "握手": 78, "抱拳": 118, "可爱": 21, "捂脸": 264, "续火": 424,
	"流泪": 5, "比心": 319, "太阳": 74, "害羞": 6, "大哭": 9, "尴尬": 10, "偷笑": 20, "鼓掌": 99, "笑哭": 182, "吃瓜": 271,
	"敬礼": 282, "拥抱": 49, "玫瑰": 63, "点赞": 201, "调皮": 12, "坏笑": 101, "惊讶": 0, "再见": 39, "斜眼笑": 178,
}

func faceID(s string) (int, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "/")
	if id, ok := faceNames[s]; ok {
		return id, true
	}
	id, err := strconv.Atoi(s)
	return id, err == nil && id >= 0 && id <= 999 && strconv.Itoa(id) == s
}

// 模型只能用独立的表情名表达一个原生 face，不把正文里的斜杠当作命令。
func modelFace(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(s, "/"):
		s = strings.TrimPrefix(s, "/")
	case strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"):
		s = strings.TrimPrefix(s[1:len(s)-1], "表情:")
	default:
		return 0, false
	}
	id, ok := faceNames[s]
	return id, ok
}

var faceSource = regexp.MustCompile(`(?i)(?:qq)?(?:原生|自带|内置)的?|qq`)
var faceVerb = regexp.MustCompile(`^(?:发给我|发|来|贴|加|送)(?:一下|一个|个)?`)
var reactionScope = regexp.MustCompile(`^(?:给|在|往)?(?:(?:我发的|我的|我)?(?:这句话|这条发言|这句|这条|那条)|我的|引用的消息|消息)(?:消息|信息)?(?:上|下面)?`)

// QQ 原生 face 是独立消息；群里可以回应当前消息或引用目标。
func naturalFace(p *part, clean string) string {
	if strings.Contains(clean, "表情包") || strings.Contains(clean, "贴纸") {
		return ""
	}
	s := strings.ReplaceAll(clean, " ", "")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "吧"), "吗")
	source := faceSource.MatchString(s)
	s = faceSource.ReplaceAllString(s, "")
	scoped := reactionScope.MatchString(s)
	s = reactionScope.ReplaceAllString(s, "")
	stick := strings.HasPrefix(s, "贴") || strings.HasPrefix(s, "加")
	verb := faceVerb.MatchString(s)
	s = faceVerb.ReplaceAllString(s, "")
	face := strings.Contains(s, "表情")
	if !verb && !(source && face) && s != "捂脸" {
		return ""
	}
	if s == "" {
		return ""
	}
	s = strings.TrimSuffix(strings.TrimPrefix(s, "表情"), "表情")
	s = strings.TrimSuffix(s, "的")
	s = strings.Trim(s, "[]【】")
	if scoped || stick && (p.IsGroup || len(p.Refs) > 0) {
		if s == "" {
			s = "赞"
		}
		if id := reactionID(s); id > 0 && (id < 1000 || id >= 0x1F000 || id >= 0x2000 && id < 0x3400) {
			if p.IsGroup && len(p.Refs) == 0 && !strings.Contains(clean, "那条") && !strings.Contains(clean, "引用") {
				return "/a 回应 本条 " + s
			}
			return "/a 回应 " + s
		}
		return ""
	}
	if s == "" {
		s = "微笑"
	}
	_, named := faceNames[s]
	if _, ok := faceID(s); ok && (face || source || named) {
		return "/a 表情 " + s
	}
	return ""
}
