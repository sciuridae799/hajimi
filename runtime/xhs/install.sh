#!/bin/bash
# 依赖放在本项目内。参数可选，指定本地 wheel 目录以便离线安装。
set -euo pipefail
umask 077
cd "$(dirname "$0")"
dest=$(cd ../.. && pwd)/data/runtime/xhs
python3 -m venv "$dest"
if [[ -n "${1:-}" ]]; then set -- --no-index --find-links "$1"; fi
"$dest/bin/python" -m pip install --only-binary=:all: "$@" -r requirements.txt
cp converter.py LICENSE "$dest/"
{ printf '#!%s/bin/python -I\n' "$dest"; cat reader.py; } > "$dest/bin/xhs.new"
chmod 700 "$dest/bin/xhs.new"
mv "$dest/bin/xhs.new" "$dest/bin/xhs"
