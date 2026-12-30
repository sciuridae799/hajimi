package core

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestQQPictureSearchScope(t *testing.T) {
	cfg := Config{ChannelBackend: "qq_onebot", AllowedGroups: []int64{42}, OwnerQQ: []int64{7},
		Tools: ToolConfig{Enabled: true, OwnerOnly: true}, Features: FeatureConfig{ExternalImages: true, ImageSearchAll: true}}
	q := (&Chat{sessions: &SessionManager{config: &cfg}}).QQ(t.Context())
	m := Incoming{Channel: "qq", UserID: 8, Text: "帮我找张西湖风景图片", qq: q, lookup: func(context.Context, string, string) object {
		t.Fatal("不应调用 QQ")
		return nil
	}}
	s := qqReadScope{ctx: t.Context(), msg: m, remaining: 5}
	if !s.canSearchImages() {
		t.Fatal("已授权的私聊找图应可用")
	}
	m.IsGroup, m.AtBot, m.GroupID = true, true, 42
	s.msg = m
	if !s.canSearchImages() {
		t.Fatal("白名单群 @ 找图应可用")
	}
	s.shared = true
	if s.canSearchImages() {
		t.Fatal("分享正文、附件不得提供搜图授权")
	}
	s.shared = false
	s.msg.Text = "西湖下雪的时候长啥样，让我瞅瞅呗"
	if !s.canSearchImages() {
		t.Fatal("模型应当看到找图工具")
	}
	if got := s.read("qq_image_search", []byte(`{"query":"西湖","request":"帮我找一张西湖的照片"}`)); !strings.HasPrefix(got, "只可使用") || s.remaining != 5 {
		t.Fatal("伪造请求", got)
	}
	s.msg = m
	q.rememberName("user", 8, "西湖")
	s.msg.contextText = "上轮的话"
	for _, query := range []string{"西湖", "https://example.com", "上轮的话"} {
		s.searchImages(query, m.Text)
	}
	if s.remaining != 5 {
		t.Fatal("名字、网址、历史内容不得外传")
	}
	for _, change := range []func(*Incoming){
		func(m *Incoming) { m.AtBot = false },
		func(m *Incoming) { m.proactive = true },
		func(m *Incoming) { m.GroupID = 43 },
		func(m *Incoming) { m.refs = []referenceSource{{}} },
		func(m *Incoming) { m.media = []MediaSource{nil} },
		func(m *Incoming) { m.Text = "" },
		func(m *Incoming) { m.Text = "不要发风景图" },
		func(m *Incoming) { m.Text = "帮我发一张群文件里的风景图" },
		func(m *Incoming) { m.Text = "给我生成一张风景图" },
	} {
		s.msg = m
		change(&s.msg)
		if s.canSearchImages() || s.searchImages("风景", m.Text) != "工具或路径未授权" {
			t.Fatal("应拒绝", s.msg.Text)
		}
	}
	s.msg = m
	cfg.Features.ExternalImages = false
	if s.canSearchImages() {
		t.Fatal("关闭图片外传后仍可用")
	}
}

func TestQQPictureSearchThumbnail(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	var calls int
	client := &http.Client{CheckRedirect: noRedirect, Transport: searchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body io.Reader
		switch r.URL.String() {
		case "https://image.so.com/j?q=%E8%A5%BF%E6%B9%96&sn=0&pn=15":
			body = strings.NewReader(`{"list":[
				{"title":"西湖","thumb":"https://p0.ssl.qhimgs1.com.evil.test/a.jpg"},
				{"title":"其他","thumb":"https://p1.ssl.qhimgs1.com/other.jpg"},
				{"title":"西湖","thumb":"https://p1.ssl.qhimgs1.com/broken.jpg"},
				{"title":"西湖风景","thumb":"https://p0.ssl.qhimgs1.com/photo.png","img":"http://127.0.0.1/"}
			]}`)
		case "https://p1.ssl.qhimgs1.com/broken.jpg":
			body = strings.NewReader("not an image")
		case "https://p0.ssl.qhimgs1.com/photo.png":
			body = bytes.NewReader(data.Bytes())
		default:
			t.Fatal("不应请求", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
	})}
	uri, failure := searchPublicPicture(t.Context(), client, "西湖")
	if calls != 3 || failure != "" || uri != pictureURI(data.Bytes()) {
		t.Fatal(calls, failure, len(uri))
	}
}
