"""在当前目录生成只绑定本机的 OneBot 配置，不覆盖用户已有配置。"""
import json
import os
from pathlib import Path
import secrets
import tomllib

os.umask(0o077)
config = Path("kovi.conf.toml")
if not config.exists():
    template = Path("kovi.conf.example.toml").read_text()
    with config.open("x") as file:
        file.write(template.replace("change-me-to-a-strong-random-token", secrets.token_urlsafe(32)).replace("123456789", "0"))

server = tomllib.loads(config.read_text())["server"]
if server["host"] != "127.0.0.1" or not server["all_in_one"] or server["path"] != "/" or server["secure"]:
    raise SystemExit("已使用自定义 OneBot 地址，保留原配置，不生成 LLBot 配置。")
if not server["access_token"] or server["access_token"] == "change-me-to-a-strong-random-token":
    raise SystemExit("请先为已有 kovi.conf.toml 设置独立的 access_token。")
Path("data").mkdir(exist_ok=True)
target = Path("data/llbot-onebot.json")
connection = {"type":"ws", "enable":True, "host":"127.0.0.1", "port":server["port"],
              "token":server["access_token"], "messageFormat":"array",
              "reportSelfMessage":False, "reportOfflineMessage":False}
content = json.dumps({"connect":[connection]}, indent=2) + "\n"
if target.exists():
    if target.read_text() != content:
        raise SystemExit("现有 LLBot 连接示例与 kovi.conf.toml 不一致，未覆盖。")
else:
    with target.open("x") as file:
        file.write(content)
print(f"已准备本机 OneBot 连接配置 {config} 和 {target}，两者含相同的私密令牌。")
