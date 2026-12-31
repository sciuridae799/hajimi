#!/usr/bin/env python3
"""每天更新梗吧近三个月月榜和当年年榜，各取前 30 名。另取 10 条公开新闻，独立于 QQ 和模型。"""
import argparse
import datetime as dt
from concurrent.futures import ThreadPoolExecutor
from email.utils import parsedate_to_datetime
import xml.etree.ElementTree as ET
import fcntl
import html
import json
import os
from pathlib import Path
import plistlib
import re
import shlex
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
CACHE = ROOT / "data" / "daily-topics.json"
LABEL = "local.hajimi.daily-topics"
ZONE = dt.timezone(dt.timedelta(hours=8))
SITE = "https://www.geng8.com"
RANK = SITE + "/rank/"
MONTHLY = RANK + "month/"
LIMIT = 30


def fetch(url):
    # macOS 系统 curl 使用系统信任的证书。-q 忽略个人配置，不携带登录信息。
    return subprocess.check_output(["/usr/bin/curl", "-q", "-fsSL", "--proto", "=https",
                                    "--compressed", "--max-time", "18", "--max-filesize", "4194304", url])


def clean(text):
    return " ".join(re.sub(r"<[^>]+>", " ", html.unescape(text or "")).split())


# 两家媒体独立发布。优先要闻，滚动新闻补缺，不依赖第三方热搜聚合。
FEEDS = (
    ("中新网", "https://www.chinanews.com.cn/rss/importnews.xml", 5),
    ("中新网", "https://www.chinanews.com.cn/rss/scroll-news.xml", 3),
    ("IT之家", "https://www.ithome.com/rss/", 2),
)


def headlines(now):
    def read(feed):
        name, url, _ = feed
        try:
            root = ET.fromstring(fetch(url))
        except (subprocess.SubprocessError, ET.ParseError, UnicodeError):
            print(name, "订阅暂时不可用", file=sys.stderr)
            return []
        rows = []
        for node in root.findall("./channel/item"):
            try:
                stamp = parsedate_to_datetime(node.findtext("pubDate") or "")
                if stamp.tzinfo is None:
                    continue
                pub = int(stamp.timestamp())
            except (TypeError, ValueError, OverflowError):
                continue
            link = (node.findtext("link") or "").strip()
            title = clean(node.findtext("title"))
            if not (title and 0 <= now - pub < 86400 and link.startswith(url.split("/rss/")[0] + "/")):
                continue
            rows.append(dict(source=name, title=title[:120], published=pub, url=link))
        return sorted(rows, key=lambda x: x["published"], reverse=True)

    # RSS 有时也包含直播、视频或整页海报。只收下能实际读取文字正文的原文。
    def article(item):
        try:
            page = fetch(item["url"]).decode()
        except (subprocess.SubprocessError, UnicodeError):
            return None
        body = re.search(r'<div class="(?:left_zw|post_content)[^>]*>(.*?)</div>', page, re.S)
        if not body or re.search(r"<(?:video|audio|iframe)\b", body[1], re.I):
            return None
        text = clean(" ".join(re.findall(r"<p\b[^>]*>(.*?)</p>", body[1], re.S)))
        title = re.sub(r"\W", "", item["title"])
        if len(text) < 60 or title[:12] not in re.sub(r"\W", "", clean(page)):
            return None
        return item

    items, seen = [], set()
    with ThreadPoolExecutor(max_workers=len(FEEDS)) as pool:
        groups = list(pool.map(read, FEEDS))
        queues = [iter(group) for group in groups]
        # 某一路停更、无法访问或正文不合格时，由其余来源递补。
        for attempt in range(4):
            for queue, (_, _, quota) in zip(queues, FEEDS):
                need = min(10 - len(items), quota if attempt == 0 else 10)
                if not need:
                    return items
                candidates = []
                for item in queue:
                    key = re.sub(r"\W", "", item["title"]).casefold()
                    if not key or key in seen or item["url"] in seen:
                        continue
                    seen.update((key, item["url"]))
                    candidates.append(item)
                    if len(candidates) == need:
                        break
                items.extend(filter(None, pool.map(article, candidates)))
    return items


def boards(date):
    month = date.replace(day=1)
    for offset in range(3):
        period = month.strftime("%Y-%m")
        yield period, MONTHLY if offset == 0 else MONTHLY + period + "/", fr"{month.year} *年 *0?{month.month} *月热词月榜"
        month = (month - dt.timedelta(days=1)).replace(day=1)
    yield str(date.year), RANK + "year/", fr"{date.year} *年度热词榜"


def collect(old, now):
    date = dt.datetime.fromtimestamp(now, ZONE).date()
    # 以词名去重，同一个梗只抓一次详情，保留各期独立名次。
    entries = {}
    for period, url, title_pattern in boards(date):
        page = fetch(url).decode()
        if not re.search("<title>" + title_pattern, page):
            raise ValueError(f"{period} 榜单日期不符，未替换缓存")
        rows = re.findall(r'<a href="(/word/[a-zA-Z0-9_-]+\.html)" class="rk-row[^"]*">.*?class="rk-word">([^<]+)</span>', page, re.S)[:LIMIT]
        if not rows or len({clean(title) for _, title in rows}) != len(rows):
            raise ValueError(f"{period} 榜单暂不可用，未替换缓存")
        for rank, (path, title) in enumerate(rows, 1):
            _, ranks = entries.setdefault(clean(title), (path, {}))
            ranks[period] = rank
        print(period, len(rows), "条")
    cached = {item["title"]: item["note"] for item in old.get("items", [])}

    def entry(row):
        title, (path, ranks) = row
        note = cached.get(title, "")
        if not note:
            try:
                detail = fetch(SITE + path).decode()
                description = re.search(r'<meta name="description" content="([^"]+)"', detail)
                if description:
                    note = clean(description[1])
                    if len(note) > 48:
                        note = note[:48] + "…"
            except (subprocess.SubprocessError, UnicodeError):
                print("词条摘要暂不可用，仍保留排名", file=sys.stderr)
        return dict(title=title, note=note, ranks=ranks)

    # map 保留网页排名。次日只需要补充新上榜或未取得摘要的词条。
    with ThreadPoolExecutor(max_workers=3) as pool:
        items = list(pool.map(entry, entries.items()))
    print("梗吧月榜和年榜去重后", len(items), "条，含释义", sum(bool(x["note"]) for x in items))
    return dict(source=RANK, collected=now, items=items)


