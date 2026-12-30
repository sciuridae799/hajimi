package core

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPublicShares(t *testing.T) {
	for _, v := range []struct{ in, kind string }{
		{"看一下 http://xhslink.com/a/abc ，复制后打开小红书", "xhs"},
		{"https://www.xiaohongshu.com/explore/abc?xsec_token=demo&amp;source=pc", "xhs"},
		{`https:\/\/www.rednote.com\/explore\/123`, "xhs"},
		{"请总结 https://b23.tv/abc", "bili"}, {"https://x.com/a/status/123", "x"},
		{"https://v.douyin.com/abc", "douyin"}, {"https://go.dev/", "page"},
		{"http://127.0.0.1/", ""}, {"http://169.254.169.254/", ""}, {"https://xhslink.cn.example.org/test 是不是小红书", ""},
	} {
		if got := detectShare(v.in); got != v.kind {
			t.Errorf("%s -> %q", v.in, got)
		}
	}
	if _, ok := ParseIncoming(Incoming{Text: "https://xhslink.cn/a/abc", IsGroup: true}); ok {
		t.Fatal("未提及不应触发访问")
	}
	page := `<html><meta name="description" content="网站占位"><script>window.__INITIAL_STATE__={"unused":undefined,"note":{"noteDetailMap":{"abc":{"note":{"title":"验证码的用处","desc":"确实写了:undefined","user":{"nickname":"小海"},"imageList":[{"urlDefault":"http://img.xhscdn.com/1.jpg"},{"urlDefault":"https://example.org/tracker"},{"infoList":[{"url":"//img.xhscdn.com/2.jpg"}]}]}}}}}</script></html>`
	note, e := parsePublicNote(strings.NewReader(page), "abc")
	if e != nil || note.Description != "确实写了:undefined" || note.Author != "小海" || !slices.Equal(note.Images, []string{"https://img.xhscdn.com/1.jpg", "https://img.xhscdn.com/2.jpg"}) {
		t.Fatalf("笔记读取错误 %+v %v", note, e)
	}
	if _, e = parsePublicNote(strings.NewReader(`<title>安全验证</title><meta name="description" content="请继续">`), "abc"); e == nil {
		t.Fatal("验证页不能当正文")
	}
	if idx, e := orderedIndices("1,3-5，3 6-10"); e != nil || idx != "1,3,4,5,6,7" {
		t.Fatal(idx, e)
	}
	if result := biliText("search", object{"result": []any{object{"title": "<em>春天</em> &amp; 花", "author": "测试", "bvid": "BV1234567"}}}); !strings.Contains(result, "春天 & 花 · 测试") {
		t.Fatal(result)
	}
	resp := &http.Response{Body: io.NopCloser(strings.NewReader("<script>secret</script><p>上</p><p>下</p>")), Header: http.Header{"Content-Type": {"text/html"}}}
	text, e := pageText(resp, 1000, false)
	if e != nil || text != "上\n下" || !strings.HasSuffix(webRange(text, "2-2"), "2  下") {
		t.Fatal(text, e)
	}
}

func TestQuotedMedia(t *testing.T) {
	ctx := t.Context()
	payload := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfixture"))
	src := referenceSource{group: 42, user: 1, refs: []object{{"type": "reply", "data": object{"id": "7"}}}}
	src.lookup = func(ctx context.Context, kind, id string) object {
		if kind == "reply" {
			return object{"group_id": 42, "message": []any{object{"type": "xml", "data": object{"data": `<msg serviceID="35" action="viewMultiMsg" m_fileName="nested" m_resid=""><title>卡片预览</title></msg>`}}}}
		}
		if id != "nested" {
			t.Error("错误的转发编号")
			return nil
		}
		return object{"messages": []any{object{"sender": object{"nickname": "甲"}, "message": []any{object{"type": "image", "data": object{"file": "base64://" + payload}}, object{"type": "record", "data": object{"transcript": "晴天"}}}}}}
	}
	var media []MediaSource
	text := expandReferences(ctx, []referenceSource{src}, &media)
	if !strings.Contains(text, "甲") || len(media) != 1 {
		t.Fatal(text)
	}
	parts, e := new(modelClient).input(ctx, text, media, "transcript")
	if e != nil {
		t.Fatal(e)
	}
	blocks := parts.([]object)
	if len(blocks) != 3 || blocks[1]["type"] != "image_url" || blocks[2]["text"] != "语音转写：晴天" {
		t.Fatal(blocks)
	}
	src.group = 43
	media = nil
	if got := expandReferences(ctx, []referenceSource{src}, &media); len(media) != 0 || strings.Contains(got, "甲") {
		t.Fatal("不同群的引用泄漏")
	}
}

