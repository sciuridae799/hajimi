"""Offline grading. A tool trace, the value returned and a human judgement are separate checks."""
from collections import Counter, defaultdict
import json
from pathlib import Path
import re
from urllib.parse import unquote, urlsplit

EVENT = re.compile(r'^(?:\d+/\d+/\d+ [\d:]+ )?(PLAN|QUERY|SENSE|PRE|SHARE|PICK|GOT|DONE|RESULT) (\d+) (.*)')
URL = re.compile(r'https?://[^\s<>「」【】。，、！？（）]+')
VERDICTS = ("通过", "部分", "失败", "待核")


def decode(text):
    try:
        return json.loads(text)
    except ValueError:
        return text


def read_log(path):
    traces = defaultdict(lambda: dict(plan="", query="", answer="", calls=[], materials=[]))
    if not path.exists():
        return traces
    with path.open(errors="replace") as lines:
        for line in lines:
            match = EVENT.match(line)
            if not match:
                continue
            op, key, value = match.groups()
            t = traces[int(key)]
            if op == "RESULT":
                result = json.loads(value)
                answer = result.pop("ans")
                if not answer and result.get("face"):
                    answer = f"【QQ 原生表情 {result['face']}】"
                t.update(answer=answer, **result)
            elif op == "PLAN":
                t["plan"] = value.split()[0]
            elif op == "QUERY":
                available, _, query = value.partition(" ")
                t.update(memeAvailable=available == "true", query=decode(query))
            elif op == "SENSE":
                t["sense"] = decode(value)
            elif op in ("PRE", "SHARE"):
                t["materials"].append([op, decode(value)])
            else:
                name, _, detail = value.partition(" ")
                if op == "PICK":
                    t["calls"].append(dict(name=name, args=decode(detail)))
                else:
                    field = "status" if op == "DONE" else "output"
                    for call in reversed(t["calls"]):
                        if call["name"] == name and field not in call:
                            call[field] = detail if field == "status" else str(decode(detail))
                            break
    return traces


def urls(s):
    return [unquote(url.rstrip(').,;:！】\x60」*"\'')) for url in URL.findall(s)]


def ref_urls(previous, rank, shown=None):
    result = set()
    positions = defaultdict(set)
    answer = previous.get("answer", "")
    for call in previous.get("calls", []):
        if call["name"] != "qq_feeds":
            continue
        for line in call.get("output", "").splitlines():
            if line.startswith(f"{rank}. "):
                result.update(urls(line))
            if shown and re.match(r"^\d+\. ", line):
                title = re.split(r" · | https?://", line.split(". ", 1)[1], 1)[0].strip()
                if title and title in answer:
                    positions[answer.index(title)].update(urls(line))
    # 追问展示顺序时，用回答里能对上的原题处理跳号、重排和重复获取。
    # 标题被翻译或改写时保留用例指定的原榜位置。
    if shown and 0 < shown <= len(positions):
        matches = positions[sorted(positions)[shown - 1]]
        if len(matches) == 1:
            return matches
    return result


def grade(case, j, trace, previous):
    exp = case["turns"][j]
    checks = {}
    if "err" not in trace or trace["err"]:
        return {"完成": False}
    calls = trace["calls"]
    answer = trace["answer"]
    compact = re.sub(r"\s+", "", answer).lower()
    checks["回复"] = bool(compact or trace["img"])
    checks["图片数量"] = trace["img"] == exp.get("images", 0)
    pages = [c.get("output", "") for c in calls if c["name"] == "read_page"]
    if pages:
        checks["网页有正文"] = any(p.startswith("以下是网页资料") for p in pages)
    if "tool" in exp:
        checks["选工具"] = any(c["name"] == exp["tool"] for c in calls)
    if "any" in exp:
        checks["回答含预期值"] = any(x.lower() in compact for x in exp["any"])
    if "exclude" in exp:
        checks["未出现受限值"] = exp["exclude"].lower() not in compact
    if exp.get("quiet"):
        checks["无额外调用"] = not (calls or trace["materials"] or trace["plan"] in ("web", "news", "meme"))
    if "feeds" in exp:
        selected = [c for c in calls if c["name"] == "qq_feeds" and isinstance(c["args"], dict)]
        def sites(calls):
            return {c["args"].get("site") for c in calls}
        checks["选齐榜源"] = set(exp["feeds"]) <= sites(selected)
        checks["各榜有数据"] = set(exp["feeds"]) <= sites(
            c for c in selected if c.get("status") == "ok" and "\n1. " in c.get("output", ""))
    if "reuse" in exp:
        refs = ref_urls(previous, exp["reuse"], exp.get("shown"))
        returned = set(urls(answer))
        checks["有原始链接"] = bool(refs)
        checks["追问链接一致"] = bool(returned) and returned <= refs
    if "url" in exp:
        def matches(u, target):
            host, _, prefix = target.partition("/")
            try:
                parsed = urlsplit(u)
                actual = parsed.hostname or ""
                return (actual == host or actual.endswith("." + host)) and parsed.path.startswith("/" + prefix)
            except ValueError:
                return False
        checks["目标网址"] = any(matches(u, v) for v in exp["url"].split("|") for u in urls(answer))
    return checks