def save(path, body):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        f.write(body)
    os.replace(f.name, path)


def sync(host, body):
    # 只能向固定缓存文件写入公开 JSON。远端替换前检查传输是否完整。
    receiver = """import json, os, sys, tempfile
from pathlib import Path
body = sys.stdin.buffer.read()
data = json.loads(body)
if not data.get("items") and not data.get("news"):
    raise SystemExit(1)
dest = Path.home() / "mon3tr/data/daily-topics.json"
with tempfile.NamedTemporaryFile(dir=dest.parent, delete=False) as f:
    f.write(body)
os.replace(f.name, dest)
"""
    cmd = "python3 -c " + shlex.quote(receiver)
    subprocess.run(["/usr/bin/ssh", "-T", "-oBatchMode=yes", "-oClearAllForwardings=yes",
                    "-oForwardAgent=no", "-oConnectTimeout=10", "--", host, cmd],
                   input=body, timeout=40, check=True)


def install(host):
    path = Path.home() / "Library/LaunchAgents" / (LABEL + ".plist")
    path.parent.mkdir(parents=True, exist_ok=True)
    # 桌面目录可能受 macOS 隐私保护，后台进程只需访问自己的程序和公开缓存。
    app = Path.home() / "Library/Application Support/Hajimi/Topics"
    script = app / "scripts" / "daily_topics.py"
    target = app / "data" / CACHE.name
    script.parent.mkdir(parents=True, exist_ok=True)
    target.parent.mkdir(parents=True, exist_ok=True)
    save(script, Path(__file__).read_bytes())
    if CACHE != target and not CACHE.is_symlink():
        if CACHE.exists():
            if target.exists():
                raise SystemExit("请先确认两份缓存的保存位置")
            CACHE.rename(target)
        CACHE.symlink_to(target)
    if CACHE.resolve() != target.resolve():
        raise SystemExit("本地缓存指向其他位置，未替换")
    args = [sys.executable, "-I", str(script), "--scheduled"]
    if host:
        args.extend(["--sync-to", host])
    log = str(target.with_suffix(".log"))
    save(path, plistlib.dumps(dict(Label=LABEL, ProgramArguments=args,
                                   RunAtLoad=True, StartCalendarInterval=dict(Hour=8, Minute=30),
                                   StandardOutPath=log, StandardErrorPath=log)))
    domain = "gui/" + str(os.getuid())
    subprocess.run(["launchctl", "bootout", domain + "/" + LABEL], stderr=subprocess.DEVNULL)
    subprocess.run(["launchctl", "bootstrap", domain, str(path)], check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--install", action="store_true", help="在本机注册每天 08:30 的任务，并立即检查缓存")
    parser.add_argument("--sync-to", metavar="SSH_HOST", help="可选，更新后同步到本人服务器的 mon3tr/data")
    parser.add_argument("--scheduled", action="store_true", help=argparse.SUPPRESS)
    args = parser.parse_args()
    os.umask(0o077)
    CACHE.parent.mkdir(parents=True, exist_ok=True)
    if args.install:
        install(args.sync_to)
        return
    path = CACHE.resolve()
    with path.with_suffix(".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        now = int(time.time())
        old = {}
        if CACHE.exists():
            try:
                old = json.loads(CACHE.read_bytes())
            except ValueError:
                pass
        if old.get("source") not in (MONTHLY, RANK):
            old = {}
        current = dt.datetime.fromtimestamp(now, ZONE)
        today = current.date()
        if args.scheduled and current.time() < dt.time(8, 30):
            return

        def due(field):
            return dt.datetime.fromtimestamp(old.get(field, 0), ZONE).date() != today

        data = dict(old)
        if old.get("source") != RANK or due("collected"):
            try:
                data.update(collect(old, now))
            except (ValueError, subprocess.SubprocessError) as err:
                print("梗榜更新失败，保留原榜单", type(err).__name__, file=sys.stderr)
        if due("news_collected"):
            news = headlines(now)
            if len(news) == 10:
                data.update(news=news, news_collected=now)
            else:
                print("有效新闻不足 10 条，保留上次缓存", file=sys.stderr)
        # 本地采集和远端写入是两次独立提交。断网后再次运行只需补传。
        pending = path.with_suffix(".sync-pending")
        if data == old and args.scheduled and not (args.sync_to and pending.exists()):
            return
        if not data.get("news") and not data.get("items"):
            raise SystemExit("未取得可用资料")
        data.setdefault("source", RANK)
        body = json.dumps(data, ensure_ascii=False).encode()
        if args.sync_to:
            pending.touch(mode=0o600)
        if data != old:
            save(path, body)
        print(today, "梗", len(data.get("items", [])), "新闻", len(data.get("news", [])))
        if args.sync_to:
            try:
                sync(args.sync_to, body)
            except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as err:
                if not args.scheduled or isinstance(err, subprocess.CalledProcessError) and err.returncode != 255:
                    raise
                time.sleep(5)
                sync(args.sync_to, body)
            pending.unlink(missing_ok=True)


if __name__ == "__main__":
    main()
