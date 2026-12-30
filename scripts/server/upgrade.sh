#!/bin/bash
# 仅部署用户已准备的本地发布包。自动模式须在现有生产配置单独开启。
set -euo pipefail
umask 077
cd "$HOME/mon3tr"
exec 8>stage/transfer.lock
flock -w 5 8
stage=stage/patch
mode=${1:---check}
case "$mode" in
 --check|--apply) ;;
 --auto) python3 scripts/server/release.py verify "${2:-}" ;;
 *) exit 2;;
esac
export HAJIMI_BINDING="$PWD/data/snowluma/.binding" RUST_LOG=warn
check() (
 set -a; source ./.env; set +a
 export HAJIMI_CONFIG="$PWD/$1"
 "$2" --check
 "$2" --probe >/dev/null
)
python3 - <<'PY'
from pathlib import Path
import tomllib
import runpy
scan=runpy.run_path("stage/patch/core/secret-guard.py")
for file in [*Path("stage/patch/scripts").rglob("*"),Path("stage/patch/runtime/rescue.py")]:
    if file.is_symlink():raise SystemExit("禁止部署符号链接")
    if file.is_file() and (scan["check_forbidden_path"](str(file)) or scan["scan_text"](str(file),file.read_text(),[])):
        raise SystemExit("脚本未通过敏感信息检查")
prod,release=[tomllib.loads(Path(p).read_text()) for p in ['hajimi.toml','stage/patch/hajimi.toml']]
for k in ['owner_qq','full_access_qq','allowed_groups','managed_groups','ignored_users','allowed_users','tools','state_path','channel_backend','model_backend']:
    if prod.get(k)!=release.get(k):raise SystemExit('发布包修改了权限或状态路径，已停止')
for k in ['outbound','approvals','external_images','image_search_all','group_private_lookup','xhs_images','publish']:
    if release.get('features',{}).get(k,False) and not prod.get('features',{}).get(k,False):raise SystemExit('禁止通过升级新增外部权限')
PY
check "$stage/hajimi.toml" "$stage/hajimi"
for item in hajimi hajimi-core hajimi-progress session-archive hajimi.toml scripts/core scripts/server/start.sh runtime/rescue.py; do test -e "$stage/$item"; done
[[ $mode != --check ]] || exit 0
# 连续空闲 4 秒才切换，新请求会重置计时。超时则保留当前服务。
quiet=0
for ((i=0;i<90;i++));do
 if [[ -f stage/active ]] || ss -Hntp | grep 'hajimi-core' >/dev/null;then quiet=0;else quiet=$((quiet+1));fi
 [[ $quiet -lt 4 ]] || break
 sleep 1
done
[[ $quiet -ge 4 ]] || { echo '服务有在途任务，继续使用当前版本。';exit 1; }
if [[ $mode == --auto ]]; then python3 scripts/server/release.py verify "$2"; fi
backup=$(mktemp -d "backups/release-$(date +%Y%m%d-%H%M%S).XXXX")
tar -czf "$backup/program.tgz" bin scripts hajimi.toml
cp data/sessions.json "$backup/sessions.json"
healthy(){
 for ((j=0;j<25;j++));do
  sleep 1
  pid=$(systemctl --user show -p MainPID --value mon3tr)
  if [[ $pid -gt 0 ]] && pgrep -P "$pid" -x hajimi-core >/dev/null && ss -Hntp |grep ":3001 .*pid=$pid," >/dev/null;then
   sleep 2
   if [[ $pid == "$(systemctl --user show -p MainPID --value mon3tr)" ]] && pgrep -P "$pid" -x hajimi-core >/dev/null;then return 0;fi
  fi
 done
 return 1
}
rescue(){
 trap - ERR
 set +e
 echo "升级失败，恢复 $backup"
 systemctl --user stop mon3tr
 mv bin "$backup/failed-bin"
 mv scripts "$backup/failed-scripts"
 tar -xzf "$backup/program.tgz"
 systemctl --user restart mon3tr
 if ! healthy;then
  python3 stage/patch/runtime/rescue.py --repair >"$backup/diagnosis.txt" 2>&1
  echo "救援检查结果已存入 $backup/diagnosis.txt"
 fi
 exit 1
}
trap rescue ERR
for item in hajimi hajimi-core session-archive hajimi-progress;do
 install -m 700 "$stage/$item" "bin/$item.new"
 mv "bin/$item.new" "bin/$item"
done
install -m 600 "$stage/hajimi.toml" hajimi.toml.new
mv hajimi.toml.new hajimi.toml
cp -R "$stage/scripts/." scripts/
rm -f scripts/core/linuxdoscope
install -m 700 "$stage/runtime/rescue.py" scripts/server/rescue.py
date -u +%Y%m%dT%H%M%SZ >bin/release
systemctl --user restart mon3tr
healthy
cp bin/release stage/healthy-release.new
mv stage/healthy-release.new stage/healthy-release
trap - ERR
if [[ -f scripts/server/release.py ]]; then python3 scripts/server/release.py stamp || true; fi
echo "服务已连接本机 OneBot。保留 $backup"
