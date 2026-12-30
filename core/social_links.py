"""微博、知乎、贴吧、小黑盒的离线正文和图片解析。网络只由 Go 端访问。"""
# Adapted from https://github.com/Qfxaile/astrbot_plugin_multi_parser/tree/f951b5116fde0b4fbe2e67135729337e730add74/platforms
# Reused tieba/thread, xiaoheihe/{game,post,common}, zhihu/resolver and weibo/post.
# The original network, login, signing and AstrBot runtime are not loaded.
# MIT License

# Copyright (c) 2026 Qfxaile

# Permission is hereby granted, free of charge, to any person obtaining a copy
# of this software and associated documentation files (the "Software"), to deal
# in the Software without restriction, including without limitation the rights
# to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
# copies of the Software, and to permit persons to whom the Software is
# furnished to do so, subject to the following conditions:

# The above copyright notice and this permission notice shall be included in all
# copies or substantial portions of the Software.

# THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
# IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
# FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
# AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
# LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
# OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
# SOFTWARE.

from __future__ import annotations

import html
import json
import re
import sys
from html.parser import HTMLParser
from typing import NamedTuple
from urllib.parse import urljoin, urlsplit, urlunsplit


class OrderedContent(NamedTuple):
    kind: str
    value: str


class _TiebaPageParser(HTMLParser):
    """提取贴吧页面中的标题、首帖作者和有序正文。"""

    BLOCK_TAGS = {"blockquote", "div", "li", "p", "pre", "section"}

    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.title = ""
        self.author = ""
        self.contents: list[OrderedContent] = []
        self.found_post = False
        self.found_content = False
        self._in_title = False
        self._title_parts: list[str] = []
        self._in_author = False
        self._author_tag = ""
        self._author_parts: list[str] = []
        self._post_depth = 0
        self._content_depth = 0
        self._ignored_depth = 0
        self._text_parts: list[str] = []

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]):
        attributes = {key: value or "" for key, value in attrs}
        classes = set(attributes.get("class", "").split())
        if not self.title and tag in {"h1", "h3"} and "core_title_txt" in classes:
            self._in_title = True
            self.title = self._clean_text(attributes.get("title", ""))
        if not self.found_post and tag == "div" and "l_post" in classes:
            self.found_post = True
            self._post_depth = 1
            self.author = self._author_from_data_field(attributes.get("data-field", ""))
            return
        if not self._post_depth:
            return
        if tag == "div":
            self._post_depth += 1
        if not self.author and "p_author_name" in classes:
            self._in_author = True
            self._author_tag = tag
        if not self.found_content and "d_post_content" in classes:
            self.found_content = True
            self._content_depth = 1
            return
        if not self._content_depth:
            return
        if tag == "div":
            self._content_depth += 1
        if tag in {"script", "style", "noscript"}:
            self._ignored_depth += 1
            return
        if self._ignored_depth:
            return
        if tag in self.BLOCK_TAGS or tag == "br":
            self._flush_text()
        if tag == "img":
            self._flush_text()
            image_url = self._normalize_url(
                attributes.get("data-original")
                or attributes.get("data-src")
                or attributes.get("data-url")
                or attributes.get("src")
            )
            if image_url:
                self.contents.append(OrderedContent(kind="image", value=image_url))

    def handle_endtag(self, tag: str):
        if self._in_title and tag in {"h1", "h3"}:
            if not self.title:
                self.title = self._clean_text(" ".join(self._title_parts))
            self._title_parts.clear()
            self._in_title = False
        if self._in_author and tag == self._author_tag:
            self.author = self._clean_text(" ".join(self._author_parts))
            self._author_parts.clear()
            self._in_author = False
            self._author_tag = ""
        if not self._post_depth:
            return
        if self._content_depth:
            if tag in {"script", "style", "noscript"} and self._ignored_depth:
                self._ignored_depth -= 1
            elif not self._ignored_depth and tag in self.BLOCK_TAGS:
                self._flush_text()
            if tag == "div":
                self._content_depth -= 1
                if not self._content_depth:
                    self._flush_text()
        if tag == "div":
            self._post_depth -= 1

    def handle_data(self, data: str):
        if self._in_title and not self.title and (text := data.strip()):
            self._title_parts.append(text)
        if self._in_author and (text := data.strip()):
            self._author_parts.append(text)
        if self._content_depth and not self._ignored_depth and (text := data.strip()):
            self._text_parts.append(text)

    def close(self):
        super().close()
        self._flush_text()

    def _flush_text(self):
        text = self._clean_text(" ".join(self._text_parts))
        self._text_parts.clear()
        if text:
            self.contents.append(OrderedContent(kind="text", value=text))

    @staticmethod
    def _normalize_url(value: str) -> str:
        candidate = value.strip()
        if not candidate:
            return ""
        if candidate.startswith("//"):
            return f"https:{candidate}"
        if candidate.startswith("/"):
            return urljoin("https://tieba.baidu.com", candidate)
        if candidate.startswith(("http://", "https://")):
            return candidate
        return ""

    @staticmethod
    def _author_from_data_field(value: str) -> str:
        try:
            payload = json.loads(value)
        except (json.JSONDecodeError, TypeError):
            return ""
        author = payload.get("author") if isinstance(payload, dict) else None
        if not isinstance(author, dict):
            return ""
        for key in ("user_name", "user_nickname", "name_show"):
            if author_name := _TiebaPageParser._clean_text(str(author.get(key) or "")):
                return author_name
        return ""

    @staticmethod
    def _clean_text(value: str) -> str:
        return re.sub(r"\s+", " ", value).strip()


