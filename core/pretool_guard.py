"""Antigravity PreToolUse, scoped to this turn and its configured approvals."""
import json
import os
import pathlib
import sys
import re
import subprocess

def allowed():
    root = pathlib.Path(os.environ["HAJIMI_GUEST_MEDIA_DIR"]).resolve(strict=True)
    call = json.load(sys.stdin)["toolCall"]
    args = call["args"]
    name = call["name"]
    scope = os.environ.get("MON3TR_SCOPE")
    if scope and name in {"search_web", "generate_image"}:
        if name == "generate_image":
            label = args.get("ImageName") or args.get("image_name") or ""
            if not isinstance(label, str) or "/" in label or "\\" in label or ".." in label:
                return False
            for key in ("ImagePaths", "image_paths"):
                refs = args.get(key) or []
                if isinstance(refs, str):
                    refs = json.loads(refs) if refs.lstrip().startswith("[") else [refs]
                if not isinstance(refs, list):
                    return False
                for ref in refs:
                    file = (root / ref).resolve(strict=True)
                    if file.parent != root / "media" or not file.is_file():
                        return False
            op, payload = "_image", {}
        else:
            if set(args) not in ({"Query"}, {"query"}):
                return False
            op, payload = "_search", args
        check = subprocess.run([sys.executable, "-I", scope, op, json.dumps(payload)],
                               capture_output=True, text=True, timeout=6)
        return check.returncode == 0 and check.stdout.strip() == "allow"
    if name in {"run_command", "command"}:
        cmd = args.get("CommandLine") or args.get("command")
        if scope and isinstance(cmd, str) and re.fullmatch(
                re.escape(scope) + r" [a-z][a-z0-9_]* '[^'\r\n]*'", cmd):
            # 仅允许一个绝对路径和一个单引号包裹的 JSON 对象。
            return isinstance(json.loads(cmd.split(" ", 2)[2][1:-1]), dict)
        cwd = pathlib.Path(args.get("Cwd") or args.get("cwd") or root).resolve(strict=True)
        return cwd == root and bool(cmd) and cmd in json.loads(os.getenv("MON3TR_COMMANDS", "[]"))
    path = args.get("Path") or args.get("AbsolutePath") or args.get("TargetFile") or args.get("file_path") or args.get("path")
    if not path:
        return False
    p = (root / path).resolve()
    rel = p.relative_to(root)
    if len(rel.parts) > 1 and rel.parts[0] == "output" and os.getenv("MON3TR_OUTPUT"):
        return name in {"write_file", "write_to_file", "edit_file", "replace_file_content", "read_file", "view_file"}
    if name not in {"read_file", "view_file", "view_file_outline"}:
        return False
    if not p.is_file():
        return False
    return (len(rel.parts) >= 3 and rel.parts[0] == "skills" and p.suffix.lower() in {".md", ".txt"}) or (
        len(rel.parts) == 2 and rel.parts[0] == "media" and p.suffix in {".jpg", ".png", ".gif", ".webp"}
    )

try:
    ok = allowed()
except (KeyError, ValueError, OSError, TypeError, AttributeError, RuntimeError, subprocess.SubprocessError):
    ok = False
print(json.dumps({"decision":"allow"} if ok else {"decision":"deny", "reason":"超出本轮已授权的工具或目录。"}))
