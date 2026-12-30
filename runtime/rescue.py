#!/usr/bin/env python3
"""回滚后单次诊断。只在实名绑定、权限和 OneBot 都正常时尝试恢复 mon3tr。"""
import argparse
import fcntl
import json
import os
from pathlib import Path
import stat
import subprocess
import time
import tomllib


def execute(argv, env, timeout=12):
    # 不继承父进程中的 API 密钥。子进程输出只用于在内存里判断状态。
    try:
        return subprocess.run(argv, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                              stderr=subprocess.DEVNULL, timeout=timeout,
                              env=env, text=True, check=False)
    except (OSError, subprocess.TimeoutExpired, UnicodeError):
        return subprocess.CompletedProcess(argv, 1, "")


def check_files():
    for name in (".env", "kovi.conf.toml", "data/snowluma/.binding", "hajimi.toml"):
        f = Path(name).lstat()
        if not stat.S_ISREG(f.st_mode) or f.st_uid != os.getuid() or f.st_mode & 0o077:
            return "文件权限不符合私有部署要求。请在本机检查配置和绑定文件的归属与访问权限。"
    bot, owner = json.loads(Path("data/snowluma/.binding").read_text())
    main = tomllib.loads(Path("hajimi.toml").read_text())
    kovi = tomllib.loads(Path("kovi.conf.toml").read_text())
    if not (bot > 0 and owner > 0 and main["owner_qq"] == [owner]
            and not main.get("full_access_qq") and main["managed_groups"]
            and main["allowed_groups"] == [0] and "allowed_users" in main
            and main["tools"]["owner_only"] and main["tools"]["root"] == "data/tools"
            and kovi["config"]["main_admin"] == owner):
        return "账号绑定或访问策略不一致。请核对管理员与原有授权范围。"
    if kovi["server"]["host"] != "127.0.0.1" or not kovi["server"]["access_token"]:
        return "OneBot 必须使用带令牌的本机端点。"
    key = {"deepseek_api": "DEEPSEEK_API_KEY", "openai_api": "OPENAI_API_KEY",
           "claude_api": "ANTHROPIC_API_KEY"}.get(main["model_backend"])
    if key:
        # 只检查变量名及非空性，不执行 .env，也不把内容传给检查进程。
        if not any(k.strip().removeprefix("export ") == key and v.strip(" '\"")
                   for k, _, v in (s.partition("=") for s in Path(".env").read_text().splitlines())):
            return "模型服务缺少环境配置，请在本机核对模型及其凭据变量。"
    if not Path(".handoff").is_file():
        return "会话尚未完成交接，等待同步后再检查。"
    for binary in ("bin/hajimi", "bin/hajimi-core"):
        if not os.access(binary, os.X_OK) or Path(binary).is_symlink():
            return "缺少可执行的已知版本。请从发布备份恢复程序。"
    return ""


def rescue(repair=False, run=execute, sleep=time.sleep):
    try:
        problem = check_files()
    except (OSError, ValueError, KeyError, TypeError):
        problem = "部署配置、绑定或凭据文件缺失或格式错误。"
    if problem:
        print(problem)
        return 2
    env = {k: os.environ[k] for k in ("USER", "HOME", "PATH", "XDG_RUNTIME_DIR",
                                     "DBUS_SESSION_BUS_ADDRESS") if k in os.environ}
    env.update(HAJIMI_CONFIG=str(Path("hajimi.toml").resolve()),
               HAJIMI_BINDING=str(Path("data/snowluma/.binding").resolve()),
               RUST_LOG="error")
    check = dict(env, DEEPSEEK_API_KEY="local-check", ANTHROPIC_API_KEY="local-check",
                 OPENAI_API_KEY="local-check")
    if run(["bin/hajimi", "--check"], check).returncode:
        print("程序本地检查失败。请核对二进制兼容性、配置和会话文件格式。")
        return 2
    if run(["bin/hajimi", "--probe"], env).returncode:
        print("无法确认本机 OneBot 已登录绑定的 QQ。保留原服务，检查 SnowLuma 状态。")
        return 2

    def service(*args):
        return run(["systemctl", "--user", *args, "mon3tr"], env, 45)

    def connected():
        pid = service("show", "-p", "MainPID", "--value").stdout.strip()
        if not pid.isdecimal() or int(pid) == 0:
            return False
        if run(["pgrep", "-P", pid, "-x", "hajimi-core"], env).returncode:
            return False
        return any(":3001 " in s and f"pid={pid}," in s and "ESTAB" in s
                   for s in run(["ss", "-Hntp"], env).stdout.splitlines())

    if connected():
        print("已恢复，Go 核心与本机 OneBot 连接均正常。")
        return 0
    if not repair:
        print("配置和 OneBot 正常，消息进程或 WebSocket 尚未恢复。仅诊断，未重启。")
        return 3
    with open("stage/rescue.cooldown", "a+") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        lock.seek(0)
        last = lock.read().strip()
        if last and (not last.isdecimal() or time.time() - int(last) < 300):
            print("距离上一次救援未满五分钟或冷却状态异常，跳过重启。")
            return 4
        if connected():
            print("服务已自行恢复。")
            return 0
        lock.seek(0)
        lock.truncate()
        lock.write(str(int(time.time())))
        lock.flush()
        service("reset-failed")
        if service("restart").returncode == 0:
            for _ in range(15):
                sleep(2)
                if connected():
                    sleep(2)
                    if connected():
                        print("已单次重启 mon3tr，确认 Go 核心和 OneBot 连接恢复。")
                        return 0
        # 只在回滚及一次常规重启均失败后，允许显式配置的本机救援程序处理一次。
        agent = os.environ.get("AGY_BIN", "")
        if os.environ.get("HAJIMI_FAIL_AUTO_AGY") == "1" and os.path.isabs(agent) and os.access(agent, os.X_OK):
            prompt = ("哈基米 回滚后仍离线。配置、绑定及 OneBot 探测已通过，重启后核心或连接缺失。"
                      "仅检查 mon3tr 用户服务和已回滚程序，尝试恢复服务。"
                      "不得读取或修改凭据、聊天、绑定、模型配置及 SnowLuma，不发布、不代发。")
            run([agent, "-p", prompt, "--output-format", "json"], env, 180)
            if connected():
                sleep(2)
                if connected():
                    print("单次代理救援后已确认核心与连接恢复。")
                    return 0
            print("单次代理救援后仍未确认恢复。")
        print("单次重启未能恢复。请检查用户服务和上一个可用版本。")
        return 5


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repair", action="store_true", help="允许在检查通过后重启一次 mon3tr")
    args = parser.parse_args()
    os.umask(0o077)
    try:
        raise SystemExit(rescue(args.repair))
    except OSError:
        raise SystemExit("诊断文件不可用，已停止。")
