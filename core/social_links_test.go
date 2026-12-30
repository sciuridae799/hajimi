package core

import (
	"context"
	"strings"
	"testing"
)

func TestSocialLinksReplay(t *testing.T) {
	for _, v := range []struct{ site, raw, data, body, image string }{
		{"微博", "https://weibo.com/123/AbC1?share=abc", `{"data":{"bid":"AbC1","user":{"screen_name":"作者"},"text":"<p>文本</p>","pics":[{"large":{"url":"//wx1.sinaimg.cn/img.jpg"}}],"retweeted_status":{"user":{"screen_name":"小明"},"text":"转发"}}}`, "文本\n转发自 @小明\n转发", "https://wx1.sinaimg.cn/img.jpg"},
		{"知乎", "https://www.zhihu.com/question/123/answer/456", `<script id="js-initialData">{"initialState":{"entities":{"answers":{"456":{"content":"<p>答案</p>"},"457":{"content":"广告"}}}}}</script>`, "答案", ""},
		{"知乎", "https://zhuanlan.zhihu.com/p/123", `{"id":123,"content":"<p>文章</p>"}`, "文章", ""},
		{"贴吧", "https://tieba.baidu.com/p/123?pn=2", `<div class="l_post"><div class="d_post_content">首帖<img src="//tiebapic.baidu.com/img.jpg"></div></div><div class="l_post"><div class="d_post_content">二楼</div></div>`, "首帖", "https://tiebapic.baidu.com/img.jpg"},
		{"小黑盒", "https://api.xiaoheihe.cn/v3/bbs/app/api/web/share?link_id=abc123", `<script id="__NUXT_DATA__">[{"link_id":1,"text":2},"abc123","[{\"text\":\"<b>帖子</b>\"}]"]</script>`, "帖子", ""},
		{"小黑盒", "https://www.xiaoheihe.cn/app/topic/game/pc/730", `<script id="__NUXT_DATA__">[{"appid":"730","name":"游戏","description":"介绍"}]</script>`, "介绍", ""},
	} {
		site, raw := findShare("看看" + v.raw + "。")
		if site != v.site || raw != v.raw {
			t.Errorf("%s route %q %q", v.raw, site, raw)
			continue
		}
		u, _ := pageURL(raw)
		s := socialTarget(u)
		n, err := s.parse(context.Background(), strings.NewReader(v.data))
		if err != nil || n.Description != v.body || strings.Join(n.Images, ",") != v.image || strings.Contains(s.page, "share=") {
			t.Errorf("%s got %+v, %v", v.raw, n, err)
		}
	}
	for _, raw := range []string{"https://link.zhihu.com/?target=http://127.0.0.1/", "https://weibo.com.evil.test/123/AbC1", "https://tieba.baidu.com:666/p/123"} {
		if site, _ := findShare(raw); site != "" {
			t.Errorf("unexpected %s for %s", site, raw)
		}
	}
}
