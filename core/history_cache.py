"""QQ 本地历史索引。一个聊天一个库，只接受 Go 核验过的行，不访问网络。"""
import json
import os
import sqlite3
import sys

os.umask(0o077)
path = sys.argv[1]
op = json.load(sys.stdin)
db = sqlite3.connect(path, timeout=5)
db.row_factory = sqlite3.Row
db.executescript("""
CREATE TABLE IF NOT EXISTS msgs(ID TEXT PRIMARY KEY, Sender TEXT, Text TEXT, Time INTEGER);
CREATE INDEX IF NOT EXISTS chronological ON msgs(Time);
CREATE TABLE IF NOT EXISTS coverage(reached INTEGER);
CREATE TABLE IF NOT EXISTS progress(anchor TEXT, synced INTEGER);
CREATE TABLE IF NOT EXISTS recalled(ID TEXT PRIMARY KEY);
""")
# 兼容旧缓存，直到重新同步前未知的同秒顺序仍沿用先前的行序。
columns = {r["name"] for r in db.execute("PRAGMA table_info(msgs)")}
if "Segments" not in columns:
    db.execute("ALTER TABLE msgs ADD COLUMN Segments TEXT")
if "Name" not in columns:
    db.execute("ALTER TABLE msgs ADD COLUMN Name TEXT NOT NULL DEFAULT ''")
if "Hint" not in columns:
    db.execute("ALTER TABLE msgs ADD COLUMN Hint INTEGER NOT NULL DEFAULT 0")
    db.execute("UPDATE msgs SET Hint=rowid")
if "Live" not in columns:
    db.execute("ALTER TABLE msgs ADD COLUMN Live TEXT")
if "LiveOnly" not in columns:
    db.execute("ALTER TABLE msgs ADD COLUMN LiveOnly INTEGER NOT NULL DEFAULT 0")
try:
    db.execute("CREATE VIRTUAL TABLE IF NOT EXISTS words USING fts5(body,tokenize='trigram')")
    indexed = True
except sqlite3.OperationalError:
    indexed = False


def add(rows, live=False):
    # 群消息优先采用 message_seq。私聊等没有序号时用同秒重叠消息校准位置。
    seconds = {}
    for row in rows:
        row.setdefault("Name", "")
        seconds.setdefault(row["Time"], []).append(row)
    for stamp, batch in seconds.items():
        existing = dict(db.execute("SELECT ID, Hint FROM msgs WHERE Time=?", (stamp,)))
        # 重叠页跨过已缓存的中段时不能给中段重新编号，否则新旧页会挤到同一位置。
        first = next((i for i, r in enumerate(batch) if r["ID"] in existing), 0)
        older = min(existing.values(), default=0) - first
        newer = max(existing.values(), default=0) + 1
        for i, row in enumerate(batch):
            hint = row.get("Seq") or existing.get(row["ID"])
            if hint is None:
                if i < first:
                    hint = older + i
                else:
                    hint = newer
                    newer += 1
            row["Hint"] = hint
    for row in rows:
        # 实时投影只来自通过群权限检查的入站文本。同步补全正文和附件时不覆盖它。
        row["Live"] = json.dumps(row, ensure_ascii=False) if live else None
        row["LiveOnly"] = int(live)
        # 旧版本缓存的正文可能在 1500 字处截断。更新原行并同步更新全文索引。
        row["Segments"] = json.dumps(row["Segments"], ensure_ascii=False) if row.get("Segments") else None
        insert = """INSERT INTO msgs (ID,Sender,Text,Time,Name,Hint,Segments,Live,LiveOnly)
            SELECT :ID,:Sender,:Text,:Time,:Name,:Hint,:Segments,:Live,:LiveOnly
            WHERE NOT EXISTS (SELECT 1 FROM recalled WHERE ID=:ID) ON CONFLICT(ID) """
        if live:
            cursor = db.execute(insert + "DO NOTHING", row)
            if not cursor.rowcount:
                db.execute("UPDATE msgs SET Live=:Live WHERE ID=:ID AND Sender=:Sender AND Live IS NULL", row)
                continue
        else:
            cursor = db.execute(insert + """DO UPDATE SET Text=excluded.Text, Sender=excluded.Sender, Name=excluded.Name, Hint=excluded.Hint,
            Time=CASE WHEN excluded.Time>0 THEN excluded.Time ELSE msgs.Time END,
            LiveOnly=0, Live=CASE WHEN msgs.Sender=excluded.Sender THEN msgs.Live END,
            Segments=CASE WHEN msgs.Sender=excluded.Sender AND msgs.Text=excluded.Text THEN COALESCE(excluded.Segments,msgs.Segments) ELSE excluded.Segments END
            WHERE msgs.LiveOnly=1 OR msgs.Text != excluded.Text OR msgs.Name != excluded.Name OR msgs.Hint != excluded.Hint OR msgs.Sender != excluded.Sender
            OR (excluded.Time>0 AND msgs.Time!=excluded.Time)
            OR (excluded.Segments IS NOT NULL AND msgs.Segments IS NOT excluded.Segments)""", row)
        if cursor.rowcount and indexed:
            changed = db.execute("SELECT rowid FROM msgs WHERE ID=?", (row["ID"],)).fetchone()
            db.execute("INSERT OR REPLACE INTO words(rowid,body) VALUES (?,?)",
                       (changed[0], row["Text"] + " " + row["Sender"] + " " + row["Name"]))