def clean_text(text: str) -> str:
    """清理小黑盒内容中的实体和冗余空白。"""
    value = html.unescape(text.replace("\xa0", " "))
    value = re.sub(r"[ \t\r\f\v]+", " ", value)
    value = re.sub(r"\n{3,}", "\n\n", value)
    return value.strip()


def normalize_media_url(value: object) -> str:
    """规范化小黑盒媒体地址并过滤非 HTTP(S) 候选。"""
    if not isinstance(value, str) or not value:
        return ""
    normalized = html.unescape(value).strip()
    if normalized.startswith("//"):
        normalized = f"https:{normalized}"
    return normalized if normalized.startswith(("http://", "https://")) else ""


def normalize_image_url(value: object) -> str:
    """规范化小黑盒图片地址并统一等价的图片域名。"""
    normalized = normalize_media_url(value)
    if not normalized:
        return ""
    try:
        parsed = urlsplit(normalized)
    except ValueError:
        return normalized
    hostname = (parsed.hostname or "").lower()
    if hostname == "imgheybox1.max-c.com":
        parsed = parsed._replace(netloc="imgheybox.max-c.com")
    return urlunsplit(parsed)


class PostHTMLParser(HTMLParser):
    """按帖子正文片段的可见顺序提取文本和图片候选。"""

    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.contents: list[OrderedContent] = []
        self._text_parts: list[str] = []
        self._ignored_depth = 0

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        if tag in {"script", "style", "noscript"}:
            self._ignored_depth += 1
            return
        if self._ignored_depth:
            return
        if tag in {"p", "div", "li", "blockquote", "br"}:
            self._flush_text()
        if tag == "img":
            self._flush_text()
            attributes = dict(attrs)
            image_url = str(
                attributes.get("data-original")
                or attributes.get("data-actualsrc")
                or attributes.get("data-src")
                or attributes.get("src")
                or ""
            )
            if image_url:
                self.contents.append(OrderedContent(kind="image", value=image_url))

    def handle_endtag(self, tag: str) -> None:
        if tag in {"script", "style", "noscript"}:
            if self._ignored_depth:
                self._ignored_depth -= 1
            return
        if not self._ignored_depth and tag in {"p", "div", "li", "blockquote"}:
            self._flush_text()

    def handle_data(self, data: str) -> None:
        if not self._ignored_depth and (text := data.strip()):
            self._text_parts.append(text)

    def close(self) -> None:
        super().close()
        self._flush_text()

    def _flush_text(self) -> None:
        text = " ".join(self._text_parts).strip()
        self._text_parts.clear()
        if text:
            self.contents.append(OrderedContent(kind="text", value=text))


def parse_post_contents(raw_text: object) -> list[OrderedContent]:
    if not isinstance(raw_text, str) or not raw_text.strip():
        return []
    try:
        blocks = json.loads(raw_text)
    except json.JSONDecodeError:
        text = clean_text(raw_text)
        return [OrderedContent(kind="text", value=text)] if text else []
    if not isinstance(blocks, list):
        text = clean_text(raw_text)
        return [OrderedContent(kind="text", value=text)] if text else []

    contents: list[OrderedContent] = []
    for block in blocks:
        if not isinstance(block, dict):
            continue
        if str(block.get("type") or "") == "img":
            append_image(contents, block.get("url"))
            continue
        fragment = str(block.get("text") or "")
        if not fragment:
            continue
        parser = PostHTMLParser()
        parser.feed(fragment)
        parser.close()
        for item in parser.contents:
            if item.kind == "image":
                append_image(contents, item.value)
            elif value := clean_text(item.value):
                contents.append(OrderedContent(kind="text", value=value))
    return contents


