#!/usr/bin/env python3
"""每天更新梗吧当月榜前 30 名。只读取梗吧公开页面，独立于 QQ 和模型。"""
import argparse
import datetime as dt
from concurrent.futures import ThreadPoolExecutor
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
MONTHLY = SITE + "/rank/month/"
LIMIT = 30


def fetch(url):
    # macOS 系统 curl 使用系统信任的证书。-q 忽略个人配置，不携带登录信息。
    return subprocess.check_output(["/usr/bin/curl", "-q", "-fsSL", "--proto", "=https",
                                    "--compressed", "--max-time", "18", "--max-filesize", "4194304", url])


def clean(text):
    return " ".join(re.sub(r"<[^>]+>", " ", html.unescape(text or "")).split())


def collect(old, now):
    page = fetch(MONTHLY).decode()
    date = dt.datetime.fromtimestamp(now, ZONE)
    if not re.search(fr"<title>{date.year} *年 *0?{date.month} *月热词月榜", page):
        raise ValueError("月榜日期不符，未替换缓存")
    rows = re.findall(r'<a href="(/word/[a-zA-Z0-9_-]+\.html)" class="rk-row[^"]*">.*?class="rk-word">([^<]+)</span>', page, re.S)[:LIMIT]
    if not rows:
        raise ValueError("梗吧月榜暂不可用，未替换缓存")
    cached = {item["title"]: item["note"] for item in old.get("items", [])}

    def entry(row):
        path, title = row
        title = clean(title)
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
        return dict(title=title, note=note)

    # map 保留网页排名。次日只需要补充新上榜或未取得摘要的词条。
    with ThreadPoolExecutor(max_workers=3) as pool:
        items = list(pool.map(entry, rows))
    print("梗吧月榜", len(items), "条，含释义", sum(bool(x["note"]) for x in items))
    return dict(source=MONTHLY, collected=now, items=items)


def save(path, body):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        f.write(body)
    os.replace(f.name, path)


def sync(host, body):
    # 只能向固定缓存文件写入公开 JSON。远端替换前检查传输是否完整。
    receiver = """import json, os, sys, tempfile
from pathlib import Path
body = sys.stdin.buffer.read()
if not json.loads(body)["items"]:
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
        if old.get("source") != MONTHLY:
            old = {}
        current = dt.datetime.fromtimestamp(now, ZONE)
        today = current.date()
        if dt.datetime.fromtimestamp(old.get("collected", 0), ZONE).date() == today:
            print(today, "今日已采集")
            if args.scheduled:
                return
            data = old
        else:
            if args.scheduled and old and current.time() < dt.time(8, 30):
                return
            print(today, "更新本地背景")
            data = collect(old, now)
            save(path, json.dumps(data, ensure_ascii=False).encode())
        if args.sync_to:
            sync(args.sync_to, json.dumps(data, ensure_ascii=False).encode())


if __name__ == "__main__":
    main()
