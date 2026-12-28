# AGENTS.md — Open Library agent-optimised migration

<!-- nift:migration:start -->
This repository contains two independent Nift v4.24.0 projects that together
publish the Open Library experimental migration. Read `MIGRATION.md`,
`HANDOVER.md`, `README.md` and this file before making changes.
<!-- nift:migration:end -->

## Project-specific instructions

- This is an unofficial Nift Labs migration experiment; never imply affiliation
  with or endorsement by Open Library or the Internet Archive.
- Pinned source snapshot: Open Library monthly bulk dumps dated **2026-11-30**
  (works, editions, authors, redirects, deletes). Do not scrape live
  openlibrary.org pages, cover binaries or book files. Raw dumps live outside
  Git under `/data/raw/ol_dump_2026-11-30` (or `$OPENLIBRARY_RAW`).
- Each migration contains **two independent Nift projects**:
  `works-and-authors/` (works/authors routes) and `editions/` (books routes).
  Keep each project independently buildable; share source tooling and assets
  through repo-level `tools/` and copies, not cross-project Nift dependencies.
- Official Nift **v4.24.0** only. Do not modify Nift core. Verify the release
  binary with `NIFT_BIN` (SHA-256 recorded in `docs/`).
- Preserve canonical routes: `/works/<id>`, `/authors/<id>`, `/books/<id>`.
  Actual Nift tracked names are `works/<id>`, `authors/<id>`, `books/<id>` and
  root `/` (Nift project-relative names; no leading slash on non-root names).
- Preparation (`tools/prepare_go`, exposed by `tools/prepare.py`) and Nift
  rendering are separate measured stages. Do not move page rendering into the
  preparation engine; do not commit generated contexts, output, raw dumps,
  `.nift/tracked.json` state, `.nift` caches, search databases or large
  evidence binaries.
- Use `NIFT_BIN=/path/to/nift-4.24.0`. Build the preparation binary once before
  measured runs (`python3 tools/prepare.py --binary-only`).
- Reproduce commands:
  ```sh
  python3 tools/fetch_data.py --dest /data/raw/ol_dump_2026-11-30
  python3 tools/prepare.py --raw /data/raw/ol_dump_2026-11-30 --mode agent
  NIFT_BIN=/root/bin/nift-4.24.0 python3 tools/build.py --cold --clean-output --skip-prepare
  python3 tools/build_search.py && python3 tools/build_sitemaps.py
  python3 tools/verify.py --sample 240
  ```
- Incremental changes use `tools/incremental.py --events <events.jsonl>` (Go
  `apply` updates affected contexts and cross-project dependants, `nift track
  --batch` updates the registry via net-delta overlay, native targeted builds,
  shard search updates and incremental sitemaps). Snapshot reconciliation uses
  `ol-prepare diff --old <snapshot> --new <snapshot> --out events.jsonl`.
- Run `python3 tools/verify.py` before checkpoint commits. Keep `HANDOVER.md`
  and `investigation/STATUS.md` current. Do not declare completion without
  clean-checkout verification.
- Licensing: experiment code AGPL-3.0-or-later; upstream attribution preserved.
  See `docs/DATA-AND-RIGHTS.md` and `ATTRIBUTION.md`.
