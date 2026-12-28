#!/usr/bin/env python3
"""Compare template engines and worker counts on a representative subset."""
from __future__ import annotations
import argparse, hashlib, json, os, shutil, subprocess, sys, tempfile, time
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
    return {"seconds": wall, "max_rss_mib": round(ru.ru_maxrss / 1024.0, 2), "stdout_tail": text[-500:]}


def set_config(proj: Path, updates: dict):
    p = proj / ".nift" / "config.json"
    d = json.loads(p.read_text())
    d.setdefault("config", {}).update(updates)
    p.write_text(json.dumps(d, indent=2) + "\n")


def clean_out(proj: Path):
    pub = proj / "public"
    for sub in ["works", "authors", "books"]:
        p = pub / sub
        if p.exists(): shutil.rmtree(p)
    for p in pub.glob("*.html"): p.unlink()


def tree_hashes(public: Path):
    out = {}
    for p in sorted(public.rglob("*.html")):
        out[str(p.relative_to(public))] = hashlib.sha256(p.read_bytes()).hexdigest()
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--project", default="works-and-authors")
    ap.add_argument("--engines", default="legacy,vm")
    ap.add_argument("--threads", default="1,2,4,8,16,32")
    ap.add_argument("--report", default=str(ROOT / "benchmarks" / "out" / "build-modes.json"))
    a = ap.parse_args()
    src = ROOT / a.project
    out = {"mode": "agent" if "agent" in ROOT.name else "faithful", "engines": {}, "threads": {}}
    # template engines on fresh copies
    engine_hashes = {}
    for eng in [x.strip() for x in a.engines.split(",") if x.strip()]:
        tmp = Path(tempfile.mkdtemp(prefix="ol-modes-"))
        proj = tmp / a.project
        shutil.copytree(src, proj, symlinks=True)
        set_config(proj, {"template-engine": eng})
        clean_out(proj)
        rec = run_measured([NIFT, "build", "--all"], proj)
        engine_hashes[eng] = tree_hashes(proj / "public")
        rec["html_files"] = len(engine_hashes[eng])
        out["engines"][eng] = rec
        shutil.rmtree(tmp, ignore_errors=True)
    if "legacy" in engine_hashes and "vm" in engine_hashes:
        out["engine_byte_identical"] = (engine_hashes["legacy"] == engine_hashes["vm"])
    # thread scaling in reused copy (clean output before each build)
    tmp = Path(tempfile.mkdtemp(prefix="ol-threads-"))
    proj = tmp / a.project
    shutil.copytree(src, proj, symlinks=True)
    set_config(proj, {"template-engine": "vm"})
    for th in [int(x) for x in a.threads.split(",") if x.strip()]:
        set_config(proj, {"build-threads": th})
        clean_out(proj)
        rec = run_measured([NIFT, "build", "--all"], proj)
        out["threads"][str(th)] = rec
        print(f"threads={th} {rec['seconds']}s {rec['max_rss_mib']}MiB", flush=True)
    shutil.rmtree(tmp, ignore_errors=True)
    rp = Path(a.report); rp.parent.mkdir(parents=True, exist_ok=True)
    rp.write_text(json.dumps(out, indent=2) + "\n")
    print(json.dumps({"engines": {k: {"seconds": v["seconds"], "rss": v["max_rss_mib"]} for k, v in out["engines"].items()},
                      "byte_identical": out.get("engine_byte_identical"),
                      "threads": {k: v["seconds"] for k, v in out["threads"].items()}}, indent=2))

if __name__ == "__main__":
    main()
