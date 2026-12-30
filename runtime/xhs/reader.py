"""GPL-3.0. Hajimi xhsscope public HTML adapter for JoeanAmier/XHS-Downloader."""
import argparse
import json
import os
from pathlib import Path
import sys
import time
from urllib.parse import urlencode, urljoin, urlsplit

from curl_cffi import requests

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from converter import Converter

# Upstream source/module/static.py and Manager.get_headers. Keep certificate checks on.
HEADERS = {
    "accept": "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
    "accept-language": "zh-CN,zh;q=0.9,en;q=0.8,en-GB;q=0.7,en-US;q=0.6",
}
SITES = ("xiaohongshu.com", "rednote.com", "xhslink.com", "xhslink.cn")
HOSTS = {prefix + site for site in SITES for prefix in ("", "www.")}
LIMIT = 6 << 20


# Auto-Claw-CC/xiaohongshu-skills, scripts/xhs/urls.py (make_search_url),
# search.py and types.py (feed and comment field mapping).
# MIT License
#
# Copyright (c) 2026 Auto-Claw-CC
#
# Permission is hereby granted, free of charge, to any person obtaining a copy
# of this software and associated documentation files (the "Software"), to deal
# in the Software without restriction, including without limitation the rights
# to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
# copies of the Software, and to permit persons to whom the Software is
# furnished to do so, subject to the following conditions:
#
# The above copyright notice and this permission notice shall be included in all
# copies or substantial portions of the Software.
#
# THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
# IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
# FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
# AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
# LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
# OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
# SOFTWARE.
def make_search_url(keyword: str) -> str:
    """构建搜索结果页 URL。"""
    params = urlencode({"keyword": keyword, "source": "web_explore_feed"})
    return f"https://www.xiaohongshu.com/search_result?{params}"


def author(user):
    return (user or {}).get("nickname") or (user or {}).get("nickName") or ""


class PublicPageError(ValueError):
    pass


def public_rows(html, command, expected):
    converter = Converter()
    state = converter._convert_object(converter._extract_object(html))
    rows = []
    if command == "search":
        feeds = converter.deep_get(state, ("search", "feeds")) or []
        if isinstance(feeds, dict):
            feeds = feeds.get("value") or feeds.get("_value") or []
        for feed in feeds:
            card = feed.get("noteCard") or {}
            key = feed.get("id") or ""
            title = card.get("displayTitle") or card.get("title")
            if title and key.isascii() and key.isalnum():
                rows.append({"title": title, "author": author(card.get("user")),
                             "url": f"https://www.xiaohongshu.com/explore/{key}"})
    else:
        detail = converter.deep_get(state, ("note", "noteDetailMap", expected))
        if not detail:
            detail = converter.deep_get(state, ("noteData", "data")) or {}
        note = detail.get("note") or detail.get("noteData") or {}
        if note.get("noteId") != expected:
            raise PublicPageError("返回的笔记编号不符")
        comments = detail.get("comments") or []
        if isinstance(comments, dict):
            comments = comments.get("list") or []
        for item in comments:
            if item.get("content") and item.get("noteId", expected) == expected:
                rows.append({"author": author(item.get("userInfo")), "content": item["content"],
                             "likes": str(item["likeCount"]) if item.get("likeCount") is not None else ""})
        # 匿名页有时只含统计。单独返回计数，不能把它当成评论文本。
        if not rows:
            counts = note.get("interactInfo") or {}
            fields = {"评论": "commentCount", "赞": "likedCount", "收藏": "collectedCount", "分享": "shareCount"}
            stats = [f"{label} {counts[k]}" for label, k in fields.items() if str(counts.get(k)).isdigit()]
            if stats:
                return [{"stats": "，".join(stats)}]
    if not rows:
        raise PublicPageError("没有公开搜索结果" if command == "search" else "没有公开评论")
    return rows[:20]


