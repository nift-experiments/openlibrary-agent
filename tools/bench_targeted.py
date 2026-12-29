#!/usr/bin/env python3
"""Benchmark native Nift targeted builds by tracked route."""
from __future__ import annotations
import argparse, gzip, json, os, random, re, statistics, subprocess, sys, tempfile, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
NIFT = os.environ.get("NIFT_BIN", "nift")


def run_once(proj: Path, names: list[str], timeout=3600):
    cmd = ["/usr/bin/time", "-v", "-o", "/tmp/bench-targeted.time", NIFT, "build", *names] if Path("/usr/bin/time").exists() else [NIFT, "build", *names]
    t = time.perf_counter()
    p = subprocess.run(cmd, cwd=proj, capture_output=True, text=True, timeout=timeout)
    wall = time.perf_counter() - t
    rss = None
    try:
        txt = Path("/tmp/bench-targeted.time").read_text(errors="replace")
        m = re.search(r"Maximum resident set size \(kbytes\):\s*(\d+)", txt)
        if m: rss = round(int(m.group(1)) / 1024.0, 2)
    except Exception:
        pass
    if p.returncode:
        raise RuntimeError(f"nift build failed: {p.stderr[-1000:]}")
    rebuilt = None
    m = re.search(r"(\d+)\s+files?\s+(?:rebuilt|built)", p.stdout + p.stderr)
    if m: rebuilt = int(m.group(1))
    return {"seconds": round(wall, 4), "max_rss_mib": rss, "rebuilt": rebuilt}


def _shard(rid: str) -> str:
    return rid[-4:-1] if len(rid) >= 4 else ("000" + rid)[-4:-1]


def _tracked(fam: str, rid: str) -> str:
    return f"{fam}/{_shard(rid)}/{rid}"


def sample_ids(fam: str, n: int, seed=20261130):
    ids = []
    dirs = {"works": ROOT / "works-and-authors" / "generated" / "routes" / "works",
            "authors": ROOT / "works-and-authors" / "generated" / "routes" / "authors",
            "books": ROOT / "editions" / "generated" / "routes" / "books"}
    for fp in sorted(dirs[fam].glob("b*.tsv.gz")):
        with gzip.open(fp, "rt", encoding="utf-8") as f:
            for line in f:
                p = line.split("\t")
                if len(p) >= 2:
                    ids.append(p[0])
                    if len(ids) >= 20000:
                        break
        if len(ids) >= 20000:
            break
    rng = random.Random(seed)
    if len(ids) <= n:
        return ids
    return rng.sample(ids, n)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--samples", type=int, default=5)
    ap.add_argument("--report", default=str(ROOT / "benchmarks" / "out" / "targeted.json"))
    ap.add_argument("--cold-first", action="store_true", help="run each case once cold then warm")
    a = ap.parse_args()
    out = {"mode": "agent" if "agent" in ROOT.name else "faithful", "cases": {}}
    cases = {}
    if (ROOT / "works-and-authors" / ".nift" / "tracked.json").exists() and (ROOT / "works-and-authors" / "generated" / "routes" / "works").exists():
        cases["home"] = (ROOT / "works-and-authors", ["/"])
    w1 = sample_ids("works", 1, 1); a1 = sample_ids("authors", 1, 2); b1 = sample_ids("books", 1, 3)
    if w1: cases["work_1"] = (ROOT / "works-and-authors", [_tracked("works", w1[0])])
    if a1: cases["author_1"] = (ROOT / "works-and-authors", [_tracked("authors", a1[0])])
    if b1: cases["edition_1"] = (ROOT / "editions", [_tracked("books", b1[0])])
    w10 = sample_ids("works", 10, 4)
    if w10: cases["work_10"] = (ROOT / "works-and-authors", [_tracked("works", x) for x in w10])
    w100 = sample_ids("works", 100, 5)
    if w100: cases["work_100"] = (ROOT / "works-and-authors", [_tracked("works", x) for x in w100])
    w1000 = sample_ids("works", 1000, 6)
    if w1000: cases["work_1000"] = (ROOT / "works-and-authors", [_tracked("works", x) for x in w1000])
    for name, (proj, names) in cases.items():
        recs = []
        for i in range(a.samples):
            try:
                recs.append(run_once(proj, names))
            except Exception as e:
                recs.append({"error": str(e)})
        good = [r for r in recs if "seconds" in r]
        out["cases"][name] = {"project": proj.name, "targets": len(names), "samples": recs,
                              "median_seconds": round(statistics.median(r["seconds"] for r in good), 4) if good else None,
                              "median_rss_mib": round(statistics.median(r["max_rss_mib"] for r in good if r.get("max_rss_mib")), 2) if any(r.get("max_rss_mib") for r in good) else None}
    rp = Path(a.report); rp.parent.mkdir(parents=True, exist_ok=True)
    rp.write_text(json.dumps(out, indent=2) + "\n")
    print(json.dumps({k: {"median_seconds": v["median_seconds"], "median_rss_mib": v["median_rss_mib"], "targets": v["targets"]} for k, v in out["cases"].items()}, indent=2))

if __name__ == "__main__":
    main()
