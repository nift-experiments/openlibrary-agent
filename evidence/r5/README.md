# Round 5 evidence — genuine full-partition monthly reconciliation (partition 0)

## Scope

Round 5 tested the real October 2026 → November 2026 monthly path for **partition 0 of 5** of the agent-optimised architecture: **23,025,941 November canonical records** (8,423,052 works, 3,128,125 authors, 11,474,764 editions), or 20.0% of the 115,143,338-record catalogue. It is not a full-catalogue monthly reconcile, and it is not a rebuild of the full 115M architecture.

Inputs:

- Pinned November 2026-11-30 official raw snapshot from `archive.org`; October raw snapshot as the October baseline input. Snapshot key checks and extraction manifests are in `r5-oct-nov-events-manifest.json`.
- Regenerated event stream: **2,403,074 lines**, **2,221,696,893 bytes**, SHA-256 `9584fc7f6de1032e624041cf709cea5fc7fe45d8d7868a64d2d23c00f5450b6f`; same counts/bytes as the retained local stream (`be18c18a3c38b893390e026260ffb45b7028ade7bf2e16dc44fd6ca336a21774`). Partition-0 direct record events **477,944** (independently verified against the raw dumps); redirect events 12,513 (12,501 redirect + 12 unredirect); partition record totals `[477944,478695,477516,478353,478053]`.
- Official Nift v4.24.0 binary SHA-256 `43f8c7767b05923360f1ea9abf7c6754eb75179188ad608fa379af79aa637b92`; Nift core was not modified.

Infrastructure and cost:

- One shared-CPU Linode `olr5a` (`115249190`, `g7-highmem-4`, 4 vCPU, 90 GiB RAM, `us-sea`), created 2026-12-30 07:26:07 UTC, plus one initially-768-GB block volume `20111385`, resized to 1024 GB and mounted after detach/attach and `e2fsck` (live resize was not picked up until the device was reattached).
- Created 2026-12-30 07:26 UTC; instance/volume deleted and verified HTTP 404 on 2026-12-31 03:05–03:07 UTC (~19 h 41 m). Estimated spend: host `$0.36/h` ≈ US$7.09 + volume `$0.14027/h` on 1024 GB ≈ US$2.76 (plus a short 768 GB period) ≈ **US$9.84**. Cumulative campaign estimate through Round 5 ≈ **US$76.86** (previous through Round 4 ≈ US$67.02). Within the US$5–10 target; hourly billing rounding may differ slightly. No Round-5 resources remain.

## October baseline and independent clean November baseline

Both baselines used the same pinned snapshot inputs and official Nift binary; the clean November build was independent of the October baseline and incremental changes.

| Stage (seconds) | Oct P0 baseline | Clean Nov P0 baseline |
|---|---:|---:|
| Prepare | 6,520.60 | 6,305.38 |
| Nift works+authors | 2,616.39 | 2,704.00 |
| Nift editions | 3,010.12 | 3,015.06 |
| Search build | 516.33 | 517.12 |
| Sitemaps | 43.18 | 44.01 |
| Go verify | 405.67 (ok) | 568.46 (ok) |
| SQLite identity | 480.23 (ok) | 574.39 (ok) |
| Sourcecheck P0 | 768.81 (ok) | 511.51 (ok) |
| Sum of listed stages | 13,592.52 | 13,738.97 |

Peak RSS: Oct prepare 30.79 GiB, Nift WA 10.77 GiB, ED 9.91 GiB; Nov prepare 30.90 GiB, Nift WA 10.05 GiB, ED 9.99 GiB. Reports: `r5-oct-baseline.json`, `r5-nov-baseline.json`, `r5-verify-go-oct.json`, `r5-sourcecheck-oct.json`, `r5-sourcecheck-nov.json`, `r5-sqlite-identity-oct.json`, `r5-sqlite-identity-nov.json`.

Clean Nov output: **8,423,052 works, 3,128,125 authors, 11,474,764 books**, matching the incremental result. Oct baseline: 8,343,838 works, 3,095,947 authors, 11,378,717 books.

## Genuine incremental reconciliation