def collect(root, reviews):
    spec = json.loads((root / "manifest.json").read_text())
    for repeat in range(1, spec["rounds"] + 1):
        traces = read_log(root / f"round-{repeat}.log")
        for i, case in enumerate(spec["cases"], 1):
            for j, turn in enumerate(case["turns"]):
                key = i * 10 + j
                trace = traces[key]
                row_id = f"{root.name}/{case['id']}/{j+1}/{repeat}"
                checks = grade(case, j, trace, traces.get(key-1, {}))
                verdict = reviews.get(row_id, {})
                if verdict and (verdict["answer"] != trace["answer"] or verdict["question"] != turn["text"]
                                or verdict["profile"] != spec["profile"] or verdict["context"] != case["turns"][:j]):
                    raise ValueError("复核与本次输入或回答不匹配 " + row_id)
                manual = verdict.get("verdict", "待核" if turn.get("review") else "")
                if manual and manual not in VERDICTS:
                    raise ValueError("无效结论 " + row_id)
                bad = [name for name, passed in checks.items() if not passed]
                state = manual or ("偏离" if bad else "通过" if len(checks) > 2 or "images" in turn else "观察")
                if "err" not in trace:
                    state = "未执行"
                elif trace["err"]:
                    state = "执行错误"
                elif not checks.get("回复"):
                    state = "无回复"
                if j and any("err" not in traces[k] or traces[k]["err"]
                             for k in range(i*10, key)) and state not in ("未执行","执行错误"):
                    state = "前文中断"
                yield dict(uid=row_id, run=root.name, profile=spec["profile"], repeat=repeat,
                           case=case["id"], suite=case["suite"], category=case["category"],
                           turn=j+1, expected=turn, context=case["turns"][:j], trace=trace, checks=checks,
                           state=state, review=manual, note=verdict.get("note", ""))


def report(folders, out, review_file):
    reviews = json.loads(review_file.read_text()) if review_file else {}
    rows = [row for folder in folders for row in collect(folder, reviews)]
    if len(set(r["uid"] for r in rows)) != len(rows):
        raise ValueError("不同批次的目录名须唯一")
    if not rows:
        raise ValueError("没有可汇总的用例")
    out.mkdir(parents=True, exist_ok=True)
    groups = defaultdict(list)
    # 不同轮次、版本的同一编号必须描述同一对话，避免把变更过的输入混为版本差异。
    inputs = {}
    for r in rows:
        identity = (r["case"], r["turn"])
        value = (r["expected"], r["context"])
        if inputs.setdefault(identity, value) != value:
            raise ValueError("同一编号的对话或预期已变化，请使用新的用例编号 " + r["case"])
    for r in rows:
        groups[r["profile"], r["suite"]].append(r)
    summary = []
    for (profile, suite), group in sorted(groups.items()):
        states = Counter(r["state"] for r in group)
        stats = {}
        for name in sorted({k for r in group for k in r["checks"]}):
            values = [r["checks"][name] for r in group if name in r["checks"]]
            stats[name] = [sum(values), len(values)]
        print(profile, suite, len(group), dict(states))
        by_question = defaultdict(list)
        for row in group:
            by_question[row["case"], row["turn"]].append(row["state"])
        stability = Counter()
        for answers in by_question.values():
            if len(answers) < 2 or not set(answers) <= {"通过", "部分", "失败", "偏离", "无回复"}:
                continue
            passed = answers.count("通过")
            stability["全通过" if passed == len(answers) else "有波动" if passed else "均未通过"] += 1
        summary.append(dict(profile=profile, suite=suite, states=states, checks=stats, stability=stability))
    for name, value in [("results", rows), ("summary", summary)]:
        (out / (name + ".json")).write_text(json.dumps(value, ensure_ascii=False, indent=2))
    template = Path(__file__).with_name("report.html").read_text()
    embedded = json.dumps(rows, ensure_ascii=False).replace("<", "\\u003c")
    (out / "index.html").write_text(template.replace("/*DATA*/", embedded))