def append_image(
    contents: list[OrderedContent],
    candidate: object,
) -> None:
    image_url = normalize_image_url(candidate)
    if image_url:
        contents.append(OrderedContent(kind="image", value=image_url))


def extract_nuxt_data_payload(html_text: str) -> list | None:
    matched = re.search(
        r'<script[^>]+id=["\']__NUXT_DATA__["\'][^>]*>(.*?)</script>',
        html_text,
        re.DOTALL | re.IGNORECASE,
    )
    if not matched:
        return None
    try:
        payload = json.loads(matched.group(1).strip())
    except json.JSONDecodeError:
        return None
    return payload if isinstance(payload, list) else None


def devalue_resolve_root(payload: list):
    total = len(payload)
    memo: dict[int, object] = {}
    resolving: set[int] = set()

    def resolve(value):
        if (
            isinstance(value, int)
            and not isinstance(value, bool)
            and 0 <= value < total
        ):
            return resolve_index(value)
        if isinstance(value, list):
            if (
                len(value) == 2
                and isinstance(value[0], str)
                and value[0]
                in {
                    "ShallowReactive",
                    "Reactive",
                    "Ref",
                    "ShallowRef",
                    "Readonly",
                    "ShallowReadonly",
                }
            ):
                return resolve(value[1])
            return [resolve(item) for item in value]
        if isinstance(value, dict):
            return {key: resolve(item) for key, item in value.items()}
        return value

    def resolve_index(index: int):
        if index in memo:
            return memo[index]
        if index in resolving:
            return None
        resolving.add(index)
        memo[index] = None
        memo[index] = resolve(payload[index])
        resolving.remove(index)
        return memo[index]

    return resolve_index(0) if payload else None


def build_game_title(game: dict) -> str:
    name = str(game.get("name") or "").strip()
    english_name = str(game.get("name_en") or "").strip()
    if name and english_name:
        return f"{name}（{english_name}）"
    return name or english_name or "小黑盒游戏详情"


def _entity(state: dict, entity_name: str, entity_id: str):
    initial_state = state.get("initialState")
    if not isinstance(initial_state, dict):
        initial_state = (
            state.get("props") if isinstance(state.get("props"), dict) else {}
        )
    entities = (
        initial_state.get("entities") if isinstance(initial_state, dict) else None
    )
    if not isinstance(entities, dict):
        page_props = (
            initial_state.get("pageProps")
            if isinstance(initial_state, dict)
            else None
        )
        entities = (
            page_props.get("entities") if isinstance(page_props, dict) else None
        )
    mapping = entities.get(entity_name) if isinstance(entities, dict) else None
    if not isinstance(mapping, dict):
        return None
    return (
        mapping.get(str(entity_id)) or mapping.get(int(entity_id))
        if str(entity_id).isdigit()
        else mapping.get(str(entity_id))
    )


def _status_images(status: dict) -> list[str]:
    pics = status.get("pics")
    if not isinstance(pics, list):
        return []
    image_urls = []
    for pic in pics:
        if not isinstance(pic, dict):
            continue
        large = pic.get("large")
        large_url = large.get("url") if isinstance(large, dict) else None
        if url := normalize_media_url(large_url or pic.get("url")):
            image_urls.append(url)
    return image_urls


def fragment(value):
    parser = PostHTMLParser()
    parser.feed(value or "")
    parser.close()
    return parser.contents


def xhh_entity(page, kind, key):
    # 只取目标 ID 对应的公开数据，不读取推荐内容或其他楼层。
    root = devalue_resolve_root(extract_nuxt_data_payload(page) or [])
    stack, seen = [root], set()
    while stack:
        v = stack.pop()
        if not isinstance(v, (list, dict)) or id(v) in seen:
            continue
        seen.add(id(v))
        if isinstance(v, dict):
            if kind == "game" and key in (str(v.get("appid")), str(v.get("steam_appid"))) and (v.get("name") or v.get("name_en")):
                return v
            if kind == "post" and key == str(v.get("link_id")) and v.get("text"):
                return v
            stack.extend(v.values())
        else:
            stack.extend(v)
    return {}


