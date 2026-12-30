#!/usr/bin/env python3
from __future__ import annotations
import json, sqlite3, threading
from pathlib import Path

SCHEMA = """
CREATE TABLE IF NOT EXISTS docs (id TEXT PRIMARY KEY, rid INTEGER NOT NULL);
CREATE VIRTUAL TABLE IF NOT EXISTS records USING fts5(
  id UNINDEXED, family UNINDEXED, url UNINDEXED,
  title, subtitle, authors_json UNINDEXED, subjects_json UNINDEXED,
  description, publish_date UNINDEXED, year UNINDEXED,
  publishers_json UNINDEXED, identifiers_json UNINDEXED,
  work_titles UNINDEXED, text,
  tokenize='unicode61 remove_diacritics 2'
);
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT);
"""
INSERT = "INSERT INTO records(rowid,id,family,url,title,subtitle,authors_json,subjects_json,description,publish_date,year,publishers_json,identifiers_json,work_titles,text) VALUES (" + ",".join(["?"]*15) + ")"

def fnv64a(data: bytes) -> int:
    h = 0xcbf29ce484222325
    for b in data:
        h ^= b
        h = (h * 0x100000001b3) & 0xFFFFFFFFFFFFFFFF
    return h

def shard_for_key(key: str, shards: int) -> int:
    return fnv64a(key.encode()) % shards

def db_path(search_root: Path, family: str, shard: int) -> Path:
    return search_root / f"{family}-{shard:03d}.sqlite"

def connect(path: Path, bulk: bool = False) -> sqlite3.Connection:
    c = sqlite3.connect(str(path), timeout=120)
    if bulk:
        c.execute("PRAGMA journal_mode=OFF")
        c.execute("PRAGMA synchronous=OFF")
        c.execute("PRAGMA locking_mode=EXCLUSIVE")
    else:
        c.execute("PRAGMA journal_mode=WAL")
        c.execute("PRAGMA synchronous=NORMAL")
    c.execute("PRAGMA temp_store=MEMORY")
    c.execute("PRAGMA cache_size=-131072")
    return c

def init_db(path: Path, bulk: bool = False) -> sqlite3.Connection:
    path.parent.mkdir(parents=True, exist_ok=True)
    c = connect(path, bulk=bulk)
    c.executescript(SCHEMA)
    return c

def row_values(row: dict):
    def lst(k):
        v = row.get(k)
        return [] if v is None else v
    def txt(k):
        v = row.get(k)
        return "" if v is None else v
    return (
        txt("id"), txt("family"), txt("url"),
        txt("title"), txt("subtitle"),
        json.dumps(lst("authors"), ensure_ascii=False),
        json.dumps(lst("subjects"), ensure_ascii=False),
        txt("description"), txt("publish_date"), txt("year"),
        json.dumps(lst("publishers"), ensure_ascii=False),
        json.dumps(lst("identifiers"), ensure_ascii=False),
        " | ".join(lst("work_titles")), txt("text"),
    )

def bulk_insert_rows(conn: sqlite3.Connection, rows, next_rid: int, batch: int = 5000):
    cur = conn.cursor()
    docs_buf = []; rec_buf = []
    n = 0
    for r in rows:
        next_rid += 1
        rid = next_rid
        vals = row_values(r)
        docs_buf.append((vals[0], rid))
        rec_buf.append((rid,) + vals)
        if len(rec_buf) >= batch:
            cur.executemany("INSERT INTO docs(id,rid) VALUES (?,?)", docs_buf)
            cur.executemany(INSERT, rec_buf)
            conn.commit()
            n += len(rec_buf); docs_buf = []; rec_buf = []
    if rec_buf:
        cur.executemany("INSERT INTO docs(id,rid) VALUES (?,?)", docs_buf)
        cur.executemany(INSERT, rec_buf)
        conn.commit()
        n += len(rec_buf)
    return n, next_rid

def insert_rows(conn: sqlite3.Connection, rows, batch: int = 2000) -> int:
    cur = conn.cursor()
    row = cur.execute("SELECT COALESCE(MAX(rid),0) FROM docs").fetchone()
    max_rid = int(row[0]) if row else 0
    n = 0
    buf_docs = []; buf_rec = []
    def flush():
        nonlocal n
        if not buf_rec: return
        cur.executemany("INSERT OR REPLACE INTO docs(id,rid) VALUES (?,?)", buf_docs)
        cur.executemany(INSERT, buf_rec)
        n += len(buf_rec)
        buf_docs.clear(); buf_rec.clear()
    for r in rows:
        rid_str = r.get("id", "")
        existing = cur.execute("SELECT rid FROM docs WHERE id=?", (rid_str,)).fetchone()
        if existing:
            rid = int(existing[0])
            cur.execute("DELETE FROM records WHERE rowid=?", (rid,))
        else:
            max_rid += 1
            rid = max_rid
        vals = row_values(r)
        buf_docs.append((vals[0], rid))
        buf_rec.append((rid,) + vals)
        if len(buf_rec) >= batch:
            flush()
    flush()
    conn.commit()
    return n

