#!/usr/bin/env python3
"""Cross-directory/timestamp incremental portability tests for v4.24."""
from __future__ import annotations
import argparse, json, os, random, re, shutil, subprocess, sys, tempfile, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
NIFT = os.environ.get("NIFT_BIN", "nift")


def run_measured(cmd, cwd, timeout=86400):
    t = time.perf_counter()
    with tempfile.TemporaryFile() as outf:
        p = subprocess.Popen(cmd, cwd=cwd, stdout=outf, stderr=subprocess.STDOUT)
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


def set_mode(proj: Path, mode: str):
    p = proj / ".nift" / "config.json"
    d = json.loads(p.read_text())
    d.setdefault("config", {})["incremental-mode"] = mode
    p.write_text(json.dumps(d, indent=2) + "\n")


def context_files(proj: Path):
    bases = [proj / "generated" / "data" / "records", proj / "generated" / "data" / "compact"]
    out = []
    for b in bases:
        if b.exists():
            out.extend([p for p in b.rglob("*.json")])
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--project", default="works-and-authors")
    ap.add_argument("--modes", default="modified,hash,hybrid")
    ap.add_argument("--copy", action="store_true", help="test copied checkout/machine path (different directory and mtimes)")
    ap.add_argument("--sample-edit", type=int, default=1)
    ap.add_argument("--report", default=str(ROOT / "benchmarks" / "out" / "portability.json"))
    a = ap.parse_args()
    src = ROOT / a.project
    out = {"mode": "agent" if "agent" in ROOT.name else "faithful", "project": a.project, "configurations": {}}
    for mode in [m.strip() for m in a.modes.split(",") if m.strip()]:
        tmp = Path(tempfile.mkdtemp(prefix="ol-port-"))
        proj = tmp / "relocated-checkout" / a.project
        shutil.copytree(src, proj, symlinks=True)
        set_mode(proj, mode)
        rec = {"mode": mode}
        rec["settle"] = run_measured([NIFT, "build"], proj)
        rec["noop"] = [run_measured([NIFT, "build"], proj) for _ in range(3)]
        if a.copy:
            # timestamps move as in a fresh checkout/transfer
            now = time.time() - 100
            files = context_files(proj) + [p for p in (proj / "templates").rglob("*") if p.is_file()]
            for i, p in enumerate(files):
                ts = now - (i % 10) * 0.01
                os.utime(p, (ts, ts))
            rec["mtime_refresh"] = run_measured([NIFT, "build"], proj)
        # real content edit of one context (and restore)
        files = context_files(proj)
        if files:
            rng = random.Random(20261130)
            chosen = rng.sample(files, min(len(files), a.sample_edit))
            backups = [(p, p.read_bytes()) for p in chosen]
            try:
                for p in chosen:
                    d = json.loads(p.read_text(encoding="utf-8"))
                    if "title" in d: d["title"] = (d.get("title") or "") + " [portability]"
                    if "t" in d: d["t"] = (d.get("t") or "") + " [portability]"
                    p.write_text(json.dumps(d, ensure_ascii=False), encoding="utf-8")
                rec["real_edit"] = run_measured([NIFT, "build"], proj)
            finally:
                for p, b in backups:
                    p.write_bytes(b)
            rec["revert"] = run_measured([NIFT, "build"], proj)
        out["configurations"][mode] = rec
        shutil.rmtree(tmp, ignore_errors=True)
    rp = Path(a.report); rp.parent.mkdir(parents=True, exist_ok=True)
    rp.write_text(json.dumps(out, indent=2) + "\n")
    print(json.dumps({m: {"noop_median_s": sorted(x["seconds"] for x in v["noop"])[1],
                           "mtime_refresh": v.get("mtime_refresh", {}).get("seconds"),
                           "real_edit": v.get("real_edit", {}).get("seconds"),
                           "rebuilt": v.get("real_edit", {}).get("rebuilt")} for m, v in out["configurations"].items()}, indent=2))

if __name__ == "__main__":
    main()
