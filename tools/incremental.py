#!/usr/bin/env python3
"""Apply known change events to contexts, Nift projects, search and sitemaps."""
from __future__ import annotations
import argparse, json, os, shutil, subprocess, sys, tempfile, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "tools"))
import search_lib as sl

NIFT = os.environ.get("NIFT_BIN", "nift")


def run(cmd, cwd=ROOT):
    t = time.perf_counter()
    with tempfile.TemporaryFile() as out:
        p = subprocess.Popen(cmd, cwd=cwd, stdout=out, stderr=subprocess.STDOUT)
        _, status, ru = os.wait4(p.pid, 0)
        rc = os.waitstatus_to_exitcode(status)
        out.seek(0)
        text = out.read().decode("utf-8", "replace")
    elapsed = round(time.perf_counter() - t, 4)
    if rc:
        sys.stderr.write(text[-3000:] + "\n")
        raise SystemExit(f"command failed ({rc}): {' '.join(cmd)}")
    return {"command": cmd, "seconds": elapsed, "max_rss_mib": round(ru.ru_maxrss / 1024.0, 3),
            "stdout_tail": text[-1200:], "stderr_tail": ""}


def ensure_binary():
    p = subprocess.run([sys.executable, str(ROOT / "tools" / "prepare.py"), "--binary-only"], capture_output=True, text=True, check=True)
    return p.stdout.strip()


