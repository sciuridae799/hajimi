package core

import (
	"encoding/json"
	"slices"
	"strings"
)

// 使用本轮已声明的参数表校验只读工具，未知字段不能被静默忽略而扩大查询范围。
func checkToolArgs(schema object, args json.RawMessage) (string, bool) {
	var values object
	if json.Unmarshal(args, &values) != nil || values == nil {
		return "", false
	}
	props := dict(schema["properties"])
	if required, ok := schema["required"].([]string); ok {
		for _, key := range required {
			if values[key] == nil {
				return "", false
			}
		}
	}
	for key, v := range values {
		spec := dict(props[key])
		switch spec["type"] {
		case "string":
			text, ok := v.(string)
			if !ok {
				return "", false
			}
			if choices, ok := spec["enum"].([]string); ok {
				if !slices.Contains(choices, text) {
					return "", false
				}
			}
			values[key] = strings.TrimSpace(text)
		case "boolean":
			if _, ok := v.(bool); !ok {
				return "", false
			}
		case "integer":
			x, ok := v.(float64)
			min, _ := spec["minimum"].(int)
			if !ok || x < float64(min) || float64(int(x)) != x {
				return "", false
			}
			if key == "offset" && x == 0 {
				delete(values, key)
			}
		default:
			return "", false
		}
	}
	key, _ := json.Marshal(values)
	return string(key), true
}
