#!/usr/bin/env python3
"""只修复预期运行的消息服务。停止、发布和配置不一致时不碰账号。"""
import fcntl
import os
from pathlib import Path
import subprocess
import time
from rescue import check_files, rescue
from release import candidate
import shutil
import tempfile


def restore_published_program():
    """只恢复最后确认且健康的本版程序。候选变化、配置变化均不碰。"""
    stage = Path("stage/patch")
    try:
        if (check_files() or Path("stage/healthy-release").read_bytes() != Path("bin/release").read_bytes()
                or Path("stage/published").read_text().strip() != candidate()
                or Path("hajimi.toml").read_bytes() != (stage/"hajimi.toml").read_bytes()):
            return False
        changed = False
        for name in ("hajimi", "hajimi-core", "hajimi-progress", "session-archive"):
            live = Path("bin", name)
            source = stage / name
            if live.is_symlink() or (live.exists() and not live.is_file()):
                continue
            if live.exists() and os.access(live, os.X_OK) and live.read_bytes() == source.read_bytes():
                continue
            with tempfile.TemporaryDirectory(dir="bin") as tmp:
                copy = Path(tmp, name)
                shutil.copyfile(source, copy)
                copy.chmod(0o700)
                copy.replace(live)
            changed = True
        return changed
    except (OSError, ValueError, KeyError, TypeError):
        return False


def watch():
    with open("stage/transfer.lock","a") as lock:
        try:
            fcntl.flock(lock,fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            return
        state = subprocess.check_output(["systemctl","--user","show","-p","ActiveState","--value","mon3tr"],text=True).strip()
        if state not in ("active","failed") or Path("stage/active").exists():
            return
        marker=Path("stage/watch-missing")
        if rescue(False)==0:
            marker.unlink(missing_ok=True)
            return
        if not marker.exists():
            marker.touch()
            return
        if time.time()-marker.stat().st_mtime<60:
            return
        if state == "failed" and restore_published_program():
            print("已从确认版本还原损坏的程序，保留配置和会话。")
        if rescue(True)==0:
            marker.unlink(missing_ok=True)
            Path("stage/rescue-notice").touch()


if __name__=="__main__":
    os.umask(0o077)
    watch()
