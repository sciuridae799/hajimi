package core

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"hajimi-go/core/internal/tieba"
)

// 沿用 aiotieba 的 get_posts 与 pack_app_proto_request。请求第一页、时间升序，
// 不传账号字段，不取楼中楼。上游协议与版本见 internal/tieba/page.proto。
func tiebaFirstPost(ctx context.Context, id string) (publicNote, error) {
	tid, err := strconv.ParseInt(id, 10, 64)
	if err != nil || tid <= 0 {
		return publicNote{}, errNoPublicPages
	}
	data, err := proto.Marshal(&tieba.PbPageReqIdl{Data: &tieba.PbPageReqIdl_DataReq{
		Common: &tieba.CommonReq{XClientType: 2, XClientVersion: "12.64.1.1"}, Kz: tid, Pn: 1, Rn: 2,
	}})
	if err != nil {
		return publicNote{}, err
	}
	// aiotieba 的固定分隔符含星号，Go multipart.Writer 不接受。此处只写一个固定字段。
	const boundary = "-*endfield-"
	var body bytes.Buffer
	body.WriteString("--" + boundary + "\r\nContent-Disposition: form-data; name=\"data\"; filename=\"file\"\r\n\r\n")
	body.Write(data)
	body.WriteString("\r\n--" + boundary + "--\r\n")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://tiebac.baidu.com/c/f/pb/page?cmd=302001", &body)
	if err != nil {
		return publicNote{}, err
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.Header.Set("x_bd_data_type", "protobuf")
	req.Header.Set("User-Agent", "Hajimi/1.0 (public page reader)")
	client := http.Client{Timeout: 12 * time.Second, CheckRedirect: noRedirect, Transport: &http.Transport{DialContext: publicDial, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}}
	resp, err := client.Do(req)
	if err != nil {
		return publicNote{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return publicNote{}, errNoPublicPages
	}
	buf, err := io.ReadAll(io.LimitReader(resp.Body, (3<<20)+1))
	if err != nil || len(buf) > 3<<20 {
		return publicNote{}, errNoPublicPages
	}
	return tiebaPostBody(tid, buf)
}

func tiebaPostBody(tid int64, buf []byte) (publicNote, error) {
	var reply tieba.PbPageResIdl
	if proto.Unmarshal(buf, &reply) != nil || reply.GetError().GetErrorno() != 0 {
		return publicNote{}, errNoPublicPages
	}
	thread := reply.GetData().GetThread()
	if thread.GetId() != tid {
		return publicNote{}, errNoPublicPages
	}
	for _, p := range reply.Data.PostList {
		// 一楼缺失时，二楼或热门回帖不代表原帖。
		if p.Floor != 1 || p.Tid != 0 && p.Tid != tid || thread.FirstPostId != 0 && thread.FirstPostId != p.Id {
			continue
		}
		author := thread.GetAuthor()
		n := publicNote{Title: thread.Title, Author: author.GetNameShow()}
		if n.Author == "" {
			n.Author = author.GetName()
		}
		var text strings.Builder
		for _, item := range p.Content {
			if item.Type == 3 {
				for _, src := range []string{item.OriginSrc, item.BigCdnSrc, item.Src} {
					if u, e := pageURL(src); e == nil && hostMatches(u.Hostname(), socialImageHosts["贴吧"]...) {
						n.Images = append(n.Images, src)
						break
					}
				}
			} else {
				text.WriteString(item.Text)
			}
		}
		n.Description = clip(strings.TrimSpace(text.String()), 12000)
		if n.Description != "" || len(n.Images) > 0 {
			return n, nil
		}
	}
	return publicNote{}, errNoPublicPages
}
