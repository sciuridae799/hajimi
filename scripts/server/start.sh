#!/bin/bash
set -euo pipefail
umask 077
cd "$HOME/mon3tr"
exec 9>stage/mon3tr.lock
flock -n 9
unset MON3TR_BUSY_FILE
rm -f "$PWD/stage/active"
python3 scripts/server/prepare.py
./bin/hajimi --check
if [[ ! -e .handoff ]]; then
  echo '等待 Mac 同步最新会话。'
  while [[ ! -e .handoff ]]; do sleep 3; done
fi
echo '等待绑定的 QQ 上线。'
until ./bin/hajimi --probe >/dev/null 2>&1; do sleep 8; done
echo '绑定账号已上线，开始接收消息。'
export MON3TR_BUSY_FILE="$PWD/stage/active"
exec ./bin/hajimi
