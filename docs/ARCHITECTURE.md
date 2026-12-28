# Architecture — agent-optimised migration

This repository is the agent-optimised sibling of
`nift-experiments/openlibrary`. It contains **two independent Nift v4.24.0
projects** covering the same verified corpus and public routes:

| Project | Routes | Record families |
|---|---|---|
| `works-and-authors/` | `/`, `/works`, `/works/<work-id>`, `/authors`, `/authors/<author-id>`, `/about`, `/rights`, `/developers`, `/search` | Works + authors |
| `editions/` | `/books`, `/books/<edition-id>` | Editions |

Each project owns its config, tracked registry, generated contexts, search and
route shards and output tree. No Nift dependency crosses project boundaries.

## Agent-oriented design

- **Compact contexts:** short keys (`k,t,st,au,sec,i,u`) and a uniform
  `sections → rows` representation minimise bytes and incidental schema while
  preserving all catalogue fields.
- **One reusable record template:** `templates/record.html` renders works,
  authors and editions from the same data-driven structure; one
  `templates/base.html` renders every base page. Template edits require small
  context and benefit all families.
- **Sharded source/index data:** contexts are sharded by identifier suffix;
  search source is sharded per hash bucket; relationship indexes
  (`author_works`, `author_editions`, `work_editions`) are gzipped per bucket.
- **Explicit dependencies:** contexts embed cross-project summaries; the
  incremental engine derives affected targets across both projects, applies
  `nift track --batch` net-delta registry changes, uses native targeted builds
  and updates search/sitemaps incrementally.
- **Portable configuration:** `incremental-mode: hybrid` is the default so
  caches survive cross-checkout/cross-machine timestamp changes without
  rebuilding unchanged output.
- **Predictable layout:** repo root, `tools/`, `shared/generated/`, and the two
  Nift projects are documented in `AGENTS.md`, `HANDOVER.md` and `README.md`.

The faithful sibling keeps explicit templates and readable contexts for human
maintainers; both publish the same verified corpus and routes.
