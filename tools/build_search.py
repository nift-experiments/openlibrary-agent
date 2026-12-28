#!/usr/bin/env python3
"""Build sharded SQLite FTS5 search indexes from prepared search source."""
from __future__ import annotations
import argparse, gzip, json, os, sys, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "tools"))
import search_lib as sl

FAMILIES = {
    "works": ROOT / "works-and-authors" / "generated" / "search" / "works",
    "authors": ROOT / "works-and-authors" / "generated" / "search" / "authors",
    "books": ROOT / "editions" / "generated" / "search" / "books",
}
FAMILY_KEY = {"works": "works", "authors": "authors", "books": "books"}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--shards", type=int, default=int(os.environ.get("OPENLIBRARY_SEARCH_SHARDS", "8")))
    ap.add_argument("--out", default="")
    a = ap.parse_args()
    out = Path(a.out) if a.out else ROOT / "shared" / "generated" / "search"
    if out.exists():
        for p in out.glob("*.sqlite*"):
            p.unlink()
    out.mkdir(parents=True, exist_ok=True)
    t0 = time.perf_counter()
    conns = {}
    counts = {}
    for fam in FAMILIES:
        for s in range(a.shards):
            p = sl.db_path(out, fam, s)
            conns[(fam, s)] = sl.init_db(p)
            counts[(fam, s)] = 0
    fam_totals = {f: 0 for f in FAMILIES}
    for fam, src in FAMILIES.items():
        files = sorted(src.glob("b*.jsonl.gz")) if src.exists() else []
        if not files:
            continue
        ft = time.perf_counter()
        for fp in files:
            with gzip.open(fp, "rt", encoding="utf-8") as f:
                bufs = {}
                for line in f:
                    line = line.strip()
                    if not line:
                        continue
                    row = json.loads(line)
                    key = "/" + fam + "/" + row.get("id", "")
                    s = sl.shard_for_key(key, a.shards)
                    bufs.setdefault(s, []).append(row)
                    if len(bufs[s]) >= 2000:
                        counts[(fam, s)] += sl.insert_rows(conns[(fam, s)], bufs[s])
                        fam_totals[fam] += len(bufs[s])
                        bufs[s] = []
                for s, buf in bufs.items():
                    if buf:
                        counts[(fam, s)] += sl.insert_rows(conns[(fam, s)], buf)
                        fam_totals[fam] += len(buf)
        print(f"[search] {fam}: {fam_totals[fam]} rows in {time.perf_counter()-ft:.1f}s", flush=True)
    for (fam, s), c in conns.items():
        c.execute("INSERT OR REPLACE INTO meta VALUES ('shard', ?)", (str(s),))
        c.execute("INSERT OR REPLACE INTO meta VALUES ('family', ?)", (fam,))
        c.commit()
        c.execute("PRAGMA wal_checkpoint(TRUNCATE)")
        c.close()
    manifest = {"shards": a.shards, "families": fam_totals,
                "counts": {f"{k[0]}-{k[1]:03d}": v for k, v in counts.items()},
                "seconds": round(time.perf_counter() - t0, 3),
                "built": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}
    (out / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    print(json.dumps({"families": fam_totals, "seconds": manifest["seconds"]}, indent=2))


if __name__ == "__main__":
    main()
