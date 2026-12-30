package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// 只从已规范化的聊天键构造目录。远端线程号只作为协议参数，绝不作为路径。
type runtimeTurn struct {
	agyScope
	backend                       string
	cfg                           DriverConfig
	home, thread, root, skillsDir string
	skills                        []string
	owner, persist, interactive   bool
}

func (d *runtimeTurn) binding(id uint64) string {
	return filepath.Join(d.home, "threads", fmt.Sprintf("%d.json", id))
}

type agyBinding struct {
	Thread, Workspace string
}

func (d *runtimeTurn) bind(id uint64) {
	if d.persist && id != 0 && d.thread != "" {
		if d.backend == "agy_acp" && d.mode == "" {
			_ = saveJSON(d.binding(id), agyBinding{d.thread, d.cwd})
		} else {
			_ = saveJSON(d.binding(id), d.thread)
		}
	}
}

func (cfg Config) driverModel() (*modelClient, error) {
	var v DriverConfig
	switch cfg.ModelBackend {
	case "agy_acp":
		v = cfg.Runtime.Agy
	case "claude_acp":
		v = cfg.Runtime.ACP
	case "codex_app_server":
		v = cfg.Runtime.Codex
	default:
		return nil, errors.New("未支持的运行时")
	}
	if !v.Enabled || !filepath.IsAbs(v.Bin) {
		return nil, errors.New("外部运行时未启用或未指定绝对路径")
	}
	if info, e := os.Stat(v.Bin); e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return nil, errors.New("未找到可执行的运行程序")
	}
	if v.TimeoutSecs <= 0 {
		v.TimeoutSecs = override(120, cfg.TimeoutSecs)
	}
	if v.IdleTimeoutSecs == nil {
		v.IdleTimeoutSecs = &cfg.StreamIdleSecs
	}
	d := &runtimeTurn{backend: cfg.ModelBackend, cfg: v, root: filepath.Dir(cfg.path)}
	return &modelClient{speech: cfg.speechDir(), config: ModelConfig{Model: v.Model, TimeoutSecs: v.TimeoutSecs, MaxHistoryMessages: 60}, driver: d}, nil
}

func (cfg Config) scopeDriver(m *modelClient, msg Incoming, kind CommandKind, key string, id uint64) error {
	if m.driver == nil {
		return nil
	}
	d := *m.driver
	d.owner = cfg.privateOwner(msg)
	if key == "" || strings.ContainsAny(key, "/\\.") {
		return errors.New("无效会话")
	}
	d.home = filepath.Join(filepath.Dir(cfg.StatePath), "runtime", d.backend, strings.ReplaceAll(key, ":", "_"))
	if d.backend == "agy_acp" {
		if err := cfg.scopeAGY(&d, msg, kind, key); err != nil {
			return err
		}
	}
	if !d.owner && !d.cfg.Guest {
		return errors.New("当前会话没有开放外部运行时")
	}
	d.skillsDir = cfg.Runtime.skillSource(d.owner)
	if !filepath.IsAbs(d.skillsDir) {
		d.skillsDir = filepath.Join(d.root, d.skillsDir)
	}
	d.skills = cfg.Runtime.GuestSkills
	if d.owner {
		d.skills = cfg.Runtime.OwnerSkills
	}
	d.interactive = !msg.proactive && !strings.Contains(key, ":job:") && (kind == Ask || kind == Stop || kind == New || kind == QueueAsk || kind == ForkTakeover || kind == Agent)
	d.persist = !msg.proactive && (kind == Ask || kind == New || kind == QueueAsk || kind == ForkTakeover || kind == Stop)
	if d.groupOwner || strings.Contains(key, ":job:") {
		d.persist = false
	}
	if d.persist && id != 0 {
		if b, e := os.ReadFile(d.binding(id)); e == nil {
			if d.backend == "agy_acp" && d.mode == "" {
				// 旧版无法验证工作区的线程只回放本地历史，不恢复已失效的临时路径。
				var saved agyBinding
				if json.Unmarshal(b, &saved) == nil && saved.Workspace == d.cwd {
					d.thread = saved.Thread
				}
			} else {
				_ = json.Unmarshal(b, &d.thread)
			}
		}
	}
	m.driver = &d
	return nil
}

var skillName = regexp.MustCompile("^[a-zA-Z0-9_-]{1,80}$")

