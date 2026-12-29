#!/usr/bin/env python3
"""Build and run the Go preparation engine for this repository."""
from __future__ import annotations
import argparse, os, subprocess, sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SRC = ROOT / "tools" / "prepare_go"
BIN = ROOT / ".build" / "ol-prepare"


def detect_mode() -> str:
    cfg = ROOT / "works-and-authors" / ".nift" / "config.json"
    try:
        import json
        return json.loads(cfg.read_text())["config"].get("migration-mode", "faithful")
    except Exception:
        return "faithful"


def ensure_binary() -> Path:
    newest = max((p.stat().st_mtime_ns for p in SRC.glob("*.go")), default=0)
    if not BIN.exists() or BIN.stat().st_mtime_ns < newest:
        BIN.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run(["go", "build", "-buildvcs=false", "-o", str(BIN), "."], cwd=SRC, check=True)
    return BIN


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--raw", default=os.environ.get("OPENLIBRARY_RAW", "/data/raw/ol_dump_2026-11-30"))
    ap.add_argument("--redirects-dir", default=os.environ.get("OPENLIBRARY_RAW", "/data/raw/ol_dump_2026-11-30"))
    ap.add_argument("--mode", choices=["faithful", "agent"], default=os.environ.get("OPENLIBRARY_MODE"))
    ap.add_argument("--workers", type=int, default=0)
    ap.add_argument("--bucket-workers", type=int, default=0)
    ap.add_argument("--keep-tmp", action="store_true")
    ap.add_argument("--report", default="")
    ap.add_argument("--partitions", type=int, default=1)
    ap.add_argument("--partition", type=int, default=0)
    ap.add_argument("--projects", default="both")
    ap.add_argument("--binary-only", action="store_true")
    a = ap.parse_args()
    binp = ensure_binary()
    if a.binary_only:
        print(binp); return
    mode = a.mode or ("agent" if "agent" in ROOT.name else detect_mode())
    args = [str(binp), "prepare", "--root", str(ROOT), "--mode", mode,
            "--raw", a.raw, "--redirects-dir", a.redirects_dir, "--projects", a.projects]
    if a.workers:
        args += ["--workers", str(a.workers)]
    if a.bucket_workers:
        args += ["--bucket-workers", str(a.bucket_workers)]
    if a.partitions > 1:
        args += ["--partitions", str(a.partitions), "--partition", str(a.partition)]
    if a.keep_tmp:
        args += ["--keep-tmp"]
    if a.report:
        args += ["--report", a.report]
    os.execv(str(binp), args)


if __name__ == "__main__":
    main()
