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
- **Round 3 high-memory agent certification:** the 16,429,970-page agent works-and-authors project that OOM-killed a 16 GiB host completed cleanly on a G7 90 GiB host: prepare 8.41 GiB/2828 s, Nift 14.33 GiB/3679 s peak RSS with zero swap, search 280 s, sitemaps 30 s, Go verify 117.6 s PASS. Targeted 8.0–9.0 ms single page / 570.7 ms for 1,000; settled no-op 39.66 s; edits 58.8 s each; end-to-end author update 0.243 s apply / 0.220 s revert. Graceful SIGTERM at 10% completed 1,643,122 pages, exited after 123.1 s, preserved state, and resume rebuilt exactly 14,786,855 remaining pages (3808 s, 19.98 GiB peak RSS); post-resume verify passed.
- **Round 3 storage findings:** G8 32 GiB full-preparation attempts consumed 30–43 GiB swap and were stopped. Local root ext4 random small-file reads were ~5× faster than block; RAID0 did not improve random read IOPS. Loop XFS with 1 KiB blocks on local root was the best context store; loop Btrfs+compression microbenchmarked fast but prepare metadata insertion degraded and was abandoned. Full single-project contexts+outputs exceed the 90 GiB high-memory root, while block-backed context reads limited rendering to ~1.2k pages/s (~13 h/project). Five high-memory hosts built all ten partition tasks in 4h50m wall using local XFS context trees + block outputs; round-3 expenditure estimated ~US$24 (five final hosts/volumes US$18.90; campaign total ~US$41). All round-3 hosts and volumes were deleted and verified HTTP 404.
- **Round 3 limits:** monolithic 57M-page projects and a second full architecture were not completed; SQLite full-table row-count scans for every block-backed shard, genuine October-vs-November snapshot reconciliation and full 1–10k batch mutation suites were not completed. Round-3 local context trees and output volumes were deleted with the temporary infrastructure at closeout; compact build/verify/search-manifest/sitemap/summary evidence JSON is retained in this repository, and task-1 works-and-authors contexts were archived as ~23 GB tar files on the output volumes before cleanup.

