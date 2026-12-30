#!/usr/bin/env python3
"""将一次管理员确认绑定到已暂存的整个包及当前版本。"""
import fcntl
import hashlib
from pathlib import Path
import subprocess
import sys
import tomllib

def candidate():
    digest = hashlib.sha256(Path("bin/release").read_bytes())
    root = Path("stage/patch")
    for name in ("hajimi", "hajimi-core", "hajimi-progress", "session-archive",
                 "hajimi.toml", "runtime/rescue.py", "core/secret-guard.py", "scripts"):
        path = root / name
        if path.is_symlink() or not path.exists():
            raise ValueError(name)
        for file in sorted(path.rglob("*")) if path.is_dir() else [path]:
            if file.is_symlink():
                raise ValueError(name)
            if file.is_dir():
                continue
            digest.update(str(file).encode() + b"\x00")
            with file.open("rb") as stream:
                digest.update(hashlib.file_digest(stream, "sha256").digest())
    return digest.hexdigest()[:20]

def main():
    operation = sys.argv[1]
    if not tomllib.loads(Path("hajimi.toml").read_text())["features"]["publish"]:
        raise SystemExit(1)
    version = candidate()
    if operation == "status":
        if all(Path("bin", s).read_bytes() == Path("stage/patch", s).read_bytes() for s in ("hajimi","hajimi-core","hajimi-progress","session-archive")) and Path("stage/published").exists() and Path("stage/published").read_text().strip()==version:
            print("当前已是该版本。")
        else:
            print("当前 " + Path("bin/release").read_text().strip() + "，候选 " + version + "。核对后发 /a 发布 确认 " + version)
        return
    if operation == "stamp":
        Path("stage/published").write_text(version)
        return
    if len(sys.argv)!=3 or version!=sys.argv[2] or (Path("stage/published").exists() and Path("stage/published").read_text().strip()==version):
        raise SystemExit(1)
    if operation=="verify":
        return
    if operation!="confirm":
        raise SystemExit(1)
    with open("stage/transfer.lock","a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        subprocess.run(["systemd-run","--user","--collect","--quiet","--unit=mon3tr-auto",
                        "/bin/bash",str(Path("scripts/server/upgrade.sh").resolve()),"--auto",version], check=True)
    print("已确认 " + version + "，空闲后自动发布。")

if __name__=="__main__":
    main()