def read_note(url, timeout, retry, delay, command="info"):
    if command == "search":
        if not url:
            raise PublicPageError("需要关键词")
        url = make_search_url(url)
    expected = None
    for _ in range(5):
        u = urlsplit(url)
        if (u.scheme not in ("http", "https") or u.hostname not in HOSTS or
                u.port is not None or u.username is not None):
            raise PublicPageError("不是公开笔记链接")
        path = u.path.rstrip("/")
        if path == "/404":
            raise PublicPageError("当前笔记暂时无法浏览")
        if path.startswith(("/login", "/captcha", "/website-login", "/verification")):
            raise PublicPageError("需要登录或验证")
        if u.hostname.removeprefix("www.") in SITES[:2] and path.startswith(("/explore/", "/discovery/item/", "/user/profile/")):
            expected = expected or path.split("/")[-1]
        url = u._replace(scheme="https", fragment="").geturl()
        site = "rednote.com" if u.hostname.endswith("rednote.com") else "xiaohongshu.com"
        headers = dict(HEADERS, referer=f"https://www.{site}/")
        # No browser state, cookies, proxy or cross-site redirects. A fresh client per URL.
        for attempt in range(min(2, retry) + 1):
            with requests.Session(impersonate="chrome146", trust_env=False) as client:
                with client.stream("GET", url, headers=headers, timeout=min(15, timeout),
                                   verify=True, allow_redirects=False) as resp:
                    if resp.status_code in (502, 503, 504) and attempt < retry:
                        time.sleep(min(1, delay))
                        continue
                    if resp.status_code in (301, 302, 303, 307, 308):
                        url = urljoin(url, resp.headers["location"])
                        break
                    if command == "search" and path != "/search_result":
                        raise PublicPageError("未返回搜索页")
                    if resp.status_code != 200 or (command != "search" and not expected):
                        raise PublicPageError("没有可读的笔记")
                    buf = bytearray()
                    for chunk in resp.iter_content():
                        if len(buf) + len(chunk) > LIMIT:
                            raise PublicPageError("页面过大")
                        buf.extend(chunk)
                    html = buf.decode("utf-8")
                    if command != "info":
                        return public_rows(html, command, expected)
                    try:
                        note = Converter().run(html)
                    except (ValueError, TypeError, KeyError, IndexError):
                        note = {}
                    if not note or note.get("noteId") != expected or not any(
                            note.get(k) for k in ("desc", "imageList", "video")):
                        # Only the local Go reader can request the original public page.
                        # Never fetch again or follow an alternate URL on a blocked page.
                        if os.environ.get("HAJIMI_XHS_FALLBACK") == "1" and expected:
                            return {"noteId": expected, "fallbackHTML": html}
                    if not expected or note.get("noteId") != expected:
                        raise PublicPageError("返回的笔记编号不符")
                    return note
    raise PublicPageError("未能解析分享链接")


def main():
    p = argparse.ArgumentParser()
    p.add_argument("command", choices=["info", "search", "comments"])
    p.add_argument("--cookie", choices=[""], default="")
    p.add_argument("--timeout", type=int, default=15)
    p.add_argument("--retry", type=int, default=2)
    p.add_argument("--delay", type=float, default=0.5)
    p.add_argument("--json", action="store_true")
    p.add_argument("url")
    args = p.parse_args()
    note = read_note(sys.stdin.read(2048).strip() if args.url == "-" else args.url,
                     args.timeout, args.retry, args.delay, args.command)
    if args.command != "info":
        if args.json:
            print(json.dumps(note, ensure_ascii=False, separators=(",", ":")))
        else:
            for row in note:
                print("  ".join(row.values()))
        return
    if args.json and args.url == "-" and note.get("fallbackHTML") and os.environ.get("HAJIMI_XHS_FALLBACK") == "1":
        print(json.dumps(note, ensure_ascii=False, separators=(",", ":")))
        return
    user = note.get("user") or {}
    summary = {"noteId": note["noteId"], "title": note.get("title") or "",
               "desc": note.get("desc") or "", "author": author(user)}
    if not args.json:
        print("\n".join(s for s in (summary["title"], summary["author"], summary["desc"]) if s))
        return
    # Keep CDN URLs out of the plain text returned to QQ and the model.
    images = []
    for image in (note.get("imageList") or [])[:50]:
        url = image.get("urlDefault") or image.get("url") or image.get("urlPre")
        if not url:
            url = next((item["url"] for item in image.get("infoList") or [] if item.get("url")), "")
        if url:
            images.append({"url": url})
    stream = ((note.get("video") or {}).get("media") or {}).get("stream") or {}
    summary["videoURL"] = next((v["masterUrl"] for c in ("h264","h265","av1")
                                for v in stream.get(c) or [] if v.get("masterUrl")), "")
    summary["imageList"] = images
    print(json.dumps(summary, ensure_ascii=False, separators=(",", ":")))


if __name__ == "__main__":
    try:
        main()
    except PublicPageError as error:
        print("公开页面读取失败", str(error), file=sys.stderr)
        sys.exit(1)
    except Exception as error:
        print("公开笔记读取失败", type(error).__name__, file=sys.stderr)
        sys.exit(1)
