"""使用临时文件和模拟服务，绝不调用系统服务或真实账号。"""
from contextlib import chdir, redirect_stdout
from io import StringIO
import os
from pathlib import Path
from subprocess import CompletedProcess
from tempfile import TemporaryDirectory

from rescue import rescue


def verify():
    for name in ("data/snowluma", "stage", "bin"):
        Path(name).mkdir(parents=True)
    for name in ("bin/hajimi", "bin/hajimi-core"):
        Path(name).touch(mode=0o700)
    Path(".handoff").touch()
    Path("data/snowluma/.binding").write_text("[42, 7]")
    Path(".env").write_text("DEEPSEEK_API_KEY=only-for-test")
    Path("kovi.conf.toml").write_text('[config]\nmain_admin=7\n[server]\nhost="127.0.0.1"\nport=3001\naccess_token="only-for-test"')
    Path("hajimi.toml").write_text('''owner_qq=[7]
allowed_groups=[0]
managed_groups=true
allowed_users=[]
model_backend="deepseek_api"
[tools]
owner_only=true
root="data/tools"
''')
    os.environ.pop("HAJIMI_FAIL_AUTO_AGY", None)
    calls = []
    available = False
    connected = False

    def fake(argv, env, timeout=12):
        assert "only-for-test" not in str(env)
        calls.append(argv)
        nonlocal connected
        if argv[0] == "/bin/echo":
            assert "only-for-test" not in str(argv) and "AGY_BIN" not in env
            connected = True
            return CompletedProcess(argv, 0, "only-for-test")
        if argv[0] == "bin/hajimi":
            return CompletedProcess(argv, int(not available and argv[1] == "--probe"), "only-for-test")
        if argv[0] == "systemctl":
            return CompletedProcess(argv, 0, "101" if connected and "restart" in str(calls) else "0")
        if argv[0] == "pgrep":
            return CompletedProcess(argv, 0, "102")
        assert argv[0] == "ss"
        return CompletedProcess(argv, 0, "ESTAB 127.0.0.1:3001 pid=101,")

    def attempt(expected, repair=True):
        stdout = StringIO()
        with redirect_stdout(stdout):
            status = rescue(repair, run=fake, sleep=lambda _: None)
        assert status == expected and "only-for-test" not in stdout.getvalue()

    attempt(2)  # 未确认 OneBot
    available = True
    attempt(3, repair=False)
    assert "restart" not in str(calls)
    attempt(5)  # 重启后仍离线
    attempt(4)  # 冷却
    assert str(calls).count("restart") == 1
    Path("stage/rescue.cooldown").write_text("0")
    calls.clear()
    os.environ.update(HAJIMI_FAIL_AUTO_AGY="1", AGY_BIN="/bin/echo")
    attempt(0)
    assert sum(a[0] == "/bin/echo" for a in calls) == 1
    assert str(calls).count("restart") == 1
    os.environ.pop("HAJIMI_FAIL_AUTO_AGY")
    Path("stage/rescue.cooldown").write_text("0")
    calls.clear()
    connected = True
    attempt(0)  # 重启后恢复
    attempt(0)  # 已恢复无需重复重启
    assert str(calls).count("restart") == 1
    calls.clear()
    Path("data/snowluma/.binding").write_text("[42, 8]")
    attempt(2)
    assert not calls
    print("rescue checks passed")


if __name__ == "__main__":
    os.umask(0o077)
    with TemporaryDirectory(dir=".") as tmp, chdir(tmp):
        verify()
