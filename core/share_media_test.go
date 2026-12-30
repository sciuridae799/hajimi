package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func classifyShare(t *testing.T, source, question, decision string) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) != 2 || body.Messages[1].Content != question || !strings.Contains(body.Messages[0].Content, decision) {
			t.Error("缺少原问题或候选类型")
		}
		json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"content": fmt.Sprintf(`{"action":"%s"}`, decision)}}}})
	}))
	defer srv.Close()
	m := &modelClient{http: srv.Client(), endpoint: srv.URL, config: ModelConfig{TimeoutSecs: 5}}
	return (&Config{}).shareIntent(&turn{ctx: t.Context(), msg: Incoming{Text: question}}, m, source, question)
}
func TestShareRequestsAndPermissions(t *testing.T) {
	for _, v := range []struct{ source, text, want string }{
		{"douyin", "帮我抽帧", "frames"}, {"bili", "听听说了什么", "audio"},
		{"douyin", "这篇图文说了什么", "body"},
		{"bili", "这个视频讲了什么", "visual"}, {"bili", "不要提取音频", "body"},
		{"xhs", "视频讲了什么", "body"}, {"bili", "看下这个分享", "body"},
	} {
		if got := classifyShare(t, v.source, v.text, v.want); got != v.want {
			t.Errorf("%s -> %s", v.text, got)
		}
	}
	cfg := Config{OwnerQQ: []int64{42}}
	owner := Incoming{Channel: "qq", UserID: 42}
	guest := Incoming{Channel: "qq", UserID: 43}
	group := Incoming{Channel: "qq", IsGroup: true, GroupID: 1, UserID: 42}
	if cfg.canSeePublicPhotos(owner) {
		t.Fatal("默认应关闭图片上传")
	}
	cfg.Features.XHSImages = true
	if !cfg.canReadNoteImages(guest) || !cfg.canReadNoteImages(group) || cfg.canSeePublicPhotos(owner) {
		t.Fatal("授权只针对小红书公开配图")
	}
	cfg.Features.XHSImages = false
	cfg.Features.ExternalImages = true
	if !cfg.canSeePublicPhotos(owner) || cfg.canSeePublicPhotos(guest) || cfg.canSeePublicPhotos(group) {
		t.Fatal("图片上传权限不正确")
	}
	for _, arg := range []string{"xhs 看图 1 https://xhslink.com/a/test", "xhs https://xhslink.com/a/test 看图 1"} {
		req := turn{ctx: t.Context(), msg: guest, cmd: Command{Platform, arg}}
		got, e := cfg.platform(&req, new(modelClient))
		if e != nil || !strings.Contains(got, "未开放") {
			t.Fatalf("%s %v", got, e)
		}
	}
}

func TestSharePhotosAndReadOnlySearch(t *testing.T) {
	path, _ := filepath.Abs("../hajimi.toml")
	cfg := Config{path: path, ChannelBackend: "qq_onebot", OwnerQQ: []int64{7}, AllowedGroups: []int64{42}}
	cfg.Tools = ToolConfig{Enabled: true, OwnerOnly: true, MaxRounds: 2}
	cfg.Features.ExternalImages = true
	q := (&Chat{sessions: &SessionManager{config: &cfg}}).QQ(t.Context())
	msg := Incoming{Channel: "qq", UserID: 7, qq: q, Card: ShareCard{URL: "https://v.douyin.com/sample?token=hidden"},
		lookup: func(context.Context, string, string) object { return nil }}
	if !cfg.canReadDouyinImages(msg) {
		t.Fatal("已授权私聊未能读取公开配图")
	}
	msg.IsGroup, msg.AtBot, msg.GroupID, msg.UserID = true, true, 42, 8
	if !cfg.canReadDouyinImages(msg) || cfg.canSeePublicPhotos(msg) || cfg.allowImageSearch(msg) {
		t.Fatal("公开配图不能放宽其他图片权限")
	}
	msg.proactive = true
	if cfg.canReadDouyinImages(msg) {
		t.Fatal("不能在插话时自动取图")
	}
	msg.proactive, msg.GroupID = false, 43
	if cfg.canReadDouyinImages(msg) {
		t.Fatal("非白名单群不能取图")
	}
	msg.IsGroup, msg.AtBot, msg.GroupID, msg.UserID = false, false, 0, 7
	requests := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		requests <- string(b)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"收到"}}]}`)
	}))
	defer server.Close()
	client := modelClient{http: server.Client(), endpoint: server.URL, deepseek: true, config: ModelConfig{APIKey: "fixture"}}
	req := turn{ctx: t.Context(), msg: msg, extraImages: []string{pictureURI([]byte("\x89PNG\r\n\x1a\nfixture"))}}
	got, err := answerPublicShare(&req, &client, "抖音分享", "这是真的么", "公开文案", "公开文案")
	if err != nil || got != "收到" || len(req.extraImages) > 0 {
		t.Fatal(got, err)
	}
	body := <-requests
	if !strings.Contains(body, "data:image/png;base64,") || !strings.Contains(body, "qq_web_search") ||
		strings.Contains(body, "read_text") || strings.Contains(body, "qq_history") || strings.Contains(body, "token=hidden") {
		t.Fatal("公开分享模型输入、工具权限或链接脱敏异常")
	}
}

func TestShareDiagramAsModelInput(t *testing.T) {
	requests := make(chan string, 1)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		requests <- string(b)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"配图示例"}}]}`)
	}))
	defer stub.Close()
	req := turn{ctx: t.Context(), cmd: Command{Platform, "xhs 帮忙总结 https://xhslink.com/x?sensitive=redacted"}, extraImages: []string{pictureURI([]byte("\x89PNG\r\n\x1a\nsynthetic"))}}
	m := modelClient{http: stub.Client(), endpoint: stub.URL}
	response, e := askPictures(&req, &m, "笔记全文")
	if e != nil {
		t.Fatal(e)
	}
	body := <-requests
	if response != "配图示例" || len(req.extraImages) != 0 || !strings.Contains(body, "data:image/png;base64,") || !strings.Contains(body, "笔记全文") || strings.Contains(body, "sensitive") {
		t.Fatalf("图文请求生成失败 %v", e)
	}
}

func TestPublicDashTrack(t *testing.T) {
	info := object{"timelength": 150000, "dash": object{"video": []any{
		object{"baseUrl": "https://mirror.bilivideo.com/480p", "bandwidth": 150, "id": 32, "codecs": "avc1"},
		object{"baseUrl": "https://mirror.bilivideo.com/360p", "bandwidth": 110, "id": 16, "codecs": "avc1", "backupUrl": []any{"https://other.bilivideo.com/360p", "https://not-bilivideo.com/invalid"}},
		object{"baseUrl": "https://mirror.bilivideo.com/1080p", "bandwidth": 100, "id": 80, "codecs": "avc1"},
	}}}
	candidates, e := biliTrack(info, "video")
	if e != nil || len(candidates) != 2 || !strings.HasSuffix(candidates[0], "/360p") {
		t.Fatal(candidates, e)
	}
	info["is_preview"] = true
	if _, e = biliTrack(info, "video"); e == nil {
		t.Fatal("不应处理试看内容")
	}
}
