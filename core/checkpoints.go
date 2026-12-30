package core

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Antigravity CLI 的增量记录只读取 CHECKPOINT 序号，不复制日志正文。
func (d *runtimeTurn) checkpoint(meta *sessionMeta) bool {
	if d == nil || d.backend != "agy_acp" || !archiveID.MatchString(d.thread) {
		return false
	}
	root, e := os.OpenRoot(d.processHome())
	if e != nil {
		return false
	}
	defer root.Close()
	f, e := root.Open(filepath.Join(".gemini", "antigravity-cli", "brain", d.thread, ".system_generated", "logs", "transcript.jsonl"))
	if e != nil {
		return false
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return false
	}
	if info.Size() < meta.Offset {
		meta.Offset = 0
	}
	if _, e := f.Seek(meta.Offset, 0); e != nil {
		return false
	}
	prev := meta.Checkpoint
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			break
		}
		meta.Offset += int64(len(line))
		if !strings.Contains(line, "CHECKPOINT") {
			continue
		}
		var record struct {
			Type string
			Step uint64 `json:"step_index"`
		}
		if json.Unmarshal([]byte(line), &record) == nil && record.Type == "CHECKPOINT" {
			meta.Checkpoint = max(meta.Checkpoint, record.Step)
		}
	}
	return prev != meta.Checkpoint
}

// 只检查本次运行更新过的隔离记录。用户输入和工具调用均切断此前的草稿。
func (d *runtimeTurn) finalTranscript(started time.Time) string {
	if d.home == "" || !archiveID.MatchString(d.thread) {
		return ""
	}
	root, err := os.OpenRoot(d.processHome())
	if err != nil {
		return ""
	}
	defer root.Close()
	for _, name := range []string{"transcript_full.jsonl", "transcript.jsonl"} {
		f, err := root.Open(filepath.Join(".gemini", "antigravity-cli", "brain", d.thread, ".system_generated", "logs", name))
		if err != nil {
			continue
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(started) {
			continue
		}
		if info.Size() > 8<<20 {
			if _, err = f.Seek(info.Size()-(8<<20), 0); err != nil {
				continue
			}
		}
		s := bufio.NewScanner(f)
		s.Buffer(nil, 8<<20)
		var reply string
		user := false
		for s.Scan() {
			var row struct {
				Type, Content, Response string
				Calls                   []json.RawMessage `json:"tool_calls"`
			}
			if json.Unmarshal(s.Bytes(), &row) != nil {
				continue
			}
			switch row.Type {
			case "USER_INPUT":
				user = true
				reply = ""
			case "GENERIC":
				reply = ""
			case "PLANNER_RESPONSE":
				if len(row.Calls) > 0 {
					reply = ""
					continue
				}
				body := strings.TrimSpace(row.Content)
				if body == "" {
					body = strings.TrimSpace(row.Response)
				}
				if body != "" && (reply == "" || !silentReply(body)) {
					reply = body
				}
			}
		}
		if user && s.Err() == nil {
			return reply
		}
	}
	return ""
}
