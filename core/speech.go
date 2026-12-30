package core

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// 只接受断网 FFmpeg 已经重新编码的单声道 MP3。限制并行数，避免挤占 QQ 进程。
var speechSlot = make(chan struct{}, 1)

func (cfg Config) speechDir() string {
	if cfg.path == "" {
		return ""
	}
	dir := filepath.Join(filepath.Dir(cfg.path), "data", "runtime", "speech")
	for _, name := range []string{"whisper-cli", "ggml-base-q5_1.bin"} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !st.Mode().IsRegular() {
			return ""
		}
	}
	return dir
}

func (m *modelClient) transcribe(ctx context.Context, mp3 string) (string, error) {
	if m.speech == "" || mp3 == "" {
		return "", errors.New("未安装本地转写或没有音轨")
	}
	// 沙箱固定输出 64 kbps，按音频秒数给本机 CPU 留出转写时间。
	seconds := base64.StdEncoding.DecodedLen(len(mp3)) / 8000
	ctx, cancel := context.WithTimeout(ctx, time.Duration(min(480, 100+seconds/3))*time.Second)
	defer cancel()
	select {
	case speechSlot <- struct{}{}:
		defer func() { <-speechSlot }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	cmd := exec.CommandContext(ctx, filepath.Join(m.speech, "whisper-cli"), "-m", "ggml-base-q5_1.bin", "-t", "2", "-ng", "-np", "-nt", "-otxt", "-of", "-", "-l", "auto", "-f", "-")
	cmd.Dir = m.speech
	cmd.Env = []string{"LANG=C.UTF-8", "OMP_NUM_THREADS=2"}
	cmd.Stdin = base64.NewDecoder(base64.StdEncoding, strings.NewReader(mp3))
	b, e := cmd.Output()
	if e != nil {
		return "", e
	}
	text := strings.TrimSpace(string(b))
	if text == "" || text == "[BLANK_AUDIO]" {
		return "", errors.New("未识别出语音")
	}
	return clip(text, 10000), nil
}

// 短路普通问答，引用范围由 expandReferences 校验，转写结果不写入模型历史。
func (m *modelClient) exportSpeech(t *turn) string {
	sources := append([]MediaSource(nil), t.msg.media...)
	if len(t.msg.refs) > 0 {
		expandReferences(t.ctx, t.msg.refs, &sources)
	}
	for _, src := range sources {
		if src == nil {
			continue
		}
		items, err := src(t.ctx)
		if err != nil {
			continue
		}
		for _, a := range items {
			if a.Kind != "record" && a.Kind != "video" && a.Kind != "file" {
				continue
			}
			if a.Kind == "record" {
				if text := strings.TrimSpace(strings.TrimPrefix(a.Transcript, "[语音转文字]")); text != "" {
					return "QQ 转写\n" + clip(text, 10000)
				}
			}
			if m.speech == "" {
				return "QQ 没有返回文字，本机未启用离线转写。"
			}
			b, e := a.data(t.ctx, maxMediaBytes)
			if e != nil || len(b) == 0 || len(b) > maxMediaBytes {
				return "没有取到可读取的语音文件。"
			}
			v, e := previewAV(t.ctx, b, "speech-audio")
			if e != nil || v.Audio == "" {
				return "没有取得音轨。单独音频最长 20 分钟，视频音轨最长 10 分钟。"
			}
			text, e := m.transcribe(t.ctx, v.Audio)
			if e != nil {
				return "这段语音没能转写成功。"
			}
			return "本地自动转写（可能有误）\n" + text
		}
	}
	return "请引用本聊天的一条语音或视频，再发「转文字」。"
}
