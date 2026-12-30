#!/usr/bin/env python3
"""One request to the current turn's local QQ dispatcher."""
import json
import pathlib
import socket
import sys

def request(path, name, args):
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as client:
        client.settimeout(120)
        client.connect(str(pathlib.Path(path).with_name("turn.sock")))
        client.sendall(json.dumps({"name": name, "args": args}, ensure_ascii=False).encode() + b"\n")
        with client.makefile("r", encoding="utf-8") as f:
            return json.load(f)

if __name__ == "__main__":
    try:
        _, name, raw = sys.argv
        print(request(__file__, name, json.loads(raw)))
    except (OSError, ValueError):
        sys.exit("本轮工具不可用或参数错误。")
