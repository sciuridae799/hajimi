#!/bin/bash
# 仅第一次接管时允许备份并替换服务器的会话，重复登录不覆盖新数据。
set -euo pipefail
umask 077
cd "$HOME/mon3tr"
exec 9>stage/transfer.lock
flock -n 9
test ! -e .handoff
export HAJIMI_CONFIG="$PWD/hajimi.toml" HAJIMI_BINDING="$PWD/data/snowluma/.binding" RUST_LOG=warn
./bin/hajimi --probe >/dev/null
tmp=$(mktemp -d "$PWD/stage/sync.XXXXXXXX")
tar -xzf - --no-same-owner -C "$tmp"
python3 - "$tmp" <<'PY'
from pathlib import Path
import json, sys
state = json.loads((Path(sys.argv[1]) / "data/sessions.json").read_text())
if "next_id" not in state or "chats" not in state:
    raise SystemExit("同步文件无效")
PY
mkdir -p backups
tar -czf "backups/initial-$(date +%Y%m%d-%H%M%S).tgz" data/sessions.json data/memory
if [[ -d "$tmp/data/memory" ]]; then
  mv data/memory "$tmp/old-memory"
  mv "$tmp/data/memory" data/memory
fi
mv "$tmp/data/sessions.json" data/sessions.json
chmod 600 data/sessions.json
touch .handoff
echo '会话已同步。'
