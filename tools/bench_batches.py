#!/usr/bin/env python3
"""Benchmark known-change-set additions, deletions and modifications."""
from __future__ import annotations
import argparse, gzip, hashlib, json, os, shutil, subprocess, sys, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
NIFT = os.environ.get("NIFT_BIN", "nift")


def _shard(rid: str) -> str:
    return rid[-4:-1] if len(rid) >= 4 else ("000" + rid)[-4:-1]


def _tracked(fam: str, rid: str) -> str:
    return f"{fam}/{_shard(rid)}/{rid}"


def raw_part_files(raw: Path, fam: str):
    return sorted((raw / fam).glob("part-*.tsv"))


def first_keys(raw: Path, fam: str, n: int):
    keys = []
    for fp in raw_part_files(raw, fam):
        with fp.open("r", encoding="utf-8", errors="replace") as f:
            for line in f:
                if "\t" in line:
                    keys.append(line.split("\t", 1)[0])
                    if len(keys) >= n:
                        return keys
    return keys


def get_payloads(raw: Path, fam: str, ids: list[str]):
    wanted = set(ids)
    out = {}
    for fp in raw_part_files(raw, fam):
        with fp.open("r", encoding="utf-8", errors="replace") as f:
            for line in f:
                if "\t" not in line:
                    continue
                key, payload = line.rstrip("\n").split("\t", 1)
                if key in wanted:
                    out[key] = json.loads(payload)
                    wanted.discard(key)
                    if not wanted:
                        return out
    return out


def run_incremental(events_path: Path, report: Path):
    cmd = [sys.executable, str(ROOT / "tools" / "incremental.py"), "--events", str(events_path),
           "--report", str(report)]
    p = subprocess.run(cmd, cwd=ROOT, text=True, capture_output=True)
    if p.returncode:
        sys.stderr.write(p.stdout[-1000:] + p.stderr[-1000:])
        raise RuntimeError("incremental apply failed")
    return json.loads(report.read_text())


def file_sha(path: Path):
    try:
        return hashlib.sha256(path.read_bytes()).hexdigest()
    except OSError:
        return None


