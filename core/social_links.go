package core

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// 纯解析器复用 Qfxaile/astrbot_plugin_multi_parser，版本和 MIT 许可见文件头。
// 只通过管道传入公开页面，不传群内容、账号凭据或浏览器状态。
//
//go:embed social_links.py
var socialParser string

type socialLink struct {
	site, kind, id, page string
}

var (
	weiboPost    = regexp.MustCompile(`^/(?:[0-9]+|status|detail)/([0-9A-Za-z]+)$`)
	zhihuQA      = regexp.MustCompile(`^/question/([0-9]+)(?:/answer/([0-9]+))?$`)
	zhihuAnswer  = regexp.MustCompile(`^/(?:answer|tardis/zm/ans)/([0-9]+)$`)
	zhihuArticle = regexp.MustCompile(`^/(?:p|tardis/zm/art)/([0-9]+)$`)
	zhihuPin     = regexp.MustCompile(`^/pin/([0-9]+)$`)
	tiebaPost    = regexp.MustCompile(`^/p/([0-9]+)$`)
	heyboxPost   = regexp.MustCompile(`^/app/bbs/link/([0-9a-z]+)$`)
	heyboxGame   = regexp.MustCompile(`^/app/topic/game/[a-z]+/([0-9a-z]+)$`)
)

// 规范化到确定的帖子地址，去掉分享追踪参数。贴吧分页不改变首帖。
func socialTarget(u *url.URL) socialLink {
	path := strings.TrimRight(u.Path, "/")
	switch strings.ToLower(u.Hostname()) {
	case "weibo.com", "www.weibo.com", "m.weibo.cn":
		if m := weiboPost.FindStringSubmatch(path); m != nil {
			return socialLink{"微博", "status", m[1], "https://m.weibo.cn/statuses/show?id=" + m[1]}
		}
	case "link.zhihu.com":
		if dest, err := pageURL(u.Query().Get("target")); err == nil && !strings.EqualFold(dest.Hostname(), "link.zhihu.com") && hostMatches(dest.Hostname(), "zhihu.com") {
			return socialTarget(dest)
		}
	case "www.zhihu.com", "zhihu.com", "zhuanlan.zhihu.com":
		if m := zhihuAnswer.FindStringSubmatch(path); m != nil {
			return socialLink{"知乎", "answers", m[1], "https://www.zhihu.com/tardis/zm/ans/" + m[1]}
		}
		if m := zhihuQA.FindStringSubmatch(path); m != nil {
			if m[2] != "" {
				return socialLink{"知乎", "answers", m[2], "https://www.zhihu.com" + path}
			}
			return socialLink{"知乎", "questions", m[1], "https://www.zhihu.com" + path}
		}
		if m := zhihuArticle.FindStringSubmatch(path); m != nil {
			return socialLink{"知乎", "articles", m[1], "https://zhuanlan.zhihu.com/p/" + m[1]}
		}
		if m := zhihuPin.FindStringSubmatch(path); m != nil {
			return socialLink{"知乎", "pins", m[1], "https://www.zhihu.com" + path}
		}
	case "tieba.baidu.com", "www.tieba.baidu.com", "c.tieba.baidu.com":
		if m := tiebaPost.FindStringSubmatch(path); m != nil {
			return socialLink{"贴吧", "thread", m[1], "https://tieba.baidu.com" + path}
		}
	case "www.xiaoheihe.cn", "xiaoheihe.cn", "api.xiaoheihe.cn":
		switch path {
		case "/v3/bbs/app/api/share", "/v3/bbs/app/api/web/share":
			path = "/app/bbs/link/" + u.Query().Get("link_id")
		case "/game/share_game_detail":
			path = "/app/topic/game/" + u.Query().Get("game_type") + "/" + u.Query().Get("appid")
		}
		if m := heyboxPost.FindStringSubmatch(path); m != nil {
			return socialLink{"小黑盒", "post", m[1], "https://www.xiaoheihe.cn" + path}
		}
		if m := heyboxGame.FindStringSubmatch(path); m != nil {
			return socialLink{"小黑盒", "game", m[1], "https://www.xiaoheihe.cn" + path}
		}
	}
	return socialLink{}
}

var socialImageHosts = map[string][]string{
	"微博": {"sinaimg.cn", "sinaimg.com"}, "知乎": {"zhimg.com"},
	"贴吧":  {"tiebapic.baidu.com", "imgsa.baidu.com", "bdimg.com", "bdstatic.com"},
	"小黑盒": {"max-c.com", "xiaoheihe.cn", "steamstatic.com"},
}

