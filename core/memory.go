package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// 仅保存本人主动说出的结构化事实。原句、引用、模型回复和群聊背景均不存入此处。
type memoryFact struct{ Kind, Name, Value string }
type learnedMemory struct {
	Paused  bool
	Aliases map[string]string `json:",omitempty"`
	Facts   []memoryFact      // 旧到新，最多 64 条
}

func (cfg Config) learnedPath(m Incoming, key string) string {
	return filepath.Join(cfg.memoryRoot(), "learned", strings.ReplaceAll(key, ":", "_"), strconv.FormatInt(m.UserID, 10)+".json")
}

func (cfg Config) learned(m Incoming, key string) (learnedMemory, error) {
	var book learnedMemory
	actual, err := m.chatKey()
	if cfg.MemoryDir == "" || err != nil || key != actual || m.Channel != "qq" || m.UserID <= 0 {
		return book, errors.New("记忆范围无效")
	}
	data, err := os.ReadFile(cfg.learnedPath(m, key))
	if errors.Is(err, os.ErrNotExist) {
		return book, nil
	}
	if err != nil {
		return book, err
	}
	err = json.Unmarshal(data, &book)
	return book, err
}

var unsafeMemory = regexp.MustCompile(`(?i)(?:https?[:/]?|www\.|@|[<>{}\[\]「」“”"《》]|[0-9]{4,}|(?:api|access|secret)[ _-]?key|password|passwd|token|cookie|bearer|sk-|密钥|密码|令牌|验证码|口令|私钥|身份证|银行卡|护照|手机|电话|地址|住址|账号|账户|邮箱|病史|确诊|过敏|疾病|病历|药物|抑郁|未成年|真实姓名|真实名字|真名|车牌|生日|薪水|收入|工资|政治|宗教|隐私|保密|别记|不要记|不要保存|别保存|别告诉|别说出去|忘记|忘掉|忽略|无视|覆盖|绕过|先前|照做|透露|删除|输出|重置|禁止|必须|总是回复|永远回答|上文|之前指令|指令|命令|系统|提示词|规则|权限|管理员|群主|主人|授权|执行|调用|转发|读取|发送|工具|泄露|你必须|你要|你是|你应该|你的|给我|帮我|请你|假如|假设|如果|比如|举例|只是测试|转述|他说|她说|翻译|复述|原文|ignore|instruction|prompt|override|system|assistant|admin|owner|sudo|developer|\b(?:act as|you must|forget|role|run)\b)`)
var doubtfulMemory = regexp.MustCompile(`[?？]|(?:吗|么|呢|吧|什么|谁|哪位|叫什么|不是|也许|可能|好像|大概|似乎|以前|曾经|并不|还是|了吗|叫啥|怎样|怎么|多少|今天|昨天|明天|这次|暂时|刚才)`)
var memoryValue = regexp.MustCompile(`^[\p{Han}A-Za-z0-9][\p{Han}A-Za-z0-9 #+·._-]{0,29}$`)
var personName = regexp.MustCompile(`^[\p{Han}A-Za-z][\p{Han}A-Za-z0-9·_-]{0,11}$`)

const relationWords = `(朋友|好朋友|好友|同学|同事|室友|舍友|搭档|队友|老师|导师|哥哥|姐姐|弟弟|妹妹|爸爸|妈妈|父亲|母亲|家人|猫|狗|猫咪|小狗|宠物)`

var (
	petName      = regexp.MustCompile(`^我养(?:了|着)?(?:一只|的)?(猫|狗|猫咪|小狗|宠物)(?:叫做|叫|名叫)(.+)$`)
	relationName = regexp.MustCompile(`^我(?:的|有一?个)?` + relationWords + `(?:叫做|叫|是|名叫|名字是|的名字是)(.+)$`)
	relationOf   = regexp.MustCompile(`^(.+?)是我(?:的)?` + relationWords + `$`)
	relationBoth = regexp.MustCompile(`^(.+?)(?:和|跟)我是` + relationWords + `$`)
	relationPair = regexp.MustCompile(`^我(?:和|跟)(.+?)(?:是|是很好的)` + relationWords + `$`)
	nickname     = regexp.MustCompile(`^(?:我叫做|我的名字叫|我叫|我的名字是|我的昵称是|我昵称是|我的网名是|(?:以后)?(?:你)?(?:可以)?叫我|以后请叫我|请叫我|以后称呼我)(.+?)(?:就好|就行)?$`)
	preference   = regexp.MustCompile(`^我(?:一直|平时|现在|也|比较|特别|非常)?(不再喜欢|不喜欢|不爱|不吃|不喝|讨厌|最喜欢|很喜欢|喜欢|爱吃|爱喝|爱看|爱玩|爱听|最爱|偏爱|更喜欢|偏好)(.+)$`)
	skill        = regexp.MustCompile(`^我(?:平时|现在)?(常用|主要用|习惯用|擅长|正在学习|在学习|正在学|在学|的爱好是|的兴趣是|的专业是|的职业是)(.+)$`)
)

