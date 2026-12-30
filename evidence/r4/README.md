# Round 4 evidence map

Canonical final evidence (prefer these files when citing results):

- `r4-summary.json` — aggregate Round-4 metrics, stage timings, verification, maintenance, monthly diff/reconciliation, recovery, storage/cost lifecycle.
- `build-p0.json` … `build-p4.json` — Round-4 agent partition build reports and stage timings (original completion run).
- `verify-go-p0.json` … `verify-go-p4.json` — original five-partition Go walk verification (all `ok=true`).
- `sqlite-identity-p0.json` … `sqlite-identity-p4.json` — original full five-partition SQLite identity/integrity audits (120 shards). After the p0 repair, p0 search was rebuilt and final p0 Go verification was rerun; the full five-partition SQLite audit was not repeated.
- `verify-go-p0-final.json` — final post-repair, post-resume p0 Go verification (`ok=true`, 12 checks, 0 errors, 402.2 s).
- `r4-sourcecheck.json`, `r4-linkcheck.json`, `r4-transfer-verify.json`, `r4-unified-tests.json`, `r4-negative-controls.json` — full source→route identity, sampled link/redirect check, route transfer checksums, integrated serving acceptance and negative controls.
- `r4-search-baseline.json`, `r4-search-optimised-clean.json` — benchmark comparison (clean final optimised run; baseline is pre-optimisation).
- `batches-r4-p0-final-fix3.json` — canonical final batch add/delete results with fixed tooling; `batches-r4-p0-final.json` duplicates this file. `e2e-r4-p0-final-fix3.json`, `targeted-r4-p0-final.json` — canonical final E2E/targeted results.
- `r4-genuine-reconciliation.json`, `r4-oct-nov-diff.json`, `r4-oct-nov-distribution.json`, `r4-oct-nov-events-manifest.json` — genuine monthly diff counts and bounded genuine reconciliation; manifest pins the 2.1 GB event stream retained locally outside Git (`openlibrary-campaign/inputs/oct-nov-events.jsonl`, SHA-256 `be18c18a3c38b893390e026260ffb45b7028ade7bf2e16dc44fd6ca336a21774`).
- `nochange-wa.log`, `nochange-wa-time.txt`, `resume-wa.log`, `resume-wa.rc` — interrupted p0 WA build and exact-resume recovery evidence. `noop-wa.log`/`noop-wa-time.txt`, `noop-ed.log`/`noop-ed-time.txt` — settled no-change builds.
- `r4-infrastructure-lifecycle.json` — estimated Round-4/cumulative spend and verified cleanup inventory.
- `r4-benchmark-summary.md` — concise outreach/infographic benchmark summary with qualifications.
- `r4-publication-validation.json` — local full-site validation diagnostic (stale ignored public assets for concurrent campaigns; Open Library had zero validation errors; remaining errors were pre-existing LeftToSolve styling issues).
- `r4-browser-audit.json` — Playwright desktop/tablet/mobile/narrow layout audit (four viewports, zero console/request errors, zero page overflow, zero chart clipping/overlaps, all fragment anchors valid; homepage/sites inventory also checked).
- `nift-mon-r4-*.jsonl`, `time-r4-*.txt`, `r4-p*-*.log`, `links-r4-p*.json` — per-partition resource monitoring, timing and logs.

Superseded/intermediate evidence retained for transparency (not for headline figures):

- `batches-r4-p0.json` — initial pre-repair run where cross-partition edition restoration failed; superseded by `batches-r4-p0-final-fix3.json`.
- `batches-r4-p0-fixed.json`, `batches-r4-p0-fixed10000.json` — intermediate fix validation runs before empty-Edition-section cleanup.
- `batches-r4-p0-final.json` — final fixed run (same content as canonical `*-fix3.json` in the committed copy).
- `e2e-r4-p0-final.json` — pre-final-fix E2E run; canonical is `e2e-r4-p0-final-fix3.json`.
- `r4-search-optimised.json` — earlier optimised benchmark run while background verification work was active; canonical clean run is `r4-search-optimised-clean.json`.
- `repair-report.json`, `cleanup-empty.json` — repair/cleanup bookkeeping for the 1,001 affected p0 works; not performance evidence.
