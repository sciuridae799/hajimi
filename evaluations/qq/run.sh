#!/bin/bash
# 在临时副本运行，避免普通 go test 自动访问外部服务。
set -euo pipefail
umask 077
if [[ ${1:-} == replay ]]; then
  shift
  exec python3 -B "$(dirname "$0")/replay/bench.py" "$@"
fi
echo "用法请参阅 evaluations/qq/replay/README.md" >&2
exit 2