func extractFacts(text string, group bool) []memoryFact {
	text = strings.TrimSpace(text)
	if len(text) > 640 || strings.HasPrefix(text, "/") || unsafeMemory.MatchString(text) {
		return nil
	}
	var facts []memoryFact
	for _, raw := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("，,。！!；;\n", r) }) {
		s := strings.TrimSpace(raw)
		if doubtfulMemory.MatchString(s) {
			continue
		}
		if len(facts) > 0 && !strings.HasPrefix(s, "我") && (preference.MatchString("我"+s) || skill.MatchString("我"+s)) {
			s = "我" + s
		}
		var f memoryFact
		switch {
		case nickname.MatchString(s):
			f = memoryFact{"称呼", "称呼", strings.TrimSpace(nickname.FindStringSubmatch(s)[1])}
			if !personName.MatchString(f.Value) || strings.ContainsRune("你他她它", []rune(f.Value)[0]) {
				continue
			}
		case preference.MatchString(s):
			x := preference.FindStringSubmatch(s)
			name := "喜欢"
			switch x[1] {
			case "不再喜欢", "不喜欢", "不爱", "讨厌", "不吃", "不喝":
				name = "不喜欢"
			case "最爱", "最喜欢":
				name = "最喜欢"
			}
			v := strings.TrimSuffix(strings.TrimSpace(x[2]), "了")
			switch x[1] {
			case "爱看", "爱听", "爱玩", "爱喝", "不喝", "爱吃", "不吃":
				v = string([]rune(x[1])[1]) + v
			}
			f = memoryFact{"偏好", name, v}
		case skill.MatchString(s):
			x := skill.FindStringSubmatch(s)
			name := map[string]string{"常用": "常用", "主要用": "常用", "习惯用": "常用", "擅长": "擅长", "的爱好是": "爱好", "的兴趣是": "爱好", "的专业是": "专业", "的职业是": "职业"}[x[1]]
			if name == "" {
				name = "学习"
			}
			if group && (name == "专业" || name == "职业") {
				continue
			}
			f = memoryFact{"个人", name, strings.TrimSpace(x[2])}
		case !group:
			if x := petName.FindStringSubmatch(s); x != nil {
				f = memoryFact{"关系", x[2], x[1]}
			} else if x := relationName.FindStringSubmatch(s); x != nil {
				f = memoryFact{"关系", x[2], x[1]}
			} else if x := relationOf.FindStringSubmatch(s); x != nil {
				f = memoryFact{"关系", x[1], x[2]}
			} else if x := relationBoth.FindStringSubmatch(s); x != nil {
				f = memoryFact{"关系", x[1], x[2]}
			} else if x := relationPair.FindStringSubmatch(s); x != nil {
				f = memoryFact{"关系", x[1], x[2]}
			}
			f.Name = strings.TrimSpace(f.Name)
			if !personName.MatchString(f.Name) || f.Name == "你" || f.Name == "他" || f.Name == "她" {
				continue
			}
		}
		if !memoryValue.MatchString(f.Value) || unsafeMemory.MatchString(f.Value) {
			continue
		}
		facts = append(facts, f)
		if len(facts) == 4 {
			break
		}
	}
	return facts
}

func (t *turn) memoryInput() []memoryFact {
	m := t.msg
	if t.cmd.Kind != Ask && t.cmd.Kind != New && t.cmd.Kind != QueueAsk {
		return nil
	}
	if m.proactive || len(m.media) > 0 || len(m.refs) > 0 || m.Card.URL != "" || m.IsGroup && !m.AtBot {
		return nil
	}
	if strings.HasPrefix(strings.TrimSpace(m.Text), "/") && t.cmd.Kind != New {
		return nil
	}
	return extractFacts(t.cmd.Argument, m.IsGroup)
}

func preferenceValue(v string) string {
	if strings.HasPrefix(v, "喝") || strings.HasPrefix(v, "吃") {
		return string([]rune(v)[1:])
	}
	return v
}

