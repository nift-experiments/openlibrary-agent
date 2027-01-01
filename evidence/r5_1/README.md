# Round 5.1 — autonomous monthly reconciliation, partition 0

Date: 2026-12-31 03:56 UTC → 2027-01-01 09:19 UTC. One host `olr51a`
(115346063, g7-highmem-4, 4 vCPU / 90 GiB) + 1024 GB volume 20127176, us-sea.
Nift v4.25.0 executable SHA-256 `505eecf1697c871bc2f7dfc207fabbcd9c76e5c7b283a263102895baaf0f4ba9`
(tar `039b1b527e10f5b3c77ff11557fde560d43ed294b2f2dc12734bbd698d88de6e`).
Both projects patched to `template-engine: vm-strict`; runs used
`NIFT_VM_TEMPLATES=require`.

## Scope and result
- Genuine October→November P0 reconciliation on the agent-optimised
  architecture, 23,025,941 November records (20.0% of the catalogue), against an
  independent clean November P0 build on the same host/version/filesystem.
- Final certified replay completed with **zero manual record edits / repair
  scripts** and final verification differences of **0**:
  - event stream: 2,403,074 lines, 2,221,696,893 bytes, SHA-256
    `6abe1ef30d4f9dc287a999a12812fe859df16bec633cebd50fb3d16fb0c87d37`
    (host regeneration 1,573.565 s; same counts/bytes as Round-5 stream).
  - P0 direct record events 477,944; final apply closure 626,677 events;
    direct targets 470,284 + indirect targets 647,673 = **1,117,957 final
    record targets**; deletes 7,660; final base counts 23,025,941 records,
    3,825,385 deletes, 1,844,015 resolved redirects.
  - final replay wall **10,234.79 s** (2 h 50 m 35 s): apply 6,498.36 s,
    tracking 3.90 s, targeted Nift 2,980.48 s, search update 472.27 s,
    sitemaps 126.78 s; peak RSS 56,046.8 MiB.
  - final contexts: all **1,117,994** event-rewritable target contexts
    byte-equal to clean; earlier full-tree context comparisons verified
    23,025,941 contexts + 8 base pages (full inventory; zero missing/extra).
  - routes/redirects/sitemaps: works 8,423,052, authors 3,128,125, books
    11,474,764; redirects 1,844,015; 769 sitemap files / 23,025,949 URLs all
    exact.
  - search: all 23,025,941 rows across 24 shards field-by-field exact
    (`verify-search-final4.json`, ok=true).
  - rendered outputs: union of initial + final targets (1,117,994 record
    targets) + all 8 base pages + 4 assets + 12,035 unchanged samples =
    **1,130,041 files byte-identical**; full output path inventory
    23,025,953 files equal, zero missing/extra (`verify-outputs-final3.json`).
    Untouched outputs (~21.9M) were not byte-hashed.

## Verification history (kept visible)
1. Initial autonomous run from October baseline: total 9,862.86 s (apply
   5,658.34 s, tracking 47.06 s, Nift 2,345.58 s, search 1,491.99 s, sitemaps
   122.06 s; max RSS ~58.4 GiB). Full context comparison (5,208.90 s) found
   **1** mismatch: `OL1742713M` cross-bucket placeholder work. All other
   contexts matched clean.
2. First fix (partition existence filter) plus interrupted replay: apply
   2:10:46; watcher killed Nift child pid 106970 during targeted build at
   00:35:30; `--skip-apply` resume 1:07:43 (tracking 3.13, Nift 3,264.47,
   search 472.05, sitemaps 125.86 s). Verification found **421,748** context
   regressions because the partition filter was over-broad; reverted it while
   retaining the edition-work bucket rule.
3. Corrected final replay (10,234.79 s) then verification:
   - Every target context exact (1,117,994).
   - Routes/redirects/sitemaps exact (155.83 s).
   - Search comparison found **156** dependency-only rows differing in text/
     work-title handling (whitespace trimmed; works lacked the 50-edition-title
     cap). The shared projection was fixed (`rawRowString`/`rawRowStrings` +
     cap 50), all 1,117,957 target rows were re-projected with the new
     `search-refresh` tool and the full search stage rerun (792.996 s total;
     search update 607.05 s); final full search verify 759 s returned zero.
   - Rendered-output verification (2,452.14 s) returned zero differences.
