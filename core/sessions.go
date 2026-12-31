package core

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var ErrSessionNotFound = errors.New("当前聊天中找不到该会话")

type Session struct {
	ID       uint64 `json:"id"`
	Preview  string `json:"preview"`
	Messages int    `json:"messages"`
}

// Layout 中的私用区字符只索引本轮已核准的动作。0 表示未指定图片。
type inlineAction struct {
	At    int64
	Image int
}
type SessionResult struct {
	DeliverySerial uint64
	Layout         string
	Inline         []inlineAction
	shareRead      bool
	chatReply      bool
	sourceQuote    int64
	Verbatim       bool
	UUIDs          map[uint64]string
	SessionModels  map[uint64]string
	Quote, Mention int64
	NoQuote        bool
	FoldAt         int
	Short          bool
	Images         []string
	Native         string
	TaskID         uint64 // 当前聊天内的模型任务编号
	Background     bool   // 结果来自已转入后台的任务
	Command        Command
	Reply          string    // 模型回复或本地命令的处理结果。
	Current        Session   // ID 为 0 表示本次没有返回会话。
	Sessions       []Session // 仅 /a ls 返回，若有当前会话则排第一。
}

// 会话列表只显示管理员可见的型号和短 UUID。完整编号仍可用于切换。
func (r SessionResult) SessionList() string {
	if len(r.Sessions) == 0 {
		return "暂无会话。"
	}
	var rows []string
	for _, s := range r.Sessions {
		mark := ""
		if s.ID == r.Current.ID {
			mark = "* "
		}
		model := ""
		if name := r.SessionModels[s.ID]; name != "" {
			model = " [" + name + "]"
		}
		row := fmt.Sprintf("%s#%d%s %s", mark, s.ID, model, s.Preview)
		if id := r.UUIDs[s.ID]; id != "" {
			row += "  " + id[:min(8, len(id))]
		}
		rows = append(rows, row)
	}
	return strings.Join(rows, "\n")
}

type exchange struct {
	checks   turnChecks // 仅在当前进程中使用
	Sender   int64      `json:"sender,omitempty"`
	Question string
	Answer   string
}

// 原始 HTTP 会话编号可以是 UUID，也可以是带后端名的字符串。
// 仅在当前聊天索引内匹配，不以用户输入的编号构造路径。
type sessionMeta struct {
	Digest     string `json:"digest,omitempty"`
	Undigested int    `json:"undigested,omitempty"`

	UUID        string
	Model       string
	Updated     int64
	SoulVersion int64
	SinceFull   int
	Compactions int
	Restored    int
	Checkpoint  uint64
	Offset      int64
}
type sessionState struct {
	ReplyStyle    *replyStyleState       `json:"reply_style,omitempty"`
	Meta          map[uint64]sessionMeta `json:"meta,omitempty"`
	ModelBackends map[string]string      `json:"model_backends,omitempty"`
	Models        map[string]string      `json:"models,omitempty"`
	Profiles      map[int64]groupProfile `json:"group_profiles,omitempty"`
	History       map[uint64][]exchange  `json:"history,omitempty"`
	NextID        uint64                 `json:"next_id"`
	Groups        []int64                `json:"managed_groups,omitempty"`
	Blocked       []int64                `json:"blocked_users,omitempty"`
	// 兼容旧文件，默认第一项为当前会话。/a new 只解除绑定，保留原有列表。
	Detached map[string]bool      `json:"detached,omitempty"`
	Chats    map[string][]Session `json:"chats"`
}

// SessionManager 由使用同一状态文件的所有渠道共享。
type SessionManager struct {
	mu       sync.RWMutex
	path     string
	config   *Config
	state    sessionState
	migrated bool
}

func OpenSessionManager(path string) (*SessionManager, error) {
	m := &SessionManager{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		m.state = sessionState{NextID: 1, Chats: make(map[string][]Session)}
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &m.state); err != nil {
		return nil, fmt.Errorf("读取会话文件 %s: %w", path, err)
	}
	if m.state.NextID == 0 || m.state.Chats == nil {
		return nil, fmt.Errorf("会话文件格式不匹配: %s", path)
	}
	m.migrated = m.state.normalize()
	return m, nil
}

