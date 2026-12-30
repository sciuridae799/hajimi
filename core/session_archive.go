package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// 格式对齐 上游 src/core/state.rs 以及 runtime/endpoint/llm_http/history.rs。
type archiveState struct {
	Next     uint64                    `json:"next_short_id"`
	Chats    map[string]archiveBinding `json:"chats"`
	Sessions []archiveSession          `json:"sessions"`
}
type archiveBinding struct {
	Active *string `json:"active_uuid"`
	Model  string `json:"model"`
}
type archiveSession struct {
	ID         uint64 `json:"short_id"`
	UUID       string `json:"uuid"`
	Key        string `json:"chat_key"`
	Owner      bool   `json:"owner_only"`
	Model      string `json:"model"`
	Preview    string `json:"preview"`
	Updated    int64  `json:"updated_at"`
	Since      int    `json:"turns_since_soul"`
	Checkpoint uint64 `json:"last_compaction_step"`
}
type archiveHistory struct {
	Messages []archiveMessage `json:"messages"`
}
type archiveMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

var qqArchiveKey = regexp.MustCompile("^qq:(group|owner:private|guest:private):[1-9][0-9]*$")
var archiveID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,80}$")

func (h archiveHistory) turns() []exchange {
	var rows []exchange
	for _, m := range h.Messages {
		body := strings.TrimSpace(m.Content)
		if body == "" {
			continue
		}
		switch m.Role {
		case "user":
			if len(rows) > 0 && rows[len(rows)-1].Answer == "" {
				rows[len(rows)-1].Question += "\n\n" + body
			} else {
				rows = append(rows, exchange{Question: body})
			}
		case "assistant":
			if len(rows) == 0 {
				continue
			}
			row := &rows[len(rows)-1]
			if row.Answer != "" {
				row.Answer += "\n\n"
			}
			row.Answer += body
		}
	}
	if len(rows) > 0 && rows[len(rows)-1].Answer == "" {
		rows = rows[:len(rows)-1]
	}
	return rows
}

func importArchive(source string) (sessionState, error) {
	var a archiveState
	st := sessionState{Meta: map[uint64]sessionMeta{}, Models: map[string]string{}, Chats: map[string][]Session{}, History: map[uint64][]exchange{}}
	data, err := os.ReadFile(source)
	if err != nil {
		return st, err
	}
	if json.Unmarshal(data, &a) != nil || a.Next == 0 || a.Chats == nil {
		return st, errors.New("上游索引格式错误")
	}
	st.NextID = a.Next
	active := map[string]string{}
	for k, b := range a.Chats {
		key := canonicalChat(k)
		if !qqArchiveKey.MatchString(key) {
			continue
		}
		if b.Active != nil {
			active[key] = *b.Active
		}
		if b.Model != "" {
			if id := number(strings.TrimPrefix(key, "qq:group:")); id > 0 {
				if st.Profiles == nil {
					st.Profiles = map[int64]groupProfile{}
				}
				st.Profiles[id] = groupProfile{Model: b.Model, InheritBanter: true, InheritShort: true, InheritVoice: true}
			} else {
				st.Models[key] = b.Model
			}
		}
	}
	src, err := os.OpenRoot(filepath.Dir(source))
	if err != nil {
		return st, err
	}
	defer src.Close()
	seen := map[string]bool{}
	for _, s := range a.Sessions {
		key := canonicalChat(s.Key)
		if !qqArchiveKey.MatchString(key) {
			continue
		}
		if s.Owner && !strings.HasPrefix(key, "qq:owner:private:") {
			return st, fmt.Errorf("会话 %d 的访问范围冲突", s.ID)
		}
		if s.ID == 0 || st.Meta[s.ID].UUID != "" || !archiveID.MatchString(s.UUID) || seen[s.UUID] {
			return st, fmt.Errorf("会话 %d 的编号无效或重复", s.ID)
		}
		seen[s.UUID] = true
		st.NextID = max(st.NextID, s.ID+1)
		st.Meta[s.ID] = sessionMeta{UUID: s.UUID, Model: s.Model, Updated: s.Updated, SinceFull: s.Since, Checkpoint: s.Checkpoint}
		h := archiveHistory{}
		raw, err := src.ReadFile(filepath.Join("http_sessions", s.UUID+".json"))
		if err == nil {
			if e := json.Unmarshal(raw, &h); e != nil {
				return st, fmt.Errorf("会话 %d 的 HTTP 历史格式无效", s.ID)
			}
		} else if !os.IsNotExist(err) {
			return st, err
		}
		rows := h.turns()
		if len(rows) > 0 {
			st.History[s.ID] = rows
		}
		st.Chats[key] = append(st.Chats[key], Session{ID: s.ID, Messages: len(rows), Preview: s.Preview})
	}
	for key, rows := range st.Chats {
		slices.SortStableFunc(rows, func(a, b Session) int {
			x, y := st.Meta[a.ID], st.Meta[b.ID]
			if x.UUID == y.UUID {
				return 0
			}
			if x.UUID == active[key] {
				return -1
			}
			if y.UUID == active[key] {
				return 1
			}
			if x.Updated > y.Updated {
				return -1
			}
			if x.Updated < y.Updated {
				return 1
			}
			return 0
		})
		if len(rows) > 0 && st.Meta[rows[0].ID].UUID != active[key] {
			if st.Detached == nil {
				st.Detached = map[string]bool{}
			}
			st.Detached[key] = true
		}
	}
	return st, nil
}