func (s socialLink) parse(ctx context.Context, input io.Reader) (publicNote, error) {
	var n publicNote
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var question string
	if s.kind == "answers" {
		if m := zhihuQA.FindStringSubmatch(strings.TrimPrefix(s.page, "https://www.zhihu.com")); m != nil {
			question = m[1]
		}
	}
	cmd := exec.CommandContext(ctx, "python3", "-I", "-B", "-c", socialParser, s.kind, s.id, question)
	cmd.Env = []string{"LANG=C.UTF-8"}
	cmd.Stdin = io.LimitReader(input, 6<<20)
	out, err := cmd.Output()
	if err != nil {
		return n, err
	}
	if json.Unmarshal(bytes.TrimSpace(out), &n) != nil || n.Description == "" && n.Title == "" && len(n.Images) == 0 {
		return publicNote{}, errNoPublicPages
	}
	return n, nil
}

func (s socialLink) fetch(ctx context.Context, raw string) (publicNote, error) {
	u, _ := url.Parse(raw)
	resp, e := publicGet(ctx, raw, func(h string) bool { return strings.EqualFold(h, u.Hostname()) })
	if e != nil {
		return publicNote{}, e
	}
	defer resp.Body.Close()
	return s.parse(ctx, resp.Body)
}

func (s socialLink) read(ctx context.Context) (publicNote, error) {
	if s.site == "贴吧" {
		if n, err := tiebaFirstPost(ctx, s.id); err == nil {
			return n, nil
		}
	}
	if s.site == "知乎" {
		// ShareXtract 公开阅读页，先取与目标 ID 匹配的回答或专栏正文。
		if kind := map[string]string{"answers": "ans", "articles": "art"}[s.kind]; kind != "" {
			reader := "https://www.zhihu.com/tardis/zm/" + kind + "/" + s.id
			if n, err := s.fetch(ctx, reader); err == nil || reader == s.page {
				return n, err
			}
		}
		api := "https://www.zhihu.com/api/v4/" + s.kind + "/" + s.id
		if s.kind == "answers" {
			api += "?include=content"
		}
		n, e := s.fetch(ctx, api)
		if e == nil {
			return n, nil
		}
	}
	return s.fetch(ctx, s.page)
}

func (cfg *Config) readSocial(t *turn, site, raw, request string, photos bool) (string, error) {
	u, err := pageURL(raw)
	if err != nil {
		return "", err
	}
	s := socialTarget(u)
	if s.site == "" || s.site != site {
		return "", errNoPublicPages
	}
	var n publicNote
	if t.msg.noteMessage == 0 {
		n, err = s.read(t.ctx)
		if err == nil {
			t.msg.cacheInitial(t.ctx, raw, &n)
		}
	} else if cached, ok := t.msg.liveShare(t.ctx, raw, nil); !ok {
		return "", context.Canceled
	} else if cached != nil {
		n = *cached
	} else {
		n, err = s.read(t.ctx)
		var save *publicNote
		if err == nil {
			save = &n
		}
		if _, ok := t.msg.liveShare(t.ctx, raw, save); !ok {
			return "", context.Canceled
		}
	}
	if t.ctx.Err() != nil {
		return "", context.Canceled
	}
	if err != nil {
		return "", err
	}
	var evidence string
	if photos && cfg.canSeePublicPhotos(t.msg) && (len(n.Images) > 0 || notePhotoNumber.MatchString(request)) {
		loaded := shareImages(t, n.Images, sharePhotoIndices(request), func(host string) bool { return hostMatches(host, socialImageHosts[site]...) })
		evidence = photoEvidence(request, loaded)
	}
	return clip(publicShareHistory(n.describe()), 12000) + evidence, nil
}

func (cfg *Config) socialTask(t *turn, m *modelClient, source, raw, arg string) (string, error) {
	if kind, _ := findShare(raw); kind != source {
		return "请附上" + source + "的公开内容链接。", nil
	}
	request := shareRequest(arg, raw)
	original := shareTextOnly(t, request) || wantsNoteText(request)
	body, err := cfg.readSocial(t, source, raw, request, !original)
	if errors.Is(err, context.Canceled) {
		return "", err
	}
	if err != nil {
		card := t.msg.Card
		if card.URL == raw && (card.Title != "" || card.Description != "") {
			return "未读到" + source + "正文，以下仅为 QQ 分享卡片预览。\n" + clip(publicShareHistory(strings.TrimSpace(card.Title+"\n"+card.Description)), 500), nil
		}
		return "没有取得" + source + "的公开正文，可能需要登录、验证或页面仅支持客户端展示。可以直接发截图或正文。", nil
	}
	if original {
		return body, nil
	}
	return answerPublicShare(t, m, source+"公开内容", request, body, body)
}
