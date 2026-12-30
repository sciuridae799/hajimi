"""本机 QQ 收发联调。依赖 websockets 15，仅读写临时配置。"""
import base64
import json
import signal
import subprocess
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

from websockets.exceptions import ConnectionClosed
from websockets.sync.server import serve

root = Path(__file__).resolve().parents[1]
exe = root / "bin/hajimi"
requests, replies, actions = [], [], []
mode = "probe"


class Model(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        requests.append(body)
        last = body["messages"][-1]
        message = {"role": "assistant", "content": "测试回复"}
        if last["content"] == "图文 owner/test.png":
            message["content"] = "上[image:owner/test.png]中[image:owner/test.png]下"
        if last["content"] == "分条":
            message["content"] = "第一条[[split]]第二条"
        if last["content"] == "工具":
            message["tool_calls"] = [
                {"id": str(i), "type": "function", "function": {
                    "name": "read_text", "arguments": json.dumps({"path": path})}}
                for i, path in enumerate(["public/test.txt", "owner/private.txt", "public/../owner/private.txt", "public/link"])]
        data = json.dumps({"choices": [{"message": message}]}).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def msg(mid, text="", user=7, group=0, segments=()):
    parts = list(segments) + [{"type": "text", "data": {"text": text}}]
    return dict(time=1234567, self_id=99, post_type="message", user_id=user, sender={"user_id": user},
                message_id=mid, message_type="group" if group else "private", group_id=group or None,
                sub_type="normal" if group else "friend", message=parts, raw_message=text, font=0)


def media(kind):
    return [{"type": kind, "data": {"file": "sample", "name": "sample.txt"}}]


def wait_for(count):
    for _ in range(100):
        if len(replies) >= count:
            return
        time.sleep(.03)
    raise AssertionError((count, replies, actions))


def onebot(sock):
    assert sock.request.headers["Authorization"] == "Bearer local-test"
    assert sock.request.path == "/"
    try:
        for raw in sock:
            call = json.loads(raw)
            action = call["action"]
            actions.append(action)
            data = {
                "get_friend_list": [{"user_id":8,"nickname":"**原文**[[split]]尾部","secret":"omit"}],
                "get_login_info": {"user_id": 99, "nickname": "测试"},
                "get_msg": {"message_id": 81, "group_id": 42, "user_id": 8, "message": "原消息"},
                "fetch_ptt_text": {"text": "语音样本"},
                "get_file": {"base64": base64.b64encode("文件正文".encode()).decode()},
                "get_image": {"base64": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="},
            }.get(action, {"message_id": 733})
            if action.startswith("send"):
                replies.append(call["params"])
            sock.send(json.dumps(dict(status="ok", retcode=0, data=data, echo=call["echo"])))
    except ConnectionClosed:
        pass


def run(d, env):
    global mode
    for option in ["--check", "--probe", "--listen"]:
        mode = option
        subprocess.run([exe, option], cwd=d, env=env, check=True, timeout=6)
        for _ in range(100):
            if not event_socket.is_set():
                break
            time.sleep(.01)
        assert not replies and not requests and not (d / "data").exists()
    mode = "chat"
    for folder in ["owner", "public"]:
        (d / "data/tools" / folder).mkdir(parents=True)
    (d / "data/tools/public/test.txt").write_text("公开资料")
    (d / "data/tools/owner/private.txt").write_text("私有资料")
    (d / "data/tools/public/link").symlink_to("../owner/private.txt")
    (d / "data/tools/owner/test.png").write_bytes(base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="))
    (d / "data/peers").mkdir()
    (d / "data/peers/private_7.toml").write_text('voice_mode="text_only"\n')
    bot = subprocess.Popen([exe], cwd=d, env=env)
    try:
        wait_for(4)
        time.sleep(.35)
        assert len(replies) == 4 and len(requests) == 5, (replies, len(requests))
        inputs = [r["messages"][-1]["content"] for r in requests]
        assert inputs[0] == "第一句\n第二句", inputs
        assert "背景" in inputs[1] and "当前问题" in inputs[1]
        assert replies[1]["group_id"] == 42 and str(replies[1]["message"][0]["data"]["id"]) == "8"
        assert inputs[2][1]["type"] == "image_url"
        assert "语音样本" in inputs[2][2]["text"] and "文件正文" in inputs[2][3]["text"]
        assert actions.count("get_image") == 1
        assert "get_record" not in actions and actions.count("fetch_ptt_text") == 1
        assert [m["content"] for m in requests[-1]["messages"][-4:]] == ["公开资料"] + ["工具或路径未授权"] * 3
        chats = json.loads((d / "data/sessions.json").read_text())["chats"]
        assert {k: v[0]["messages"] for k, v in chats.items()} == {"qq:guest:private:7": 3, "qq:group:42": 1}
        assert "set_input_status" in actions
        wait_for(6)
        segments = replies[4]["message"]
        assert [item["type"] for item in segments] == ["text","image","text","image","text"], segments
        assert [item["data"]["text"] for item in segments[::2]] == list("上中下")
        raw = replies[5]["message"]
        assert len(raw) == 1 and raw[0]["type"] == "text", raw
        row = json.loads(raw[0]["data"]["text"])["items"][0]
        assert row["nickname"] == "**原文**[[split]]尾部" and "secret" not in row
        wait_for(7)
        assert replies[6]["group_id"] == 42 and str(replies[6]["message"][0]["data"]["id"]) == "81"
        wait_for(10)
        assert [r["message"][0]["data"]["text"] for r in replies[7:10]] == ["第一条", "第二条", "测试回复"], replies[7:]
        print("QQ 联调通过，已检查访客、群聊、管理员、输入状态、图文顺序、JSON 原文、仅转写、原消息引用和连续分条顺序。")
    finally:
        if bot.poll() is None:
            bot.send_signal(signal.SIGINT)
        bot.wait(timeout=5)


def connection(sock):
    # Kovi 先建立 API 连接，登录成功后再建立事件连接。
    if not event_socket.is_set():
        event_socket.set()
        try:
            onebot(sock)
        finally:
            event_socket.clear()
        return
    send = lambda v: sock.send(json.dumps(v))
    time.sleep(.25)
    if mode == "--listen":
        send(msg(1, "/a status"))
    else:
        send(msg(1, "第一句"))
        time.sleep(.03)
        send(msg(1, "第一句"))
        send(msg(2, "第二句"))
        send(msg(3, "未授权", user=12, segments=media("image")))
        send(msg(4, "自己", user=99))
        wait_for(1)
        send(msg(5, "撤回"))
        time.sleep(.025)
        send(dict(time=1234567, post_type="notice", notice_type="friend_recall", self_id=99, user_id=7, message_id=5))
        send(msg(6, "背景", group=42, user=8))
        send(msg(7, "别群", group=43))
        time.sleep(.05)
        send(msg(8, "当前问题", group=42, segments=[{"type": "at", "data": {"qq": "99"}}]))
        wait_for(2)
        send(msg(9, segments=media("image") + media("record") + media("file")))
        wait_for(3)
        send(msg(10, "工具"))
        wait_for(4)
        time.sleep(.65)
        send(msg(11, "图文 owner/test.png", user=17))
        wait_for(5)
        send(msg(12, "/a QQ 好友 --json", user=17))
        wait_for(6)
        send(msg(13, group=42, segments=[{"type":"reply","data":{"id":"81"}},{"type":"at","data":{"qq":"99"}}]))
        wait_for(7)
        send(msg(14, "分条", user=17))
        wait_for(8)
        send(msg(15, "下一轮", user=17))
    try:
        for _ in sock:
            pass
    except ConnectionClosed:
        pass


event_socket = threading.Event()
http = ThreadingHTTPServer(("127.0.0.1", 0), Model)
threading.Thread(target=http.serve_forever, daemon=True).start()
with serve(connection, "127.0.0.1", 0) as ws, tempfile.TemporaryDirectory() as tmp:
    threading.Thread(target=ws.serve_forever, daemon=True).start()
    d = Path(tmp)
    kovi = (root / "kovi.conf.example.toml").read_text()
    (d / "kovi.conf.toml").write_text(kovi.replace("3001", str(ws.socket.getsockname()[1])).replace("change-me-to-a-strong-random-token", "local-test"))
    (d / "hajimi.toml").write_text("""owner_qq=[17]
allowed_users=[7]
allowed_groups=[42]
group_context_groups=[42]
debounce_text_ms=150
debounce_media_ms=150
[tools]
enabled=true
""")
    run(d, dict(HOME=tmp, PATH="/usr/bin:/bin", OPENAI_API_KEY="local", OPENAI_API_BASE=f"http://127.0.0.1:{http.server_port}", RUST_LOG="warn"))
http.shutdown()
