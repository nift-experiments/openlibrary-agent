# Open Library × Nift v4.24.0 — verified benchmark summary

**Scope:** experimental migration of the pinned Open Library 2026-11-30 metadata snapshot using official, unmodified Nift v4.24.0 (executable SHA-256 `43f8c7767b05923360f1ea9abf7c6754eb75179188ad608fa379af79aa637b92`). Not affiliated with or endorsed by Open Library or the Internet Archive. Metadata only.

## Scale (do not double-count)
- **115,143,338 canonical record pages per architecture:** 42,129,289 works + 15,635,340 authors + 57,378,709 editions.
- **Both architectures complete and certified:** faithful (Round 3) and agent-optimised (Round 4), each as deterministic **5-way hash partitions** (works-and-authors + editions = 10 Nift projects per architecture).
- The two architecture runs generated **230,286,676 record pages in total**, but the lab inventory counts the Open Library catalogue **once** (115,143,338).
- Round 4 agent build: **115,143,378** Nift pages including 40 base/static pages.

## Round 4 agent pipeline
- Aggregate stage compute across five hosts: **64,309.5 s (17 h 52 m)**; recorded pipeline total including stage overhead: **64,353.2 s (17 h 53 m)**.
- Parallel wall-clock: **~4 h 02 m** on five G7 high-memory 4 vCPU / 90 GiB hosts.
- Peak prepare RSS **30.8 GiB**; peak Nift RSS **~10.1 GiB**; no swap pressure.
- Storage per host: local XFS 1 KiB-block contexts+SQLite **73/80 GiB**; 1 TiB block volume ~**175 GiB** used.

## Maintenance (final corrected tooling, partition 0)
| Editions changed | Addition wall | Deletion wall |
|---:|---:|---:|
| 1 | 3.74 s | 1.01 s |
| 10 | 1.24 s | 0.97 s |
| 100 | 2.15 s | 1.08 s |
| 1,000 | 8.21 s | 2.52 s |
| 10,000 | 37.32 s | 18.03 s |

All loops restored affected work pages exactly. Single-record author update **810 ms** (revert **410 ms**). Native targeted single-page builds **52–128 ms** on the full partition (cold-ish cache; 7–12 ms warm on the earlier 100k fixture). Settled no-change build across **11,551,184** tracked p0 WA pages: **94.71 s** (1.75 GiB RSS); p0 editions **218.51 s** (5.07 GiB RSS).

## Search (full federated catalogue)
Warm latencies: author **15.5 ms**, partial title **~16 ms**, rare **~15 ms**, `history` **1.06 s**, broad `the` **4.43 s** (down from 10.13 s baseline via persistent workers/connections). Mixed 32-request/8-client concurrency: **0 errors, 1.70 req/s, p95 5.09 s**. Backend RSS ~0.87 GiB each. **Not production-ready search at scale**; ranking is approximate cross-shard/partition BM25 and broad-query cost is dominated by exact FTS count scans.

## Correctness certification
- Source→route identity: all 115,143,338 keys — **0 missing, extra, wrong-partition, duplicate, redirect-source or stale-deleted** (exhaustive 128-bit key-hash membership; negligible collision probability, not byte-for-byte payload comparison).
- Original completion audits: Go walk verification all five partitions; SQLite search identity/integrity **120 shards**; sitemap/manifest checks.
- Post-repair p0 final verification: `ok=true`, 12 checks, 0 errors, **402.2 s**. Full five-partition SQLite identity audit was not repeated after that repair.
- Links: **14,379 observations**, 14,378 canonical + 1 redirect-mediated, **0 broken** (sampled). Nine injected negative controls **9/9 detected**.
- Unified serving acceptance passed: all partitions/families, cross-partition links, redirects (no auto-follow), 404s, compression/ETag/304, unified sitemaps, search correctness/pagination and partition failure isolation/recovery. Python serving layer is experimental, not production-hardened.
- Genuine Oct→Nov diff: **2,403,074 events** in 1,563.093 s. Bounded genuine reconciliation matched **11/11** selected author contexts, pages, logical routes and search documents; full October baseline/full 2.4M-event apply was **not** run.

## Cost and cleanup
- Round 4 estimated spend: **US$26.02**; cumulative estimated through Round 4: **≈US$67.02**. Estimates use list rates/timestamps; invoices may differ.
- All Round-4 Linodes and volumes deleted; API verified 404; no `openlibrary-v424` infrastructure remains.

## Primary evidence
- Report: <https://lab.nift.dev/sites/openlibrary/>
- `openlibrary-agent` and `openlibrary` repositories, `evidence/r4/` and `tools/experiment/`.
- Event stream manifest: `r4-oct-nov-events-manifest.json` (2,221,696,893 bytes; 2,403,074 lines; SHA-256 `be18c18a3c38b893390e026260ffb45b7028ade7bf2e16dc44fd6ca336a21774`; stream retained locally outside Git).

**Qualification:** comparisons with other static-generation projects in the report are documentary context, not controlled benchmarks; no world-record claim is made. Full catalogue is partitioned, not a single monolithic Nift project. Detailed limitations are in the report and both `HANDOVER.md` files.
