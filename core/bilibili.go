package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var biliID = regexp.MustCompile(`(?i)^(BV[A-Za-z0-9]{6,20}|av[0-9]{1,15})$`)
var resultTags = regexp.MustCompile(`<[^>]+>`)

// 未安装上游命令行工具时仅请求公开视频资料。拒绝登录、验证码页和付费媒体。
func biliTarget(ctx context.Context, target string) (string, int, error) {
	page := 1
	fail := errors.New("未取得公开的 B 站资料")
	allowed := func(h string) bool { return hostMatches(h, "bilibili.com", "b23.tv") }
	if u, e := pageURL(target); e == nil {
		if !allowed(u.Hostname()) {
			return "", 0, fail
		}
		if hostMatches(u.Hostname(), "b23.tv") {
			resp, e := publicGet(ctx, target, allowed)
			if e != nil {
				return "", 0, e
			}
			u = resp.Request.URL
			resp.Body.Close()
		}
		if n, e := strconv.Atoi(u.Query().Get("p")); e == nil && n > 0 && n <= 200 {
			page = n
		}
		for _, piece := range strings.Split(u.Path, "/") {
			if biliID.MatchString(piece) {
				target = piece
				break
			}
			if _, e := strconv.ParseUint(piece, 10, 64); e == nil && u.Hostname() == "space.bilibili.com" {
				target = piece
				break
			}
		}
	}
	return target, page, nil
}

func biliPublic(ctx context.Context, sub, target string) (string, error) {
	var err error
	if sub == "video" || sub == "user" || sub == "user-videos" {
		target, _, err = biliTarget(ctx, target)
		if err != nil {
			return "", err
		}
	}
	data, e := biliData(ctx, sub, target)
	if e != nil {
		return "", e
	}
	out := biliText(sub, data)
	if out == "" {
		return "", errors.New("没有读到 B 站资料")
	}
	return out, nil
}
func biliData(ctx context.Context, sub, target string) (object, error) {
	fail := errors.New("没有公开的 B 站资料")
	var path string
	switch sub {
	case "video":
		if !biliID.MatchString(target) {
			return nil, fail
		}
		if strings.EqualFold(target[:2], "av") {
			path = "/x/web-interface/view?aid=" + target[2:]
		} else {
			path = "/x/web-interface/view?bvid=" + target
		}
	case "hot":
		path = "/x/web-interface/popular?pn=1&ps=10"
	case "rank":
		path = "/x/web-interface/ranking/v2?rid=0&type=all"
	case "user", "user-videos":
		if _, e := strconv.ParseUint(target, 10, 64); e != nil {
			return nil, fail
		}
		path = "/x/web-interface/card?mid=" + target
		if sub == "user-videos" {
			path = "/x/space/arc/search?pn=1&ps=10&mid=" + target
		}
	case "search":
		if strings.TrimSpace(target) == "" {
			return nil, fail
		}
		path = "/x/web-interface/search/type?search_type=video&keyword=" + url.QueryEscape(target)
	default:
		return nil, fail
	}
	return biliAPI(ctx, path)
}

func biliAPI(ctx context.Context, path string) (object, error) {
	allowed := func(host string) bool { return host == "api.bilibili.com" }
	resp, e := publicGet(ctx, "https://api.bilibili.com"+path, allowed)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	var body struct {
		Code int
		Data object
	}
	d := json.NewDecoder(io.LimitReader(resp.Body, 3<<20))
	d.UseNumber()
	if d.Decode(&body) != nil || body.Code != 0 || body.Data == nil {
		return nil, errors.New("B 站未提供公开数据")
	}
	return body.Data, nil
}

func biliText(sub string, data object) string {
	var results []string
	var rows []any
	switch sub {
	case "video":
		rows = []any{data}
	case "user":
		c := dict(data["card"])
		if name := field(c, "name"); name != "" {
			return fmt.Sprintf("%s（UID %s）\n%s", name, field(c, "mid"), clip(field(c, "sign"), 400))
		}
	case "user-videos":
		rows, _ = dict(data["list"])["vlist"].([]any)
	case "search":
		rows, _ = data["result"].([]any)
	default:
		rows, _ = data["list"].([]any)
	}
	for _, it := range rows {
		v := dict(it)
		name := field(dict(v["owner"]), "name")
		if name == "" {
			name = field(v, "author")
		}
		title := html.UnescapeString(resultTags.ReplaceAllString(field(v, "title"), ""))
		if title == "" {
			continue
		}
		line := title
		if name != "" {
			line += " · " + name
		}
		if sub == "video" {
			line += "\n" + clip(field(v, "desc"), 3000)
		}
		if id := field(v, "bvid"); biliID.MatchString(id) {
			line += "\nhttps://www.bilibili.com/video/" + id
		}
		results = append(results, line)
		if len(results) >= 10 {
			break
		}
	}
	return strings.Join(results, "\n\n")
}

