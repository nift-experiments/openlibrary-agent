# KNOWN-DIVERGENCES.md

- Static catalogue only: accounts, editing, borrowing, reading lists, ratings/reviews, community features, authentication, administration and live availability remain upstream Open Library services.
- Cover images and book binaries are excluded; cover identifiers are text metadata only.
- Search is a local SQLite FTS5 service with sharded approximate global ordering, not upstream Open Library search.
- Redirects are handled by the unified serving layer (301) rather than duplicated static HTML pages and are not counted as catalogue records.