legacy = path.removesuffix(".sqlite3") + ".json"
with db:
    if os.path.exists(legacy):
        with open(legacy, encoding="utf-8") as f:
            add(json.load(f))
    if op.get("clear"):
        if indexed:
            db.execute("DELETE FROM words")
        db.execute("DELETE FROM msgs")
        db.execute("DELETE FROM progress")
        db.execute("DELETE FROM coverage")
    if op.get("recall"):
        key = (op["recall"],)
        db.execute("INSERT OR IGNORE INTO recalled VALUES (?)", key)
        if indexed:
            db.execute("DELETE FROM words WHERE rowid IN (SELECT rowid FROM msgs WHERE ID=?)", key)
        # 若游标本身刚被撤回，退到紧邻的较新消息，避免重复从最新页扫描。
        db.execute("""UPDATE progress SET anchor=(
            SELECT ID FROM msgs WHERE ID!=? AND ID NOT LIKE 'tip-%' AND LiveOnly=0
            AND (Time,Hint,rowid) > (SELECT Time,Hint,rowid FROM msgs WHERE ID=?) ORDER BY Time,Hint,rowid LIMIT 1
            ) WHERE anchor=?""", key * 3)
        db.execute("DELETE FROM msgs WHERE ID=?", key)
    add(op.get("live") or [], live=True)
    add(op.get("rows") or [])
    if op.get("synced"):
        db.execute("DELETE FROM progress")
        db.execute("DELETE FROM coverage")
        anchor = op["anchor"]
        if db.execute("SELECT 1 FROM recalled WHERE ID=?", (anchor,)).fetchone():
            anchor = next((row["ID"] for row in op["rows"] if db.execute(
                "SELECT 1 FROM msgs WHERE ID=?", (row["ID"],)).fetchone()), None)
        db.execute("INSERT INTO progress VALUES (?,?)", (anchor,op["synced"]))
    if op.get("reached"):
        db.execute("INSERT INTO coverage SELECT 1 WHERE NOT EXISTS (SELECT 1 FROM coverage)")
    if op.get("rows") or op.get("live"):
        excess = "SELECT rowid FROM msgs ORDER BY Time DESC, Hint DESC, rowid DESC LIMIT -1 OFFSET 5000"
        if indexed:
            db.execute("DELETE FROM words WHERE rowid IN (" + excess + ")")
        if db.execute("DELETE FROM msgs WHERE rowid IN (" + excess + ")").rowcount:
            db.execute("DELETE FROM coverage")
if os.path.exists(legacy):
    os.replace(legacy, legacy + ".migrated")
if op.get("writeOnly"):
    sys.exit(0)
if "restore" in op:
    rows = db.execute("""SELECT Live,Time FROM msgs WHERE Live IS NOT NULL AND ID NOT IN (SELECT ID FROM recalled)
                         ORDER BY Time DESC,Hint DESC,rowid DESC LIMIT 256 OFFSET ?""", (op["restore"],))
    # 仅用同步校正后的时间覆盖实时投影，不将同步正文或附件带进群背景。
    json.dump(dict(live=[dict(json.loads(r["Live"]), Time=r["Time"]) for r in rows]), sys.stdout, ensure_ascii=False)
    sys.exit(0)
if "check" in op:
    hidden = [key for key in op["check"] if db.execute("SELECT 1 FROM recalled WHERE ID=?", (key,)).fetchone()]
    json.dump(dict(recalled=hidden), sys.stdout)
    sys.exit(0)
query = "SELECT ID, Sender, Name, Text, Time" + (", Segments" if op.get("segments") else "") + " FROM msgs"
args = []
if op.get("id"):
    query += " WHERE ID=?"
    args.append(op["id"])
elif indexed and op.get("term"):
    query += " WHERE rowid IN (SELECT rowid FROM words WHERE words MATCH ?)"
    args.append('"' + op["term"].replace('"', '""') + '"')
count = db.execute("SELECT count(*) FROM msgs WHERE ID NOT LIKE 'tip-%'").fetchone()[0]
reached = bool(db.execute("SELECT 1 FROM coverage").fetchone())
rows = [dict(row) for row in db.execute(query + " ORDER BY Time,Hint,rowid", args)]
for row in rows:
    if row.get("Segments"):
        row["Segments"] = json.loads(row["Segments"])
pos = db.execute("SELECT anchor, synced, Time FROM progress INNER JOIN msgs ON ID=anchor").fetchone()
anchor, synced, oldest = pos or ("", 0, 0)
covered = []
if anchor and op.get("progress"):
    covered = [r[0] for r in db.execute("""SELECT ID FROM msgs WHERE (Time,Hint,rowid) >=
        (SELECT Time,Hint,rowid FROM msgs WHERE ID=?) AND ID NOT LIKE 'tip-%' AND LiveOnly=0
        ORDER BY Time,Hint,rowid""", (anchor,))]
recalled = [r[0] for r in db.execute("SELECT ID FROM recalled")] if op.get("progress") else []
json.dump(dict(recalled=recalled, covered=covered, anchor=anchor, synced=synced, oldest=oldest, rows=rows, count=count, reached=reached, indexed=indexed), sys.stdout, ensure_ascii=False)
