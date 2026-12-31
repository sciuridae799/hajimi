"""Exercise the offline report with mixed turns, retries and a missing third run."""
import json
from score import collect, ref_urls, report


def check(tmp):
    items = {"name": "qq_feeds", "output": "1. 甲 https://example.org/a\n3. 乙 · 5 points https://example.org/b"}
    previous = {"calls": [items, items], "answer": "甲、乙"}
    assert ref_urls(previous, 2, shown=2) == {"https://example.org/b"}
    assert not ref_urls(previous, 2)
    previous["answer"] = "乙、甲"
    assert ref_urls(previous, 3, shown=2) == {"https://example.org/a"}
    folder = tmp / "offline"
    folder.mkdir()
    case = dict(id="sample", suite="feeds", category="追问链接", turns=[
        {"as": "member", "text": "榜首", "feeds": ["B站热搜"]},
        {"as": "member", "text": "把上个词的网址发来", "reuse": 1, "quiet": True}])
    spec = dict(cases=[case], profile="baseline", rounds=3)
    (folder / "manifest.json").write_text(json.dumps(spec))
    target = "https://search.bilibili.com/all?keyword=%E4%B9%A6"
    for i in (1, 2):
        body = json.dumps("榜单\n1. 书 " + target)
        answers = ["书", target if i == 1 else target.partition("?")[0]]
        log = ['PICK 10 qq_feeds {"site":"B站热搜"}', f'GOT 10 qq_feeds {body}', 'DONE 10 qq_feeds ok']
        for j, answer in enumerate(answers):
            result = dict(img=0, ms=1, ans=answer, err=False)
            log.append(f'RESULT {10+j} ' + json.dumps(result))
        (folder / f"round-{i}.log").write_text("\n".join(log))
    rows = list(collect(folder, {}))
    assert [r["state"] for r in rows] == ["通过", "通过", "通过", "偏离", "未执行", "未执行"]
    assert rows[3]["checks"]["追问链接一致"] is False
    report([folder], tmp / "report", None)
    print("离线检查通过，缺失轮次和截断链接均已识别。")
