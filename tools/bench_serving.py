#!/usr/bin/env python3
"""Load-generation benchmark for the unified local serving layer."""
from __future__ import annotations
import argparse, gzip, http.client, json, os, random, statistics, sys, threading, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def load_paths(fam: str, n: int, seed=1):
    proj = ROOT / ("editions" if fam == "books" else "works-and-authors")
    d = proj / "generated" / "routes" / fam
    rows = []
    for fp in sorted(d.glob("b*.tsv.gz")):
        with gzip.open(fp, "rt", encoding="utf-8") as f:
            for line in f:
                p = line.split("\t")
                if len(p) >= 2:
                    rows.append(p[1])
                    if len(rows) >= n:
                        break
        if len(rows) >= n:
            break
    rng = random.Random(seed)
    rng.shuffle(rows)
    return rows


def worker(args, paths, results, idx):
    host, port, seconds = args.host, args.port, args.seconds
    end = time.time() + seconds
    lok = []
    lerr = 0
    conn = http.client.HTTPConnection(host, port, timeout=10)
    rng = random.Random(1000 + idx)
    i = 0
    while time.time() < end:
        path = paths[i % len(paths)] if paths else "/"
        i += 1
        t = time.perf_counter()
        try:
            conn.request("GET", path, headers={"Connection": "keep-alive"})
            r = conn.getresponse()
            body = r.read()
            if r.status not in (200, 301):
                lerr += 1
            lok.append((time.perf_counter() - t) * 1000.0)
        except Exception:
            lerr += 1
            try: conn.close()
            except Exception: pass
            conn = http.client.HTTPConnection(host, port, timeout=10)
    try: conn.close()
    except Exception: pass
    results.append((lok, lerr))


def summarize(vals):
    if not vals: return {"count": 0}
    s = sorted(vals)
    def pct(p): return s[min(len(s) - 1, int(len(s) * p))]
    return {"count": len(s), "mean_ms": round(sum(s) / len(s), 3), "p50_ms": round(pct(0.5), 3),
            "p95_ms": round(pct(0.95), 3), "p99_ms": round(pct(0.99), 3), "max_ms": round(s[-1], 3)}


def run_workload(host, port, paths, concurrency, seconds):
    results = []
    threads = [threading.Thread(target=worker, args=((argparse.Namespace(host=host, port=port, seconds=seconds)), paths, results, i)) for i in range(concurrency)]
    t0 = time.perf_counter()
    for t in threads: t.start()
    for t in threads: t.join()
    wall = time.perf_counter() - t0
    vals = []; errs = 0
    for v, e in results:
        vals.extend(v); errs += e
    sm = summarize(vals)
    sm["errors"] = errs
    sm["wall_s"] = round(wall, 3)
    sm["throughput_rps"] = round(len(vals) / wall, 2) if wall > 0 else 0
    return sm


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8080)
    ap.add_argument("--seconds", type=float, default=3.0)
    ap.add_argument("--concurrency", default="1,8,32")
    ap.add_argument("--report", default=str(ROOT / "benchmarks" / "out" / "serving.json"))
    a = ap.parse_args()
    works = load_paths("works", 5000, 1)
    authors = load_paths("authors", 5000, 2)
    books = load_paths("books", 5000, 3)
    workloads = {}
    for conc in [int(x) for x in a.concurrency.split(",") if x.strip()]:
        workloads[f"random_mixed_c{conc}"] = run_workload(a.host, a.port, works[:2000] + authors[:1000] + books[:2000], conc, a.seconds)
        workloads[f"home_c{conc}"] = run_workload(a.host, a.port, ["/"], conc, max(0.5, a.seconds / 2))
    # Search workload (sequential + concurrent) using /api/search
    qs = ["love", "history", "science", "tolstoy", "shakespeare", "computing"]
    search_paths = ["/api/search?q=" + qs[i % len(qs)] + "&per_page=10" for i in range(64)]
    # Record one cold first search request separately, then warm the indexes.
    cold_ms = None
    try:
        t = time.perf_counter()
        c = http.client.HTTPConnection(a.host, a.port, timeout=30)
        c.request("GET", search_paths[0]); r = c.getresponse(); r.read(); c.close()
        cold_ms = round((time.perf_counter() - t) * 1000.0, 2)
    except Exception:
        pass
    def search_run(conc, secs):
        return run_workload(a.host, a.port, search_paths, conc, secs)
    # warm-up pass
    try: run_workload(a.host, a.port, search_paths, 1, 1.0)
    except Exception: pass
    for conc in [1, 4]:
        workloads[f"search_c{conc}"] = search_run(conc, max(1.0, a.seconds))
    workloads["search_cold_first"] = {"ms": cold_ms}
    out = {"mode": "agent" if "agent" in ROOT.name else "faithful", "workloads": workloads}
    rp = Path(a.report); rp.parent.mkdir(parents=True, exist_ok=True)
    rp.write_text(json.dumps(out, indent=2) + "\n")
    print(json.dumps(workloads, indent=2))

if __name__ == "__main__":
    main()