4. Tiny fixture end-to-end test and 11/11 negative controls passed with v4.25.0
   (`r5_1-tiny-autonomous.json/.log`).

## No-change and NHM
- Fresh OL no-op medians on host (volume contexts/outputs): Oct WA 28.074 s,
  Oct ED 27.881 s, Nov WA 27.597 s, Nov ED 28.321 s; drop-caches cold
  106.076 / 105.965 / 106.169 / 106.220 s; first runs ~90–105 s. All report
  `NIFT_AUTH_FAST_STATS path=fast` and `NIFT_TRACKED_STATS
  validation=metadata-fast-path`; WA reports 5 dependency entries/page
  (57,198,960 deps at 11,439,792 pages).
- Same-host NHM build (project 7,204,807 files): prepare 1,025.80 s, search+
  sitemaps 296 s, Nift full build 2,549.95 s (42.5 min; peak 4.9 GiB).
  Warm no-op median **7.118 s** (first 31.545, then 7.118, 6.686); cold
  (drop-caches) 56.115 s. Warm normalized 0.988 s/M vs OL ~2.43 s/M (2.46×);
  cold normalized ~7.79 vs ~9.2 s/M (~1.18×).
- 100k stat microbenchmark (4 threads): volume 1.65 µs, XFS 1K loop 1.63 µs,
  ext4 4K 1.30 µs, XFS 4K 1.57 µs, root ext4 1.34 µs; filesystem/1KiB loop is
  not the 10× explanation. Tracking-overlay compaction tiny test removed the
  overlay but did not produce the authoritative fast sidecar and triggered a
  rebuild; no safe normal public compaction path found.
- Honest misses: warm no-op remains ~28 s (goal <15 s); apply ~108 min
  (goal <30 min). Contexts/output images are on the block volume with 1 KiB
  output blocks; Nift baselines were also slower than Round 5 (Oct WA 4,655 s,
  ED 4,998 s; Nov WA 4,868 s, ED 5,573 s).

## Baselines on the same host
- Oct P0 baseline (Oct raw, P0): prepare 5,358 s wall, search 480 s, sitemaps
  46 s, Nift WA 4,655 s / ED 4,998 s, Go verify 1,328 s, sourcecheck 482 s,
  SQLite identity 1,883 s. Counts: works 8,343,838, authors 3,095,947,
  editions 11,378,717.
- Clean Nov P0 baseline: prepare 5,546 s, search 492 s, sitemaps 42 s, Nift WA
  4,868 s / ED 5,573 s, verify 1,548 s, sourcecheck 490 s, SQLite identity
  2,178 s. Counts: works 8,423,052, authors 3,128,125, editions 11,474,764.
- Failed XFS context move was aborted/deleted; contexts stayed on volume ext4.
- Output images `out-{oct,nov}.img` (ext4 `-b 1024 -N 26000000`) mounted under
  `/mnt/out/mnt/`; contexts on volume `/mnt/out/mnt/.../generated/data/compact`.

## Tooling and evidence
- Agent + faithful `tools/prepare_go/`: `monthly.go`, `monthly_fixes.go`,
  `monthly_search.go`, `monthly_test.go`, `apply.go`, `search_refresh.go`,
  `main.go`; `tools/incremental.py`; `tools/experiment/r5/
  r5_monthly_autonomous_test.py`; `tools/experiment/r51/` verification/no-op
  scripts. Regression tests include raw whitespace preservation and the
  50-edition-title cap.
- `host_pack/logs_r51/`: initial/final/reapply/searchfix reports & timings,
  verification JSONs (precert, final contexts/nontext/search, search-final4),
  output verification, target SHA summaries, NHM/no-op logs, diff/statbench,
  baseline sourcecheck/SQLite reports and time files.
- `cleanup-cost.json`: instance deleted 2027-01-01 09:16:45 UTC (HTTP 404),
  volume deleted 09:19:06 UTC (HTTP 404); Round 5.1 estimate **US$14.68**
  (instance $10.56 + volume $4.12; 29.34/29.37 h), cumulative through 5.1
  **US$91.54**. Above the US$10 target because of retries, full context/output
  verification and same-host NHM build; below the US$15 ceiling.
- Cleanup verified via Linode API: no active `olr5` resources; other campaigns
  untouched. Full 2.1 GB event stream remains outside Git in `inputs/`.