// SessionArchive 仅处理离线副本，不导入管理员、群白名单、密钥或运行中任务。
func SessionArchive(mode, source, dest string) (int, error) {
	if mode == "import" {
		st, e := importArchive(source)
		if e != nil {
			return 0, e
		}
		if err := os.Mkdir(dest, 0700); err != nil {
			return 0, err
		}
		return len(st.Meta), saveJSON(filepath.Join(dest, "sessions.json"), st)
	}
	if mode != "export" {
		return 0, errors.New("未知转换方向")
	}
	if _, err := os.Stat(source); err != nil {
		return 0, err
	}
	m, err := OpenSessionManager(source)
	if err != nil {
		return 0, err
	}
	if err = os.Mkdir(dest, 0700); err != nil {
		return 0, err
	}
	st := m.state
	a := archiveState{Next: st.NextID, Chats: map[string]archiveBinding{}, Sessions: []archiveSession{}}
	for k, rows := range st.Chats {
		if !qqArchiveKey.MatchString(k) || len(rows) == 0 {
			continue
		}
		model := st.Models[k]
		if id := number(strings.TrimPrefix(k, "qq:group:")); id > 0 {
			model = st.Profiles[id].Model
		}
		// QQ 原版使用不带渠道前缀的会话键。未绑定不能回退到最新一项。
		upstream := strings.TrimPrefix(k, "qq:")
		binding := archiveBinding{Model: model}
		if !st.Detached[k] {
			uuid := st.Meta[rows[0].ID].UUID
			binding.Active = &uuid
		}
		a.Chats[upstream] = binding
		for _, s := range rows {
			v := st.Meta[s.ID]
			if !archiveID.MatchString(v.UUID) {
				return 0, fmt.Errorf("会话 %d 的编号无效", s.ID)
			}
			a.Sessions = append(a.Sessions, archiveSession{s.ID, v.UUID, upstream, strings.HasPrefix(k, "qq:owner:private:"), v.Model, s.Preview, v.Updated, v.SinceFull, v.Checkpoint})
			h := archiveHistory{Messages: []archiveMessage{}}
			for _, r := range st.History[s.ID] {
				h.Messages = append(h.Messages, archiveMessage{"user", r.Question}, archiveMessage{"assistant", r.Answer})
			}
			if err := saveJSON(filepath.Join(dest, "http_sessions", v.UUID+".json"), h); err != nil {
				return 0, err
			}
		}
	}
	return len(a.Sessions), saveJSON(filepath.Join(dest, "state.json"), a)
}
