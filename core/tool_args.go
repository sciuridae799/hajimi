package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// 使用本轮已声明的参数表校验工具，未知字段不能被静默忽略而扩大查询范围。
func checkToolArgs(schema object, args json.RawMessage) (string, string) {
	var values object
	if json.Unmarshal(args, &values) != nil || values == nil {
		return "", "参数必须是完整的 JSON 对象"
	}
	props := dict(schema["properties"])
	if required, ok := schema["required"].([]string); ok {
		for _, key := range required {
			if values[key] == nil {
				return "", "缺少必填字段 " + key
			}
		}
	}
	for key, v := range values {
		spec := dict(props[key])
		switch spec["type"] {
		case "string":
			text, ok := v.(string)
			if !ok {
				return "", "字段 " + key + " 必须是字符串"
			}
			if choices, ok := spec["enum"].([]string); ok {
				if !slices.Contains(choices, text) {
					return "", "字段 " + key + " 的可选值为 " + strings.Join(choices, "、")
				}
			}
			values[key] = strings.TrimSpace(text)
		case "boolean":
			if _, ok := v.(bool); !ok {
				return "", "字段 " + key + " 必须是布尔值"
			}
		case "integer":
			x, ok := v.(float64)
			min, _ := spec["minimum"].(int)
			if !ok || x < float64(min) || float64(int(x)) != x {
				return "", fmt.Sprintf("字段 %s 必须是至少 %d 的整数", key, min)
			}
			if key == "offset" && x == 0 {
				delete(values, key)
			}
		default:
			return "", "包含未声明字段，请移除工具定义之外的参数"
		}
	}
	key, _ := json.Marshal(values)
	return string(key), ""
}
