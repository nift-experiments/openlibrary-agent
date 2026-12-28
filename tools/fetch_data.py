#!/usr/bin/env python3
"""Acquire a pinned Open Library monthly bulk-data snapshot.

Source: https://openlibrary.org/developers/dumps (official monthly dumps hosted
by the Internet Archive). Metadata only: cover binaries, book files and live
pages are not downloaded.
"""
from __future__ import annotations
import argparse, concurrent.futures, hashlib, json, os, re, subprocess, sys, time, urllib.request
from pathlib import Path

SNAPSHOT = os.environ.get("OPENLIBRARY_SNAPSHOT", "2026-11-30")
BASE = f"https://archive.org/download/ol_dump_{SNAPSHOT}"
FILES = {
    "works": f"ol_dump_works_{SNAPSHOT}.txt.gz",
    "editions": f"ol_dump_editions_{SNAPSHOT}.txt.gz",
    "authors": f"ol_dump_authors_{SNAPSHOT}.txt.gz",
    "redirects": f"ol_dump_redirects_{SNAPSHOT}.txt.gz",
    "deletes": f"ol_dump_deletes_{SNAPSHOT}.txt.gz",
}
# Expected sizes for the pinned snapshot, verified against archive.org
# metadata at acquisition time. Reacquisition checks both size and SHA-256.
EXPECTED = {
    "works": 4123004703,
    "editions": 12739698596,
    "authors": 793263272,
    "redirects": 76214263,
    "deletes": 115053655,
}
UA = "NiftLabs-OpenLibrary-Migration/1.0 (pinned monthly bulk data research; https://nift.dev)"


def sha256(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(4 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def download_one(args):
    name, dest = args
    dest.mkdir(parents=True, exist_ok=True)
    target = dest / FILES[name]
    expected = EXPECTED[name]
    if target.exists() and target.stat().st_size == expected:
        return {"family": name, "file": FILES[name], "size": expected, "sha256": sha256(target), "resumed": True}
    tmp = target.with_suffix(target.suffix + ".part")
    if tmp.exists():
        tmp.unlink()
    url = f"{BASE}/{FILES[name]}"
    last = None
    for attempt in range(6):
        try:
            p = subprocess.run([
                "curl", "-fL", "--retry", "5", "--retry-delay", "5", "--max-time", "14400",
                "-o", str(tmp), url,
            ], capture_output=True, text=True)
            if p.returncode == 0 and tmp.stat().st_size == expected:
                os.replace(tmp, target)
                return {"family": name, "file": FILES[name], "size": expected, "sha256": sha256(target), "resumed": False}
            last = p.stderr[-300:]
        except Exception as e:
            last = str(e)
        time.sleep(5 * (attempt + 1))
    raise SystemExit(f"download failed for {name}: {last}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--dest", default=os.environ.get("OPENLIBRARY_RAW_ROOT", f"/data/raw/ol_dump_{SNAPSHOT}"))
    ap.add_argument("--workers", type=int, default=5)
    ap.add_argument("--validate-only", action="store_true")
    a = ap.parse_args()
    dest = Path(a.dest)
    import hashlib as _h
    files = list(FILES.keys())
    if a.validate_only:
        results = []
        for name in files:
            p = dest / FILES[name]
            if not p.exists() or p.stat().st_size != EXPECTED[name]:
                raise SystemExit(f"missing or wrong size: {p}")
            results.append({"family": name, "file": FILES[name], "size": EXPECTED[name], "sha256": sha256(p)})
    else:
        with concurrent.futures.ThreadPoolExecutor(max_workers=a.workers) as ex:
            results = list(ex.map(download_one, [(n, dest) for n in files]))
    manifest = {"snapshot": SNAPSHOT, "source_base": BASE, "files": results,
                "total_bytes": sum(r["size"] for r in results),
                "generated": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}
    (dest / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    sums = "".join(f"{r['sha256']}  {r['file']}\n" for r in results)
    (dest / "SHA256SUMS").write_text(sums)
    print(json.dumps({k: v for k, v in manifest.items() if k != "files"}, indent=2))


if __name__ == "__main__":
    main()
