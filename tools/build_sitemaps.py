#!/usr/bin/env python3
"""Build or incrementally maintain sharded XML sitemaps."""
from __future__ import annotations
import argparse, concurrent.futures, gzip, json, os, re, sys, time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BASE = os.environ.get("OPENLIBRARY_PUBLIC_BASE", "https://openlibrary.lab.nift.dev")
MAX_URLS = 50000
FAMILIES = {
    "works": ROOT / "works-and-authors" / "generated" / "routes" / "works",
    "authors": ROOT / "works-and-authors" / "generated" / "routes" / "authors",
    "books": ROOT / "editions" / "generated" / "routes" / "books",
}
BASE_URLS = ["/", "/works", "/authors", "/books", "/about", "/rights", "/developers", "/search"]
DATE_RE = re.compile(r"^\d{4}-\d{2}-\d{2}")


def gzopen_write(path: Path):
    fh = open(path, "wb")
    gz = gzip.GzipFile(filename="", mode="wb", fileobj=fh, mtime=0)
    return fh, gz


def write_parts(out: Path, prefix: str, entries: list[tuple[str, str]]):
    for p in out.glob(f"{prefix}-p*.xml.gz"):
        p.unlink()
    if not entries:
        return []
    names = []
    for i in range(0, len(entries), MAX_URLS):
        chunk = entries[i:i + MAX_URLS]
        name = f"{prefix}-p{i // MAX_URLS}.xml.gz"
        fh, gz = gzopen_write(out / name)
        gz.write(b'<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n')
        for url, lm in chunk:
            loc = BASE + url
            if lm and DATE_RE.match(lm):
                gz.write(f"<url><loc>{loc}</loc><lastmod>{lm[:10]}</lastmod></url>\n".encode())
            else:
                gz.write(f"<url><loc>{loc}</loc></url>\n".encode())
        gz.write(b"</urlset>\n"); gz.close(); fh.close()
        names.append(name)
    return names


def build_base(out: Path):
    return write_parts(out, "sitemap-base", [(u, "") for u in BASE_URLS])


def build_bucket(out: Path, fam: str, b: int):
    prefix = f"sitemap-{fam}-b{b:03d}"
    route_file = FAMILIES[fam] / f"b{b:03d}.tsv.gz"
    overlay_file = ROOT / "shared" / "generated" / "routes-overlay" / fam / f"b{b:03d}.jsonl"
    overlay = {}
    if overlay_file.exists():
        with overlay_file.open("r", encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if not line:
                    continue
                try:
                    obj = json.loads(line)
                except Exception:
                    continue
                overlay[obj.get("id", "")] = obj
    entries = []
    seen = set()
    if route_file.exists():
        with gzip.open(route_file, "rt", encoding="utf-8") as f:
            for line in f:
                p = line.rstrip("\n").split("\t")
                if len(p) < 2:
                    continue
                rid, url = p[0], p[1]
                lm = p[2] if len(p) > 2 else ""
                ov = overlay.get(rid)
                if ov is not None:
                    if ov.get("op") == "delete":
                        continue
                    url = ov.get("url", url)
                    lm = ov.get("lastmod", lm)
                    overlay.pop(rid, None)
                entries.append((url, lm))
                seen.add(rid)
    for rid, ov in overlay.items():
        if ov.get("op") != "delete":
            entries.append((ov.get("url", f"/{fam}/{rid}"), ov.get("lastmod", "")))
    names = write_parts(out, prefix, entries)
    return len(entries), names


def write_index(out: Path):
    parts = sorted(p.name for p in out.glob("sitemap-*.xml.gz"))
    idx = ['<?xml version="1.0" encoding="UTF-8"?>', '<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">']
    for name in parts:
        idx.append(f"<sitemap><loc>{BASE}/sitemaps/{name}</loc></sitemap>")
    idx.append("</sitemapindex>")
    (out / "sitemap-index.xml").write_text("\n".join(idx) + "\n")
    return len(parts)


def _bucket_task(args):
    out, fam, b = args
    n, names = build_bucket(Path(out), fam, b)
    return fam, b, n, names


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default="")
    ap.add_argument("--buckets", default="", help="comma-separated fam:bNNN incremental buckets")
    ap.add_argument("--workers", type=int, default=0)
    a = ap.parse_args()
    out = Path(a.out) if a.out else ROOT / "shared" / "generated" / "sitemaps"
    out.mkdir(parents=True, exist_ok=True)
    t0 = time.perf_counter()
    if a.buckets:
        touched = []
        for spec in a.buckets.split(","):
            spec = spec.strip()
            if not spec or ":" not in spec:
                continue
            fam, bs = spec.split(":", 1)
            b = int(bs)
            if fam in FAMILIES and 0 <= b < 256:
                build_bucket(out, fam, b)
                touched.append(spec)
        parts = write_index(out)
        manifest = {"incremental": True, "touched_buckets": touched, "parts": parts,
                    "seconds": round(time.perf_counter() - t0, 3)}
    else:
        for p in out.glob("sitemap-*.xml.gz"):
            p.unlink()
        build_base(out)
        tasks = [(str(out), fam, b) for fam in FAMILIES for b in range(256)]
        workers = a.workers or min(len(tasks), max(1, os.cpu_count() or 1))
        urls = 0
        with concurrent.futures.ProcessPoolExecutor(max_workers=workers) as ex:
            for fam, b, n, names in ex.map(_bucket_task, tasks):
                urls += n
        total_buckets = len(tasks)
        urls += len(BASE_URLS)
        parts = write_index(out)
        manifest = {"urls": urls, "parts": parts, "buckets": total_buckets, "workers": workers,
                    "seconds": round(time.perf_counter() - t0, 3),
                    "generated": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}
    (out / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    print(json.dumps(manifest, indent=2))


if __name__ == "__main__":
    main()