func TestPlatformPermissions(t *testing.T) {
	path, _ := filepath.Abs("../hajimi.toml")
	cfg := Config{path: path, OwnerQQ: []int64{1}}
	task := turn{ctx: t.Context(), msg: Incoming{UserID: 1, Channel: "qq"}}
	for _, name := range []string{"小红书 看图 1 https://xhslink.com/abc", "搜图", "绘图 test"} {
		task.cmd = Command{Platform, name}
		reply, e := cfg.platform(&task, new(modelClient))
		if e != nil || !strings.Contains(reply, "开放") {
			t.Fatalf("%q %v", reply, e)
		}
	}
	repo := t.TempDir()
	for name, body := range map[string]string{"guide.md": "第一行\n第二行\n第三行\n", ".gitignore": "internal.txt\n", "internal.txt": "忽略文件"} {
		if e := os.WriteFile(filepath.Join(repo, name), []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "guide.md", ".gitignore"}, {"-c", "user.name=Test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-q", "-m", "sample"}} {
		if e := exec.Command("git", append([]string{"-C", repo}, args...)...).Run(); e != nil {
			t.Fatal(e)
		}
	}
	cfg.Repositories = []RepoConfig{{ID: "manual", Path: repo, GroupNames: []string{"读书会"}}}
	task.msg = Incoming{Channel: "qq", IsGroup: true, GroupID: 42, groupName: "本地读书会"}
	task.cmd = Command{Platform, "仓库 manual 读取 guide.md 2-2"}
	reply, e := cfg.platform(&task, new(modelClient))
	if e != nil || !strings.Contains(reply, "第二行") || strings.Contains(reply, "第一行") {
		t.Fatalf("%q %v", reply, e)
	}
	task.cmd.Argument = "仓库 manual 读取 internal.txt"
	reply, _ = cfg.platform(&task, new(modelClient))
	if strings.Contains(reply, "忽略文件") {
		t.Fatal(reply)
	}
	task.msg.groupName = "其他群"
	reply, _ = cfg.platform(&task, new(modelClient))
	if !strings.Contains(reply, "没有可访问") {
		t.Fatal(reply)
	}
}

func TestPublicScopeCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XHS_COOKIE", "must-not-transfer")
	t.Setenv("DEEPSEEK_API_KEY", "must-not-transfer")
	bin := filepath.Join(home, ".local/bin")
	if e := os.MkdirAll(bin, 0700); e != nil {
		t.Fatal(e)
	}
	fixture := `#!/usr/bin/env python3
import sys, os
assert os.environ["HOME"].startswith("/tmp/hajimi-media/turn-mon3tr-")
assert not os.environ.get("DEEPSEEK_API_KEY")
assert not os.environ.get("XHS_COOKIE")
assert sys.argv[1:4]==["info","--cookie",""]
assert sys.argv[-1]=="https://xhslink.com/a/mock"
print("示例笔记正文")
`
	if e := os.WriteFile(filepath.Join(bin, "xhs"), []byte(fixture), 0700); e != nil {
		t.Fatal(e)
	}
	path, _ := filepath.Abs("../hajimi.toml")
	cfg := Config{path: path}
	dir, e := workspace()
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	result, e := cfg.scope(t.Context(), dir, "xhsscope", "--media-dir", dir, "info", "https://xhslink.com/a/mock")
	if e != nil || result != "示例笔记正文" {
		t.Fatal(result, e)
	}
}

func TestXHSMobileNote(t *testing.T) {
	page := `<meta property="og:description" content="卡片摘要"><script>window.__INITIAL_STATE__={"other":new Map([]),"extra":new Set([]),"noteData":{"data":{"noteData":{"noteId":"abc","desc":"完整正文，保留 new Map([]) 和 undefined","user":{"nickName":"示例"}}}}}</script>`
	n, err := parsePublicNote(strings.NewReader(page), "abc")
	if err != nil || n.Author != "示例" || n.Description != "完整正文，保留 new Map([]) 和 undefined" {
		t.Fatal(n, err)
	}
	if n, _ := parsePublicNote(strings.NewReader(page), "other"); n.Author != "" || strings.Contains(n.Description, "完整正文") {
		t.Fatal("错用了另一条笔记")
	}
}

func TestQuotedQQVoiceWithOriginalURL(t *testing.T) {
	src := referenceSource{user: 7, refs: []object{{"type": "reply", "data": object{"id": "-31"}}}}
	src.lookup = func(ctx context.Context, kind, ref string) object {
		switch kind {
		case "reply":
			return object{"user_id": 7, "message": []any{object{"type": "record", "data": object{"file": "voice.amr", "file_id": "fallback", "url": "https://example.qq.com/voice.amr"}}}}
		case "fetch_ptt_text":
			return nil
		case "get_record":
			if !strings.Contains(ref, `"file":"voice.amr"`) || !strings.Contains(ref, `"out_format":"mp3"`) {
				t.Error(ref)
			}
			return object{"ok": true, "result": object{"base64": "SUQz"}}
		}
		return nil
	}
	var sources []MediaSource
	expandReferences(t.Context(), []referenceSource{src}, &sources)
	if len(sources) != 1 {
		t.Fatal("未取得引用语音")
	}
	data, err := sources[0](t.Context())
	if err != nil || len(data) != 1 || data[0].Base64 != "SUQz" {
		t.Fatal("有原始链接时未取转码音频")
	}
}
