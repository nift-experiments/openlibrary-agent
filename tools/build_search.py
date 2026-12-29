#!/usr/bin/env python3
"""Build sharded SQLite FTS5 search indexes in parallel from prepared source shards.

Source files are partitioned by preparation bucket b (000..255). The search
shard for every row in a source file is b % shards, matching the incremental
routing used by apply/incremental (works/authors by key bucket; editions by
primary-work bucket). Each shard database is built independently in a worker
process with bulk SQLite pragmas.
"""
from __future__ import annotations
import argparse, concurrent.futures, gzip, json, os, re, shutil, sys, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "tools"))
import search_lib as sl

FAMILIES = {
    "works": ROOT / "works-and-authors" / "generated" / "search" / "works",
    "authors": ROOT / "works-and-authors" / "generated" / "search" / "authors",
    "books": ROOT / "editions" / "generated" / "search" / "books",
}
BUCKET_RE = re.compile(r"b(\d{3})\.jsonl\.gz$")


def _build_task(args):
    out, fam, shard, files, shards = args
    p = sl.db_path(Path(out), fam, shard)
    if p.exists():
        p.unlink()
    c = sl.init_db(p, bulk=True)
    next_rid = 0
    total = 0
    cur = c.cursor()
    cur.executemany("INSERT OR REPLACE INTO meta VALUES (?,?)", [("shard", str(shard)), ("family", fam)])
    for fp in files:
        with gzip.open(fp, "rt", encoding="utf-8") as f:
            buf = []
            for line in f:
                line = line.strip()
                if not line:
                    continue
                buf.append(json.loads(line))
                if len(buf) >= 4000:
                    n, next_rid = sl.bulk_insert_rows(c, buf, next_rid, batch=4000)
                    total += n
                    buf = []
            if buf:
                n, next_rid = sl.bulk_insert_rows(c, buf, next_rid, batch=4000)
                total += n
    c.commit()
    c.execute("PRAGMA optimize")
    c.close()
    return fam, shard, total


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--shards", type=int, default=int(os.environ.get("OPENLIBRARY_SEARCH_SHARDS", "8")))
    ap.add_argument("--out", default="")
    ap.add_argument("--workers", type=int, default=0)
    a = ap.parse_args()
    if 256 % a.shards != 0 or a.shards < 1:
        raise SystemExit("--shards must divide 256 (e.g. 8, 16, 32)")
    out = Path(a.out) if a.out else ROOT / "shared" / "generated" / "search"
    out.mkdir(parents=True, exist_ok=True)
    for p in out.glob("*.sqlite*"):
        p.unlink()
    t0 = time.perf_counter()
    tasks = []
    for fam, src in FAMILIES.items():
        groups = {s: [] for s in range(a.shards)}
        files = sorted(src.glob("b*.jsonl.gz")) if src.exists() else []
        for fp in files:
            m = BUCKET_RE.search(fp.name)
            if not m:
                continue
            b = int(m.group(1))
            groups[b % a.shards].append(str(fp))
        for s in range(a.shards):
            tasks.append((str(out), fam, s, groups[s], a.shards))
    workers = a.workers or min(len(tasks), max(1, os.cpu_count() or 1))
    workers = max(1, min(workers, len(tasks)))
    counts = {}
    fam_totals = {f: 0 for f in FAMILIES}
    with concurrent.futures.ProcessPoolExecutor(max_workers=workers) as ex:
        for fam, shard, n in ex.map(_build_task, tasks):
            counts[f"{fam}-{shard:03d}"] = n
            fam_totals[fam] += n
    manifest = {"shards": a.shards, "families": fam_totals, "counts": counts,
                "workers": workers, "seconds": round(time.perf_counter() - t0, 3),
                "built": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}
    (out / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    print(json.dumps({"families": fam_totals, "workers": workers, "seconds": manifest["seconds"]}, indent=2))


if __name__ == "__main__":
    main()