def route_bucket(root: Path, fam: str, rid: str) -> int:
    if fam != "books":
        return sl.shard_for_key("/" + fam + "/" + rid, 256)
    # Edition route shards in preparation are keyed by primary work bucket
    # (or edition key when the edition has no linked work).
    sh = rid[-4:-1] if len(rid) >= 4 else ("000" + rid)[-4:-1]
    base = root / "editions" / "generated" / "data"
    for sub in ("records", "compact"):
        p = base / sub / "books" / sh / (rid + ".json")
        if p.exists():
            try:
                d = json.loads(p.read_text(encoding="utf-8"))
            except Exception:
                continue
            wid = ""
            if isinstance(d.get("works"), list) and d["works"]:
                wid = str(d["works"][0].get("id", "")).strip("/")
                if "/" in wid: wid = wid.split("/")[-1]
            elif isinstance(d.get("sec"), list):
                for sec in d["sec"]:
                    if sec.get("h") == "Works":
                        for row in sec.get("r", []):
                            u = row.get("u", "")
                            if isinstance(u, str) and u.startswith("/works/"):
                                wid = u.split("/")[-1]; break
                    if wid: break
            if wid:
                return sl.shard_for_key("/works/" + wid, 256)
            break
    return sl.shard_for_key("/books/" + rid, 256)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--events", required=True)
    ap.add_argument("--mode", choices=["faithful", "agent"], default=None)
    ap.add_argument("--skip-apply", action="store_true", help="reuse existing .tmp-apply artifacts instead of rerunning Go apply")
    ap.add_argument("--skip-build", action="store_true")
    ap.add_argument("--skip-search", action="store_true")
    ap.add_argument("--skip-sitemaps", action="store_true")
    ap.add_argument("--redirects-dir", default=os.environ.get("OPENLIBRARY_RAW", "/data/raw/ol_dump_2026-11-30"))
    ap.add_argument("--raw", default="", help="old snapshot directory for monthly dependency build")
    ap.add_argument("--new-raw", default="", help="new snapshot directory (optional metadata for exact delete-dump count)")
    ap.add_argument("--partitions", type=int, default=1)
    ap.add_argument("--partition", type=int, default=0)
    ap.add_argument("--workers", type=int, default=4)
    ap.add_argument("--monthly-stats-out", default="")
    ap.add_argument("--report", default="")
    a = ap.parse_args()
    os.environ.setdefault("GOGC", "100")
    os.environ.setdefault("GOMEMLIMIT", "55GiB")
    mode = a.mode or ("agent" if "agent" in ROOT.name else "faithful")
    t0 = time.perf_counter()
    stages = {}
    apply_dir = ROOT / ".tmp-apply"
    if not a.skip_apply and apply_dir.exists(): shutil.rmtree(apply_dir)
    binp = ensure_binary()
    apply_cmd = [binp, "apply", "--root", str(ROOT), "--mode", mode,
                 "--events", str(Path(a.events).resolve()),
                 "--redirects-dir", a.redirects_dir,
                 "--out", str(apply_dir)]
    if a.partitions > 1:
        if not a.raw: raise SystemExit("--raw required with --partitions > 1")
        apply_cmd += ["--raw", a.raw, "--partitions", str(a.partitions), "--partition", str(a.partition), "--workers", str(a.workers)]
        if a.new_raw: apply_cmd += ["--new-raw", a.new_raw]
        if a.monthly_stats_out: os.environ["MONTHLY_STATS_OUT"] = a.monthly_stats_out
    if a.skip_apply:
        if not (apply_dir / "targets.json").exists(): raise SystemExit("--skip-apply requires existing .tmp-apply artifacts")
        stages["apply_contexts"] = {"seconds": 0.0, "skipped": True}
    else:
        stages["apply_contexts"] = run(apply_cmd)
    def read_jsonl(path):
        return [json.loads(l) for l in Path(path).read_text().split("\n") if l.strip()]
    targets = json.loads((apply_dir / "targets.json").read_text())
    tracked_ops = read_jsonl(apply_dir / "tracked-ops.jsonl")
    search_rows = read_jsonl(apply_dir / "search-rows.jsonl")
    search_deletes = read_jsonl(apply_dir / "search-deletes.jsonl")
    redirect_ops = read_jsonl(apply_dir / "redirect-ops.jsonl")
    # 1. tracking registry (net-delta overlay)
    by_proj = {}
    removed = []
    for op in tracked_ops:
        by_proj.setdefault(op["project"], []).append(op)
        if op["op"] == "remove":
            removed.append((op["project"], op["name"]))
    track_seconds = 0.0
    track_rss = 0.0
    for proj_name, ops in by_proj.items():
        proj = ROOT / proj_name
        manifest = ROOT / "shared" / "generated" / f"tracked-batch-{proj_name}.jsonl"
        manifest.parent.mkdir(parents=True, exist_ok=True)
        with manifest.open("w", encoding="utf-8") as f:
            for op in ops:
                if op["op"] == "remove":
                    f.write(json.dumps({"op": "remove", "name": op["name"]}) + "\n")
                else:
                    f.write(json.dumps({"op": "ensure", "name": op["name"], "title": op.get("title", ""), "template": op.get("template", "")}) + "\n")
        rec = run([NIFT, "track", "--batch", str(manifest)], cwd=proj)
        track_seconds += rec["seconds"]
        track_rss = max(track_rss, rec["max_rss_mib"])
        # preserve optional-content layout: remove materialised empty content files
        content = proj / "content"
        if content.exists():
            for p in list(content.rglob("*")):
                try:
                    if p.is_file() and p.stat().st_size == 0:
                        p.unlink()
                except OSError:
                    pass
            for p in sorted(content.rglob("*"), reverse=True):
                try:
                    if p.is_dir() and not any(p.iterdir()):
                        p.rmdir()
                except OSError:
                    pass
    for proj_name, name in removed:
        out = ROOT / proj_name / "public" / (name + ".html")
        if out.exists():
            out.unlink()
    stages["tracking_registry"] = {"seconds": round(track_seconds, 4), "max_rss_mib": track_rss,
                                    "ops": len(tracked_ops)}
    # 2. targeted Nift builds per project
    build_seconds = 0.0
    build_rss = 0.0
    build_targets = 0
    if not a.skip_build:
        for proj_name in ("works-and-authors", "editions"):
            names = targets.get(proj_name, [])
            if not names:
                continue
            proj = ROOT / proj_name
            # chunk very large batches to stay below argument limits
            chunk = 2000
            for i in range(0, len(names), chunk):
                rec = run([NIFT, "build", *names[i:i + chunk]], cwd=proj)
                build_seconds += rec["seconds"]
                build_rss = max(build_rss, rec["max_rss_mib"])
            build_targets += len(names)
    stages["nift_build"] = {"seconds": round(build_seconds, 4), "max_rss_mib": build_rss,
                            "targets": build_targets}
    # 3. search update
    search_seconds = 0.0
    if not a.skip_search and (search_rows or search_deletes):
        ts = time.perf_counter()
        manifest = json.loads((ROOT / "shared" / "generated" / "search" / "manifest.json").read_text())
        shards = manifest["shards"]
        root = ROOT / "shared" / "generated" / "search"
        ops = {}
        def search_shard_for(fam, rid, bucket_hint=None):
            if bucket_hint is not None:
                return int(bucket_hint) % shards
            return sl.shard_for_key("/" + fam + "/" + rid, shards)
        for d in search_deletes:
            fam = d["family"]; rid = d["id"]
            s = search_shard_for(fam, rid, d.get("bucket", d.get("route_bucket")))
            ops.setdefault((fam, s), {"del": [], "ins": []})["del"].append(rid)
        for row in search_rows:
            fam = row["family"]; rid = row["id"]
            s = search_shard_for(fam, rid, row.get("route_bucket"))
            old_b = row.get("old_route_bucket")
            if old_b is not None and int(old_b) != int(row.get("route_bucket", -1)):
                os_ = search_shard_for(fam, rid, old_b)
                ops.setdefault((fam, os_), {"del": [], "ins": []})["del"].append(rid)
            ops.setdefault((fam, s), {"del": [], "ins": []})
            ops[(fam, s)]["ins"].append(row)
        for (fam, s), group in ops.items():
            p = sl.db_path(root, fam, s)
            if not p.exists():
                c = sl.init_db(p)
            else:
                c = sl.connect(p)
            try:
                if group["del"]:
                    sl.delete_ids(c, group["del"])
                if group["ins"]:
                    # delete any prior row then insert
                    sl.delete_ids(c, [r["id"] for r in group["ins"]])
                    sl.insert_rows(c, group["ins"])
            finally:
                c.close()
        search_seconds = round(time.perf_counter() - ts, 4)
    stages["search_update"] = {"seconds": search_seconds, "rows": len(search_rows), "deletes": len(search_deletes)}
    # 4. redirects overlay
    if redirect_ops:
        ov = ROOT / "shared" / "generated" / "redirects.overlay.tsv"
        ov.parent.mkdir(parents=True, exist_ok=True)
        with ov.open("a", encoding="utf-8") as f:
            for op in redirect_ops:
                if op["op"] == "redirect":
                    f.write(f"{op['from']}\t{op['to']}\n")
                else:
                    f.write(f"{op['from']}\t!\n")
    # 5. route overlay + incremental sitemaps
    # Route/sitemap membership changes are driven by the final search-row route
    # buckets (including edition bucket moves), additions and deletions.
    sitemap_buckets = set()
    def _record_id_from_tracked(name: str) -> str:
        return name.rsplit("/", 1)[-1]
    if search_rows or search_deletes:
        for row in search_rows:
            fam, rid = row["family"], row["id"]
            b = int(row.get("route_bucket")) if row.get("route_bucket") is not None else route_bucket(ROOT, fam, rid)
            old_b = row.get("old_route_bucket")
            if old_b is not None and int(old_b) != b:
                ob = int(old_b)
                sitemap_buckets.add(f"{fam}:{ob:03d}")
                pold = ROOT / "shared" / "generated" / "routes-overlay" / fam / f"b{ob:03d}.jsonl"
                pold.parent.mkdir(parents=True, exist_ok=True)
                with pold.open("a", encoding="utf-8") as f:
                    f.write(json.dumps({"op": "delete", "id": rid}) + "\n")
            sitemap_buckets.add(f"{fam}:{b:03d}")
            p = ROOT / "shared" / "generated" / "routes-overlay" / fam / f"b{b:03d}.jsonl"
            p.parent.mkdir(parents=True, exist_ok=True)
            with p.open("a", encoding="utf-8") as f:
                f.write(json.dumps({"op": "update", "id": rid, "url": row.get("url", f"/{fam}/{rid}"),
                                    "lastmod": row.get("last_modified", "")}) + "\n")
        for d in search_deletes:
            fam, rid = d["family"], d["id"]
            b = int(d.get("bucket")) if d.get("bucket") is not None else route_bucket(ROOT, fam, rid)
            sitemap_buckets.add(f"{fam}:{b:03d}")
            p = ROOT / "shared" / "generated" / "routes-overlay" / fam / f"b{b:03d}.jsonl"
            p.parent.mkdir(parents=True, exist_ok=True)
            with p.open("a", encoding="utf-8") as f:
                f.write(json.dumps({"op": "delete", "id": rid}) + "\n")
    added = [op for op in tracked_ops if op["op"] == "ensure"]
    for op in tracked_ops:
        if op["op"] == "remove":
            fam, rid = op["name"].split("/", 1)[0], _record_id_from_tracked(op["name"])
            sitemap_buckets.add(f"{fam}:{route_bucket(ROOT, fam, rid):03d}")
    for proj_name, name in removed:
        fam, rid = name.split("/", 1)[0], _record_id_from_tracked(name)
        sitemap_buckets.add(f"{fam}:{route_bucket(ROOT, fam, rid):03d}")
    for op in added:
        fam, rid = op["name"].split("/", 1)[0], _record_id_from_tracked(op["name"])
        sitemap_buckets.add(f"{fam}:{route_bucket(ROOT, fam, rid):03d}")
    if not a.skip_sitemaps and sitemap_buckets:
        stages["sitemaps"] = run([sys.executable, str(ROOT / "tools" / "build_sitemaps.py"),
                                  "--buckets", ",".join(sorted(sitemap_buckets))])
    total = round(time.perf_counter() - t0, 4)
    monthly = None
    if a.monthly_stats_out and Path(a.monthly_stats_out).exists():
        try: monthly = __import__("json").loads(Path(a.monthly_stats_out).read_text())
        except Exception: monthly = None
    report = {"mode": mode, "events": len(search_rows) + len(search_deletes), "seconds": total,
              "stages": {k: v.get("seconds") for k, v in stages.items()},
              "stage_rss_mib": {k: v.get("max_rss_mib") for k, v in stages.items()},
              "targets": build_targets, "tracked_ops": len(tracked_ops),
              "search_rows": len(search_rows), "search_deletes": len(search_deletes),
              "touched_buckets": len(sitemap_buckets), "detail": stages}
    if monthly is not None: report["monthly"] = monthly
    out = Path(a.report) if a.report else ROOT / "benchmarks" / "out" / "incremental-report.json"
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(report, indent=2) + "\n")
    print(json.dumps({k: report[k] for k in ("events", "seconds", "stages", "stage_rss_mib", "targets",
                                              "tracked_ops", "search_rows", "search_deletes")}, indent=2))


if __name__ == "__main__":
    main()