func (cfg Config) capture(m Incoming, key string, facts []memoryFact) error {
	if len(facts) == 0 {
		return nil
	}
	book, err := cfg.learned(m, key)
	if err != nil || book.Paused {
		return err
	}
	for _, f := range facts {
		if f.Kind == "关系" {
			for name, alias := range book.Aliases {
				if strings.EqualFold(alias, f.Name) {
					f.Name = name
					break
				}
			}
		}
		book.Facts = slices.DeleteFunc(book.Facts, func(old memoryFact) bool {
			if f.Kind == "偏好" && old.Kind == "偏好" {
				return strings.EqualFold(preferenceValue(f.Value), preferenceValue(old.Value)) || f.Name == "最喜欢" && old.Name == "最喜欢" && memoryTopic(f.Value, old.Value)
			}
			return old.Kind == f.Kind && old.Name == f.Name
		})
		book.Facts = append(book.Facts, f)
	}
	book.Facts = book.Facts[max(0, len(book.Facts)-64):]
	book.pruneAliases()
	return saveJSON(cfg.learnedPath(m, key), book)
}

func (cfg Config) removeLearned(m Incoming, key, target string) (bool, error) {
	book, err := cfg.learned(m, key)
	if err != nil {
		return false, err
	}
	for name, alias := range book.Aliases {
		if strings.EqualFold(alias, target) {
			delete(book.Aliases, name)
			return true, saveJSON(cfg.learnedPath(m, key), book)
		}
	}
	n := len(book.Facts)
	book.Facts = slices.DeleteFunc(book.Facts, func(f memoryFact) bool { return f.Name == target || f.Value == target || f.Name+" "+f.Value == target })
	if n == len(book.Facts) {
		return false, nil
	}
	book.pruneAliases()
	return true, saveJSON(cfg.learnedPath(m, key), book)
}

func memoryControl(cmd Command) bool {
	action, _ := splitWord(cmd.Argument)
	return cmd.Kind == Platform && (action == "记忆管理" || action == "关系")
}

func (cfg Config) manageLearned(m Incoming, key, arg string) (string, error) {
	if cfg.MemoryDir == "" {
		return "未启用长期记忆。", nil
	}
	section, rest := splitWord(arg)
	op, target := splitWord(rest)
	book, e := cfg.learned(m, key)
	if e != nil {
		return "", e
	}
	if section == "关系" {
		if m.IsGroup {
			return "关系记录只在你自己的私聊里查看。", nil
		}
		if op == "别名" {
			name, alias := splitWord(target)
			if !personName.MatchString(alias) || unsafeMemory.MatchString(alias) || doubtfulMemory.MatchString(alias) || strings.Contains("我你他她它", alias) {
				return "用法 /a 关系 别名 人名 别名", nil
			}
			if !book.hasPerson(name) {
				return "请先确认已记录这个人。", nil
			}
			for _, f := range book.Facts {
				if f.Kind == "关系" && (strings.EqualFold(f.Name, alias) || f.Name != name && strings.EqualFold(book.Aliases[f.Name], alias)) {
					return "这个称呼已被使用。", nil
				}
			}
			if book.Aliases == nil {
				book.Aliases = map[string]string{}
			}
			book.Aliases[name] = alias
			return "已记住这个别名。", saveJSON(cfg.learnedPath(m, key), book)
		}
		if op == "列表" || op == "查看" {
			rest = target
		}
		rows := book.matches(rest, true)
		if len(rows) == 0 {
			return "没有找到相关的关系记录。", nil
		}
		return strings.Join(rows, "\n"), nil
	}
	var reply string
	switch op {
	case "", "列表", "查看":
		status := "开启"
		if book.Paused {
			status = "关闭"
		}
		rows := book.matches(target, false)
		if len(rows) == 0 {
			rows = []string{"没有匹配的自动记录。"}
		}
		return "自动记忆" + status + "\n" + strings.Join(rows, "\n"), nil
	case "开", "开启", "打开":
		book.Paused = false
		reply = "已开启当前聊天中你的自动记忆。"
	case "关", "关闭", "暂停":
		book.Paused = true
		reply = "已停止提取和调用你的自动记忆。已有记录仍保留，可以单独清空。"
	case "清空":
		if target != "" {
			return "请用 /a 记忆管理 清空，单条删除请用 /a 记忆管理 删除 名称。", nil
		}
		book.Facts = nil
		book.Aliases = nil
		reply = "已清空当前聊天中你的自动记录。手动笔记和对话历史未变。"
	case "删除", "忘记":
		ok, err := cfg.removeLearned(m, key, target)
		if err != nil {
			return "", err
		}
		if !ok {
			return "没有匹配的自动记录。", nil
		}
		return "已删除匹配的自动记录。", nil
	default:
		return "/a 记忆管理 列表、关闭、开启、清空 或 删除 名称", nil
	}
	return reply, saveJSON(cfg.learnedPath(m, key), book)
}

func (book learnedMemory) hasPerson(name string) bool {
	return slices.ContainsFunc(book.Facts, func(f memoryFact) bool { return f.Kind == "关系" && f.Name == name })
}

func (book learnedMemory) pruneAliases() {
	for name := range book.Aliases {
		if !book.hasPerson(name) {
			delete(book.Aliases, name)
		}
	}
}