func newUUID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func canonicalChat(key string) string {
	key = strings.TrimPrefix(key, "qq:")
	key = strings.TrimPrefix(key, "qq_onebot:")
	if strings.HasPrefix(key, "guest:group:") {
		key = strings.TrimPrefix(key, "guest:")
	}
	if strings.HasPrefix(key, "group:") || strings.HasPrefix(key, "guest:private:") || strings.HasPrefix(key, "owner:private:") {
		return "qq:" + key
	}
	return key
}

func (st *sessionState) normalize() (changed bool) {
	if st.Meta == nil {
		st.Meta = make(map[uint64]sessionMeta)
	}
	for key, rows := range st.Chats {
		for _, s := range rows {
			if meta := st.Meta[s.ID]; meta.UUID == "" {
				changed = true
				meta.UUID = newUUID()
				st.Meta[s.ID] = meta
			}
		}
		if k := canonicalChat(key); k != key {
			changed = true
			st.Chats[k] = append(st.Chats[k], rows...)
			delete(st.Chats, key)
			if st.Models[key] != "" && st.Models[k] == "" {
				st.Models[k] = st.Models[key]
			}
			delete(st.Models, key)
			if st.Detached[key] {
				st.Detached[k] = true
				delete(st.Detached, key)
			}
		}
	}
	return changed
}
func (cfg *Config) ownerBackend() string {
	if cfg.Runtime.Owner.Backend != "" {
		return cfg.Runtime.Owner.Backend
	}
	return cfg.ModelBackend
}

func (m *SessionManager) boundModel(key string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	model := m.state.Models[key]
	if model != "" && m.config != nil {
		cfg := m.config.Live()
		backend := m.state.ModelBackends[key]
		if backend == "" && strings.HasPrefix(model, "deepseek-") {
			backend = "deepseek_api"
		}
		if !slices.Contains(cfg.SelectableModels, model) || backend != "" && backend != cfg.ownerBackend() {
			return ""
		}
	}
	return model
}

// 群模型和“群设置”使用同一份记录。清除型号不影响人设、语音或插话设置。
func (m *SessionManager) bindModel(key string, msg Incoming, model string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.state
	next.Models = maps.Clone(next.Models)
	delete(next.Models, key)
	next.ModelBackends = maps.Clone(next.ModelBackends)
	delete(next.ModelBackends, key)
	if msg.IsGroup {
		next.Profiles = maps.Clone(next.Profiles)
		if next.Profiles == nil {
			next.Profiles = make(map[int64]groupProfile)
		}
		p := m.config.Live().groupSettings(next.Profiles, msg.GroupID)
		p.Model = model
		next.Profiles[msg.GroupID] = p
	} else if model != "" {
		if next.Models == nil {
			next.Models = make(map[string]string)
		}
		next.Models[key] = model
		if next.ModelBackends == nil {
			next.ModelBackends = map[string]string{}
		}
		next.ModelBackends[key] = m.config.Live().ownerBackend()
	}
	if err := saveJSON(m.path, next); err != nil {
		return err
	}
	m.state = next
	return nil
}

func (msg Incoming) chatKey() (string, error) {
	if msg.IsGroup {
		if msg.GroupID == 0 {
			return "", errors.New("群聊缺少 GroupID")
		}
		return fmt.Sprintf("%s:group:%d", msg.Channel, msg.GroupID), nil
	}
	if msg.UserID == 0 {
		return "", errors.New("私聊缺少 UserID")
	}
	role := "guest"
	if msg.FullAccess {
		role = "owner"
	}
	return fmt.Sprintf("%s:%s:private:%d", msg.Channel, role, msg.UserID), nil
}

// Handle 解析消息并处理会话命令。未触发时返回零值，其他命令原样交给调用方。
func (m *SessionManager) Handle(msg Incoming) (SessionResult, error) {
	cmd, key, err := m.prepare(&msg)
	if err != nil || key == "" {
		return SessionResult{Command: cmd}, err
	}
	switch cmd.Kind {
	case New, Ask, List, Switch:
		return m.apply(key, cmd, msg)
	default:
		return SessionResult{Command: cmd}, nil
	}
}

