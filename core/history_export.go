package core

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// 保留 OneBot 分段顺序、类型和可复用字段。下载凭据、附件内容和本地路径不进入缓存。
func archivedSegments(row object) []object {
	segments, _ := row["message"].([]any)
	if len(segments) == 0 {
		segments, _ = row["content"].([]any)
	}
	if len(segments) == 0 {
		return nil
	}
	out := make([]object, 0, len(segments))
	for _, v := range segments {
		segment := dict(v)
		data, safe := dict(segment["data"]), object{}
		for _, key := range []string{"id", "qq", "name", "file_name", "file_id", "file_size", "summary", "sub_type", "type", "text", "title", "time", "user_id"} {
			if value := field(data, key); value != "" && !strings.HasPrefix(value, "base64://") {
				safe[key] = publicShareHistory(value)
			}
		}
		if field(segment, "type") == "forward" && field(data, "id") == "" {
			safe["id"] = field(data, "res_id", "resid", "forward_id")
		}
		if file := field(data, "file"); file != "" && len(file) <= 255 && !strings.ContainsAny(file, "/\\:") {
			safe["file"] = file
		}
		out = append(out, object{"type": field(segment, "type"), "data": safe})
	}
	return out
}

// 从最新命中开始分页。保留有效 JSON，避免普通文本裁剪把末条记录切断。
func (h historyQuery) exportJSON(rows []historyRow) string {
	messages := []object{}
	result := object{"partial": h.partial}
	if (h.more || h.partial) && h.resumeBefore != "" {
		result["next_before"] = h.resumeBefore
		result["partial"] = true
	}
	size := 100
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		item := object{"message_id": r.ID, "user_id": r.Sender, "name": r.Name, "time": r.Time, "text": r.Text}
		if len(r.Segments) > 0 {
			item["message"] = r.Segments
		}
		b, _ := json.Marshal(item)
		if len(messages) > 0 && size+len([]rune(string(b))) > 3400 {
			result["partial"] = true
			result["next_before"] = rows[i+1].ID
			break
		}
		if len([]rune(string(b))) > 3350 {
			result["partial"] = true
			item = object{"message_id": r.ID, "error": "单条超出 QQ 导出上限。"}
		}
		messages = append(messages, item)
		size += len([]rune(string(b))) + 1
	}
	if !h.descending {
		slices.Reverse(messages)
	}
	result["messages"] = messages
	data, _ := json.Marshal(result)
	return string(data)
}

// 目录、单条消息和文件复用原查询过滤器。只允许导出选定字段，不透传原始 OneBot 响应。
type directoryExport struct {
	totalFiles                *int
	items                     []object
	offset, seen, size, limit int
	partial                   bool
	more                      bool
}

func hasJSONFlag(raw string) bool {
	for _, word := range strings.Fields(raw) {
		if word == "--" {
			break
		}
		if word == "--json" {
			return true
		}
	}
	return false
}

func parseDirectoryExport(raw string) (string, *directoryExport, error) {
	e := &directoryExport{items: []object{}}
	var args []string
	for raw != "" {
		word, rest := splitWord(raw)
		raw = rest
		switch word {
		case "--json":
		case "--json-offset":
			val, tail := splitWord(rest)
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return "", nil, errors.New("请指定有效的 --json-offset。")
			}
			e.offset, raw = n, tail
		case "--":
			args = append(args, word, rest)
			raw = ""
		default:
			args = append(args, word)
		}
	}
	return strings.Join(args, " "), e, nil
}
func (e *directoryExport) pick(row object, keys ...string) {
	if e == nil {
		return
	}
	out := object{}
	for _, k := range keys {
		if v := field(row, k); v != "" {
			out[k] = publicShareHistory(v)
		}
	}
	e.add(out)
}
func (e *directoryExport) file(f groupFile) {
	if e != nil {
		e.add(object{"file_id": f.id, "path": f.path, "uploader": f.uploader, "file_size": f.size, "modify_time": f.modified, "upload_time": f.uploaded, "folder_id": f.folder})
	}
}
func (e *directoryExport) add(row object) {
	if e == nil || e.more {
		return
	}
	e.seen++
	if e.seen <= e.offset {
		return
	}
	b, _ := json.Marshal(row)
	if (e.limit > 0 && len(e.items) >= e.limit) || len(e.items) > 0 && len([]rune(string(b)))+e.size > 3300 {
		e.more = true
		return
	}
	if len([]rune(string(b))) > 3300 {
		row = object{"error": "单条超出 QQ 导出上限。"}
		e.partial = true
	}
	e.items = append(e.items, row)
	e.size += len([]rune(string(b))) + 1
}
func (e *directoryExport) render() string {
	result := object{"items": e.items, "partial": e.partial || e.more}
	if e.totalFiles != nil {
		result["total_matched"] = *e.totalFiles
	}
	if e.more {
		result["next_offset"] = e.offset + len(e.items)
	}
	b, _ := json.Marshal(result)
	return string(b)
}
