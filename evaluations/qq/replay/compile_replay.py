"""Instrument a throwaway Go build. No modifications in the production source tree."""
import json
import os
from pathlib import Path
import subprocess
import tempfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]


def replace(text, before, after):
    if text.count(before) != 1:
        raise ValueError(f"评测插桩位置已变化，请核对 {before[:65]!r}")
    return text.replace(before, after)


def build(binary, profile, linux=False):
    core = ROOT / "core"
    tools = (core / "tools.go").read_text()
    plan = (core / "qq_presearch.go").read_text()
    shares = (core / "shares.go").read_text()
    # 正式代码已使用 full。只在对照版本中还原相应的旧提示。
    for edit in json.loads((HERE / "experiment.json").read_text()):
        if profile != "full" and profile != edit["stage"]:
            plan = replace(plan, edit["after"], edit["before"])

    # Record the actual return, including early schema rejection and cache hits.
    sig = "func (s toolScope) invoke(name string, args json.RawMessage) string {"
    tools = replace(tools, sig, sig.replace(" string {", " (returned string) {") + r'''
    if s.renderTurn != nil {
        id := s.renderTurn.msg.messageID
        log.Printf("PICK %d %s %s", id, name, args)
        defer func(){
            b,_:=json.Marshal(clip(returned, 6000))
            log.Printf("GOT %d %s %s",id,name,b)
            status,_:=toolOutcome(returned)
            if strings.HasPrefix(returned,"本次未执行。"){status="schema"}
            if strings.HasPrefix(returned,"当前没有这个工具"){status="denied"}
            log.Printf("DONE %d %s %s",id,name,status)
        }()
    }
''')
    plan = replace(plan, 'search_plan mode=%s duration_ms=%d", p.Mode',
                   'PLAN %d %s duration_ms=%d", t.msg.messageID, p.Mode')
    plan = replace(plan, 'switch p.Mode {\n\tcase "offline":',
                   'log.Printf("QUERY %d %t %q",t.msg.messageID,s.canLookUpMeme(),p.Query)\n'
                   'switch p.Mode {\n\tcase "offline":')
    plan = replace(plan, 'if e == nil && liveText(meaning) != "" {',
                   'log.Printf("SENSE %d %q",t.msg.messageID,meaning)\n'
                   'if e == nil && liveText(meaning) != "" {')
    plan = replace(plan, 'if ctx.Err() != nil || !s.canSearchWeb() {',
                   'b,_:=json.Marshal(clip(result,1200));log.Printf("PRE %d %s",t.msg.messageID,b)\n'
                   'if ctx.Err() != nil || !s.canSearchWeb() {')
    sig = 'func answerPublicShare(t *turn, m *modelClient, label, request, body, publicText string) (string, error) {'
    shares = replace(shares, sig, sig + '\n b,_:=json.Marshal(clip(body,1800));log.Printf("SHARE %d %s",t.msg.messageID,b)')
    with tempfile.TemporaryDirectory() as tmp:
        overlay = {str(core / "qq_replay_test.go"): str(HERE / "testdata" / "flow_test.go")}
        for name, text in [("qq_presearch.go", plan), ("tools.go", tools), ("shares.go", shares)]:
            path = Path(tmp) / name
            path.write_text(text)
            overlay[str(core / name)] = str(path)
        manifest = Path(tmp) / "overlay.json"
        manifest.write_text(json.dumps({"Replace": overlay}))
        env = os.environ.copy()
        if linux:
            env.update(GOOS="linux", GOARCH="amd64", CGO_ENABLED="0")
        subprocess.run(["go", "test", "-c", "-overlay", str(manifest), "-o",
                        str(binary.resolve()), "./core"], cwd=ROOT, env=env, check=True)
    binary.with_suffix(".profile.json").write_text(json.dumps({
        "profile": profile, "changes": [x for x in json.loads((HERE / "experiment.json").read_text())
                                         if profile in ("full", x["stage"])]
    }, ensure_ascii=False))