func (m *SessionManager) prepare(msg *Incoming) (Command, string, error) {
	if m.config != nil && !m.authorize(msg) {
		return Command{}, "", nil
	}
	cmd, ok := ParseIncoming(*msg)
	if !ok {
		return Command{}, "", nil
	}
	// 读取器从本轮事件取原网址。普通问答在入队前去掉临时参数，避免进入提示、记忆和会话。
	if msg.Channel == "qq" {
		switch cmd.Kind {
		case Ask, QueueAsk, New, ForkSide, ForkTakeover, Agent:
			cmd.Argument = publicShareHistory(cmd.Argument)
		}
	}
	switch cmd.Kind {
	case New, Ask, List, Switch, Remember, Forget, Status, Jobs, Stop, QueueAsk, ForkSide, ForkTakeover, ModelInfo, ModelSwitch, Search, ReadWeb, Research, Agent, Platform:
		key, err := msg.chatKey()
		return cmd, key, err
	default:
		return cmd, "", nil
	}
}

func (m *SessionManager) currentID(key string) uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if sessions := m.state.Chats[key]; len(sessions) > 0 && !m.state.Detached[key] {
		return sessions[0].ID
	}
	return 0
}

func (m *SessionManager) apply(key string, cmd Command, msg Incoming) (SessionResult, error) {
	var viewer *turn
	if cmd.Kind == List {
		viewer = &turn{msg: msg}
	}
	return m.commit(key, cmd, nil, "", 0, viewer)
}

func (m *SessionManager) recent(id uint64, limit int) ([]message, sessionMeta) {
	return m.recentFor(id, limit, 0)
}

func (m *SessionManager) recentFor(id uint64, limit int, viewer int64) ([]message, sessionMeta) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	h := m.state.History[id]
	var out []message
	h = h[max(0, len(h)-limit/2):]
	for i, turn := range h {
		question := turn.Question
		if m.config != nil && m.config.ChannelBackend == "qq_onebot" {
			// 兼容旧版本保存的普通提问。
			question = publicShareHistory(question)
		}
		if turn.Sender > 0 {
			question = fmt.Sprintf("群友%d：%s", turn.Sender, question)
		}
		if viewer > 0 && len(h)-i <= 6 {
			question += turn.checks.note(turn.Sender == 0 || turn.Sender == viewer)
		}
		out = append(out, message{"user", question}, message{"assistant", turn.Answer})
	}
	return out, m.state.Meta[id]
}