// 只选公开的标准清晰度 DASH 单轨。画面请求不会附带音轨。
func biliTrack(info object, kind string) ([]string, error) {
	fail := errors.New("公开播放器未提供可用的媒体轨道")
	if info["is_preview"] == true || number(field(info, "is_preview")) != 0 || number(field(info, "timelength")) > 600000 {
		return nil, fail
	}
	items, _ := dict(info["dash"])[kind].([]any)
	var selected []string
	var rate int64
	for _, v := range items {
		track := dict(v)
		if kind == "video" && (number(field(track, "id")) > 32 || !strings.HasPrefix(field(track, "codecs"), "avc1")) {
			continue
		}
		addr := field(track, "baseUrl", "base_url")
		u, e := pageURL(addr)
		if e != nil || u.Scheme != "https" || !hostMatches(u.Hostname(), "bilivideo.com", "bilivideo.cn") {
			continue
		}
		bandwidth := number(field(track, "bandwidth"))
		if bandwidth > 0 && (rate == 0 || bandwidth < rate) {
			rate = bandwidth
			selected = []string{addr}
			alt, _ := track["backupUrl"].([]any)
			if len(alt) == 0 {
				alt, _ = track["backup_url"].([]any)
			}
			for _, v := range alt[:min(2, len(alt))] {
				if backup, ok := v.(string); ok {
					if b, e := pageURL(backup); e == nil && b.Scheme == "https" && hostMatches(b.Hostname(), "bilivideo.com", "bilivideo.cn") {
						selected = append(selected, backup)
					}
				}
			}
		}
	}
	if len(selected) == 0 {
		return nil, fail
	}
	return selected, nil
}

func biliMedia(ctx context.Context, target, sub string) ([]byte, error) {
	id, page, e := biliTarget(ctx, target)
	if e != nil {
		return nil, e
	}
	info, e := biliData(ctx, "video", id)
	if e != nil {
		return nil, e
	}
	if number(field(dict(info["rights"]), "pay", "is_pay")) != 0 || number(field(info, "state")) != 0 {
		return nil, errors.New("该视频未公开或有付费限制")
	}
	cid := number(field(info, "cid"))
	duration := number(field(info, "duration"))
	if pages, ok := info["pages"].([]any); ok {
		if page < 1 || page > len(pages) {
			return nil, errors.New("找不到这一分集")
		}
		selected := dict(pages[page-1])
		cid = number(field(selected, "cid"))
		duration = number(field(selected, "duration"))
	}
	bvid := field(info, "bvid")
	if cid <= 0 || !biliID.MatchString(bvid) || duration <= 0 || duration > 600 {
		return nil, errors.New("只支持时长明确且不超过 10 分钟的公开视频片段")
	}
	kind, limit := "video", 50<<20
	if sub == "audio" {
		kind, limit = "audio", maxMediaBytes
		if strings.Contains(field(info, "tname"), "音乐") || strings.Contains(field(info, "tname_v2"), "音乐") {
			return nil, errors.New("仅支持公开讲解等语音内容")
		}
	}
	// 校验公开播放页与用户指定的视频一致。访问受限、登录和验证页均在此停止。
	canonical := "https://www.bilibili.com/video/" + bvid + "/"
	if page > 1 {
		canonical += "?p=" + strconv.Itoa(page)
	}
	watch, e := publicGet(ctx, canonical, func(h string) bool { return h == "www.bilibili.com" })
	if e != nil {
		return nil, e
	}
	html, e := io.ReadAll(io.LimitReader(watch.Body, 3<<20))
	watch.Body.Close()
	if e != nil || !bytes.Contains(html, []byte("window.__INITIAL_STATE__")) || !bytes.Contains(html, []byte(`"bvid":"`+bvid+`"`)) || !strings.HasPrefix(watch.Request.URL.Path, "/video/"+bvid) {
		return nil, errors.New("没有取得可公开阅读的播放页")
	}
	path := fmt.Sprintf("/x/player/playurl?bvid=%s&cid=%d&qn=16&fnval=16", bvid, cid)
	player, e := biliAPI(ctx, path)
	if e != nil {
		return nil, e
	}
	links, e := biliTrack(player, kind)
	if e != nil {
		return nil, e
	}
	client := &http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{DialContext: publicDial, DisableKeepAlives: true}, CheckRedirect: noRedirect}
	var resp *http.Response
	for _, raw := range links {
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if e != nil {
			continue
		}
		req.Header.Set("Referer", watch.Request.URL.String())
		req.Header.Set("User-Agent", "Hajimi/1.0 (public page reader)")
		resp, e = client.Do(req)
		if e == nil {
			break
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if resp == nil {
		return nil, errors.New("暂时无法连接 B 站的媒体节点")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("B 站媒体节点未提供内容（HTTP %d）", resp.StatusCode)
	}
	if resp.ContentLength > int64(limit) {
		return nil, errors.New("媒体超过本轮大小限制")
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if e != nil || len(data) < 12 || len(data) > limit || string(data[4:8]) != "ftyp" {
		return nil, errors.New("B 站没有返回可解码的公开音视频")
	}
	return data, nil
}

// 直连搜索不可用时，复用已配置的公开搜索。只保留明确的视频地址，
// 不把网页摘要误当成已经读过的视频，也不传入历史或分享链接参数。
func (m *modelClient) searchBili(ctx context.Context, query string) string {
	if query == "" || firstPublicURL(query) != "" {
		return "请在 B 站搜索后填写关键词。"
	}
	hits, err := m.searchWeb(ctx, "site:www.bilibili.com/video/ "+query)
	var lines []string
	seen := map[string]bool{}
	if err == nil {
		for _, h := range hits {
			u, e := pageURL(h.URL)
			if e != nil || !hostMatches(u.Hostname(), "bilibili.com") {
				continue
			}
			path := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(path) != 2 || path[0] != "video" || !biliID.MatchString(path[1]) || seen[path[1]] {
				continue
			}
			seen[path[1]] = true
			lines = append(lines, strings.TrimSuffix(h.Title, "_哔哩哔哩_bilibili")+"\nhttps://www.bilibili.com/video/"+path[1])
		}
	}
	if len(lines) == 0 {
		return "暂时没有查到公开的视频结果。可以打开 B 站搜索页，选好后把链接发给我。\nhttps://search.bilibili.com/all?keyword=" + url.QueryEscape(query)
	}
	return "公开网页检索到的 B 站视频\n" + strings.Join(lines, "\n\n")
}
