package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func removeRules(rules []string, names ...string) []string {
	return slices.DeleteFunc(rules, func(s string) bool { return slices.Contains(names, s) })
}

// 调用方必须提交完整命令。不要把不同参数用空格拼接后放行。
func (r driverRequest) allowCommand(p object) bool {
	if len(r.commands) == 0 {
		return false
	}
	if cwd := field(p, "cwd", "workdir"); cwd != "" && filepath.Clean(cwd) != filepath.Clean(r.work) {
		return false
	}
	cmd := field(p, "command", "parsedCmd", "cmd", "CommandLine")
	if args, ok := p["command"].([]any); ok {
		a := make([]string, len(args))
		for i, v := range args {
			s, ok := v.(string)
			if !ok {
				return false
			}
			a[i] = s
		}
		if len(a) == 3 && slices.Contains([]string{"/bin/bash", "/bin/sh", "/bin/zsh", "bash", "sh", "zsh"}, a[0]) && (a[1] == "-lc" || a[1] == "-c") {
			cmd = a[2]
		} else {
			for _, arg := range a {
				if arg == "" || strings.ContainsAny(arg, " \t\r\n") {
					return false
				}
			}
			cmd = strings.Join(a, " ")
		}
	}
	return cmd != "" && slices.Contains(r.commands, cmd)
}

func (r driverRequest) canWrite(path string) bool {
	if r.output == "" || path == "" {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.work, path)
	}
	rel, err := filepath.Rel(r.output, path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return false
	}
	// 无论目标是否已存在，每一级都拒绝经过符号链接。
	for p := filepath.Clean(path); p != filepath.Clean(r.work); p = filepath.Dir(p) {
		info, e := os.Lstat(p)
		if e == nil && info.Mode()&os.ModeSymlink != 0 || e != nil && !os.IsNotExist(e) || filepath.Dir(p) == p {
			return false
		}
	}
	return true
}
func (r driverRequest) allowChanges(p object) bool {
	if r.output == "" || p["grantRoot"] != nil {
		return false
	}
	paths := []string{}
	for _, k := range []string{"path", "file_path", "filePath", "Path", "TargetFile"} {
		if p[k] != nil {
			paths = append(paths, field(p, k))
		}
	}
	for _, k := range []string{"changes", "fileChanges", "files"} {
		switch entries := p[k].(type) {
		case nil:
		case map[string]any:
			for path, item := range entries {
				paths = append(paths, path)
				if dest := field(dict(item), "move_path", "movePath"); dest != "" {
					paths = append(paths, dest)
				}
			}
		case []any:
			for _, item := range entries {
				path, ok := item.(string)
				if !ok {
					path = field(dict(item), "path", "filePath")
				}
				paths = append(paths, path)
				if dest := field(dict(item), "move_path", "movePath"); dest != "" {
					paths = append(paths, dest)
				}
			}
		default:
			return false
		}
	}
	return len(paths) > 0 && !slices.ContainsFunc(paths, func(path string) bool { return !r.canWrite(path) })
}
