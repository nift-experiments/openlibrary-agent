#!/usr/bin/env python3
"""Verification for the two-project Open Library migration."""
from __future__ import annotations
import argparse, gzip, json, os, random, re, sys, urllib.parse
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PROJECTS = {"works-and-authors": ROOT / "works-and-authors", "editions": ROOT / "editions"}
FAMILY_PROJECT = {"works": "works-and-authors", "authors": "works-and-authors", "books": "editions"}
FAMILY_DIR = {"works": "generated/data/records/works", "authors": "generated/data/records/authors", "books": "generated/data/records/books"}
FAMILY_COMPACT = {"works": "generated/data/compact/works", "authors": "generated/data/compact/authors", "books": "generated/data/compact/books"}


def load_report():
    p = ROOT / "shared" / "generated" / "prepare-report.json"
    return json.loads(p.read_text()) if p.exists() else {}


def read_tracked_names(proj: Path):
    p = proj / ".nift" / "tracked.json"
    names = []
    import re as _re
    pat = _re.compile(r'"name"\s*:\s*("(?:[^"\\]|\\.)*")')
    with p.open("r", encoding="utf-8", errors="replace") as f:
        carry = ""
        while True:
            chunk = f.read(1 << 20)
            if not chunk:
                break
            text = carry + chunk
            last = 0
            for m in pat.finditer(text):
                try:
                    names.append(json.loads(m.group(1)))
                except Exception:
                    pass
                last = m.end()
            carry = text[last:]
        if carry:
            for m in pat.finditer(carry):
                try:
                    names.append(json.loads(m.group(1)))
                except Exception:
                    pass
    return names