- **Apply:** partition-aware three-phase apply (authors → editions → works) with global dependency caches and final redirect resolution. Successful run 15:34:30–16:32:54 UTC = **3,504 s (58.4 min)** on 4 vCPU with `GOGC=100 GOMEMLIMIT=55GiB`; sampled RSS peaked around 56.7 GiB. Size and phase stats are in `r5-monthly-apply-stats.json`: direct events 477,944; cross-relevant authors 2,972, editions 140,177, works 429,459; closure events 572,608; direct targets 470,284; indirect targets 559,484; **1,029,768 targeted pages**; 1,029,762 search rows; 7,660 search deletes; base final counts 23,025,941; final resolved redirects 1,844,015.
- An earlier attempt inherited `GOGC=400` and was OOM-killed at ~14:24 UTC (~67 GiB RSS, rc -9). The October baseline context image was restored before the successful run. This is a documented memory-tuning failure, not a successful run.
- **Post-apply:** tracking-registry update, targeted Nift build of 1,029,768 pages, search update and sitemaps. The complete first pass took ~61 min (16:42–17:44 UTC); a repeat with exact reporting took **2,317.93 s (38.6 min)**: tracking 3.13 s, Nift 1,971.89 s, search 110.93 s, sitemaps 120.79 s; stage RSS 9,098.84 MiB (`r5-postapply-report.json`). The first cold search pass was slower; the reported search timing is from the repeat.
- **Steady monthly change path (apply + post-apply) ≈ 5,822 s (1 h 37 m)** vs clean November build **13,738.97 s (3 h 49 m)** from raw inputs. If the first October baseline preparation/build (13,592.52 s) is included, first-month start-to-November is ~12,343 s (excluding verification) versus ~13,739 s clean. Recurring months reuse the existing baseline; the tooling still required manual repairs described below before a trustworthy exact reconciliation.
- **Post-apply Nift catch-up:** the first `nift build` after apply reported `page build metadata changed` and rebuilt **1,029,768 pages** (WA 508,754 in 255.9 s; ED 521,014 in 332.9 s), exactly the target set. Nift metadata grew with a delta page cache: WA `.nift` 4.394 GB, ED 4.354 GB (`r5-noop-probe-postapply.json`).
- Provenance of raw/new-raw inputs and diff records: `r5-oct-nov-diff-report.json`, `r5-oct-nov-events-manifest.json`, `r5-oct-prepare.log`.

## Exact reconciliation against independent clean November

Every check below compares the repaired incremental state with the independent clean November build.

| Check | Result | Evidence |
|---|---|---|
| Contexts WA | 11,551,185 files; 0 missing/extra/different | `r5-context-compare-wa.json` |
| Contexts ED | 11,474,765 files; pre-repair 257 different, 0 missing/extra | `r5-context-compare-ed.json`, `r5-context-ed-diffs.txt` |
| Context repair | 257/257 fixed (hash-verified, 0 failed) | `r5-context-fix-ed-result.json` |
| Logical routes | works 8,423,052; authors 3,128,125; books 11,474,764; all missing/extra/different = 0 (bucket-aware compare) | `r5-verify-nontext.json` |
| Redirects | 1,844,015 maps; missing/extra/different = 0 | `r5-verify-nontext.json` |
| Sitemaps | 769 files, 23,025,949 URLs; file/URL missing/extra/different = 0 | `r5-verify-nontext.json` |
| Search SQLite | all 23,025,941 rows exact (24 shards; 0 missing/extra/different field-by-field) | `r5-verify-search.json` |
| Rendered outputs | 1,029,772 target/base file pairs + 9,035 unchanged sample pairs = 1,038,807 checked; 0 missing/different; 1,845.48 s | `r5-verify-outputs.json` |
| Negative controls | 7/7 injected defects detected; baseline restored check passed | `r5-tiny-negative.json` |
| Tiny full-stream reapply | 38 context/page files and 41 output files exact; routes/redirects/search/sitemap URL sets exact; ok=true | `r5-tiny-reapply-verify.json` |

Important scope qualification: rendered-output byte comparison covered every target and base file (1,029,772 pairs) plus a deterministic 9,035-file unchanged sample, not all 23M output files. All contexts are exactly equal and unchanged outputs follow from deterministic Nift rendering, but full-output byte equality over the entire untouched 22M page tree was not exhaustively measured; loop-mounted output trees on this host made a full-tree byte hash impractically slow (~600 files/s random loop reads). The "unchanged sample" result is a sample, not a full-tree inventory.

### Discrepancies found and resolved during verification

These were tooling/representation defects, not Nift core defects; original failure reports are retained.

