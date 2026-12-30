package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type jobTask struct {
	Name, Model string
	Group       int64 `json:",omitempty"`
	Seconds     int
}

// 分隔符只在选项以外生效，允许 [名称||60] 继承原模型。
func splitJobTasks(text string) []string {
	var tasks []string
	for {
		text = strings.TrimSpace(text)
		start := 0
		if strings.HasPrefix(text, "[") {
			if end := strings.IndexByte(text, ']'); end > 0 && strings.Count(text[:end], "|") == 2 {
				start = end + 1
			}
		}
		part, rest, ok := strings.Cut(text[start:], "||")
		tasks = append(tasks, text[:start]+part)
		if !ok {
			return tasks
		}
		text = rest
	}
}

// 不允许用户指定工作目录或命令。仅接受与管理员私聊一致的模型选择。
func (cfg *Config) parseJobTask(text string) (string, jobTask, error) {
	var opt jobTask
	first, rest, ok := strings.Cut(text, "]")
	if !ok || !strings.HasPrefix(first, "[") || !strings.Contains(first, "|") {
		return text, opt, nil
	}
	fields := strings.Split(first[1:], "|")
	invalid := errors.New("子任务格式为 [名称|模型|秒数] 问题，模型可留空，最长 900 秒。")
	if len(fields) != 3 || strings.TrimSpace(rest) == "" {
		return "", opt, invalid
	}
	opt.Name = clip(fields[0], 40)
	opt.Model = strings.TrimSpace(fields[1])
	if opt.Model != "" && !slices.Contains(cfg.SelectableModels, opt.Model) {
		return "", opt, invalid
	}
	if v := strings.TrimSpace(fields[2]); v != "" {
		opt.Seconds, _ = strconv.Atoi(v)
		if opt.Seconds < 1 || opt.Seconds > 900 {
			return "", opt, invalid
		}
	}
	return strings.TrimSpace(rest), opt, nil
}

func (j backgroundJob) option(i int) jobTask {
	if i < len(j.Options) {
		return j.Options[i]
	}
	return jobTask{}
}

func (cfg *Config) resumableJobs() bool {
	backend := cfg.ownerBackend()
	switch backend {
	case "", "deepseek_api", "openai_api", "claude_api":
		return true
	}
	return false
}

// 内核在进程退出、崩溃或重启时释放锁。避免旧 worker 仍活跃时重放请求。
func jobLock(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, "worker.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (c *Chat) recoverJob(id string) bool {
	return c.resumeJob(id, false)
}

func (c *Chat) resumeJob(id string, manual bool) bool {
	cfg := c.sessions.config
	dir := cfg.jobDir(id)
	f, err := jobLock(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	job, err := cfg.loadJob(id, "")
	// 状态在取得锁以后复核，连续发送两个恢复命令也只提交一次。
	if err != nil || !job.Restartable || (job.Status != "运行中" && job.Status != "进程中断" && (manual || job.Status != "等待启动")) {
		return false
	}
	msg := Incoming{Channel: "qq", UserID: job.Owner}
	allowed := cfg.privateOwner(msg) && c.sessions.authorize(&msg)
	key, _ := msg.chatKey()
	switch {
	case !allowed || job.Key != key || !cfg.resumableJobs() || !job.modelsAllowed(cfg):
		job.Status = "权限已变更"
	case jobCancelled(dir):
		job.Status = "已取消"
	case job.Restarts >= 3 || time.Since(job.Created) > 24*time.Hour:
		job.Status = "已中断"
	default:
		job.Restarts++
		job.Status = "等待启动"
		job.Started = time.Time{}
	}
	return saveJSON(filepath.Join(dir, "job.json"), job) == nil && job.Status == "等待启动"
}

func jobCancelled(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "cancel"))
	return !os.IsNotExist(err)
}

func (c *Chat) recoverJobs(ctx context.Context, before time.Time) {
	cfg := c.sessions.config
	for _, id := range cfg.jobIDs() {
		if ctx.Err() != nil {
			return
		}
		if j, e := cfg.loadJob(id, ""); e == nil && j.Created.Before(before) && j.Restartable && (j.Status == "运行中" || j.Status == "进程中断" || j.Status == "等待启动") && c.recoverJob(id) {
			if err := cfg.spawnWorker(id); err != nil {
				cfg.workerInterrupted(id)
			}
		}
	}
}

func (cfg *Config) workerInterrupted(id string) {
	dir := cfg.jobDir(id)
	f, err := jobLock(dir)
	if err != nil {
		return
	}
	defer f.Close()
	j, e := cfg.loadJob(id, "")
	if e == nil && (j.Status == "等待启动" || j.Status == "运行中") {
		j.Status = "进程中断"
		_ = saveJSON(filepath.Join(dir, "job.json"), j)
	}
}