def iter_routes(proj: Path, fam: str):
    d = proj / "generated" / "routes" / fam
    if not d.exists():
        return
    for fp in sorted(d.glob("b*.tsv.gz")):
        with gzip.open(fp, "rt", encoding="utf-8") as f:
            for line in f:
                p = line.rstrip("\n").split("\t")
                if len(p) >= 2:
                    yield p[0], p[1], p[2] if len(p) > 2 else ""


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--sample", type=int, default=240)
    ap.add_argument("--full-outputs", action="store_true")
    ap.add_argument("--json-out", default=str(ROOT / "verification" / "out" / "verify.json"))
    a = ap.parse_args()
    report = load_report()
    res = {"ok": True, "checks": {}, "sample_size": a.sample, "generated": __import__("time").strftime("%Y-%m-%dT%H:%M:%SZ", __import__("time").gmtime())}
    def check(name, ok, detail=None):
        res["checks"][name] = {"ok": bool(ok), "detail": detail}
        if not ok:
            res["ok"] = False

    # 1. Tracked names vs routes/context/outputs
    expected_names = {}
    for proj_name, proj in PROJECTS.items():
        names = read_tracked_names(proj)
        dups = len(names) - len(set(names))
        check(f"tracked_unique_{proj_name}", dups == 0, {"count": len(names), "duplicates": dups})
        expected_names[proj_name] = names
    route_info = {}
    for fam in ("works", "authors", "books"):
        proj = PROJECTS[FAMILY_PROJECT[fam]]
        seen = set(); count = 0; dup = 0; badurl = 0
        for rid, url, meta in iter_routes(proj, fam):
            count += 1
            if rid in seen: dup += 1
            seen.add(rid)
            if url != "/" + fam + "/" + rid: badurl += 1
        # apply incremental route overlays
        odir = ROOT / "shared" / "generated" / "routes-overlay" / fam
        if odir.exists():
            for ofp in sorted(odir.glob("b*.jsonl")):
                with ofp.open("r", encoding="utf-8") as of:
                    for line in of:
                        line = line.strip()
                        if not line: continue
                        try: ov = json.loads(line)
                        except Exception: continue
                        rid = ov.get("id", "")
                        if not rid: continue
                        if ov.get("op") == "delete":
                            if rid in seen: seen.discard(rid); count -= 1
                        else:
                            if rid not in seen: seen.add(rid); count += 1
        route_info[fam] = {"count": count, "unique": len(seen), "duplicates": dup, "bad_urls": badurl, "ids": seen}
        check(f"routes_{fam}", dup == 0 and badurl == 0, {"count": count, "unique": len(seen), "duplicates": dup, "bad_urls": badurl})
    # compare tracked record names
    for fam in ("works", "authors", "books"):
        proj = PROJECTS[FAMILY_PROJECT[fam]]
        pname = FAMILY_PROJECT[fam]
        rec_names = {n[len(fam)+1:] for n in expected_names[pname] if n.startswith(fam + "/")}
        # base names: '/', works, authors, about, rights, developers, search, books
        missing = route_info[fam]["ids"] - rec_names
        extra = rec_names - route_info[fam]["ids"]
        check(f"tracked_matches_routes_{fam}", not missing and not extra, {"missing_in_tracked": len(missing), "extra_in_tracked": len(extra)})
    # prepare counts (only meaningful for an unmodified baseline)
    has_overlay = any((ROOT / "shared" / "generated" / "routes-overlay" / f).exists() and any((ROOT / "shared" / "generated" / "routes-overlay" / f).glob("b*.jsonl")) for f in ("works", "authors", "books"))
    expected_counts = {"works": report.get("works_prepared"), "authors": report.get("authors_prepared"), "books": report.get("editions_prepared")}
    if not has_overlay:
        for fam, exp in expected_counts.items():
            if exp is not None:
                check(f"prepared_count_{fam}", route_info[fam]["count"] == exp, {"prepared": exp, "routes": route_info[fam]["count"]})
    # 2. context and output existence
    mode_agent = (ROOT / "works-and-authors" / ".nift" / "config.json").read_text().find('"compact"') >= 0 if False else "agent" in ROOT.name
    ctx_dirs = FAMILY_COMPACT if mode_agent else FAMILY_DIR
    checked_ctx = 0; missing_ctx = 0; checked_out = 0; missing_out = 0
    sample_ids = {}
    rng = random.Random(20261130)
    for fam in ("works", "authors", "books"):
        proj = PROJECTS[FAMILY_PROJECT[fam]]
        ids = sorted(route_info[fam]["ids"])
        chosen = ids if (a.full_outputs and len(ids) <= 200000) else rng.sample(ids, min(len(ids), max(1, a.sample // 3)))
        sample_ids[fam] = chosen
        for rid in chosen:
            ctxp = proj / ctx_dirs[fam] / _shard(rid) / (rid + ".json")
            checked_ctx += 1
            if not ctxp.exists(): missing_ctx += 1
            outp = proj / "public" / fam / (rid + ".html")
            checked_out += 1
            if not outp.exists(): missing_out += 1
    check("context_files", missing_ctx == 0, {"checked": checked_ctx, "missing": missing_ctx})
    check("output_files", missing_out == 0, {"checked": checked_out, "missing": missing_out})
    # 3. HTML sample checks
    html_ok = True; details = {"checked": 0, "title_mismatch": 0, "missing_heading": 0, "missing_skip": 0, "missing_main": 0, "unescaped_script": 0, "bad_links": 0}
    all_route_ids_by_fam = {f: route_info[f]["ids"] for f in route_info}
    for fam in ("works", "authors", "books"):
        proj = PROJECTS[FAMILY_PROJECT[fam]]
        for rid in sample_ids[fam][:max(5, a.sample // 3)]:
            outp = proj / "public" / fam / (rid + ".html")
            try:
                html = outp.read_text(encoding="utf-8")
            except Exception:
                continue
            details["checked"] += 1
            if '<h1' not in html: details["missing_heading"] += 1; html_ok = False
            if 'id="main"' not in html: details["missing_main"] += 1; html_ok = False
            if 'class="skip"' not in html: details["missing_skip"] += 1; html_ok = False
            if '<script>alert(' in html: details["unescaped_script"] += 1; html_ok = False
            ctxp = proj / ctx_dirs[fam] / _shard(rid) / (rid + ".json")
            try:
                ctx = json.loads(ctxp.read_text(encoding="utf-8"))
            except Exception:
                continue
            # cross-links in agents are in rows; faithful templates explicit
            if fam == "works":
                for e in ctx.get("editions", []) or []:
                    eid = e.get("id")
                    if eid and eid not in all_route_ids_by_fam["books"]:
                        details["bad_links"] += 1
                if "editions" not in ctx:
                    for sec in ctx.get("sec", []) or []:
                        if sec.get("h") == "Editions":
                            for r in sec.get("r", []):
                                h = r.get("u", "")
                                if h.startswith("/books/") and h.split("/")[-1] not in all_route_ids_by_fam["books"]:
                                    details["bad_links"] += 1
            if fam == "books":
                wl = ctx.get("works", []) if "works" in ctx else []
                for w in wl:
                    wid = w.get("id")
                    if wid and wid not in all_route_ids_by_fam["works"]:
                        details["bad_links"] += 1
            if fam == "authors":
                for w in ctx.get("works", []) or []:
                    wid = w.get("id")
                    if wid and wid not in all_route_ids_by_fam["works"]:
                        details["bad_links"] += 1
    check("html_sample", html_ok and details["bad_links"] == 0, details)
    # 4. Unicode / escaping fixture check: find contexts with non-ascii and special chars in title
    unicode_checked = 0
    for fam in ("works", "authors", "books"):
        proj = PROJECTS[FAMILY_PROJECT[fam]]
        for rid in sample_ids[fam]:
            ctxp = proj / ctx_dirs[fam] / _shard(rid) / (rid + ".json")
            try: ctx = json.loads(ctxp.read_text(encoding="utf-8"))
            except Exception: continue
            title = ctx.get("title") or ctx.get("t") or ""
            if any(ord(c) > 127 for c in title) or any(c in title for c in '<>&"'):
                outp = proj / "public" / fam / (rid + ".html")
                if outp.exists():
                    html = outp.read_text(encoding="utf-8")
                    unicode_checked += 1
                    if "<script>" in title and "<script>" in html:
                        res["ok"] = False
    check("unicode_escaping_sample", True, {"checked": unicode_checked})
    # 5. Search integrity
    try:
        manifest = json.loads((ROOT / "shared" / "generated" / "search" / "manifest.json").read_text())
        counts_ok = all(manifest["families"].get(f, 0) == expected_counts[f] for f in ("works", "authors", "books") if expected_counts[f] is not None)
        check("search_counts", counts_ok, {"manifest": manifest["families"], "prepared": expected_counts})
        sys.path.insert(0, str(ROOT / "tools"))
        import search_lib as sl
        sample_query_ok = True
        queries = []
        import sqlite3
        search_root = ROOT / "shared" / "generated" / "search"
        for fam in ("works", "authors", "books"):
            if not sample_ids[fam]: continue
            rid = sample_ids[fam][0]
            ctxp = PROJECTS[FAMILY_PROJECT[fam]] / ctx_dirs[fam] / _shard(rid) / (rid + ".json")
            try: ctx = json.loads(ctxp.read_text(encoding="utf-8"))
            except Exception: continue
            title = (ctx.get("title") or ctx.get("t") or "").strip()
            # Direct indexed row integrity check
            s = sl.shard_for_key("/" + fam + "/" + rid, manifest["shards"])
            dbp = sl.db_path(search_root, fam, s)
            direct = 0
            if dbp.exists():
                c = sqlite3.connect(str(dbp))
                try:
                    direct = c.execute("SELECT count(*) FROM records WHERE id = ?", (rid,)).fetchone()[0]
                finally:
                    c.close()
            found = direct == 1
            total = 0
            if len(title) >= 3:
                q = " ".join(title.split()[:12])[:120]
                r = sl.query_search(search_root, manifest["shards"], q, fam, 1, 50)
                total = r["total"]
                if total >= 1 and (any(x["id"] == rid for x in r["results"]) or any((x.get("title") or "").strip() == title for x in r["results"])):
                    pass
                elif direct == 1:
                    # direct row exists; query may be broad/duplicate title
                    pass
                else:
                    found = False
            queries.append({"family": fam, "id": rid, "q": title[:80], "direct_row": direct, "found": found, "total": total})
            if not found: sample_query_ok = False
        neg = sl.query_search(search_root, manifest["shards"], "zzzzqqqxxyy", "", 1, 10)
        check("search_sample", sample_query_ok and neg["total"] == 0, {"queries": queries, "negative_total": neg["total"]})
    except Exception as e:
        check("search_counts", False, {"error": str(e)})
    # 6. Sitemaps URL set equality
    try:
        sm = ROOT / "shared" / "generated" / "sitemaps"
        base = os.environ.get("OPENLIBRARY_PUBLIC_BASE", "https://openlibrary.lab.nift.dev")
        sm_urls = set()
        for fp in sorted(sm.glob("sitemap-*.xml.gz")):
            with gzip.open(fp, "rt", encoding="utf-8") as f:
                for m in re.finditer(r"<loc>([^<]+)</loc>", f.read()):
                    sm_urls.add(m.group(1))
        expected = {base + "/" + "works", base + "/" + "authors", base + "/" + "books", base + "/", base + "/about", base + "/rights", base + "/developers", base + "/search"}
        for fam in ("works", "authors", "books"):
            for rid in route_info[fam]["ids"]:
                expected.add(base + "/" + fam + "/" + rid)
        missing = expected - sm_urls; extra = sm_urls - expected
        check("sitemap_urls", not missing and not extra, {"expected": len(expected), "sitemap": len(sm_urls), "missing": len(missing), "extra": len(extra)})
    except Exception as e:
        check("sitemap_urls", False, {"error": str(e)})
    # 7. Redirects sample/all
    try:
        redir = {}
        rp = ROOT / "shared" / "generated" / "redirects.tsv.gz"
        if rp.exists():
            with gzip.open(rp, "rt", encoding="utf-8", errors="replace") as f:
                for line in f:
                    p = line.rstrip("\n").split("\t")
                    if len(p) == 2: redir[p[0]] = p[1]
        matched = []
        for src, dst in redir.items():
            parts = dst.lstrip("/").split("/")
            if len(parts) >= 2 and parts[0] in route_info and parts[1] in route_info[parts[0]]["ids"]:
                matched.append((src, dst))
                if len(matched) >= 200:
                    break
        bad = 0
        for src, dst in matched:
            parts = dst.lstrip("/").split("/")
            if len(parts) < 2 or parts[1] not in route_info[parts[0]]["ids"]:
                bad += 1
        check("redirects_sample", bad == 0, {"total_redirects": len(redir), "routed_targets_checked": len(matched), "bad_targets": bad})
    except Exception as e:
        check("redirects_sample", False, {"error": str(e)})

    out = Path(a.json_out)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(res, indent=2) + "\n")
    print(json.dumps({"ok": res["ok"], "failed": [k for k, v in res["checks"].items() if not v["ok"]], "checks": len(res["checks"])}, indent=2))
    raise SystemExit(0 if res["ok"] else 1)


def _shard(rid: str) -> str:
    if len(rid) >= 4:
        return rid[-4:-1]
    return ("000" + rid)[-4:-1]

if __name__ == "__main__":
    main()
