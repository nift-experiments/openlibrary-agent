#!/usr/bin/env python3
"""Interrupted build recovery tests on a disposable project copy."""
from __future__ import annotations
import argparse, hashlib, json, os, shutil, signal, subprocess, sys, tempfile, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
NIFT = os.environ.get("NIFT_BIN", "nift")


def tree_digest(public: Path):
    h = hashlib.sha256()
    count = 0
    for p in sorted(public.rglob("*")):
        if p.is_file() and p.suffix == ".html":
            rel = str(p.relative_to(public)).encode()
            h.update(rel); h.update(b"\0")
            with p.open("rb") as f:
                for chunk in iter(lambda: f.read(1 << 20), b""):
                    h.update(chunk)
            h.update(b"\0")
            count += 1
    return h.hexdigest(), count


def _shard(rid: str) -> str:
    return rid[-4:-1] if len(rid) >= 4 else ("000" + rid)[-4:-1]


def _tracked(fam: str, rid: str) -> str:
    return f"{fam}/{_shard(rid)}/{rid}"


def run_measured(cmd, cwd, timeout=86400):
    t = time.perf_counter()
    with tempfile.TemporaryFile() as outf:
        p = subprocess.Popen(cmd, cwd=cwd, stdout=outf, stderr=subprocess.STDOUT)
        _, status, ru = os.wait4(p.pid, 0)
        rc = os.waitstatus_to_exitcode(status)
        outf.seek(0)
        text = outf.read().decode("utf-8", "replace")
    return {"seconds": round(time.perf_counter() - t, 4), "rc": rc,
            "max_rss_mib": round(ru.ru_maxrss / 1024.0, 2), "stdout_tail": text[-1200:]}


def interrupted_run(cmd, cwd, sig, delay):
    t = time.perf_counter()
    sent = False
    rss = 0.0
    with tempfile.TemporaryFile() as outf:
        p = subprocess.Popen(cmd, cwd=cwd, stdout=outf, stderr=subprocess.STDOUT)
        time.sleep(delay)
        if p.poll() is None:
            sent = True
            try:
                p.send_signal(sig)
            except ProcessLookupError:
                sent = False
        try:
            _, status, ru = os.wait4(p.pid, 0)
            rc = os.waitstatus_to_exitcode(status)
            rss = ru.ru_maxrss / 1024.0
        except ChildProcessError:
            rc = p.returncode if p.returncode is not None else 0
        outf.seek(0)
        text = outf.read().decode("utf-8", "replace")
    return {"seconds": round(time.perf_counter() - t, 4), "signal_sent": sent, "rc": rc,
            "max_rss_mib": round(rss, 2), "stdout_tail": text[-1500:]}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--project", default="works-and-authors")
    ap.add_argument("--scenario", action="append", default=[], help="full-int, full-term, full-kill, targeted-int")
    ap.add_argument("--delay", type=float, default=1.5)
    ap.add_argument("--report", default=str(ROOT / "benchmarks" / "out" / "recovery.json"))
    a = ap.parse_args()
    scenarios = a.scenario or ["full-int", "full-term", "full-kill", "targeted-int"]
    src = ROOT / a.project
    base_tmp = Path(tempfile.mkdtemp(prefix="ol-recovery-"))
    work = base_tmp / a.project
    shutil.copytree(src, work, symlinks=True)
    # Ensure baseline is complete and hash its HTML outputs.
    base_build = run_measured([NIFT, "build"], work)
    digest, count = tree_digest(work / "public")
    out = {"mode": "agent" if "agent" in ROOT.name else "faithful", "project": a.project,
           "baseline": {"seconds": base_build["seconds"], "html_files": count, "digest": digest}, "scenarios": {}}
    # pick sample targeted names
    target_names = []
    route_dir = work / "generated" / "routes" / ("works" if a.project == "works-and-authors" else "books")
    if route_dir.exists():
        import gzip
        for fp in sorted(route_dir.glob("b*.tsv.gz"))[:3]:
            with gzip.open(fp, "rt", encoding="utf-8") as f:
                for line in f:
                    p = line.split("\t")
                    if len(p) >= 2:
                        target_names.append(p[0])
                    if len(target_names) >= 1000:
                        break
            if len(target_names) >= 1000: break
    for sc in scenarios:
        rec = {}
        if sc.startswith("full"):
            cmd = [NIFT, "build", "--all"]
            sig = {"full-int": signal.SIGINT, "full-term": signal.SIGTERM, "full-kill": signal.SIGKILL}.get(sc, signal.SIGINT)
            rec["interrupt"] = interrupted_run(cmd, work, sig, a.delay)
            failed = work / ".nift" / "failed.json"
            rec["failed_manifest_present"] = failed.exists()
            if failed.exists():
                try:
                    obj = json.loads(failed.read_text())
                    rec["failed_manifest_entries"] = len(obj) if isinstance(obj, (list, dict)) else None
                except Exception:
                    rec["failed_manifest_entries"] = "unreadable"
            resume_cmd = [NIFT, "build", "--repair"] if sc == "full-kill" else [NIFT, "build"]
            rec["resume"] = run_measured(resume_cmd, work)
            d, c = tree_digest(work / "public")
            rec["output_parity"] = (d == digest)
            rec["html_files_after"] = c
        elif sc == "targeted-int":
            fam = "works" if a.project == "works-and-authors" else "books"
            names = [f"{fam}/{_shard(x)}/{x}" for x in target_names[:800]]
            if not names:
                rec["error"] = "no targets"
            else:
                cmd = [NIFT, "build", *names]
                rec["interrupt"] = interrupted_run(cmd, work, signal.SIGINT, min(a.delay, 0.35))
                rec["resume"] = run_measured([NIFT, "build", *names], work)
                d, c = tree_digest(work / "public")
                rec["output_parity"] = (d == digest)
        out["scenarios"][sc] = rec
    shutil.rmtree(base_tmp, ignore_errors=True)
    rp = Path(a.report); rp.parent.mkdir(parents=True, exist_ok=True)
    rp.write_text(json.dumps(out, indent=2) + "\n")
    print(json.dumps({k: {"interrupt_rc": v.get("interrupt", {}).get("rc"), "signal_sent": v.get("interrupt", {}).get("signal_sent"),
                           "resume_seconds": v.get("resume", {}).get("seconds"), "output_parity": v.get("output_parity")}
                      for k, v in out["scenarios"].items()}, indent=2))

if __name__ == "__main__":
    main()
