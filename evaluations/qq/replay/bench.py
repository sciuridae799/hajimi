"""Multi-turn evaluation for the QQ bot. Only 'run' uses remote services."""
import argparse
import datetime
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
DEFAULT_PROFILE = "full"
ROLES = {"owner": "7", "member": "8", "private": "9"}


def corpus(suites):
    cases = []
    for suite in suites.split(","):
        path = HERE / "cases" / (suite + ".jsonl")
        if path not in (HERE / "cases").glob("*.jsonl"):
            raise ValueError("找不到用例集 " + suite)
        for line in path.read_text().splitlines():
            case = json.loads(line)
            if not 1 <= len(case["turns"]) <= 10:
                raise ValueError("每组须为 1–10 轮 " + case["id"])
            for turn in case["turns"]:
                if turn["as"] not in ROLES or not turn["text"].strip():
                    raise ValueError(case["id"])
            cases.append(dict(case, suite=suite))
    if len(set(c["id"] for c in cases)) != len(cases):
        raise ValueError("重复用例编号")
    return cases


def schedule(cases):
    return [[ROLES[t["as"]] + t["text"] for t in c["turns"]] for c in cases]


def run(args, binary):
    cases = corpus(args.suites)
    if args.only:
        ids = set(args.only.split(","))
        cases = [c for c in cases if c["id"] in ids]
        if len(cases) != len(ids):
            raise ValueError("用例编号不在所选集合内")
    if args.retry:
        from score import collect
        failed = {r["case"] for r in collect(args.retry, {}) if r["state"] in ("未执行", "执行错误", "无回复", "前文中断")}
        cases = [c for c in cases if c["id"] in failed]
        if not cases:
            sys.exit("所选集合没有中断或空回复的会话")
    meta = json.loads(binary.with_suffix(".profile.json").read_text())
    root = args.root.resolve()
    out = args.out.resolve()
    if not os.getenv("DEEPSEEK_API_KEY"):
        sys.exit("请设置 DEEPSEEK_API_KEY")
    if not (root / "data/SOUL.md").is_file() or not (root / "scripts/core/memescope").is_file():
        sys.exit("--root 请指向含 data/SOUL.md 和 scripts/core/memescope 的运行目录")
    out.mkdir(parents=True, exist_ok=False)
    info = dict(meta, cases=cases, rounds=args.rounds, parallel=args.parallel,
                started=datetime.datetime.now().astimezone().isoformat())
    (out / "manifest.json").write_text(json.dumps(info, ensure_ascii=False, indent=2))
    inputs = out / "questions.json"
    inputs.write_text(json.dumps(schedule(cases), ensure_ascii=False))
    print(f"{meta['profile']} · {len(cases)} 组 · {sum(len(c['turns']) for c in cases)} 轮 × {args.rounds}", flush=True)
    env = dict(os.environ, MON3TR_SYNTHETIC_EVAL="1", RUN_ROOT=str(root / "data"),
               SCENARIOS=str(inputs), HAJIMI_FEEDS="1")
    failed = False
    for i in range(1, args.rounds + 1):
        path = out / f"round-{i}.log"
        with path.open("w") as log:
            result = subprocess.run([str(binary.resolve()), "-test.v", "-test.run=^TestFeedsFlow$",
                                     f"-test.parallel={args.parallel}", "-test.timeout=0"],
                                    env=env, cwd=root, stdout=log, stderr=subprocess.STDOUT,
                                    stdin=subprocess.DEVNULL)
        print(f"第 {i} 次执行结束，进程退出码 {result.returncode}", flush=True)
        if result.returncode:
            failed = True
    from score import report
    report([out], out / "report", None)
    if failed:
        sys.exit("有回放进程出错，已保留明细。")


def positive(s):
    value = int(s)
    if value < 1:
        raise argparse.ArgumentTypeError("须为正整数")
    return value


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    sub.add_parser("list", help="列出用例规模，不访问网络")
    sub.add_parser("check", help="离线验证编译与打分，不调用真实模型")
    build = sub.add_parser("build", help="在源码目录构建隔离测试程序")
    build.add_argument("--profile", choices=["baseline", "planner", "full"], default=DEFAULT_PROFILE)
    build.add_argument("--binary", type=Path, required=True)
    build.add_argument("--linux", action="store_true")
    test = sub.add_parser("run", help="执行真实模型请求，会产生 API 费用")
    test.add_argument("--root", type=Path, required=True)
    test.add_argument("--binary", type=Path, help="已有评测程序，默认从当前源码构建")
    test.add_argument("--suites", required=True)
    test.add_argument("--retry", type=Path, help="仅重放上批缺失、出错或空回复所在的完整会话")
    test.add_argument("--only", help="逗号分隔的用例编号")
    test.add_argument("--out", type=Path, required=True)
    test.add_argument("--rounds", type=positive, default=3)
    test.add_argument("--parallel", type=positive, default=4)
    view = sub.add_parser("report", help="合并或离线重算评测")
    view.add_argument("folders", type=Path, nargs="+")
    view.add_argument("--out", type=Path, required=True)
    view.add_argument("--review", type=Path)
    args = parser.parse_args()
    if args.action == "list":
        for f in sorted((HERE / "cases").glob("*.jsonl")):
            cases = corpus(f.stem)
            print(f"{f.stem:12} {len(cases):3} 组 {sum(len(c['turns']) for c in cases):3} 轮")
    elif args.action == "check":
        from compile_replay import build
        from selfcheck import check
        with tempfile.TemporaryDirectory() as tmp:
            binary = Path(tmp) / "trial"
            build(binary, DEFAULT_PROFILE)
            check(Path(tmp))
    elif args.action == "report":
        from score import report
        report(args.folders, args.out, args.review)
    elif args.action == "build":
        from compile_replay import build
        build(args.binary, args.profile, args.linux)
    elif args.binary:
        run(args, args.binary)
    else:
        from compile_replay import build
        with tempfile.TemporaryDirectory() as tmp:
            binary = Path(tmp) / "trial"
            build(binary, DEFAULT_PROFILE)
            run(args, binary)


if __name__ == "__main__":
    main()