def delete_ids(conn: sqlite3.Connection, ids) -> int:
    cur = conn.cursor()
    n = 0
    for rid_str in ids:
        row = cur.execute("SELECT rid FROM docs WHERE id=?", (rid_str,)).fetchone()
        if row:
            cur.execute("DELETE FROM records WHERE rowid=?", (int(row[0]),))
            cur.execute("DELETE FROM docs WHERE id=?", (rid_str,))
            n += 1
    conn.commit()
    return n

def encode_row_dict(row: dict) -> dict:
    return {
        "id": row.get("id", ""), "family": row.get("family", ""), "url": row.get("url", ""),
        "title": row.get("title", ""), "subtitle": row.get("subtitle", ""),
        "authors": row.get("authors", []), "subjects": row.get("subjects", []),
        "description": row.get("description", ""), "publish_date": row.get("publish_date", ""),
        "year": row.get("year", ""), "publishers": row.get("publishers", []),
        "identifiers": row.get("identifiers", []), "work_titles": row.get("work_titles", []),
        "text": row.get("text", ""),
    }

def sanitize_query(q: str) -> str:
    import re
    toks = []
    for t in re.findall(r"[0-9A-Za-z_]+", q)[:16]:
        toks.append(t + "*")
    return " AND ".join(toks)

def decode_result(row):
    (rid, fam, url, title, subtitle, authors, subjects, desc, pdate, year,
     pubs, ids, wtitles, rank) = row
    try: authors = json.loads(authors) if authors else []
    except Exception: authors = []
    try: subjects = json.loads(subjects) if subjects else []
    except Exception: subjects = []
    try: pubs = json.loads(pubs) if pubs else []
    except Exception: pubs = []
    try: ids = json.loads(ids) if ids else []
    except Exception: ids = []
    return {"id": rid, "family": fam, "url": url, "title": title, "subtitle": subtitle,
            "authors": authors, "subjects": subjects, "description": desc,
            "publish_date": pdate, "year": year, "publishers": pubs,
            "identifiers": ids, "work_titles": wtitles.split(" | ") if wtitles else [],
            "rank": rank}

SELECT_COLS = "id,family,url,title,subtitle,authors_json,subjects_json,description,publish_date,year,publishers_json,identifiers_json,work_titles,bm25(records)"

_tls = threading.local()


def _read_conn(path: Path):
    cache = getattr(_tls, "conns", None)
    if cache is None:
        cache = {}
        _tls.conns = cache
    key = str(path)
    c = cache.get(key)
    if c is None:
        c = sqlite3.connect(f"file:{path}?mode=ro", uri=True, timeout=60)
        c.execute("PRAGMA query_only=ON")
        cache[key] = c
    return c


def _query_shard(task):
    search_root, fq, fam, s, limit = task
    p = db_path(Path(search_root), fam, s)
    if not p.exists():
        return 0, []
    total = 0
    rows = []
    try:
        c = _read_conn(p)
        try:
            total = c.execute("SELECT count(*) FROM records WHERE records MATCH ?", (fq,)).fetchone()[0]
        except sqlite3.OperationalError:
            pass
        cur = c.execute(f"SELECT {SELECT_COLS} FROM records WHERE records MATCH ? ORDER BY bm25(records) LIMIT ?", (fq, limit))
        rows = cur.fetchall()
    except sqlite3.OperationalError as e:
        if "no such table" not in str(e):
            raise
    return total, rows

def query_search(search_root: Path, shards: int, q: str, family: str = "", page: int = 1, per_page: int = 20, executor=None, workers: int = 8):
    fq = sanitize_query(q)
    if not fq:
        return {"query": q, "total": 0, "page": page, "per_page": per_page, "results": []}
    fams = [family] if family in ("works", "authors", "books") else ["works", "authors", "books"]
    tasks = [(str(search_root), fq, fam, s, per_page * 4) for fam in fams for s in range(shards)]
    if executor is not None:
        out = list(executor.map(_query_shard, tasks))
    elif workers and len(tasks) > 1:
        import concurrent.futures
        with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as ex:
            out = list(ex.map(_query_shard, tasks))
    else:
        out = [_query_shard(t) for t in tasks]
    rows = []
    total = 0
    for t, rs in out:
        total += t
        rows.extend(rs)
    rows.sort(key=lambda r: r[13])
    off = max(0, (page - 1) * per_page)
    sliced = rows[off:off + per_page]
    return {"query": q, "total": total, "page": page, "per_page": per_page,
            "results": [decode_result(r) for r in sliced]}