# Adapted from wuaishare/sharextract, 9934bdd16f2804c3ee956569138f81313d01c8a5
# sharextract/extractors/zhihu.py, Apache-2.0 (LICENSE.sharextract).
# Also check the public permalink, page type and parent question before rendering.
def reader_entity(page, kind, key, question):
    raw = page.partition("window.g_initialProps = ")[2]
    props, _ = json.JSONDecoder().raw_decode(raw)
    render = props.get("renderHtml") or {}
    link = urlsplit(render.get("deeplink_url") or "")
    if link.hostname != "oia.zhihu.com" or link.path.rstrip("/").split("/")[-1] != key:
        return {}
    if kind == "answers" and render.get("type") == "ans":
        if question and str(render.get("question_token")) != question:
            return {}
        return render
    if kind == "articles" and render.get("type") == "art":
        return render
    return {}


def parse(kind, key, page, question=""):
    title = author = ""
    contents, images = [], []
    if kind == "thread":
        parser = _TiebaPageParser()
        parser.feed(page)
        parser.close()
        if not parser.found_content:
            return {}
        title, author, contents = parser.title, parser.author, parser.contents
    elif kind == "status":
        data = json.loads(page).get("data") or {}
        author = (data.get("user") or {}).get("screen_name")
        if not author or key not in [str(data.get(k)) for k in ("id", "idstr", "bid", "mid", "mblogid")]:
            return {}
        title = (data.get("page_info") or {}).get("title") or data.get("status_title")
        contents = fragment(data.get("text"))
        images = _status_images(data)
        repost = data.get("retweeted_status") or {}
        if repost.get("text"):
            sender = (repost.get("user") or {}).get("screen_name") or "未知作者"
            contents.append(OrderedContent("text", "转发自 @" + sender))
            contents.extend(fragment(repost["text"]))
            images.extend(_status_images(repost))
    elif kind in ("game", "post"):
        item = xhh_entity(page, kind, key)
        if not item:
            return {}
        if kind == "post":
            title = item.get("title")
            user = item.get("user") or {}
            author = user.get("username") or user.get("nickname")
            contents = parse_post_contents(item.get("text"))
        else:
            title = build_game_title(item)
            contents = fragment(item.get("about_the_game") or item.get("description"))
            if item.get("score"):
                contents.append(OrderedContent("text", "小黑盒评分 " + str(item["score"])))
            for image in (item.get("screenshots") or item.get("screenshot_list") or [])[:50]:
                url = image.get("url") if isinstance(image, dict) else image
                if url:
                    images.append(url)
    else:
        # 知乎问题、回答、文章和想法。按 ID 匹配，避免用推荐回答冒充目标。
        if page.lstrip().startswith("{"):
            item = json.loads(page)
            if str(item.get("id")) != key:
                return {}
        elif "window.g_initialProps = " in page:
            item = reader_entity(page, kind, key, question)
        else:
            match = re.search(r"""<script[^>]+id=["'](?:js-initialData|__NEXT_DATA__)["'][^>]*>(.*?)</script>""", page, re.S | re.I)
            if not match:
                return {}
            item = _entity(json.loads(match.group(1)), kind, key) or {}
        parent = item.get("question") or {}
        if question and parent.get("id") and str(parent["id"]) != question:
            return {}
        title = item.get("title") or parent.get("title")
        author = (item.get("author") or {}).get("name")
        content = item.get("content") or item.get("contentHtml") or item.get("content_html") or item.get("detail") or item.get("description")
        if isinstance(content, list):
            for block in content:
                if block.get("type") in ("text", "paragraph"):
                    contents.extend(fragment(block.get("content") or block.get("text")))
                if block.get("type") in ("image", "img"):
                    images.append(block.get("original_url") or block.get("url"))
        else:
            contents = fragment(content)
    text = "\n".join(c.value for c in contents if c.kind == "text")
    images.extend(c.value for c in contents if c.kind == "image")
    images = list(dict.fromkeys(u for v in images if (u := normalize_image_url(v))))[:50]
    if not text and not images and not (title and kind in ("questions", "game")):
        return {}
    return dict(Title=title, Author=author, Description=text[:12000], Images=images)


if __name__ == "__main__":
    print(json.dumps(parse(sys.argv[1], sys.argv[2], sys.stdin.read(), sys.argv[3]), ensure_ascii=False))
