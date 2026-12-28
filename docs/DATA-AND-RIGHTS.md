# Data provenance, rights and scope

## Pinned snapshot

- Snapshot directory: `ol_dump_2026-11-30` (Open Library monthly bulk dumps).
- Acquisition endpoint: `https://archive.org/download/ol_dump_2026-11-30/`
  via the official links at https://openlibrary.org/developers/dumps.
- Files acquired: works, editions, authors, redirects and deletes dumps.
- No live openlibrary.org pages, APIs, cover images, book files or
  borrowable content were crawled or downloaded.

### File sizes and SHA-256 checksums

| Family | File | Bytes | SHA-256 |
|---|---|---:|---|
| Works | `ol_dump_works_2026-11-30.txt.gz` | 4,123,004,703 | `9f5a245c3eb7a07eceb9084b0e2f901ca4888da81beb49c814d5d5bf35e3ced6` |
| Editions | `ol_dump_editions_2026-11-30.txt.gz` | 12,739,698,596 | `5566c9feec45126202c69005300d2c8604500fd7b1f7decc047b0a4861a6bee8` |
| Authors | `ol_dump_authors_2026-11-30.txt.gz` | 793,263,272 | `d4e7c8f3ba09e10087e59880e707ec4671430ed27945580b246fd73fbcbbae89` |
| Redirects | `ol_dump_redirects_2026-11-30.txt.gz` | 76,214,263 | `79759ab0d9a46f7ba560bbbb75ee020f93782618d44012748cf6c6fb6470a294` |
| Deletes | `ol_dump_deletes_2026-11-30.txt.gz` | 115,053,655 | `85b4d0e2f845cc838048a2608ee0f209484cb435eae3a5c8389dc68c9b5a8d21` |

Total compressed acquisition: 17,847,234,489 bytes.

## Verified census (streaming full-scan evidence)

Full streaming census (`evidence/census.json`) over the pinned snapshot:

| Family | Raw lines | Unique keys | Duplicate occurrences | Canonical records |
|---|---:|---:|---:|---:|
| Works | 42,129,289 | 42,129,289 | 0 | 42,129,289 |
| Editions | 57,378,709 | 57,378,709 | 0 | 57,378,709 |
| Authors | 15,635,340 | 15,635,340 | 0 | 15,635,340 |
| **Total** | **115,143,338** | **115,143,338** | **0** | **115,143,338** |

- No duplicate keys or invalid JSON lines were found in the three record dumps.
- The main dumps contain 0 keys marked as redirects or deletes; deleted and
  redirected records are excluded from the dump record families.
- Redirects dump: 1,844,041 entries, 1,844,015 resolved to a canonical target,
  26 unresolved, max chain 9. Redirects are handled by the serving layer and
  are not counted as catalogue records.
- Deletes dump: 3,825,385 deleted keys (excluded).
- Reported planning figures on openlibrary.org/stats differed from this pinned
  snapshot (43,041,486 works; 58,410,200 editions; 16,021,495 authors; 117,473,181
  total). Campaign results use the verified snapshot census, not the planning
  figures.

### Referential integrity

- Work→author references: 45,690,730, of which 45,690,688 resolve to an author
  record and 42 are missing (53,058 references resolved through redirects).
  2,351,215 works have no author reference.
- Edition→work references: 55,677,639, of which 55,676,424 resolve to a work
  and 1,215 are missing (4,423 resolved through redirects); 1,701,075 editions
  have no work reference. 5 editions reference multiple works.
- Edition→author references: 59,078,047, of which 59,077,673 resolve and 374
  are missing (8,781 through redirects).
- 41,991,489 works have at least one linked edition (max 6,122 editions for a
  work); 137,800 works have no linked edition.
- 15,225,484 authors have at least one linked work; 409,856 have none; max
  61,636 linked works for a single author.

## Rights and exclusions

- Metadata is public Open Library catalogue metadata. The experiment code is
  AGPL-3.0-or-later; upstream attribution is preserved.
- Media binaries (covers, scans, book files) are excluded. No bulk cover image
  collection or copyrighted book content is downloaded or redistributed.
- Accounts, editing, borrowing/reading, reading lists, ratings, reviews,
  community features, authentication, administration and live availability
  remain Open Library platform responsibilities and are not reproduced here.
