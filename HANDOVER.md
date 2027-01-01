# HANDOVER.md
v0.0.8

This is a living handover for working effectively in a Nift project.

Canonical version:

https://nift.dev/HANDOVER.md

Check the version at the top of this file against the canonical copy when the
project is old, unfamiliar, or behaving differently from the current Nift
documentation.

To replace this file with the latest canonical version:

```sh
curl -fsSL https://nift.dev/HANDOVER.md -o HANDOVER.md
```

If this project has project-specific additions, preserve or reapply them when
updating the canonical handover.

This project uses Nift as part of its website build process.

Nift is the project's build-time templating and dependency layer. It does not determine what the website is about or what other technologies the project should use.

Keep the existing project architecture and use the project's normal HTML, CSS, JavaScript, frameworks, backend, and other tooling where appropriate.

Do not introduce Nift-specific machinery where ordinary web tooling is the clearer solution.

## Start here

Before making substantial changes:

1. Inspect `.nift/config.json` and `.nift/tracked.json`.
2. Inspect the existing `content/`, `templates/`, and output structure.
3. Read this project's `README.md` and other project-specific documentation.
4. Run:

```sh
nift status
```

During normal development, build frequently:

```sh
nift build
```

Use this throughout a task, not only at the end. Rebuild after meaningful
changes so Nift can surface template, path, dependency, configuration, and
tracking errors while the cause is still obvious.

In particular, run `nift build` immediately after editing
`.nift/config.json` or `.nift/tracked.json`.

Use:

```sh
nift status
```

when you want to inspect what Nift considers stale and why.

Successful `nift build` output may include indented `↳ ...` lines explaining
why a page was considered stale and rebuilt, such as a missing generated output
or a changed dependency. These are rebuild reasons, not errors. Actual build
failures are reported as errors and cause the build to fail.

Do not delete or recreate `.nift/`.

## Nift's core template model

Most Nift websites need very little Nift-specific syntax.

The three primitives you will use most often are:

```text
@content
@input(...)
@path(...)
```

`@content` inserts the tracked page's content into its template.

```html
<main>
    @content
</main>
```

`@content` should execute exactly once across the rendered template/input graph
for a tracked page. It is normally placed in the page's template; the tracked
content file supplies the content inserted there.

Content files may still use other Nift syntax when needed. If page text needs
to display Nift syntax literally, prefix the active sigil with `\` rather than
leaving it as template syntax:

```html
<code>\@content</code>
<code>\@path('about')</code>
<code>\$[title]</code>
```

This applies whenever `@...`, `$[...]`, or other Nift syntax is intended as
literal output rather than something Nift should execute or resolve.

`@input(...)` inserts a reusable file and automatically makes it a dependency of the output using it.

```html
@input('templates/header.html')

<main>
    @content
</main>

@input('templates/footer.html')
```

### Structured JSON and markup sources

Use name-first `@json` when a template needs immutable structured data:

```text
@json(name, path)
@json(name, schema-path, path)
@json(name, schema-name, path)
@json(name){...}
@json(name, schema-path){...}
@json(name, schema-name){...}
```

Inline bodies are evaluated as Nift templates before JSON parsing. A schema
name refers to an earlier JSON binding. Data and schema files are automatic
dependencies and paths must stay inside the project.

Use `@markup(format){...}` or `@markup(format, path)` for Markdown (`md`),
AsciiDoc (`adoc`) or reStructuredText (`rst`). Nift evaluates template syntax in
the source first, Markup++ converts it once, and the resulting HTML is appended
without being parsed as Nift syntax again. File sources and host-resolved
AsciiDoc/RST includes are automatic dependencies.

`@path(...)` creates project-aware links to tracked pages and local assets.

Nift has additional features including metadata, JSON data, loops, conditionals, pagination, contracts, and explicit dependencies. Use them when the project actually needs them; do not use advanced features merely because they exist.

When writing expressions inside constructs such as `@if(...)`, refer to values directly rather than wrapping them in `$[...]`. For example:

```html
@if(name == 'about'){...}
```

Use `$[...]` when resolving or rendering a value into output, for example `$[title]`. Consult the expressions and control-flow documentation when using more advanced expression syntax.

## Internal links: use `@path`

Use `@path(...)` for internal links.

This applies to:

- links between pages;
- stylesheets;
- JavaScript;
- images and other local assets where Nift should know the relationship.

For pages, link to the **tracked page name**, not its generated file.

```html
<nav>
    <a href="@path('/')">Home</a>
    <a href="@path('about')">About</a>
    <a href="@path('docs')">Docs</a>
    <a href="@path('contact')">Contact</a>
