package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// start.sh 只在正式启动服务时导出忙碌标记路径。配置检查、测试和后台
// 工作进程都不参与升级续接。
func (cfg *Config) runningRelease() string {
	if cfg.path == "" || os.Getenv("MON3TR_BUSY_FILE") == "" || os.Getenv("HAJIMI_TEST_QQ") != "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(cfg.path), "bin", "release"))
	if err != nil {
		return ""
	}
	release := strings.TrimSpace(string(raw))
	if _, err := time.Parse("20060102T150405Z", release); err != nil {
		return ""
	}
	return release
}

func (c *Chat) resumeAfterUpgrade(ctx context.Context, release string) {
	started := time.Now()
	cfg := c.sessions.config
	healthy := filepath.Join(filepath.Dir(cfg.path), "stage", "healthy-release")
	// 升级脚本在重启、本机 OneBot 复连、核心存活检查均成功后提交版本标记。
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	timeout := time.After(time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-timeout:
			return
		case <-tick.C:
			if raw, err := os.ReadFile(healthy); err != nil || strings.TrimSpace(string(raw)) != release {
				continue
			}
		}
		break
	}
	// 启动健康检查通过后才恢复未完成的只读任务。升级预约仍要求版本递增。
	c.recoverJobs(ctx, started)
	for _, id := range cfg.jobIDs() {
		if ctx.Err() != nil {
			return
		}
		job, err := cfg.loadJob(id, "")
		if err != nil || job.Status != "等待升级" || job.ResumeAfter == "" || job.ResumeAfter >= release {
			continue
		}
		msg := Incoming{Channel: "qq", UserID: job.Owner}
		allowed := cfg.privateOwner(msg) && c.sessions.authorize(&msg)
		key, _ := msg.chatKey()
		path := filepath.Join(cfg.jobDir(id), "job.json")
		if !allowed || key != job.Key {
			job.Status = "权限已变更"
			_ = saveJSON(path, job)
			continue
		}
		job.Status, job.Created, job.ResumedOn = "等待启动", time.Now(), release
		job.Restartable = cfg.resumableJobs()
		if saveJSON(path, job) != nil {
			continue
		}
		if err := cfg.spawnWorker(id); err != nil {
			job.Status = "启动失败"
			_ = saveJSON(path, job)
		}
	}
}
