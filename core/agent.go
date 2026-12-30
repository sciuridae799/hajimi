package core

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"strconv"
	"strings"
)

// 复用单文件读取的权限、大小和符号链接检查。
func (s toolScope) searchFiles(query string) string {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return "请提供搜索关键词"
	}
	pending := []string{"owner/"}
	var hits []string
	for scanned := 0; len(pending) > 0; scanned++ {
		if scanned >= 200 || len(hits) >= 12 {
			hits = append(hits, "已达到本轮检索上限")
			break
		}
		name := pending[0]
		pending = pending[1:]
		args, _ := json.Marshal(object{"path": name})
		var entries []string
		if json.Unmarshal([]byte(s.call("list_files", args)), &entries) == nil {
			pending = append(pending, entries...)
			continue
		}
		text := s.call("read_text", args)
		if text == "工具或路径未授权" {
			continue
		}
		for n, line := range strings.Split(text, "\n") {
			if strings.Contains(strings.ToLower(line), query) {
				hits = append(hits, fmt.Sprintf("%s:%d %s", name, n+1, clip(line, 240)))
				if len(hits) >= 12 {
					break
				}
			}
		}
	}
	if len(hits) == 0 {
		return "未发现包含关键词的可读文本"
	}
	return strings.Join(hits, "\n")
}

// 只计算数值和四则运算。解析为语法树后逐项求值，不运行用户代码。
func calculate(expr string) string {
	const invalid = "请使用数字、括号和四则运算，除数不能为零"
	if len(expr) > 300 {
		return invalid
	}
	tree, err := parser.ParseExpr(expr)
	if err != nil {
		return invalid
	}
	var value func(ast.Expr) float64
	value = func(e ast.Expr) float64 {
		switch x := e.(type) {
		case *ast.BasicLit:
			if x.Kind == token.INT || x.Kind == token.FLOAT {
				if n, err := strconv.ParseFloat(x.Value, 64); err == nil {
					return n
				}
			}
		case *ast.ParenExpr:
			return value(x.X)
		case *ast.UnaryExpr:
			switch x.Op {
			case token.ADD:
				return value(x.X)
			case token.SUB:
				return -value(x.X)
			}
		case *ast.BinaryExpr:
			a, b := value(x.X), value(x.Y)
			switch x.Op {
			case token.ADD:
				return a + b
			case token.SUB:
				return a - b
			case token.MUL:
				return a * b
			case token.QUO:
				if b != 0 {
					return a / b
				}
			}
		}
		return math.NaN()
	}
	n := value(tree)
	if math.IsInf(n, 0) || math.IsNaN(n) {
		return invalid
	}
	return strconv.FormatFloat(n, 'g', 15, 64)
}