1. **Redirect final resolution and slash representation:** 6,965 resolved redirects differed because internal targets lacked the leading `/` used by `writeRedirectsMap`; one `location` had leading whitespace (`\t/authors/OL3281458A`). Rebuilt the redirect overlay from the base map + final resolved targets with leading `/` and whitespace handling: 1,844,015 exact.
2. **Route bucket for editions linked to a missing work:** 233 new editions referenced a work absent as a real record. The context carries a placeholder work row (`Work record OL…W`) and the route bucket must use that Works label edge when `u` is absent. Fixed route-overlay bucket selection, then full sitemap rebuild: routes and 23,025,949 sitemap URLs exact.
3. **256 editions referencing a redirected author:** clean November resolves author `OL5816217A` → `OL408879A` and adds the name “Eleanor Hodgman Porter”; incremental contexts kept the old unknown placeholder. Repaired those contexts with Go-compatible JSON serialization (HTML escaping, no trailing newline).
4. **Cross-bucket missing work context:** one edition (`OL1742713M`) had `Work record OL14850262W` with a link in incremental context where clean omits the `u` href / keeps only the placeholder. Repaired.
5. **Search row reconstruction:** 913,289 rows were repaired from contexts/raw validation; 115,878 further mismatched rows were repaired from raw November records (includes publisher, text, identifiers, subjects, year, description and work_titles edge cases). Two Python edge bugs were fixed: byte truncation must replace each invalid byte like Go JSON (3- and 2-byte partial sequences differ from Python's `errors='replace'`), and raw Works placeholder titles must be excluded from edition `work_titles`/text. Final full-table compare: 0 different of 23,025,941 rows. Reports/logs: `r5-search-repair1-report.json`, `r5-search-repair2-report.json`, `r5-search-repair3-report.json`, `r5-search-raw-fix1.log`, `r5-search-raw-fix2.log`, `r5-search-repair1.log`, `r5-search-repair2.log`, `r5-search-mismatch.log`, `r5-context-fix-ed-search-rows.json`.
6. **Post-apply page cache:** all 1,029,768 targeted pages were rebuilt on the first post-apply Nift build (`page build metadata changed`), then settled no-ops were clean. The final target/base output comparison passed after context/search fixes.

These repairs mean the reconciliation is complete and verified for P0, but the automated monthly tool still needed explicit edge-case repair passes; it is not yet a hands-off production monthly job.

## No-change investigation

The apparent contradiction between Round-4 OL no-op times (94.71 s WA / 218.51 s ED) and NHM's 1.77 s no-op is explained by scale, hardware and cache/filesystem state, not a Nift scheduling change.

| Measurement | Works+authors | Editions |
|---|---:|---:|
| Round-4 historical p0, post-resume/churn | 94.71 s, 1.75 GiB RSS, CPU 201%, fs_inputs 8,918,912, major faults 4 | 218.51 s, 5.07 GiB, CPU 131%, fs_inputs 12,618,664, major faults 83 |
| Fresh R5 Oct baseline first build | 34.51 s, 1.73 GiB, CPU 328%, fs_inputs 224,376 | 100.47 s, 1.70 GiB, CPU 240%, fs_inputs 13,155,784, major faults 95 |
| Fresh R5 Oct settled (samples) | 32.46 / 32.25 / 29.46 s; final fs_inputs 8, major 0, CPU 395% | 89.12 / 32.59 / 28.09 s; final fs_inputs 0, major 0, CPU 393% |
| Fresh probe: warm after snapshot copy | 103.51 s, fs_inputs 17,045,128, major 1,530 | 89.63 s, fs_inputs 10,814,252 |
| Fresh probe: cold after `drop_caches` | 118.79 s, fs_inputs 21.7M | 89.23 s, fs_inputs 13.1M |
| Fresh probe: rewarm | 29.29 s, fs_inputs 0 | 27.98 s, fs_inputs 0 |
| Post-apply first catch-up | 255.92 s (508,754 pages), 6.32 GiB, fs_inputs 15.78M | 332.93 s (521,014 pages), 6.25 GiB, fs_inputs 18.08M |
| Post-apply settled | 45.31 s (fs 60,168) / 43.00 s (fs 0), 5.05 GiB, CPU 329% | 46.22 s (fs 1,080,152) / 43.47 s (fs 0), 5.02 GiB, CPU 327% |
| NHM comparison (7,204,807 files, 8 dedicated EPYC 9845 cores / 32 GiB) | 1.77 s, 642 MiB RSS, CPU 716%, fs_inputs 0, major 0 | n/a |

The work is dominated by metadata reconciliation and filesystem/cache state; NHM has ~1.59× more tracked files, 8 dedicated cores, a different host FS and a smaller 549.6 MB tracked JSON / 1.10 GB page cache, while OL P0 runs on 4 shared vCPUs and reads a ~917 MB tracked JSON / 2.57 GB page cache after churn. Once both projects' derived caches are warm, OL settles to ~28–33 s fresh and ~43–45 s post-apply (fs_inputs 0, major faults 0), still not NHM's 1.77 s; that remaining gap is hardware, file count, metadata size and per-file CPU/syscall cost, not a hidden full rebuild (`files_rebuilt: 0`). Exact major-fault/RSS variation across samples is preserved in `r5-noop-probe-oct.json` and `r5-noop-probe-postapply.json`.

## Files in this directory

- `r5-oct-baseline.json`, `r5-nov-baseline.json` — full stage reports, disk/Nift metadata sizes, no-change runs.
- `r5-monthly-apply-stats.json` — closure/target/base/redirect counts and apply phase timings.
- `r5-postapply-report.json` — tracking/Nift/search/sitemap post-apply timings.
- `r5-noop-probe-oct.json`, `r5-noop-probe-postapply.json` — warm/cold/settled no-change probes and metadata before/after.
- `r5-context-*` — context manifest comparisons, 257 diff list, repair result.
- `r5-verify-nontext.json`, `r5-verify-search.json`, `r5-verify-outputs.json` — route/redirect/sitemap, full SQLite row, and rendered-output comparisons.
- `r5-tiny-*` — tiny fixture reconcile, reapply and 7 negative controls.
- `r5-search-*` / `r5-context-fix-ed-*` — repair logs and reports; superseded/intervening failures retained for transparency.
- `r5-sourcecheck-*.json`, `r5-sqlite-identity-*.json`, `r5-verify-go-oct.json`, `r5-time-*.txt` — baseline verification/timing evidence.
- `r5-oct-nov-*`, `r5-oct-prepare.log`, `r5-sitemap-rebuild.log` — event-stream provenance and sitemap rebuild log.
