#!/usr/bin/env python3
"""Orchestrate preparation, Nift build, search and sitemap publication."""
from __future__ import annotations
import argparse, json, os, re, shutil, stat, subprocess, sys, tempfile, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PROJECTS = [ROOT / "works-and-authors", ROOT / "editions"]


def parse_time(path: str) -> dict:
    out = {}
    try:
        text = Path(path).read_text(errors="replace")
    except Exception:
        return out
    pats = {
        "user_s": r"User time \(seconds\):\s*([0-9.]+)",
        "system_s": r"System time \(seconds\):\s*([0-9.]+)",
        "max_rss_kib": r"Maximum resident set size \(kbytes\):\s*(\d+)",
        "fs_inputs": r"File system inputs:\s*(\d+)",
        "fs_outputs": r"File system outputs:\s*(\d+)",
        "minor_faults": r"Minor \(reclaiming a frame\) page faults:\s*(\d+)",
        "major_faults": r"Major \(requiring I/O\) page faults:\s*(\d+)",
        "voluntary_ctx": r"Voluntary context switches:\s*(\d+)",
        "involuntary_ctx": r"Involuntary context switches:\s*(\d+)",
        "swaps": r"Swaps:\s*(\d+)",
    }
    for k, pat in pats.items():
        m = re.search(pat, text)
        if m:
            out[k] = float(m.group(1)) if "." in m.group(1) else int(m.group(1))
    if "max_rss_kib" in out:
        out["max_rss_mib"] = round(out["max_rss_kib"] / 1024.0, 2)
    return out


def run_measured(cmd, label, cwd=ROOT, env=None, timeout=86400):
    t = time.perf_counter()
    fd, tf = tempfile.mkstemp(prefix="ol-time-", suffix=".txt")
    os.close(fd)
    full = ["/usr/bin/time", "-v", "-o", tf] + cmd if Path("/usr/bin/time").exists() else cmd
    e = os.environ.copy()
    if env:
        e.update(env)
    p = subprocess.run(full, cwd=cwd, capture_output=True, text=True, timeout=timeout, env=e)
    wall = round(time.perf_counter() - t, 4)
    rec = {"label": label, "command": cmd, "cwd": str(cwd), "rc": p.returncode,
           "seconds": wall, "stdout_tail": p.stdout[-1200:], "stderr_tail": p.stderr[-1200:]}
    rec.update(parse_time(tf))
    try: os.unlink(tf)
    except OSError: pass
    if p.returncode:
        sys.stderr.write(p.stdout[-3000:] + "\n" + p.stderr[-3000:] + "\n")
        raise SystemExit(f"stage {label} failed rc={p.returncode}: {' '.join(cmd)}")
    return rec


def clean_output(projects=PROJECTS):
    for proj in projects:
        pub = proj / "public"
        for sub in ["works", "authors", "books"]:
            p = pub / sub
            if p.exists(): shutil.rmtree(p)
        for p in pub.glob("*.html"):
            p.unlink()


def nift_binary():
    return os.environ.get("NIFT_BIN") or "nift"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--cold", action="store_true", help="nift build --all (with --clean-output removes generated pages)")
    ap.add_argument("--clean-output", action="store_true")
    ap.add_argument("--target", action="append", default=[], help="targeted build in project:name e.g. works-and-authors:works/OL1W")
    ap.add_argument("--raw", default=os.environ.get("OPENLIBRARY_RAW", "/data/raw/ol_dump_2026-11-30"))
    ap.add_argument("--redirects-dir", default=os.environ.get("OPENLIBRARY_RAW", "/data/raw/ol_dump_2026-11-30"))
    ap.add_argument("--mode", default=None)
    ap.add_argument("--workers", type=int, default=0)
    ap.add_argument("--bucket-workers", type=int, default=0)
    ap.add_argument("--projects", default="both")
    ap.add_argument("--skip-prepare", action="store_true")
    ap.add_argument("--skip-build", action="store_true")
    ap.add_argument("--skip-search", action="store_true")
    ap.add_argument("--skip-sitemaps", action="store_true")
    ap.add_argument("--search-shards", type=int, default=int(os.environ.get("OPENLIBRARY_SEARCH_SHARDS", "8")))
    ap.add_argument("--report", default="")
    a = ap.parse_args()
    t0 = time.perf_counter()
    stages = {}
    if not a.skip_prepare:
        cmd = [sys.executable, str(ROOT / "tools" / "prepare.py"),
               "--raw", a.raw, "--redirects-dir", a.redirects_dir, "--projects", a.projects]
        if a.mode: cmd += ["--mode", a.mode]
        if a.workers: cmd += ["--workers", str(a.workers)]
        if a.bucket_workers: cmd += ["--bucket-workers", str(a.bucket_workers)]
        if a.partitions > 1: cmd += ["--partitions", str(a.partitions), "--partition", str(a.partition)]
        stages["prepare"] = run_measured(cmd, "prepare")
    if a.skip_build:
        stages['nift_build'] = {'seconds': 0.0, 'skipped': True}
    elif a.target:
        stages["nift_targeted"] = []
        for spec in a.target:
            proj_name, name = spec.split(":", 1)
            proj = ROOT / proj_name
            rec = run_measured([nift_binary(), "build", name], f"target:{spec}", cwd=proj)
            rec["project"] = proj_name; rec["target"] = name
            stages["nift_targeted"].append(rec)
    else:
        if a.cold and a.clean_output:
            clean_output()
        cmd = [nift_binary(), "build", "--all"] if a.cold else [nift_binary(), "build"]
        tproj = time.perf_counter()
        proj_recs = []
        selected = PROJECTS
        if a.projects == "works-and-authors":
            selected = [ROOT / "works-and-authors"]
        elif a.projects == "editions":
            selected = [ROOT / "editions"]
        for proj in selected:
            rec = run_measured(cmd, f"nift:{proj.name}", cwd=proj)
            proj_recs.append(rec)
        stages["nift_build"] = {"seconds": round(time.perf_counter() - tproj, 4),
                                "projects": proj_recs,
                                "max_rss_mib": max((r.get("max_rss_mib", 0) for r in proj_recs), default=0)}
    if not a.skip_search:
        stages["search_build"] = run_measured([sys.executable, str(ROOT / "tools" / "build_search.py"),
                                                "--shards", str(a.search_shards)], "search_build")
    if not a.skip_sitemaps:
        stages["sitemaps"] = run_measured([sys.executable, str(ROOT / "tools" / "build_sitemaps.py")], "sitemaps")
    total = round(time.perf_counter() - t0, 4)
    report = {"mode": a.mode or ("agent" if "agent" in ROOT.name else "faithful"),
              "cold": a.cold, "seconds": total,
              "stages": {k: (v if not isinstance(v, dict) else v.get("seconds")) for k, v in stages.items()},
              "detail": stages}
    out = Path(a.report) if a.report else ROOT / "benchmarks" / "out" / "build-report.json"
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(report, indent=2) + "\n")
    print(json.dumps({"seconds": total, "stages": report["stages"]}, indent=2))


if __name__ == "__main__":
    main()