def nift_state(project: str):
    proj = ROOT / project
    n = proj / ".nift"
    sizes = {}
    for p in n.rglob("*"):
        if p.is_file():
            sizes[str(p.relative_to(n))] = p.stat().st_size
    tracked = n / "tracked.json"
    return {"nift_files": len(sizes), "nift_bytes": sum(sizes.values()),
            "tracked_bytes": tracked.stat().st_size if tracked.exists() else 0,
            "overlay_bytes": sum(v for k, v in sizes.items() if "overlay" in k.lower())}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--raw", default="/data/subsets/100000")
    ap.add_argument("--sizes", default="1,10,100,1000")
    ap.add_argument("--skip-verify-counts", action="store_true")
    ap.add_argument("--report", default=str(ROOT / "benchmarks" / "out" / "batches.json"))
    a = ap.parse_args()
    raw = Path(a.raw)
    sizes = [int(x) for x in a.sizes.split(",") if x.strip()]
    out = {"mode": "agent" if "agent" in ROOT.name else "faithful", "raw": str(raw), "workloads": {}}
    # baseline page hashes for sample works and editions
    work_ids_available = first_keys(raw, "works", max(sizes) + 10)
    ed_ids_available = first_keys(raw, "editions", max(sizes) + 10)
    base_files = {}
    for wid in work_ids_available[:max(sizes) + 5]:
        p = ROOT / "works-and-authors" / "public" / "works" / _shard(wid) / (wid + ".html")
        base_files[("works", wid)] = file_sha(p)
    for eid in ed_ids_available[:max(sizes) + 5]:
        p = ROOT / "editions" / "public" / "books" / (eid + ".html")
        base_files[("books", eid)] = file_sha(p)
    # 1. modifications of works
    for n in sizes:
        ids = work_ids_available[:n]
        payloads = get_payloads(raw, "works", ids)
        events = []
        revert = []
        for key in ids:
            if key not in payloads: continue
            old = payloads[key]
            new = dict(old)
            new["title"] = (new.get("title") or "") + " [batch-edit]"
            events.append({"family": "works", "key": key, "id": key.split("/")[-1], "op": "update", "payload": new})
            revert.append({"family": "works", "key": key, "id": key.split("/")[-1], "op": "update", "payload": old})
        ep = ROOT / "benchmarks" / "out" / f"events-mod-{n}.jsonl"
        rp = ROOT / "benchmarks" / "out" / f"events-mod-{n}-revert.jsonl"
        ep.parent.mkdir(parents=True, exist_ok=True)
        ep.write_text("\n".join(json.dumps(e, ensure_ascii=False) for e in events) + "\n")
        rp.write_text("\n".join(json.dumps(e, ensure_ascii=False) for e in revert) + "\n")
        before = nift_state("works-and-authors")
        rec = run_incremental(ep, ROOT / "benchmarks" / "out" / f"batches-mod-{n}.json")
        marker_ok = True
        for key in ids[:3]:
            html = (ROOT / "works-and-authors" / "public" / "works" / _shard(key.split("/")[-1]) / (key.split("/")[-1] + ".html")).read_text(encoding="utf-8", errors="replace")
            if "[batch-edit]" not in html: marker_ok = False
        rec2 = run_incremental(rp, ROOT / "benchmarks" / "out" / f"batches-mod-{n}-revert.json")
        restored = all(file_sha(ROOT / "works-and-authors" / "public" / "works" / _shard(k.split("/")[-1]) / (k.split("/")[-1] + ".html")) == base_files.get(("works", k.split("/")[-1])) for k in ids if ("works", k.split("/")[-1]) in base_files)
        after = nift_state("works-and-authors")
        out["workloads"][f"modify_works_{n}"] = {"apply": rec, "revert": rec2, "marker_ok": marker_ok,
                                                 "restored_output": restored, "state_before": before, "state_after": after}
        print(f"modify {n}: {rec['seconds']}s marker={marker_ok} restored={restored}", flush=True)
    # 2. additions / deletions of editions linked to existing works
    for n in sizes:
        work_keys = work_ids_available[:max(1, min(len(work_ids_available), n))]
        existing_author_keys = first_keys(raw, "authors", 1)
        events = []
        revert = []
        added_ids = []
        for i in range(n):
            eid = f"OLBATCHADD{i+1:06d}M"
            wid = work_keys[i % len(work_keys)].split("/")[-1]
            payload = {"key": f"/books/{eid}", "title": f"Batch Added Edition {i+1}",
                       "works": [{"key": f"/works/{wid}"}], "publish_date": "2026",
                       "publishers": ["Nift Labs Test Press"], "type": {"key": "/type/edition"}}
            if existing_author_keys:
                payload["authors"] = [{"key": existing_author_keys[0]}]
            events.append({"family": "editions", "key": f"/books/{eid}", "id": eid, "op": "add", "payload": payload})
            revert.append({"family": "editions", "key": f"/books/{eid}", "id": eid, "op": "delete"})
            added_ids.append(eid)
        ep = ROOT / "benchmarks" / "out" / f"events-add-{n}.jsonl"
        rp = ROOT / "benchmarks" / "out" / f"events-add-{n}-remove.jsonl"
        ep.write_text("\n".join(json.dumps(e, ensure_ascii=False) for e in events) + "\n")
        rp.write_text("\n".join(json.dumps(e, ensure_ascii=False) for e in revert) + "\n")
        before = nift_state("editions")
        rec = run_incremental(ep, ROOT / "benchmarks" / "out" / f"batches-add-{n}.json")
        exists = all((ROOT / "editions" / "public" / "books" / _shard(eid) / (eid + ".html")).exists() for eid in added_ids[:5])
        rec2 = run_incremental(rp, ROOT / "benchmarks" / "out" / f"batches-add-{n}-remove.json")
        gone = all(not (ROOT / "editions" / "public" / "books" / _shard(eid) / (eid + ".html")).exists() for eid in added_ids[:5])
        restored = all(file_sha(ROOT / "works-and-authors" / "public" / "works" / _shard(k.split("/")[-1]) / (k.split("/")[-1] + ".html")) == base_files.get(("works", k.split("/")[-1])) for k in work_keys[:5] if ("works", k.split("/")[-1]) in base_files)
        after = nift_state("editions")
        out["workloads"][f"add_delete_editions_{n}"] = {"add": rec, "delete": rec2, "outputs_exist": exists,
                                                       "outputs_removed": gone, "works_restored": restored,
                                                       "state_before": before, "state_after": after}
        print(f"add/delete editions {n}: add={rec['seconds']}s delete={rec2['seconds']}s", flush=True)
    rp = Path(a.report); rp.parent.mkdir(parents=True, exist_ok=True)
    rp.write_text(json.dumps(out, indent=2) + "\n")
    print(json.dumps({k: {"add_or_apply": v.get("apply", v.get("add", {})).get("seconds"),
                           "revert_or_delete": v.get("revert", v.get("delete", {})).get("seconds")}
                      for k, v in out["workloads"].items()}, indent=2))

if __name__ == "__main__":
    main()
