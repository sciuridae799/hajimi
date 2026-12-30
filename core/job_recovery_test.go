package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJobRestartAndReadOnly(t *testing.T) {
	// Unix socket 路径在 macOS 上限 104 字节，测试目录使用短名。
	d, e := os.MkdirTemp("/tmp", "job-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(d)
	cfg := Config{StatePath: filepath.Join(d, "s"), OwnerQQ: []int64{7}, ChannelBackend: "qq_onebot", AllowedGroups: []int64{42}, Tools: ToolConfig{Enabled: true}}
	c := &Chat{sessions: &SessionManager{config: &cfg}}
	job := backgroundJob{ID: "abcdef012345", Owner: 7, Key: "qq:owner:private:7", Tasks: []string{"群42历史", "算术"}, Status: "运行中", Results: []string{"", "42"}, Restartable: true, Created: time.Now()}
	dir := cfg.jobDir(job.ID)
	save := func() {
		if err := saveJSON(filepath.Join(dir, "job.json"), job); err != nil {
			t.Fatal(err)
		}
	}
	save()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.QQ(ctx).watchJobReads(ctx, func(_ context.Context, kind, args string) object { return object{"ok": true} })
	read := cfg.jobLookup(job.ID, 0)
	if read(ctx, "get_group_msg_history", "{\"group_id\":42}")["ok"] != true || read(ctx, "get_group_msg_history", "{\"group_id\":43}") != nil || read(ctx, "send_group_msg", "{\"group_id\":42}") != nil {
		t.Fatal("后台只读范围错误")
	}
	lock, err := jobLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.recoverJob(job.ID) {
		t.Fatal("重复启动")
	}
	lock.Close()
	if !c.recoverJob(job.ID) {
		t.Fatal("未恢复任务")
	}
	got, e := cfg.loadJob(job.ID, job.Key)
	if e != nil || got.Restarts != 1 || got.Status != "等待启动" || got.Results[1] != "42" {
		t.Fatal(got, e)
	}
	os.WriteFile(filepath.Join(dir, "cancel"), nil, 0600)
	if c.recoverJob(job.ID) {
		t.Fatal("取消后不能恢复")
	}
}
