package core

import (
	"bufio"
	"compress/flate"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
)

// 沿用公开播放器的 BV/AV、分 P 和访问策略。评论属于整稿，弹幕只属于指定分 P。
func biliDiscussion(ctx context.Context, op, target string) string {
	if op == "动态" {
		return biliDynamic(ctx, target)
	}
	id, page, err := biliTarget(ctx, target)
	if err != nil || !biliID.MatchString(id) {
		return "请提供 B 站 BV 号、av 号或视频链接。"
	}
	v, err := biliData(ctx, "video", id)
	if err != nil || number(field(v, "state")) != 0 || number(field(dict(v["rights"]), "pay", "is_pay")) != 0 {
		return "没有取得公开视频资料，无法确认对应的评论或弹幕。"
	}
	if op == "评论" {
		aid := number(field(v, "aid"))
		if aid <= 0 {
			return "没有取得视频编号。"
		}
		data, err := biliAPI(ctx, fmt.Sprintf("/x/v2/reply?type=1&oid=%d&sort=2&pn=1&ps=10", aid))
		if err != nil {
			return "B 站没有返回可读评论，可能需要登录或评论区未开放。"
		}
		rows, _ := data["replies"].([]any)
		var lines []string
		for _, r := range rows {
			row := dict(r)
			if text := field(dict(row["content"]), "message"); text != "" {
				lines = append(lines, fmt.Sprintf("%s（赞 %s） %s", field(dict(row["member"]), "uname"), field(row, "like"), clip(text, 180)))
			}
		}
		if len(lines) == 0 {
			return "这次没有读到公开评论。"
		}
		return "《" + field(v, "title") + "》公开热评\n" + strings.Join(lines, "\n")
	}
	cid := number(field(v, "cid"))
	if pages, ok := v["pages"].([]any); ok {
		if page > len(pages) {
			return "没有找到该分 P。"
		}
		cid = number(field(dict(pages[page-1]), "cid"))
	}
	if cid <= 0 {
		return "没有取得分 P 编号。"
	}
	resp, err := publicGet(ctx, fmt.Sprintf("https://comment.bilibili.com/%d.xml", cid), func(h string) bool { return h == "comment.bilibili.com" })
	if err != nil {
		return "B 站暂时没有提供可读弹幕。"
	}
	defer resp.Body.Close()
	lines := biliDanmaku(resp.Body)
	if len(lines) == 0 {
		return "这次没有读到公开弹幕。"
	}
	return fmt.Sprintf("《%s》P%d 弹幕节选\n%s", field(v, "title"), page, strings.Join(lines, "\n"))
}

func biliDanmaku(body io.Reader) []string {
	src := bufio.NewReader(io.LimitReader(body, 3<<20))
	var reader io.Reader = src
	if ch, err := src.Peek(1); err == nil && ch[0] != '<' {
		z := flate.NewReader(src)
		defer z.Close()
		reader = z
	}
	dec := xml.NewDecoder(io.LimitReader(reader, 6<<20))
	var lines []string
	for len(lines) < 20 {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "d" {
			continue
		}
		var item struct {
			P    string `xml:"p,attr"`
			Text string `xml:",chardata"`
		}
		if dec.DecodeElement(&item, &start) != nil {
			break
		}
		s, _, _ := strings.Cut(item.P, ",")
		sec, e := strconv.ParseFloat(s, 64)
		if e == nil && sec >= 0 && strings.TrimSpace(item.Text) != "" {
			lines = append(lines, fmt.Sprintf("%02d:%02d %s", int(sec)/60, int(sec)%60, clip(item.Text, 80)))
		}
	}
	return lines
}

// UID 查空间，动态链接只取指定一条；无法读取时不把投稿列表当作动态。
func biliDynamic(ctx context.Context, target string) string {
	var post bool
	if u, e := pageURL(target); e == nil && hostMatches(u.Hostname(), "bilibili.com") {
		p := strings.Trim(u.Path, "/")
		switch {
		case u.Hostname() == "t.bilibili.com":
			target, post = p, true
		case strings.HasPrefix(p, "opus/"):
			target, post = strings.TrimPrefix(p, "opus/"), true
		case u.Hostname() == "space.bilibili.com":
			target, _, _ = strings.Cut(p, "/")
		}
	}
	if _, e := strconv.ParseUint(target, 10, 64); e != nil || target == "0" {
		return "请提供 UP 主 UID、空间链接或单条动态链接。"
	}
	path := "/x/polymer/web-dynamic/v1/feed/space?host_mid=" + url.QueryEscape(target)
	link := "https://space.bilibili.com/" + target + "/dynamic"
	if post {
		path = "/x/polymer/web-dynamic/v1/detail?id=" + target
		link = "https://t.bilibili.com/" + target
	}
	data, e := biliAPI(ctx, path)
	if e != nil {
		return "B 站暂未开放这次动态读取，可能需要登录。可直接查看\n" + link
	}
	rows, _ := data["items"].([]any)
	if post {
		rows = []any{data["item"]}
	}
	var lines []string
	for _, v := range rows {
		row := dict(v)
		mod := dict(row["modules"])
		author := dict(mod["module_author"])
		if !post && field(author, "mid") != target || post && field(row, "id_str") != target {
			continue
		}
		dyn := dict(mod["module_dynamic"])
		body := field(dict(dyn["desc"]), "text")
		major := dict(dyn["major"])
		for _, k := range []string{"archive", "article", "opus"} {
			card := dict(major[k])
			if title := field(card, "title"); title != "" {
				body = strings.TrimSpace(title + " " + body)
			}
			if body == "" {
				body = field(dict(card["summary"]), "text")
			}
		}
		id := field(row, "id_str")
		if body != "" && id != "" {
			lines = append(lines, field(author, "name")+" "+field(author, "pub_time")+"\n"+clip(body, 240)+"\nhttps://t.bilibili.com/"+id)
		}
		if len(lines) == 5 {
			break
		}
	}
	if len(lines) == 0 {
		return "这次没有读到可展示的动态。\n" + link
	}
	return strings.Join(lines, "\n\n")
}
