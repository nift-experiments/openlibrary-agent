#!/usr/bin/env python3
"""Unified local serving layer for the two independent Nift catalogue projects."""
from __future__ import annotations
import argparse, gzip, json, mimetypes, os, posixpath, sys, threading, time, urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "tools"))
import search_lib as sl

MIME = {".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8",
        ".js": "application/javascript; charset=utf-8", ".json": "application/json; charset=utf-8",
        ".xml": "application/xml; charset=utf-8", ".gz": "application/gzip", ".svg": "image/svg+xml",
        ".ico": "image/x-icon", ".png": "image/png", ".txt": "text/plain; charset=utf-8"}

class State:
    def __init__(self, root: Path, shards: int):
        self.root = root
        self.shards = shards
        self.works = root / "works-and-authors" / "public"
        self.editions = root / "editions" / "public"
        self.shared = root / "shared" / "generated"
        self.search = self.shared / "search"
        self.sitemaps = self.shared / "sitemaps"
        self.redirects = None
        self.redirect_lock = threading.Lock()

    def load_redirects(self):
        if self.redirects is not None:
            return self.redirects
        with self.redirect_lock:
            if self.redirects is not None:
                return self.redirects
            d = {}
            p = self.shared / "redirects.tsv.gz"
            if p.exists():
                with gzip.open(p, "rt", encoding="utf-8", errors="replace") as f:
                    for line in f:
                        parts = line.rstrip("\n").split("\t")
                        if len(parts) == 2 and parts[0] != parts[1]:
                            d[parts[0]] = parts[1]
            ov = self.shared / "redirects.overlay.tsv"
            if ov.exists():
                with ov.open("r", encoding="utf-8", errors="replace") as f:
                    for line in f:
                        parts = line.rstrip("\n").split("\t")
                        if len(parts) != 2:
                            continue
                        if parts[1] == "!":
                            d.pop(parts[0], None)
                        elif parts[0] != parts[1]:
                            d[parts[0]] = parts[1]
            self.redirects = d
            return d

    def resolve(self, urlpath: str):
        if urlpath in ("/sitemap-index.xml",):
            return self.sitemaps / "sitemap-index.xml"
        if urlpath.startswith("/sitemaps/"):
            name = posixpath.basename(urlpath)
            return self.sitemaps / name
        if urlpath.startswith("/books"):
            base = self.editions
        else:
            base = self.works
        rel = urlpath.lstrip("/")
        if rel == "":
            return base / "index.html"
        # assets can live in either project; prefer works then editions
        if rel.startswith("assets/"):
            for b in (self.works, self.editions):
                p = b / rel
                if p.is_file():
                    return p
            return None
        safe = posixpath.normpath(rel)
        if safe.startswith("..") or safe.startswith("/"):
            return None
        candidates = []
        parts = safe.split("/")
        if len(parts) == 2 and parts[0] in ("works", "authors", "books"):
            fam, rid = parts
            sh = _shard(rid)
            candidates.append(base / fam / sh / (rid + ".html"))
        elif len(parts) == 3 and parts[0] in ("works", "authors", "books"):
            # also accept the actual tracked/output path directly
            candidates.append(base / safe + ".html")
        candidates.append(base / safe)
        if "." not in posixpath.basename(safe):
            candidates.append(base / (safe + ".html"))
            candidates.append(base / safe / "index.html")
        for p in candidates:
            if p.is_file():
                return p
        return None


def _shard(rid: str) -> str:
    if len(rid) >= 4:
        return rid[-4:-1]
    return ("000" + rid)[-4:-1]


def make_handler(state: State):
    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"
        server_version = "OpenLibraryNiftLab/1.0"
        disable_nagle_algorithm = True

        def log_message(self, fmt, *args):
            pass

        def _send(self, code, body: bytes, ctype="text/plain; charset=utf-8", headers=None):
            self.send_response(code)
            self.send_header("Content-Type", ctype)
            self.send_header("Content-Length", str(len(body)))
            self.send_header("X-Content-Type-Options", "nosniff")
            if headers:
                for k, v in headers.items():
                    self.send_header(k, v)
            self.end_headers()
            if self.command != "HEAD":
                self.wfile.write(body)

        def _send_file(self, path: Path, cache="public, max-age=300"):
            try:
                f = open(path, "rb")
            except OSError:
                self._send(404, b"Not found\n")
                return
            try:
                size = os.fstat(f.fileno()).st_size
                ctype = MIME.get(path.suffix.lower()) or mimetypes.guess_type(str(path))[0] or "application/octet-stream"
                self.send_response(200)
                self.send_header("Content-Type", ctype)
                self.send_header("Content-Length", str(size))
                self.send_header("Cache-Control", cache)
                self.send_header("X-Content-Type-Options", "nosniff")
                self.end_headers()
                if self.command != "HEAD":
                    try:
                        self.connection.sendfile(f)
                    except Exception:
                        while True:
                            chunk = f.read(262144)
                            if not chunk:
                                break
                            self.wfile.write(chunk)
            finally:
                f.close()

        def do_HEAD(self):
            self.do_GET()

        def do_GET(self):
            parsed = urllib.parse.urlsplit(self.path)
            path = urllib.parse.unquote(parsed.path)
            if path == "/api/search":
                self.handle_search(parsed.query)
                return
            if path == "/api/health":
                self._send(200, json.dumps({"ok": True}).encode(), "application/json")
                return
            redirects = state.load_redirects()
            if path in redirects:
                self._send(301, b"", headers={"Location": redirects[path]})
                return
            if path != "/" and path.endswith("/"):
                path2 = path.rstrip("/")
                p = state.resolve(path2)
                if p is not None:
                    self._send(301, b"", headers={"Location": path2})
                    return
            p = state.resolve(path)
            if p is None:
                self._send(404, b"Not found\n")
                return
            self._send_file(p)

        def handle_search(self, query: str):
            qs = urllib.parse.parse_qs(query, keep_blank_values=True)
            q = (qs.get("q") or [""])[0].strip()
            family = (qs.get("family") or [""])[0].strip()
            try:
                page = max(1, int((qs.get("page") or ["1"])[0]))
            except ValueError:
                page = 1
            try:
                per_page = min(100, max(1, int((qs.get("per_page") or ["20"])[0])))
            except ValueError:
                per_page = 20
            t = time.perf_counter()
            try:
                res = sl.query_search(state.search, state.shards, q, family, page, per_page)
            except Exception as e:
                self._send(500, json.dumps({"error": str(e)}).encode(), "application/json; charset=utf-8")
                return
            res["elapsed_ms"] = round((time.perf_counter() - t) * 1000, 2)
            body = json.dumps(res, ensure_ascii=False).encode()
            self._send(200, body, "application/json; charset=utf-8", {"Cache-Control": "no-store"})
    return Handler


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--root", default=str(ROOT))
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8080)
    ap.add_argument("--shards", type=int, default=0)
    a = ap.parse_args()
    root = Path(a.root)
    shards = a.shards
    if not shards:
        try:
            shards = json.loads((root / "shared" / "generated" / "search" / "manifest.json").read_text())["shards"]
        except Exception:
            shards = int(os.environ.get("OPENLIBRARY_SEARCH_SHARDS", "8"))
    state = State(root, shards)
    ThreadingHTTPServer.request_queue_size = 256
    srv = ThreadingHTTPServer((a.host, a.port), make_handler(state))
    srv.daemon_threads = True
    print(f"serving {root} on http://{a.host}:{a.port} (search shards={shards})", flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        srv.server_close()

if __name__ == "__main__":
    main()
