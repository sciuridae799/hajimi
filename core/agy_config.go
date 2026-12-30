package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// 兼容快照的顶层配置。仅指定二进制或目录不会授予桌面权限。
type AGYConfig struct {
	NoServer            bool    `toml:"agy_no_server"`
	AGYBin              string  `toml:"agy_bin"`
	OwnerCWD            string  `toml:"owner_cwd"`
	GuestCWD            string  `toml:"guest_cwd"`
	GuestHome           string  `toml:"guest_home"`
	OwnerMode           string  `toml:"owner_mode"`
	AutoCompactOverride string  `toml:"auto_compact_override"`
	ProxyURL            string  `toml:"proxy_url"`
	OwnerGroups         []int64 `toml:"agy_owner_groups"`
	GuestKeychain       bool    `toml:"agy_guest_keychain"`
	TrustFullAccess     bool    `toml:"agy_trust_full_access"`
}

func (cfg *Config) configureAGY(base string) error {
	a := &cfg.AGYConfig
	if !cfg.Runtime.Agy.Enabled && cfg.ModelBackend != "agy_acp" {
		return nil
	}
	bin := &cfg.Runtime.Agy.Bin
	if *bin == "" {
		*bin = envOr("AGY_BIN", a.AGYBin)
	}
	if *bin == "" && cfg.Runtime.Agy.Enabled {
		*bin = "~/.local/bin/agy"
	}
	for _, p := range []struct {
		dst *string
		env string
	}{
		{bin, ""}, {&a.OwnerCWD, "AGY_OWNER_CWD"}, {&a.GuestCWD, "AGY_GUEST_CWD"}, {&a.GuestHome, "AGY_GUEST_HOME"},
	} {
		if p.env != "" {
			*p.dst = envOr(p.env, *p.dst)
		}
		if *p.dst != "" {
			if cfg.Runtime.Agy.Enabled && p.dst == bin && !filepath.IsAbs(*bin) && !strings.HasPrefix(*bin, "~/") {
				return errors.New("agy_bin 需要绝对路径或 ~/ 路径")
			}
			path, err := resolvePath(base, *p.dst)
			if err != nil {
				return err
			}
			*p.dst = path
		}
	}
	a.AutoCompactOverride = envOr("AGY_CLI_AUTO_COMPACT_OVERRIDE", a.AutoCompactOverride)
	a.ProxyURL = envOr("AGY_PROXY_URL", a.ProxyURL)
	switch a.OwnerMode {
	case "":
	case "default", "plan", "auto", "accept-edits", "bypass", "dangerously-skip-permissions":
		if a.OwnerCWD == "" {
			return errors.New("启用 AGY 主人模式须指定 owner_cwd")
		}
	default:
		return errors.New("未知的 AGY owner_mode")
	}
	if a.GuestCWD != "" && a.OwnerCWD != "" {
		guest, _ := os.Stat(a.GuestCWD)
		owner, _ := os.Stat(a.OwnerCWD)
		if a.GuestCWD == a.OwnerCWD || guest != nil && owner != nil && os.SameFile(guest, owner) {
			return errors.New("AGY 访客工作目录不能与主人相同")
		}
	}
	if a.GuestKeychain && runtime.GOOS != "darwin" {
		return errors.New("agy_guest_keychain 仅限 macOS")
	}
	return nil
}

type agyScope struct {
	mode, desktop, cwd, compact, proxy         string
	groupOwner, keychain, classifier, noServer bool
}

func (d *runtimeTurn) processHome() string {
	if d.desktop != "" {
		return d.desktop
	}
	return d.home
}

// 权限依据可信 QQ 号码重算。分流、插话、旁支、批处理和平台内容不进入主人模式。
func (cfg *Config) scopeAGY(d *runtimeTurn, m Incoming, kind CommandKind, key string) error {
	a := cfg.AGYConfig
	d.compact, d.proxy = a.AutoCompactOverride, a.ProxyURL
	d.classifier = strings.HasSuffix(key, ":router")
	d.noServer = a.NoServer
	direct := m.Channel == "qq" && m.UserID > 0 && !m.proactive && !strings.Contains(key, ":job:") && !d.classifier
	owner := slices.Contains(cfg.OwnerQQ, m.UserID) || a.TrustFullAccess && slices.Contains(cfg.FullAccessQQ, m.UserID)
	chat := kind == Ask || kind == QueueAsk || kind == New || kind == Stop || kind == ForkTakeover
	if a.OwnerMode != "" && direct && owner {
		prefix, _ := splitWord(strings.TrimSpace(m.Text))
		// 群内只有名单群中主人本人显式发出的纯文字 /a 提问能使用工作区。
		d.groupOwner = m.IsGroup && m.GroupID > 0 && slices.Contains(a.OwnerGroups, m.GroupID) && m.AtBot && prefix == "/a" && kind == Ask && len(m.refs)+len(m.media) == 0 && m.Card.URL == "" && m.recentNote.URL == ""
		if d.groupOwner || !m.IsGroup && m.GroupID == 0 && (chat || kind == ModelInfo || kind == ModelSwitch) {
			d.owner = true
			d.mode, d.cwd = a.OwnerMode, a.OwnerCWD
			if !d.groupOwner {
				home, e := os.UserHomeDir()
				if e != nil || !filepath.IsAbs(home) {
					return errors.New("AGY 主人 HOME 不可用")
				}
				d.desktop = home
				d.home = filepath.Join(d.home, "desktop")
				return nil
			}
		}
	}
	if a.GuestHome != "" {
		d.home = filepath.Join(a.GuestHome, strings.ReplaceAll(key, ":", "_"))
	}
	// 后台工作进程每次启动的任务号都不同。按主人固定独立认证目录，
	// 不继承桌面权限，也不接续前台聊天线程。
	if d.owner && strings.Contains(key, ":job:") && cfg.Tools.BackgroundTasks {
		d.home = filepath.Join(filepath.Dir(d.home), fmt.Sprintf("background-%d", m.UserID))
	}
	if d.groupOwner {
		d.home = filepath.Join(filepath.Dir(d.home), fmt.Sprintf("owner-%d-group-%d", m.UserID, m.GroupID))
	}
	if d.mode == "" {
		d.cwd = a.GuestCWD
	}
	if a.GuestKeychain {
		d.keychain = true
		d.home = filepath.Join(d.home, "mac-auth")
	}
	// AGY 把会话绑定到工作区。每轮只清理附件目录，不能让会话指向已删除的 turn-*。
	if d.mode == "" && d.cwd == "" {
		d.cwd = filepath.Join(d.home, "empty_cwd")
	}
	return nil
}

func (d *runtimeTurn) prepareAGYHome() error {
	if d.cwd != "" {
		if err := os.MkdirAll(d.cwd, 0700); err != nil {
			return err
		}
	}
	if !d.keychain {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	source := filepath.Join(home, "Library", "Keychains")
	if info, err := os.Stat(source); err != nil || !info.IsDir() {
		return errors.New("未找到 macOS 钥匙串目录")
	}
	dir := filepath.Join(d.home, "Library")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	dst := filepath.Join(dir, "Keychains")
	if err = os.Symlink(source, dst); err == nil {
		return nil
	}
	if target, e := os.Readlink(dst); e == nil && target == source {
		return nil
	}
	return errors.New("访客钥匙串路径已占用，未覆盖")
}