</nav>
```

Do this:

```html
<a href="@path('about')">About</a>
```

Do not do this:

```html
<a href="@path('about.html')">About</a>
```

and do not hard-code the generated output path:

```html
<a href="about.html">About</a>
```

The tracked page name is the stable project identity. Its output filename or location may change independently.

CSS and JavaScript includes should also use `@path(...)`:

```html
<link rel="stylesheet" href="@path('public/assets/style.css')">
<script src="@path('public/assets/app.js')"></script>
```

Do not calculate relative paths such as:

```html
<link rel="stylesheet" href="../../assets/style.css">
```

Using `@path` lets Nift resolve the correct output-relative path and check the project relationship during the build.

## Project configuration

`.nift/config.json` contains project-level Nift configuration.

`.nift/tracked.json` describes tracked pages and their metadata, including things such as their content, template, and output relationships.

By default, ordinary CSS, JavaScript, images, fonts and other static assets live
directly in the configured output tree (normally `public/`) and do not have
entries in `.nift/tracked.json`. Edit those files in place. This keeps Nift's
tracked graph focused on content that Nift actually renders and avoids duplicate
source/output copies for files that need no build-time transformation.

Track an asset only when Nift genuinely needs to generate it from content,
templates or build-time data. Template-less tracked entries remain available for
that advanced case; they are not the default asset workflow.

These files are part of the project and should evolve with its structure.

If you add, remove, or reorganise pages, templates, outputs, deployment settings, or other Nift-managed structure, inspect the relevant `.nift` configuration and update it where necessary.

A project can opt into VM templating persistently with `"template-engine": "vm"` (fallback for unsupported templates) or `"vm-strict"` (require admission). `legacy` remains the default. An explicit `NIFT_VM_TEMPLATES` environment setting wins over the project config for that invocation. Do not change the template engine just to work around an unsupported template, and do not assume the VM is active unless the project or invocation explicitly selects it; check `NIFT_TEMPLATE_STATS` when evidence of VM execution is required.

Choose incremental mode deliberately in `.nift/config.json`: use `modified` for a local persistent checkout, and `hash` or `hybrid` when the project may move between machines, CI jobs, agents or fresh checkouts. `hybrid` uses compact metadata fingerprints plus content-hash verification and is usually the best choice for collaborative cross-machine work. `hybrid-exp` is retained as a backwards-compatible alias for `hybrid`.

Do not treat `.nift/` as disposable generated state.

Do not invent `.nift/tracked.json` fields or assume arbitrary fields become
`$[...]` metadata. When you need tracking behaviour or metadata that is not
already demonstrated by the project, consult the tracked-files and metadata
documentation rather than guessing.

## Output directory

Do not assume the generated website always lives in `public/`.

A normal Nift project may use `public/`, but deployment targets can use a different output structure appropriate to the platform.

Inspect `.nift/config.json` before making assumptions about output paths.

Edit Nift-managed page sources rather than their generated output. Edit untracked
static assets directly in the configured output tree, unless the project
documents another tool or source directory as their owner.

## Pagination

Pagination has several related pieces across `.nift/tracked.json`, page
content, pagination templates, and generated page links. Do not infer its full
behaviour from this handover.

If working with pagination, read the dedicated documentation first:

https://nift.dev/docs/pagination.html

Preserve the project's existing pagination structure unless the task actually
requires changing it, and run `nift build` frequently while doing so.

## Other stacks and tools

Nift does not need to own the whole application.

A project may use Nift alongside tools such as Vite, React, Vue, Svelte, TypeScript, Go, Node, Python, PHP, serverless functions, or other systems.

Keep responsibilities separated:

- use Nift for build-time composition, tracked relationships, and dependencies;
- use the neighbouring tool for the job it is designed to do.

Do not replace an existing stack with Nift-specific code simply to make more of the project use Nift.

## Before finishing

Run:

```sh
nift build
nift status
```

The build should succeed and `nift status` should report the project up to date.
Spot-check generated output when changes affect paths, templates, tracked
relationships, or deployment structure.

## Documentation

Nift documentation:

https://nift.dev/docs.html

When unfamiliar with the project, prioritise:

1. Getting started — https://nift.dev/docs/getting-started.html
2. the three-primitives/template-language material;
3. paths and tracked files, especially `@path`;
4. project structure;
5. `.nift/config.json` and `.nift/tracked.json`;
6. incremental builds and CLI commands.

Then read feature documentation only when the task requires it, for example:

- JSON and control flow;
- pagination;
- contracts;
- minification;
- deployment targets;
- integration with other application stacks.

Prefer documented Nift behaviour and the existing project structure over guessing based on another website generator or framework.

---

## Open Library v4.24 campaign handover

- **Snapshot:** `ol_dump_2026-11-30` (works, editions, authors, redirects, deletes), pinned checksums in `docs/DATA-AND-RIGHTS.md`.
- **Official binary:** Nift v4.24.0 Linux x86_64 archive SHA-256 `704d397fd8b7c1a41c6f0eb39b211e19b94f6b0acac6b208bacb10f297f2e642`, executable SHA-256 `43f8c7767b05923360f1ea9abf7c6754eb75179188ad608fa379af79aa637b92`. Nift core was not modified.
- **Verified census:** 115,143,338 canonical records (42,129,289 works; 57,378,709 editions; 15,635,340 authors). `evidence/census.json`.
- **Round 1 largest complete build:** 1,317,411 pages per migration (works+authors 832,808; editions 484,603) on the 1M subset; 10k and 100k scales also verified. Evidence: `evidence/build-*.json`, `evidence/verify-*.json`.
- **Round 2 largest complete subset (verified):** **28,635,062 pages per migration** on the 25M extraction (works+authors 16,429,970; editions 12,205,092), built and fully verified for both faithful and agent-optimised migrations on official Nift v4.24.0 with no core changes. The 12,156,769-page subset was also completed/verified in both modes. Evidence: `evidence/build-*-25m.json`, `verify-*-25m.json`, `targeted-*-25m.json`, `incremental-*-25m.json`, `e2e-faithful-wa-25m.json`, `*-r2.json`.
- **Round 2 optimisations:** Go direct bucket sinks/byte parsing/parallel context compression/lazy redirect shards/partial projects; sharded routes and contexts; admitted VM templates; agent mode switched from hybrid to modified after controlled 100k test (faithful legacy 13.77s vs VM 4.48s; agent modified legacy 11.20s vs VM 4.64s); parallel FTS5 shards with docs→rowid updates; streaming Go verifier. Same-host-class 1M pipeline: faithful 301.58s→149.56s, agent 522.46s→154.24s; search index build 62–65s→8.2s.
- **Agent WA 25M OOM caveat:** the 16 GiB G7 host wrote all 16,429,970 output pages, then Nift was OOM-killed during finalisation; Go verify of outputs passed (309.1s after an interrupted recovery rebuild). One 8 GiB-swapfile recovery rebuild also OOM-killed after 58.9 min, leaving Nift's unfinished-build marker. No 25M agent WA targeted/incremental benchmark was run after that; clean 12M agent WA targeted/incremental evidence is retained.
- **Round 2 storage findings:** local root had ~21M native inodes; 25M projects used ext4 loop images on root disk (32.86M files WA / 24.41M editions; online `resize2fs` 153→191G used). Block volumes were good for sequential raw input (~540MB/s vs ~2.8GB/s root) but poor for flat small-file trees; sharding is mandatory; split contexts-on-block/public-on-root was slower. 25M loop footprint ~156–203GB per project; full 115M migration would need ~230M context+output files and >1TB.
- **Round 1 operations evidence:** `evidence/*-100k-targeted.json`, `*-incremental-nift.json`, `*-build-modes.json`, `*-batches.json`, `*-recovery.json`, `*-portability.json`, `*-serving.json`; snapshot reconciliation fixture in `openlibrary/evidence/reconcile-*.json`; cross-Linode hybrid check in `openlibrary-agent/evidence/cross-machine-portability.json`.
- **Known limitations:** full 115M-page migration / 57M individual projects not executed; 25M agent WA Nift metadata finalisation blocked by 16 GiB OOM; full-corpus production search serving not load-tested; genuine second-month snapshot diff not applied; local FTS5 shard ordering approximate.
- **Campaign infrastructure:** Round 1 primary Linode `ol1` (8 vCPU/32 GiB, 1 TiB volume) and `olport` deleted (~US$2.22). Round 2 used `ol4` (G8 32 GiB, 3 TiB volume), `ol2` (G7 16 GiB, 1.5 TiB volume), `ol6` (G8 32 GiB, 500 GiB volume), `ol7` (G7 16 GiB, 500 GiB volume), all in us-sea; all four instances and volumes were deleted and verified HTTP 404 at closeout (estimated ~US$15.05 compute/storage for Round 2; ~US$17.3 campaign total).
- **Do not commit:** raw snapshots, generated contexts, public output, `.nift` caches, search databases or large temporary event files. Compact evidence JSON and docs are committed.

- **Round 3 full catalogue (partitioned, faithful):** the complete verified snapshot census **115,143,338 record pages** (42,129,289 works + 15,635,340 authors + 57,378,709 editions) was published as a deterministic **5-way hash-partitioned faithful deployment** — ten Nift v4.24.0 projects, five per project family. Every route was checked for partition membership (`wrong_partition=0`), exact context/output/tracked/search-manifest/sitemap inventories and sampled HTML/links; all ten verifications passed and route totals sum exactly to the census. This is explicitly a partitioned deployment, not a monolithic 57M-page Nift project result.
- **Round 3 high-memory agent verification run:** the 16,429,970-page agent works-and-authors project that OOM-killed a 16 GiB host completed cleanly on a G7 90 GiB host: prepare 8.41 GiB/2828 s, Nift 14.33 GiB/3679 s peak RSS with zero swap, search 280 s, sitemaps 30 s, Go verify 117.6 s PASS. Targeted 8.0–9.0 ms single page / 570.7 ms for 1,000; settled no-op 39.66 s; edits 58.8 s each; end-to-end author update 0.243 s apply / 0.220 s revert. Graceful SIGTERM at 10% completed 1,643,122 pages, exited after 123.1 s, preserved state, and resume rebuilt exactly 14,786,855 remaining pages (3808 s, 19.98 GiB peak RSS); post-resume verify passed.
- **Round 3 storage findings:** G8 32 GiB full-preparation attempts consumed 30–43 GiB swap and were stopped. Local root ext4 random small-file reads were ~5× faster than block; RAID0 did not improve random read IOPS. Loop XFS with 1 KiB blocks on local root was the best context store; loop Btrfs+compression microbenchmarked fast but prepare metadata insertion degraded and was abandoned. Full single-project contexts+outputs exceed the 90 GiB high-memory root, while block-backed context reads limited rendering to ~1.2k pages/s (~13 h/project). Five high-memory hosts built all ten partition tasks in 4h50m wall using local XFS context trees + block outputs; round-3 expenditure estimated ~US$24 (five final hosts/volumes US$18.90; campaign total ~US$41). All round-3 hosts and volumes were deleted and verified HTTP 404.
- **Round 3 limits:** monolithic 57M-page projects and a second full architecture were not completed; SQLite full-table row-count scans for every block-backed shard, genuine October-vs-November snapshot reconciliation and full 1–10k batch mutation suites were not completed. Round-3 local context trees and output volumes were deleted with the temporary infrastructure at closeout; compact build/verify/search-manifest/sitemap/summary evidence JSON is retained in this repository, and task-1 works-and-authors contexts were archived as ~23 GB tar files on the output volumes before cleanup.


## Round 4 — complete agent migration, verification and integrated serving (2026-12-30)

Round 4 completed the equivalent **agent-optimised** migration at full catalogue scale alongside Round 3's complete faithful deployment. Both architectures now cover the verified **115,143,338** canonical records of the pinned `ol_dump_2026-11-30` snapshot as **deterministic five-way partitions** (works-and-authors + editions per partition = 10 Nift projects per architecture). Nift core was not modified; the official v4.24.0 binary SHA-256 `43f8c7767b05923360f1ea9abf7c6754eb75179188ad608fa379af79aa637b92` was used.

### Round 4 results (agent partitions)

- Built Nift pages: **115,143,378** (115,143,338 record pages + 40 base/static pages), all five partitions verified.
- Per-partition stage sums (seconds, five hosts): prepare **29,284.02**, Nift WA **13,093.73**, Nift editions **14,359.88**, search build **2,549.22**, sitemaps **219.76**, Go verify **2,270.20**, SQLite identity **2,529.41**, link sample **3.32**; aggregate stage sum **64,309.5 s (17 h 52 m)**, recorded pipeline total including stage overhead **64,353.2 s (17 h 53 m)**, parallel wall ~**4 h 02 m** (21:22–01:24 UTC).
- Preparation combined works-and-authors + editions in one raw pass per host; peak prepare RSS **31,581.6 MiB (30.8 GiB)**; Nift peak **~10.1 GiB**; final per-host local XFS **73/80 GiB (91%)**; block volumes ~175 GiB used (1 TiB allocated each).
- Full source→route identity (`sourcecheck`): works 42,129,289, authors 15,635,340, books 57,378,709; all missing/extra/wrong-partition/duplicate/redirect-source/stale-deleted = 0 (816.3 s). **Caveat:** identity uses two 64-bit FNV-1a key hashes (128-bit membership, negligible collision probability), not byte-for-byte payload comparison.
- Go `verify --walk-outputs` passed all five partitions (exhaustive context/output/route/shard/partition inventories; sampled HTML/links 360 contexts per partition, 0 bad). SQLite identity passed all five partitions / 120 shards (exact route/doc/record counts, zero missing/extra, integrity/FTS integrity). Linkcheck: 14,379 observations, 14,378 canonical + 1 redirect-mediated, 0 broken. Nine negative controls all detected.
- Search optimisation: persistent 8-worker search pool + SQLite connection reuse; warm common `history` 2.52 s → 1.06 s, broad `the` 10.13 s → 4.43 s, author 26.7 ms → 15.5 ms; 32 concurrent mixed requests 0 errors, 1.70 req/s, p95 5.09 s; ~0.87 GiB RSS per backend, router ~31 MiB. Ranking is approximate cross-shard/partition BM25; broad-query cost is exact FTS count scans.
- Maintenance (p0 full partition, final code): add/delete wall `1: 3.74/1.01 s`, `10: 1.24/0.97 s`, `100: 2.15/1.08 s`, `1,000: 8.21/2.52 s`, `10,000: 37.32/18.03 s`, all restored exactly. End-to-end author rename 0.81 s apply / 0.41 s revert; targeted builds 52–128 ms single page on cold-ish full partition; earlier 100k warm targeted 7–12 ms.
- Genuine Oct→Nov diff (2026-10-31→2026-11-30): **1,563.093 s**, 2,403,074 events = 1,074,321 additions + 1,277,767 updates + 38,473 deletions + 12,513 redirects; 2.1 GB event stream retained on `olr4m` and preserved in evidence. Bounded genuine reconciliation: actual October baseline + genuine November events for 2 updates/2 adds/2 deletes + 5 unchanged author controls; apply 0.174 s; 11 contexts, 11 pages, logical routes and search documents all matched November baseline exactly. A full October catalogue baseline/full 2.4M-event apply was **not** executed.
- Unified serving: five backends + router passed all 150 partition×family crawl pages, 182 discovered links, 100 cross-partition links from all five partitions, redirects (no auto-follow), 404s, gzip/ETag/304, 3,846-entry unified sitemap index, search correctness/pagination, and isolated p4 failure (p4 503, p0 200, health 503) + recovery (200). Serving layer is an experimental Python demonstration, not production-hardened.
- Recovery: incident full WA build on p0 received SIGTERM at 600 s; safe cancel completed 2,445,640 pages, saved state, exited at 680.2 s (≈80 s signal-to-exit), peak 8.05 GiB; resume with `nift build` rebuilt exactly the remaining 9,105,544 pages in 2,406.64 s, rc 0; settled no-change `nift build` p0 WA 94.71 s (1.75 GiB), p0 editions 218.51 s (5.07 GiB). Other partitions/backends were unaffected.

### Fixes made during verification (tooling/serving only)

1. `apply.go` (`setWorkEditions`/`buildAndSaveWork`): preserve existing edition summaries/rows when their contexts live in another partition. This fixed cross-partition edition loss after incremental add/delete; affected p0 contexts/pages/search were repaired and re-verified, and restoration loops now pass.
2. Omit empty Editions sections in agent contexts to match canonical build output.
3. `searchRowFromContext`: reconstruct author personal-name/alternate-name fields and preserve `last_modified`, so incremental search rows, route overlays and sitemaps match full builds.
4. Backend serves `/books` from editions `books.html`; router does not auto-follow backend redirects; linkcheck resolves redirect-mediated links separately.
5. Experimental repair scripts retained in `tools/experiment/` (`repair_p0.py`, `cleanup_p0_empty_eds.py`); all shared Go/Python tooling synchronized between both repositories.

### Evidence and reproduction

- `evidence/r4/` in `openlibrary-agent` (and shared evidence in `openlibrary/evidence/r4/`): `r4-summary.json`, per-partition `build-p*.json`, `verify-go-p*.json`, `sqlite-identity-p*.json`, `links-r4-p*.json`, Nift monitor/timing logs, `r4-sourcecheck.json`, `r4-linkcheck.json`, `r4-transfer-verify.json`, `r4-unified-tests.json`, `r4-search-baseline.json`, `r4-search-optimised-clean.json`, `r4-negative-controls.json`, `batches-r4-p0-final.json`, `e2e-r4-p0-final.json`, `targeted-r4-p0-final.json`, `r4-genuine-reconciliation.json`, `r4-oct-nov-diff.json`, `r4-oct-nov-distribution.json`, `nochange-wa*`, `resume-wa*`, `noop-*`.
- Exact operational scripts: `tools/experiment/` (partition task, backends/router, unified tests, search benchmark, batching/E2E, reconciliation/repair, watcher/central scripts, `nift-mon.sh`). Shared Go tools: `tools/prepare_go/{prepare,apply,verify,sourcecheck,linkcheck,main}.go`; shared Python: `tools/search_lib.py`, `tools/incremental.py`.
- Reproduce a partition: unpack `ol-agent-r4.tgz`, point generated symlinks at local XFS, run `.build/ol-prepare prepare --mode agent --projects both --raw <snapshot> --partitions 5 --partition K`, Nift `build --all` in each project, `build_search.py --shards 8`, `build_sitemaps.py`, then `.build/ol-prepare verify --walk-outputs --partitions 5 --partition K --families works,authors,books` and `tools/experiment/check_sqlite_identity.py`. Run central `sourcecheck`/`linkcheck` over collected `routes-r4-pK`/`links-r4-pK.json`; run `tools/experiment/r4_unified_tests2.py` and `r4_search_bench.py` for serving acceptance/benchmarks.

### Costs, cleanup and remaining limits

- Round 4 estimated expenditure: US$26.02. Cumulative through Round 4: US$67.02 (previous cumulative ≈US$41 through Round 3).
- Cleanup: all six active Round-4 Linodes (olr4a, olr4b2, olr4c, olr4d, olr4e, olr4m) and the five attached 1 TiB volumes were deleted; the replaced olr4b host/volume had already been deleted. Linode API GET returned 404 for all deleted resources and no openlibrary-v424 resources remain. Other campaigns (zernio, v425) were untouched. Evidence, local summaries, remote script/output tarballs and the complete 2.1 GB Oct→Nov event stream (campaign workspace inputs/, outside Git) were preserved before deletion. Estimated Round-4 spend was US$26.02 (including short-lived olr4b and olr4m); cumulative through Round 4 was about US$67.02..
- Remaining limitations: partitioned only (no monolithic 57M retry); full October baseline/2.4M-event full-corpus apply not run; search broad-query latency/approximate ranking and experimental Python serving; verification collision/scope caveats above; sampled HTML/accessibility checks rather than full browser/axe audit; no upstream runtime throughput baseline. Further full-scale rebuilds are not warranted merely to repeat these results; next work should target production search, full monthly reconciliation and hardened serving/CDN/rollback.


### Round 4 publication receipt

Report source commit `d7495ea8cb3496d03b5644bd6c1e946f974444c7` on `origin/methodology-2026`; deployment/public commit `9e8567fa03ca7019a9058f91716e9a3acf22f1fc` on `origin/main`. GitHub Pages deployment run `52689480382` completed successfully. Live cache-busted verification (`2026-12-30T05:59Z`) matched local bytes exactly for `/`, `/sites/` and `/sites/openlibrary/`, with Round-4 content, costs/cleanup and evidence links present. Migration repository evidence revisions: `openlibrary-agent` `dbf8cf1d779aa47acf7fa1719038b6e6d2b408da`, `openlibrary` `e136b354e7e2df50b61372d250574f009abc5e3d` (publication-receipt documentation commit follows).

### Final editorial and evidence audit (2026-12-30, no new infrastructure)

- Reconciled report figures against `evidence/r4/r4-summary.json` and raw evidence. Corrected stage-compute rounding to distinguish aggregate stage sum (64,309.5 s / 17 h 52 m) from recorded pipeline total including stage overhead (64,353.2 s / 17 h 53 m). Confirmed maintenance tables use final fix3 measurements and lab inventory counts the 115,143,338 Open Library pages once (not twice).
- Event-stream preservation manifest: `evidence/r4/r4-oct-nov-events-manifest.json` pins the locally retained 2.1 GB stream (`openlibrary-campaign/inputs/oct-nov-events.jsonl`, outside Git): **2,221,696,893 bytes**, **2,403,074 lines**, SHA-256 `be18c18a3c38b893390e026260ffb45b7028ade7bf2e16dc44fd6ca336a21774`.
- Clarified verification scope in report: original five-partition Go/SQLite audits were completion audits; after the p0 cross-partition repair p0 contexts/pages/search were rebuilt and p0 Go verification repeated (`ok=true`, 12 checks, 0 errors, 402.2 s); full five-partition SQLite audit was not repeated after repair. Source→route identity is exhaustive 128-bit key-hash membership (negligible collision probability), not byte-for-byte payload comparison. Monthly reconciliation remains bounded to 11 author records.
- Local lab validation diagnostic recorded in `evidence/r4/r4-publication-validation.json`: build/validation failures were from stale ignored local `lab-source/public` assets for concurrent campaigns; after restoring untracked deployment assets locally, `nift build --all` succeeded 41/41 and validation showed only pre-existing LeftToSolve dark-scheme/blue-palette findings, zero Open Library errors. Published bytes were verified live separately.
- Concise outreach/infographic summary: `evidence/r4/r4-benchmark-summary.md` (with qualifications and no world-record claim).
- Evidence map distinguishing canonical final files from superseded pre-repair/intermediate files: `evidence/r4/README.md`.
- Remaining engineering opportunities recorded for future work (not another infrastructure round): (1) large-scale search optimisation/calibrated global ranking without sacrificing exact totals; (2) full monthly reconciliation against a complete October baseline for all 2.4M events; (3) production deployment hardening (CDN/proxy, atomic release/rollback, HA, monitoring/SLOs, auth/rate limits, full accessibility audit); (4) large-project graceful cancellation latency (the p0 WA incident took 680.2 s wall from start to exit, ≈80 s signal-to-exit at 600 s timeout; resumption rebuilt exactly the remaining 9,105,544 pages).

### Editorial publication audit follow-up

- Fixed Open Library-specific presentation defects found by browser audit: wrapped the new search benchmark table in `.table-scroll`; widened three SVG chart viewBoxes to prevent 2–3 px clipping; shortened overlapping industry chart labels and the hero caption; added narrow-screen CSS for `.grid2`, `.chart-grid` and card text wrapping in Open Library `report.css`.
- Playwright audit across 1440×900, 1024×768, 390×844 and 320×640 passed with zero page horizontal overflow, zero chart label clipping/overlaps, zero console/page errors, zero failed requests and all local fragment anchors valid. Homepage and `/sites/` passed desktop/mobile checks. Evidence: `evidence/r4/r4-browser-audit.json` and `r4-publication-validation.json`.

### Final local editorial pass (hero, historical labels, numbering)

- Reconciled stale historical language: Round-1 verification now explicitly historical with subsequent Round3/Round4 full-catalogue outcomes; Round-2 "unbuilt" statements marked as position at conclusion of Round 2; Round-3 auditing gaps marked historical with Round-4 outcomes; all Round-1 scaling/incremental/targeted/recovery/portability/serving/verification tables labelled with tested corpus size/round.
- Reconciled agent incremental-mode descriptions: Round-1 experiments used `hybrid`; final verified Round 2–4 configuration checked into agent projects is `modified`; `hybrid` documented as recommended optional portable/cross-machine configuration.
- Renumbered sections sequentially 01–18 and reconciled single report navigation (removed duplicate mast nav; sticky single navigation without visible horizontal scrollbar).
- Replaced hero illustration with a compact architecture diagram (one 115,143,338-record source corpus → five deterministic partitions → works+authors + editions projects = 10 Nift projects per architecture → faithful Round 3 and agent-optimised Round 4 complete implementations → unified router for static HTML/federated search/redirects/sitemaps), with accessible SVG title/desc/aria-label. Top-aligned diagram alongside intro on desktop/tablet; full-width benchmark cards; enlarged diagram labels for mobile.
- Final Playwright audit at 1440/1024/390/320: zero overflow, zero chart/diagram clipping or overlaps, zero console/request errors, single nav, hero side-by-side desktop/tablet, stats full width; homepage/sites checks passed. Evidence: `evidence/r4/r4-browser-audit.json` and `r4-publication-validation.json`.

### Final architecture-diagram polish

- Corrected notation: `5 partitions × 2 projects = 10 Nift projects per architecture`, with each partition explicitly listing Works & authors and Editions.
- Rebalanced hero to give diagram ~45% more width on desktop (586px rendered SVG in 620px panel), top-aligned with copy; increased padding and vertical separation; removed nested border and redundant figcaption; enlarged diagram typography and raised secondary text contrast to 8.4–9.5:1 (WCAG AA).
- Added adaptive mobile/tablet diagram (<=1100px): vertical partition rows and stacked breathing room rather than shrinking desktop diagram; verified 1920/1440/1024/768/390/320 screenshots and bounding/overlap checks with zero overflow/clipping/overlap.
- Replaced second hero benchmark card with **52–128 ms** native targeted single-page builds on full catalogue partitions; exact 115,143,378 emitted page count remains in the detailed Round-4 pipeline results.
- Updated browser evidence: `evidence/r4/r4-browser-audit.json`, `r4-publication-validation.json`.

### Correctness terminology and scope (Round 5 clarification)

- **Exhaustive source-key membership:** every raw record key checked against route inventory using 128-bit key hashes; not byte-for-byte payload comparison.
- **Exhaustive route/context/output inventories:** directory walks verify every expected path, count, URL, duplicate and partition assignment; rendered HTML correctness is sampled (360 contexts/partition in Round 4), not independently rendered/compared for all 115M pages.
- **SQLite identity/integrity:** all indexed document/record row identities, counts, duplicates, integrity and FTS integrity checked; not field-by-field equality of every text blob.
- **Sampled rendered-page and link checks:** deterministic samples (1,800 contexts; 14,379 links); not exhaustive content/link verification.
- **Exact byte equivalence:** claimed only where explicitly tested (bounded genuine reconciliation, mutation restoration, and Round-5 full-partition reconciliation against an independent clean November build).
- **Serving acceptance:** automated experimental tests, not production hardening.

### Round-4 post-repair verification chronology

1. Original full-completion Go walk verification and 120-shard SQLite identity audits ran before the cross-partition repair (p0 Go completed ~01:14 UTC and original SQLite ~01:23 UTC; all five partitions complete ~01:30 UTC).
2. Route trees were copied for central audit at 03:50 UTC. Central sourcecheck/linkcheck completed around 04:05–04:07 UTC on those copied route trees.
3. The p0 cross-partition edition-deletion repair ran ~04:07 UTC: repaired 1,001 affected work contexts, 1,341 edition rows and 1,001 targeted pages; rebuilt p0 search. The repair did not modify route files.
4. The exhaustive sourcecheck (routing membership only) therefore covered the transferred p0 route tree, not the repaired p0 contexts/pages/search. Because routes were unchanged by the repair, its route-key membership result still applies to p0 routes, but it is not evidence of post-repair context/page content.
5. Final post-repair/post-resume p0 Go walk verification passed at 05:24 UTC (`ok=true`, 12 checks, 0 errors, 402.2 s). The full five-partition SQLite identity audit and exhaustive sourcecheck were **not** rerun on the repaired p0 page state. Subsequent batch, serving, search and bounded monthly tests exercised repaired state. Round 5 adds exact comparison of one full partition against an independent clean November build.

## Round 5 — genuine full-partition monthly reconciliation, P0 (2026-12-31)

Round 5 executed the real October 2026 → November 2026 monthly reconciliation for **partition 0 of 5 of the agent-optimised architecture** — **23,025,941 November canonical records** (8,423,052 works, 3,128,125 authors, 11,474,764 editions; 20.0% of the catalogue). This is not a full-catalogue monthly reconcile and Nift core was not modified (official v4.24.0 binary SHA-256 `43f8c7767b05923360f1ea9abf7c6754eb75179188ad608fa379af79aa637b92`). October and November raw snapshots were used to regenerate the full 2,403,074-line event stream (2,221,696,893 bytes, SHA-256 `9584fc7f6de1032e624041cf709cea5fc7fe45d8d7868a64d2d23c00f5450b6f`; same counts/bytes as the retained local stream). Partition-0 direct record events: 477,944; redirects: 12,513.

- **Baselines:** October P0 baseline 13,592.52 s listed stage sum (prepare 6,520.60, Nift WA 2,616.39, editions 3,010.12, search 516.33, sitemaps 43.18, Go verify 405.67, SQLite identity 480.23); independent clean November P0 baseline 13,738.97 s (prepare 6,305.38, Nift WA 2,704.00, editions 3,015.06, search 517.12, sitemaps 44.01, Go verify 568.46, SQLite identity 574.39). Both sourcecheck P0 runs passed (`ok=true`).
- **Incremental path:** monthly apply took **3,504 s** with `GOGC=100 GOMEMLIMIT=55GiB` (an initial `GOGC=400` run was OOM-killed at ~67 GiB and the baseline context image was restored). Dependency closure: 572,608 events; 1,029,768 targeted pages; 1,029,762 search rows + 7,660 deletes; base final counts 23,025,941; resolved redirects 1,844,015. Post-apply tracking/Nift/search/sitemaps took **2,317.93 s** on a repeat with exact reporting (Nift 1,971.89 s, search 110.93 s, sitemaps 120.79 s). Apply + post-apply steady monthly change path ≈ **5,822 s (1 h 37 m)** versus 13,738.97 s (3 h 49 m) for a clean November build from raw; including the October baseline, first-month from raw is ~12,343 s (excluding verification). The first post-apply Nift build rebuilt all 1,029,768 targeted pages due to page-cache metadata changes (WA 255.9 s / ED 332.9 s), exactly the target set.
- **Exact reconciliation vs independent clean November:** contexts WA 11,551,185 files / ED 11,474,765 files exact after repairing 257 edition contexts (256 redirected-author references + 1 cross-bucket placeholder work row); logical routes 8,423,052 / 3,128,125 / 11,474,764 all exact bucket-aware (0 missing/extra/different); redirects 1,844,015 exact; sitemaps 769 files / 23,025,949 URLs exact; search all **23,025,941 rows** field-by-field exact (0 missing/extra/different); rendered outputs **1,029,772 target/base pairs + 9,035 unchanged sample pairs**, 0 missing/different (1,845.48 s). Rendered comparison does not exhaustively byte-hash all 23M untouched output files; all contexts are exact and unchanged rendering is deterministic, but that is a documented limitation.
- **Discrepancies fixed in tooling/state:** redirect leading-slash/whitespace resolution, 233 missing-work edition route buckets, 256 author-redirect context placeholders, 1 missing-work placeholder link, and search reconstruction (913,289 rows from contexts + 115,878 raw-derived rows; Go-compatible per-byte UTF-8 replacement and exclusion of placeholder work titles). Original failures and repair logs are retained in `evidence/r5/`. The monthly tool still required explicit edge-case repair passes; it is not yet a hands-off production pipeline.
- **No-change investigation:** fresh/settled P0 no-ops were WA 34.51 s first / 29.46–32.46 s settled and ED 100.47 s first / 28.09–89.12 s over initial cache reads, with final `fs_inputs` 8/0, major faults 0, CPU ~395%, RSS ~1.7 GiB; post-apply settled WA 45.31/43.00 s and ED 46.22/43.47 s, RSS ~5.0 GiB, fs_inputs 0 on final samples. NHM's 1.77 s on 7,204,807 files used 8 dedicated EPYC cores / 32 GiB and a different metadata/cache/host state; the gap is scale/hardware/filesystem, not a hidden full rebuild (`files_rebuilt: 0`).
- **Controls:** tiny fixture full-stream reapply matched 38 context/page files and 41 rendered outputs exactly plus exact route/redirect/search/sitemap URL sets; 7/7 injected negative controls detected (`evidence/r5/r5-tiny-*`).
- **Cost/cleanup:** one shared `g7-highmem-4` Linode `olr5a` (`115249190`, 4 vCPU/90 GiB, `us-sea`) + 1024 GB volume `20111385`, created 2026-12-30 07:26 UTC and deleted 2026-12-31 03:05–03:07 UTC (~19 h 41 m). Estimated spend **US$9.84** (host ≈US$7.09 + volume ≈US$2.76); cumulative ≈**US$76.86** (through Round 4 ≈US$67.02), within the US$5–10 target. Both resources returned HTTP 404 and no `olr5` labels remain; only unrelated campaigns remain.
- **Evidence/reproduction:** compact evidence, README and repair/verification scripts are in `evidence/r5/` and `tools/experiment/r5/`. Monthly flags added to `tools/incremental.py`: `--raw`, `--new-raw`, `--partitions`, `--partition`, `--workers`, `--monthly-stats-out`, `--skip-apply`; Go monthly/prepare/apply/sourcecheck changes are shared in `tools/prepare_go/` (`monthly.go`). The monthly Go path was exercised end-to-end only on agent P0 in Round 5; faithful Go compilation is checked but faithful monthly execution was not rerun. Handover caveats: one partition only; output-tree byte comparison sampled unchanged files; tool needed manual repair passes; no full Oct catalogue baseline or full 2.4M-event apply.

## Round 5.1 — autonomous monthly replay, P0 (2026-12-31 → 2027-01-01)

- **Result:** replayed the genuine October→November event stream autonomously for P0 (23,025,941 records, 20% of catalogue) on one shared `g7-highmem-4` host/volume with unmodified Nift v4.25.0 and independent clean November baseline. Final state matched clean November with **zero manual repairs** in tooling runs: 1,117,994 target contexts, 23,025,941 routes, 1,844,015 redirects, 769 sitemaps / 23,025,949 URLs, all 23,025,941 search rows, and 1,130,041 rendered files (union targets + 8 base + 4 assets + 12,035 samples); full output path inventory 23,025,953 files equal.
- **Final run:** 10,234.79 s wall (apply 6,498.36; tracking 3.90; Nift 2,980.48; search 472.27; sitemaps 126.78). Final targets 1,117,957 record pages; apply closure 626,677 events; peak 56,046.8 MiB. Stream SHA-256 `6abe1ef30d4f9dc287a999a12812fe859df16bec633cebd50fb3d16fb0c87d37`.
- **Verification history:** initial run full context verify found 1 cross-bucket placeholder (`OL1742713M`); first fix over-filtered partition existence and full verify caught 421,748 context regressions; reverting that and keeping the bucket rule fixed contexts. Final replay then showed 156 dependency-only search rows with trimmed whitespace / missing 50-edition-title cap; fixed the shared projection (`rawRowString`/`rawRowStrings`, cap 50), added `search-refresh` to re-project all 1,117,957 target rows, reran search update (792.996 s total; search update 607.05 s) and final search verify returned 0 differences. No manual record edits/repair scripts were used.
- **Replay recovery:** pre-certification replay completed apply in 2:10:46, deliberately killed Nift pid 106970 during targeted build, and `--skip-apply` resume took 1:07:43 (tracking 3.13, Nift 3,264.47, search 472.05, sitemaps 125.86 s). Final corrected replay was uninterrupted.
- **No-change / NHM:** fresh OA medians 27.6–28.3 s warm / 106 s cold; same-host NHM (7,204,807 files) 7.118 s warm / 56.115 s cold; NHM build 1,025.80 s prepare + 2,549.95 s Nift. Warm normalized gap ~2.46× (NHM 0.988 vs OL ~2.43 s/M); cold gap ~1.18×. 100k stat microbench 1.30–1.65 µs/stat across volume/ext4/XFS loops; 1 KiB XFS not primary cause. Tracking-overlay compaction has no safe normal public path; misses documented (no-op ~28 s >15 s goal, apply ~108 min >30 min goal).
- **Historical Round-5 arithmetic correction:** clean November listed stage sum was 13,728.42 s (not 13,738.97); operational clean Nov 12,585.57 s; steady change path 5,821.93 s; first-month raw→November excluding verification 18,528.55 s (5 h 08 m 49 s), not ~12,343 s. Round-5 target 1,029,768 = 1,029,762 record + 6 base pages; indirect record targets 559,478; historic repair totals are operations, not proven distinct IDs. Report corrected accordingly.
- **Tests/tooling:** added `tests/prepare_go/monthly_test.go` cases including raw whitespace/cap; tiny genuine Oct→Nov fixture + 11/11 negative controls passed on v4.25 (`evidence/r5_1/r5_1-tiny-autonomous.*`). `search_refresh.go` and `search-refresh` subcommand added.
- **Cost/cleanup:** host `olr51a` (115346063) + volume 20127176 created 2026-12-31 03:56 UTC, deleted 2027-01-01 09:16–09:19 UTC; API 404 confirmed, no `olr5` resources. Estimated Round 5.1 **US$14.68** (host $10.56 + volume $4.12), cumulative through 5.1 **US$91.54**; above US$10 target due retries/verification/NHM build, below US$15 ceiling.
- **Evidence:** `evidence/r5_1/README.md`, `host_pack/`, `cleanup-cost.json`, target SHA summaries and verification JSONs in both migration repos; `tools/experiment/r51/` scripts. Full 2.1 GB event stream remains outside Git.
