package core_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"hajimi-go/core"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	for _, key := range []string{"HAJIMI_CONFIG", "HAJIMI_STATE_PATH", "HAJIMI_CHANNEL_BACKEND"} {
		t.Setenv(key, "")
	}
	cfg, err := core.LoadConfig("")
	if err != nil || cfg.ChannelBackend != "qq_onebot" || cfg.StatePath != filepath.Join(dir, "data/sessions.json") {
		t.Fatalf("默认配置 %+v, %v", cfg, err)
	}
	t.Setenv("HAJIMI_CONFIG", "~/local.toml")
	if _, err := core.LoadConfig(""); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("指定文件缺失时应报错，实际 %v", err)
	}
	if err := os.WriteFile("local.toml", []byte("allowed_user = [7]"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := core.LoadConfig(""); err == nil {
		t.Fatal("未发现名单字段拼写错误")
	}
	if err := os.WriteFile("local.toml", []byte("state_path = 'file.json'"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HAJIMI_CHANNEL_BACKEND", "onebot")
	t.Setenv("HAJIMI_STATE_PATH", "~/new/sessions.json")
	cfg, err = core.LoadConfig("")
	if err != nil || cfg.ChannelBackend != "qq_onebot" || cfg.StatePath != filepath.Join(dir, "new/sessions.json") {
		t.Fatalf("环境变量覆盖 %+v, %v", cfg, err)
	}
}

func TestConfiguredSessions(t *testing.T) {
	t.Setenv("HAJIMI_CHANNEL_BACKEND", "")
	t.Setenv("HAJIMI_STATE_PATH", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "hajimi.toml")
	const data = `channel_backend = "qq"
state_path = "run/state.json"
owner_qq = [7]
allowed_users = [8]
ignored_users = [9]
allowed_groups = [42]
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := cfg.OpenSessionManager()
	if err != nil {
		t.Fatal(err)
	}
	send := func(msg core.Incoming, want uint64) {
		t.Helper()
		msg.Text = "测试"
		msg.AtBot = true
		got, err := m.Handle(msg)
		if err != nil || got.Current.ID != want || (want == 0 && got.Command.Kind != "") {
			t.Fatalf("%+v → %+v, %v", msg, got, err)
		}
	}
	send(core.Incoming{Channel: "qq", UserID: 10, FullAccess: true}, 0)
	send(core.Incoming{Channel: "unknown", UserID: 7}, 0)
	send(core.Incoming{Channel: "qq", UserID: 9, IsGroup: true, GroupID: 42}, 0)
	if _, err := os.Stat(cfg.StatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("未授权消息不应创建会话文件，实际 %v", err)
	}
	send(core.Incoming{Channel: "qq", UserID: 7}, 1)
	send(core.Incoming{Channel: "qq", UserID: 8, FullAccess: true}, 2)
	send(core.Incoming{Channel: "qq_onebot", UserID: 8}, 2)
	send(core.Incoming{Channel: "qq", UserID: 8, IsGroup: true, GroupID: 42}, 3)
	if _, err := os.Stat(filepath.Join(dir, "run/state.json")); err != nil {
		t.Fatal(err)
	}
}