// 每轮重新复制白名单中的说明。包内脚本、环境变量和凭据不会进入工作区。
func (d *runtimeTurn) syncSkills(work string) (string, error) {
	if len(d.skills) == 0 {
		return "", nil
	}
	root, e := os.OpenRoot(d.skillsDir)
	if e != nil {
		return "", e
	}
	defer root.Close()
	var prompt strings.Builder
	for _, name := range d.skills {
		if !skillName.MatchString(name) {
			return "", errors.New("技能名称无效")
		}
		p := filepath.Join(name, "SKILL.md")
		dir, e := root.Lstat(name)
		if e != nil || !dir.IsDir() {
			return "", errors.New("未找到授权技能目录")
		}
		source := p
		files := d.cfg.SkillFiles
		if d.backend == "agy_acp" && !d.owner {
			guest := filepath.Join(name, "GUEST_SKILL.md")
			if _, e := root.Lstat(guest); e == nil {
				source = guest
			}
			dir := filepath.Join(name, "references")
			if info, e := root.Lstat(dir); e == nil && info.IsDir() {
				refs, e := fs.ReadDir(root.FS(), dir)
				if e != nil {
					return "", e
				}
				files = slices.Clone(files)
				for _, ref := range refs {
					file := ref.Name()
					ext := strings.ToLower(filepath.Ext(file))
					if strings.HasPrefix(file, ".") || !ref.Type().IsRegular() || (ext != ".md" && ext != ".txt") {
						continue
					}
					path := filepath.Join(dir, file)
					if stat, e := ref.Info(); e == nil && stat.Size() <= 1<<20 && !slices.Contains(files, path) {
						files = append(files, path)
					}
				}
			}
		}
		info, e := root.Lstat(source)
		if e != nil || !info.Mode().IsRegular() || info.Size() > 65536 {
			return "", errors.New("技能说明文件无效")
		}
		b, e := root.ReadFile(source)
		if e != nil {
			return "", e
		}
		if work == "" {
			fmt.Fprintf(&prompt, "\n可用技能 %s\n%s\n", name, b)
			continue
		}
		path := filepath.Join(work, "skills", p)
		if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			return "", e
		}
		if e = os.WriteFile(path, b, 0400); e != nil {
			return "", e
		}
		fmt.Fprintf(&prompt, "\n可用技能 %s\n%s\n", name, b)
		for _, rel := range files {
			if !strings.HasPrefix(rel, name+"/") || rel == p {
				continue
			}
			ext := strings.ToLower(filepath.Ext(rel))
			if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || (ext != ".md" && ext != ".txt") {
				return "", errors.New("技能资料需要使用技能目录内的 Markdown 或文本路径")
			}
			for cur := rel; cur != name; cur = filepath.Dir(cur) {
				info, e := root.Lstat(cur)
				if e != nil || info.Mode()&os.ModeSymlink != 0 || (cur == rel && (!info.Mode().IsRegular() || info.Size() > 1<<20)) {
					return "", errors.New("技能资料不可用")
				}
			}
			data, e := root.ReadFile(rel)
			if e != nil {
				return "", e
			}
			dst := filepath.Join(work, "skills", rel)
			if e = os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
				return "", e
			}
			if e = os.WriteFile(dst, data, 0400); e != nil {
				return "", e
			}
			reference := filepath.Join("skills", rel)
			if d.cwd != "" {
				reference = dst
			}
			fmt.Fprintf(&prompt, "\n本轮可读技能资料 %s", reference)
		}
	}
	return prompt.String(), nil
}

func (d *runtimeTurn) environment(ctx context.Context, work string) []string {
	env := []string{"HOME=" + d.processHome(), "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "TMPDIR=" + work, "HAJIMI_GUEST_MEDIA_DIR=" + work, "HAJIMI_GUEST_SKILLS_DIR=" + filepath.Join(work, "skills")}
	if d.backend == "agy_acp" {
		if d.compact != "" {
			env = append(env, "AGY_CLI_AUTO_COMPACT_OVERRIDE="+d.compact)
		}
		if d.proxy != "" {
			env = append(env, "HTTPS_PROXY="+d.proxy, "HTTP_PROXY="+d.proxy, "ALL_PROXY="+d.proxy, "NO_PROXY=127.0.0.1,localhost,::1")
		}
	}
	if d.owner {
		if p := progressPath(ctx); p != "" {
			env = append(env, "HAJIMI_PROGRESS_FILE="+p)
		}
	}
	if d.cfg.PassAPIKey {
		name := map[string]string{"codex_app_server": "OPENAI_API_KEY", "claude_acp": "ANTHROPIC_API_KEY", "agy_acp": "GEMINI_API_KEY"}[d.backend]
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	return env
}
