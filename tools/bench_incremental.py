#!/usr/bin/env python3
"""Measure Nift global incremental no-ops and context edits (Nift-only)."""
from __future__ import annotations
import argparse, gzip, json, os, random, re, statistics, subprocess, sys, tempfile, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
NIFT = os.environ.get("NIFT_BIN", "nift")
PROJECTS = [p for p in [ROOT / "works-and-authors", ROOT / "editions"] if (p / '.nift' / 'tracked.json').exists()]


def run_measured(proj: Path, args: list[str], timeout=86400):
    cmd = ([NIFT] + args)
    t = time.perf_counter()
    with tempfile.TemporaryFile() as outf:
        p = subprocess.Popen(cmd, cwd=proj, stdout=outf, stderr=subprocess.STDOUT)
        _, status, ru = os.wait4(p.pid, 0)
        rc = os.waitstatus_to_exitcode(status)
        outf.seek(0)
        text = outf.read().decode("utf-8", "replace")
    wall = round(time.perf_counter() - t, 4)
    if rc:
        raise RuntimeError(f"{' '.join(cmd)} failed: {text[-2000:]}")
    rebuilt = None
    m = re.search(r"(\d+)\s+files?\s+(?:rebuilt|built)", text)
    if m: rebuilt = int(m.group(1))
    return {"seconds": wall, "max_rss_mib": round(ru.ru_maxrss / 1024.0, 2), "rebuilt": rebuilt, "stdout_tail": text[-600:]}


def _shard(rid: str) -> str:
    return rid[-4:-1] if len(rid) >= 4 else ("000" + rid)[-4:-1]


def _tracked(fam: str, rid: str) -> str:
    return f"{fam}/{_shard(rid)}/{rid}"


def ctx_path(fam: str, rid: str):
    proj = ROOT / ("editions" if fam == "books" else "works-and-authors")
    sh = rid[-4:-1] if len(rid) >= 4 else ("000" + rid)[-4:-1]
    base = proj / "generated" / "data" / ("compact" if "agent" in ROOT.name else "records") / fam / sh / (rid + ".json")
    return base

def edit_target():
    for proj_name, fam in [("works-and-authors", "works"), ("editions", "books")]:
        proj = ROOT / proj_name
        if (proj / ".nift" / "tracked.json").exists() and (proj / "generated" / "routes" / fam).exists():
            return proj, fam
    raise SystemExit("no tracked editable project")


def list_ids(fam: str, limit=5000):
    proj = ROOT / ("editions" if fam == "books" else "works-and-authors")
    d = proj / "generated" / "routes" / fam
    ids = []
    for fp in sorted(d.glob("b*.tsv.gz")):
        with gzip.open(fp, "rt", encoding="utf-8") as f:
            for line in f:
                p = line.split("\t")
                if len(p) >= 2:
                    ids.append(p[0])
                    if len(ids) >= limit:
                        return ids
    return ids


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--samples", type=int, default=3)
    ap.add_argument("--counts", default="1,10,100,1000")
    ap.add_argument("--report", default=str(ROOT / "benchmarks" / "out" / "incremental-nift.json"))
    a = ap.parse_args()
    out = {"mode": "agent" if "agent" in ROOT.name else "faithful", "noop": {}, "status": {}, "edits": {}, "targeted_edit": {}}
    # settle with one incremental build each
    for proj in PROJECTS:
        run_measured(proj, ["build"], timeout=7200)
    for proj in PROJECTS:
        recs = []
        for _ in range(a.samples):
            recs.append(run_measured(proj, ["build"]))
        out["noop"][proj.name] = {"samples": recs,
                                  "median_seconds": round(statistics.median(r["seconds"] for r in recs), 4),
                                  "median_rss_mib": round(statistics.median(r["max_rss_mib"] for r in recs), 2)}
        srecs = []
        for _ in range(max(1, a.samples - 1)):
            srecs.append(run_measured(proj, ["status"]))
        out["status"][proj.name] = {"median_seconds": round(statistics.median(r["seconds"] for r in srecs), 4),
                                     "median_rss_mib": round(statistics.median(r["max_rss_mib"] for r in srecs), 2)}
    edit_proj, edit_fam = edit_target()
    out["edit_family"] = edit_fam
    ids = list_ids(edit_fam, 2000)
    rng = random.Random(20261130)
    for n in [int(x) for x in a.counts.split(",") if x.strip()]:
        if len(ids) < n:
            continue
        chosen = rng.sample(ids, n)
        backups = []
        for rid in chosen:
            p = ctx_path(edit_fam, rid)
            backups.append((p, p.read_bytes()))
        try:
            for rid in chosen:
                p = ctx_path(edit_fam, rid)
                d = json.loads(p.read_text(encoding="utf-8"))
                if "title" in d:
                    d["title"] = (d.get("title") or "") + " [incremental-bench]"
                if "t" in d:
                    d["t"] = (d.get("t") or "") + " [incremental-bench]"
                p.write_text(json.dumps(d, ensure_ascii=False), encoding="utf-8")
            t = time.perf_counter()
            rec = run_measured(edit_proj, ["build"], timeout=86400)
            rec["total_seconds"] = round(time.perf_counter() - t, 4)
            out["edits"][str(n)] = rec
            if n == 1:
                tgt = run_measured(edit_proj, ["build", _tracked(edit_fam, chosen[0])], timeout=3600)
                out["targeted_edit"]["1"] = tgt
        finally:
            for p, b in backups:
                p.write_bytes(b)
        out["edits"][str(n)]["revert"] = run_measured(edit_proj, ["build"], timeout=86400)
    rp = Path(a.report); rp.parent.mkdir(parents=True, exist_ok=True)
    rp.write_text(json.dumps(out, indent=2) + "\n")
    print(json.dumps({"noop": {k: v["median_seconds"] for k, v in out["noop"].items()},
                      "edits": {k: v.get("seconds") for k, v in out["edits"].items()}}, indent=2))

if __name__ == "__main__":
    main()
