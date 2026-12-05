# 09 — Memory and performance goals

## The failure mode this responds to

Documented directly by the reference implementation's own maintainers
(`jellyfin/jellyfin` discussion #10444): a server can start at roughly 400MB and grow to several
GB over normal browsing on a mid-sized library, because the library manager caches aggressively
in memory — including data the maintainers themselves describe as non-critical — instead of
querying the database per request. A separate, also-documented failure mode (`jellyfin/jellyfin`
issue #11588) is unbounded `ffprobe` subprocess spawning during a library scan causing
out-of-memory conditions, independent of the caching issue.

Neither of these is a .NET-runtime-overhead problem. Both are specific, nameable design
decisions. Tinyfin's memory goals exist to make the opposite decision in both cases, deliberately,
from the start — not to chase a number for its own sake.

## Concrete design rules

1. **No full-catalog cache, ever.** Every list/detail/search request served by the API/metadata
   role is a query against the active storage driver (`05`), using indexes (FTS5, generated
   columns) chosen so that "just query it" doesn't mean "make every request slow." This directly
   targets discussion #10444's root cause. See `AGENTS.md` principle 1 — this is not negotiable
   for "performance" reasons; if a query pattern is slow, the fix is a better index, not a cache
   that reintroduces the failure mode this project exists to avoid.
2. **Bounded scan-time subprocess concurrency.** `ffprobe` (and any other scan-time subprocess) is
   invoked with an explicit concurrency limit, not one-per-discovered-file. Directly targets issue
   #11588's root cause. See `08`.
3. **Idle baseline independent of library size.** Because rule 1 removes the size-proportional
   cache, idle memory usage should not meaningfully grow as the catalog grows — a library of a
   few hundred items and one of tens of thousands should have comparable idle footprints. This is
   the property being protected, more than any single absolute number.
4. **Transcode memory is out of this budget's scope.** Memory used by an active `jellyfin-ffmpeg`
   subprocess during a transcode is a function of the codec work being done, not of Tinyfin's own
   design — see `07`. The goals in this document are about the API/metadata role's own footprint
   independent of active transcoding sessions.

## What "near-zero idle" means in practice

Not literally zero — a Go binary with an open SQLite connection and an HTTP server has some
baseline. The goal is a baseline that stays roughly flat as the catalog and the number of known
(but currently inactive) sessions grow, in contrast to the reference implementation's documented
growth curve. A specific numeric target (e.g. an idle-RSS ceiling for a library of a given size)
belongs in this document once there's a working implementation to measure — recorded here as a
placeholder rather than a number invented ahead of any measurement.

## Verification

Once implementation exists, this document should be checked against actual measurements (idle
RSS at a few library sizes, RSS during a bounded scan, RSS during N concurrent Direct Play
sessions with zero active transcodes) rather than left as an aspiration. Until then, the rules
above are the commitment; the numbers come later.

## Measured: the search hints rank classes (issue #121)

The one read that still followed the size of the catalog was `GET /Search/Hints`. It matched with
a substring test and then ordered every match, so a term that matches most of the catalog cost
what it matched — a fourth of the items and four fifths of the names — to answer a page of a
hundred. The rank it orders by already classes a row (exact, prefix, word-end, season/episode,
everything else), and the first two of those classes are not substrings: exact is an equality on
the folded key and prefix is a range over it. So the read now walks the classes in rank order and
stops when the page is full, which is rule 1 above applied to a read: a better index, and no
cache.

Measured on a copy of the production catalog (22 662 items, 62 123 names) before the change, best
of three, milliseconds for a page of ten / twenty / a hundred hints:

| term | before (10 / 20 / 100) | after (10 / 20 / 100) |
|---|---|---|
| `o` | 82.1 / 82.5 / 92.9 | 7.2 / 8.3 / 14.2 |
| `e` | 85.6 / 87.3 / 95.3 | 22.2 / 21.2 / 28.3 |
| `s` | 77.7 / 79.8 / 87.5 | 14.0 / 15.1 / 19.6 |
| `the` | 59.1 / 59.8 / 68.4 | 5.1 / 5.9 / 31.2 |
| `zz` (matches 20 items, no prefix) | 56.9 / 57.3 / 68.4 | 58.0 / 57.7 / 61.7 |

The last row is the point of the fallback: a term the index range cannot fill still runs the
substring classes, and costs what it cost. No shape in the matrix is slower; the walk is a
constant number of statements (one more per side at most), never a function of the page.

The answer does not change: the walk was compared with the single statement over the same catalog
across thirteen terms, four limits, two kind sets, a scope and the count-only form — identical
hits, identical order, identical totals. The two tests that do this are
`TestSearchSnapshotClassWalkMatchesTheSingleStatement` and `TestSearchSnapshotClassWalkCost` in
`internal/storage/sqlite/search_snapshot_test.go`; they need a catalog snapshot and are skipped
without `TINYFIN_SEARCH_SNAPSHOT`.
