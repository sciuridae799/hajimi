"""在服务器本机读取 SnowLuma 的 OneBot 令牌，校验 QQ 绑定和权限。"""
import json
import os
import subprocess
import tomllib
from pathlib import Path

os.umask(0o077)
bot, owner = json.loads(Path("data/snowluma/.binding").read_text())
cfg = tomllib.loads(Path("hajimi.toml").read_text())
if not (bot > 0 and owner > 0 and cfg.get("owner_qq") == [owner] and
        not cfg.get("full_access_qq") and cfg.get("managed_groups") and
        cfg.get("allowed_groups") == [0] and "allowed_users" in cfg and
        cfg["tools"].get("owner_only") and cfg["tools"].get("root") == "data/tools"):
    raise SystemExit("账号绑定或权限设置不一致，停止启动。")
raw = subprocess.check_output(["podman", "exec", "snowluma", "cat", "/app/data/config/onebot.json"])
ws = json.loads(raw)["networks"]["wsServers"][0]
if ws.get("port") != 3001 or ws.get("path") != "/" or not ws.get("accessToken"):
    raise SystemExit("请检查 SnowLuma 的 WebSocket 端口、路径和令牌。")
template = Path("kovi.conf.example.toml").read_text()
text = template.replace("main_admin = 123456789", f"main_admin = {owner}").replace(
    '"change-me-to-a-strong-random-token"', json.dumps(ws["accessToken"]))
config = tomllib.loads(text)
if (config["server"]["host"] != "127.0.0.1" or config["server"]["access_token"] != ws["accessToken"]
        or config["config"]["main_admin"] != owner):
    raise SystemExit("请检查 Kovi 配置模板。")
p = Path("kovi.conf.toml.new")
p.write_text(text)
p.chmod(0o600)
p.replace("kovi.conf.toml")