// 同一次原子替换保存会话索引和问答。只保留用户原文与最终回答。
func (m *SessionManager) commit(key string, cmd Command, backgroundID *uint64, reply string, limit int, t *turn) (SessionResult, error) {
	result := SessionResult{Command: cmd}
	if cmd.Kind == List {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.migrated {
			if err := saveJSON(m.path, m.state); err != nil {
				return result, err
			}
			m.migrated = false
		}
		rows := m.state.Chats[key]
		result.Sessions = slices.Clone(rows[:min(12, len(rows))])
		if t != nil && m.config != nil && slices.Contains(m.config.Live().OwnerQQ, t.msg.UserID) {
			result.UUIDs = make(map[uint64]string, len(result.Sessions))
			result.SessionModels = make(map[uint64]string, len(result.Sessions))
			for _, session := range result.Sessions {
				result.SessionModels[session.ID] = m.state.Meta[session.ID].Model
				result.UUIDs[session.ID] = m.state.Meta[session.ID].UUID
			}
		}
		if len(result.Sessions) > 0 && !m.state.Detached[key] {
			result.Current = result.Sessions[0]
		}
		return result, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// 只复制本次涉及的聊天。落盘成功后再发布新状态。
	next := m.state
	if cmd.Kind == New && cmd.Argument == "" && backgroundID == nil {
		if !next.Detached[key] && len(next.Chats[key]) > 0 {
			next.Detached = maps.Clone(next.Detached)
			if next.Detached == nil {
				next.Detached = make(map[string]bool)
			}
			next.Detached[key] = true
			if err := saveJSON(m.path, next); err != nil {
				return result, err
			}
			m.state = next
		}
		result.Reply = "已重置上下文，下一条消息将开启新会话。"
		return result, nil
	}
	history := slices.Clone(next.Chats[key])
	index := 0
	switch cmd.Kind {
	case Switch:
		id, err := strconv.ParseUint(cmd.Argument, 10, 64)
		i := -1
		if err == nil {
			i = slices.IndexFunc(history, func(s Session) bool { return s.ID == id })
		}
		if i < 0 && len(cmd.Argument) >= 8 {
			code := strings.ToLower(cmd.Argument)
			for j, s := range history {
				uuid := strings.ToLower(next.Meta[s.ID].UUID)
				if uuid == code {
					i = j
					break
				}
				if strings.HasPrefix(uuid, code) {
					if i != -1 {
						i = -2
					} else {
						i = j
					}
				}
			}
		}
		if i < 0 {
			return result, ErrSessionNotFound
		}
		selected := history[i]
		copy(history[1:i+1], history[:i])
		history[0] = selected
	case New, Ask:
		if backgroundID != nil {
			index = slices.IndexFunc(history, func(s Session) bool { return s.ID == *backgroundID })
			if index < 0 {
				index = len(history)
				history = append(history, Session{ID: next.NextID})
				next.NextID++
			}
		} else if cmd.Kind == New || len(history) == 0 || next.Detached[key] {
			history = append([]Session{{ID: next.NextID}}, history...)
			next.NextID++
		}
		if cmd.Argument != "" {
			if history[index].Messages == 0 {
				history[index].Preview = preview(cmd.Argument)
			}
			history[index].Messages++
		}
	}

	// 后台按启动时的会话编号写回，不能恢复后来被解除的绑定。
	if backgroundID == nil && next.Detached[key] {
		next.Detached = maps.Clone(next.Detached)
		delete(next.Detached, key)
	}
	id := history[index].ID
	next.Meta = maps.Clone(next.Meta)
	if next.Meta == nil {
		next.Meta = make(map[uint64]sessionMeta)
	}
	meta := next.Meta[id]
	if meta.UUID == "" {
		meta.UUID = newUUID()
	}
	meta.Updated = time.Now().Unix()
	if t != nil {
		meta.Model = t.modelName
		if t.driver != nil && t.driver.backend == "agy_acp" {
			meta.Checkpoint = t.checkpoint
			meta.Offset = t.offset
		}
		if t.usedSoul {
			if !t.msg.light {
				meta.SinceFull = 0
				meta.SoulVersion = t.soulVersion
				meta.Restored = meta.Compactions
			}
			meta.SinceFull++
		}
	}
	if limit >= 2 && reply != "" {
		next.History = maps.Clone(next.History)
		if next.History == nil {
			next.History = make(map[uint64][]exchange)
		}
		rows := next.History[id]
		trim := max(0, len(rows)+1-limit/2)
		if t != nil && t.newDigest != "" && meta.Compactions == t.summaryAt && t.sessionID == id {
			meta.Digest, meta.Undigested = t.newDigest, 0
		}
		if trim > 0 {
			if m.config != nil && m.config.MemoryDir != "" && t != nil && t.driver == nil {
				meta.rememberTrimmed(rows[:trim])
			}
			meta.Compactions += trim
		}
		rows = slices.Clone(rows[trim:])
		item := exchange{Question: cmd.Argument, Answer: reply}
		if t != nil {
			item.checks = t.checks
		}
		if len(rows) >= 6 {
			rows[len(rows)-6].checks = turnChecks{}
		}
		if t != nil && t.msg.IsGroup {
			item.Sender = t.msg.UserID
		}
		next.History[id] = append(rows, item)
	}
	next.Meta[id] = meta
	next.Chats = maps.Clone(m.state.Chats)
	next.Chats[key] = history
	if err := saveJSON(m.path, next); err != nil {
		return result, err
	}
	m.state = next
	result.Current = history[index]
	return result, nil
}

func preview(text string) string {
	chars := []rune(strings.Join(strings.Fields(text), " "))
	if len(chars) > 28 {
		return string(chars[:28]) + "..."
	}
	return string(chars)
}

func saveJSON(path string, state any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".hajimi-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(state); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
