package core

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// 仅拦截明确拒绝、私有来源和其他图片操作，不靠正向词表判断找图意图。
var excludePictureRequest = regexp.MustCompile(`(?i)(?:(?:不要|不用|不准|别|禁止|无需).{0,10}|不想[^，。！？,!?\n]{0,10})(?:搜|查|找|发|给|看|联网|外传|图|照)|生成.{0,8}(?:图|照|画)|画一|画张|绘制|聊天记录|群成员|群友|我的头像|你的头像|以图搜图`)

func (s *qqReadScope) canSearchImages() bool {
	m := s.msg
	// 只有支持网页预查的模型能在预查阶段选中 platform。其他模型沿用独立的搜图授权和原话校验。
	if s.noSearch || (s.textOnly && (s.client == nil || s.client.deepseek)) || s.shared || m.qq == nil || m.lookup == nil || m.jobGroup != nil || m.Card.URL != "" || len(m.media) != 0 || len(m.refs) != 0 ||
		s.privateRead || strings.TrimSpace(m.Text) == "" || privateSearchContent.MatchString(m.Text) || excludePictureRequest.MatchString(m.Text) {
		return false
	}
	cfg := m.qq.cfg.Live()
	return cfg.Tools.Enabled && cfg.allowImageSearch(m) && m.qq.chat.sessions.authorize(&m)
}

func (s *qqReadScope) searchImages(query, request string) string {
	const denied = "工具或路径未授权"
	if s.remaining <= 0 || s.ctx == nil || s.ctx.Err() != nil || !s.canSearchImages() {
		return denied
	}
	if len(s.imageResults) > 0 {
		return "本轮已有一张图片待发送，无需重复搜图。"
	}
	query = strings.TrimSpace(query)
	request = strings.TrimSpace(request)
	if request == "" || !strings.Contains(s.msg.Text, request) {
		return "只可使用本轮对方要求收到图片的原话。没有这种请求时不要搜图。"
	}
	if !s.publicTopic(query) {
		return "只查本轮想看的公开主题，换成简短关键词，不传账号、链接或聊天资料。"
	}
	s.remaining--
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{DialContext: publicDial, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}, CheckRedirect: noRedirect}
	uri, failure := searchPublicPicture(ctx, client, query)
	if uri == "" {
		return failure
	}
	if ctx.Err() != nil || !s.canSearchImages() || !s.publicTopic(query) {
		return denied
	}
	s.imageResults = []string{uri}
	return "已找到一张公开图片，程序会随本轮回复发送。无需重复发图、解释操作或猜测画面。"
}

// 只读取搜索服务自己的 HTTPS 缩略图。绝不跟随重定向、第三方原图和来源页面。
var publicPictureThumbnail = regexp.MustCompile(`^https://p[0-9]+\.ssl\.qhimgs1?\.com/(?:[a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]+\.(?:jpg|jpeg|png|gif)$`)

func searchPublicPicture(ctx context.Context, client *http.Client, query string) (uri, failure string) {
	get := func(raw string, limit int64) []byte {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return nil
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil || int64(len(data)) > limit {
			return nil
		}
		return data
	}
	var hits struct {
		Sens, Pornn int
		List        []struct{ Title, Thumb string }
	}
	data := get("https://image.so.com/j?q="+url.QueryEscape(query)+"&sn=0&pn=15", 512<<10)
	if json.Unmarshal(data, &hits) != nil {
		return "", "图片搜索服务暂时不可用，可以稍后重试。"
	}
	if hits.Sens != 0 || hits.Pornn != 0 || len(hits.List) == 0 {
		return "", "没有找到可用的公开图片，可以换个主题。"
	}
	var match, other []string
	for _, item := range hits.List {
		if !publicPictureThumbnail.MatchString(item.Thumb) {
			continue
		}
		if strings.Contains(strings.ToLower(item.Title), strings.ToLower(query)) {
			match = append(match, item.Thumb)
		} else {
			other = append(other, item.Thumb)
		}
	}
	for i, raw := range append(match, other...) {
		if i >= 3 || ctx.Err() != nil {
			break
		}
		img := get(raw, 5<<20)
		meta, _, err := image.DecodeConfig(bytes.NewReader(img))
		if err != nil || meta.Width <= 0 || meta.Height <= 0 || int64(meta.Width)*int64(meta.Height) > 4<<20 {
			continue
		}
		if _, _, err := image.Decode(bytes.NewReader(img)); err == nil {
			if result := pictureURI(img); result != "" {
				return result, ""
			}
		}
	}
	return "", "搜到了结果，但没能取得可发送的图片，可以换个关键词。"
}
