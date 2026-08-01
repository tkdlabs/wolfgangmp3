# MUSIC.LIB sort-array key identification (T1.4b)

Re-derived 2026-07-11 against the current, sole published corpus, `testdata/device-2026-07-11/MUSIC.LIB`
(1287 records). Supersedes the previous version of this document, which was derived against a since-deleted
capture (see `LIB_FORMAT_SPEC.md` §0) — the structural conclusions carry over unchanged, but this version
adds one genuinely new finding (track-number as a within-group key) that the earlier corpus's mostly-MP3,
mostly-untracked library didn't surface as cleanly.

Method: parsed the header, category table, all 1287 records (Title/Artist/Album/Genre/Track), and the
pages pointed to by `v6`/`v7`/`v8` for every category; then tried to reproduce each permutation array by
sorting the decoded records on candidate keys (title, artist, album, genre, track number; case-sensitive
and case-insensitive; with and without leading-article stripping; and combinations), and separately tested
grouping *contiguity* and *within-group order* directly, which turned out to be the more informative lens.
Script lives in the scratchpad and is not checked in — this document is the deliverable.

## Inventory: 11 pointers, 8 permutations + 3 reverse-maps

Confirmed unchanged from the structural finding already in `LIB_FORMAT_SPEC.md` §6.1: `v6`/`v7` are
`u16[1287]` permutations in every category (8 arrays total — ALLSONG has 2, ALBUM/ARTIST/GENRE have 3
each); `v8`, present only for ALBUM/ARTIST/GENRE, is **not** a permutation — a per-record reverse-lookup
to that category's level-1 node, bounded by node count and using every node at least once (ALBUM: 72 of
73; ARTIST: 323 of 324; GENRE: 335 of 336).

## Finding 1 (confirmed): `v6` is the node tree's flat song array, `v7` has no identified purpose

Same as before. Every node in a category's node table(s) has `first_song`/`count` indexing directly into
`v6`. `v7` is a valid, distinct permutation in every category, referenced by no node table, and — see
below — uncorrelated with every candidate key tried.

## Finding 2 (new, positive): within-group order is ascending track number, where track number is populated

This is the one genuinely new result this corpus surfaced. For every contiguous group in `ALBUM.v6` and
`ARTIST.v6` where **all** members have a real (non-`0xFFFF`) `TrackNumber` — which per spec §5.0b means
every member is an M4A record, since MP3/FLAC never populate this field — the group's order in the array
is **exactly** ascending track number. **4 of 4** such fully-covered multi-member groups match, in both
`ALBUM.v6` and `ARTIST.v6` (the same 4 groups, since the array orders agree there — see Finding 3).

Concretely: a two-disc M4A album (`Journey — Don't Stop Believin'`) has `ALBUM.v6`/`ARTIST.v6` interleave
disc 1 and disc 2 by track number (`1-01, 2-01, 1-02, 2-02, 1-03, 2-03, …`) — track number ascending,
disc number breaking ties in the album's own disc order. `ALLSONG.v6`, by contrast, does **not** do this
for the same group — it keeps the two discs as two separate contiguous runs (all of disc 1, then all of
disc 2) rather than interleaving by track. That's a genuine, reproducible difference between `ALLSONG.v6`
and the three hierarchical categories' `v6` arrays, not previously documented.

Caveat: only 4 groups in the whole corpus have full track-number coverage (M4A is 78 of 1287 records,
and groups also need ≥2 members all fully tagged) — this is real, but a narrow slice. The vast majority
of groups (MP3/FLAC, or any group with mixed/absent track numbers) remain unexplained by this or any
other tested key; see Finding 3.

## Finding 3 (unresolved, refined): neither group order nor the general within-group order matches any tested key

**a) Group order** (which album/artist/genre block comes first) — measured as the percentage of adjacent
group-pairs in case-insensitive, article-stripped alphabetical order:

| array | groups | adjacent pairs correctly ordered |
|---|---|---|
| `ALLSONG.v6` | 1283 | 1225/1282 (95.6%) |
| `ALBUM.v6` | 92 | 78/91 (85.7%) |
| `ARTIST.v6` | 338 | 302/337 (89.6%) |
| `GENRE.v6` | 47 | 34/46 (73.9%) |

Strong but imperfect correlation with case-insensitive alphabetical order in every category — consistent
with the previous corpus's finding, and with the likely explanation that the true sort key is the
*untruncated* tag (Artist/Album/Genre are truncated to ~12/~12/~16 chars in storage, §4.1), not the
stored, truncated value this analysis has to work from.

**b) General within-group order** (excluding the track-number-covered case above): no tested key —
title, artist, album, genre, record index, exFAT `DirentOffset`/`DirCluster`, any case/article-stripping
variant, or combinations — reproduces it. Best raw positional-match candidates and their match rates
(a weak signal, well short of exact):

| array | best candidate key | positions matching |
|---|---|---|
| `ALLSONG.v6` | title, case-insensitive | 1171/1287 (91.0%) |
| `ALBUM.v6` | album, case-insensitive | 538/1287 (41.8%) |
| `ARTIST.v6` | artist, case-insensitive | 556/1287 (43.2%) |
| `GENRE.v6` | genre + artist + album, case-insensitive | 165/1287 (12.8%) |
| `ALLSONG.v7` / `ALBUM.v7` / `ARTIST.v7` / `GENRE.v7` | — | ≤4/1287 (noise level) |

The `v7` row is the clean negative result: every `v7` array is uncorrelated with every candidate tried,
at the level of random chance for a 1287-element permutation. Whatever `v7` encodes, if anything beyond
"a valid alternate permutation," it isn't recoverable from LIB-decodable fields.

For the non-track-number-coverable majority of groups, the likely remaining candidate — as before — is
the source files' exFAT timestamps, invisible from the LIB file alone and requiring a raw card image
(T0.1's `card.img`, though note it must be re-captured against the current library state first, per
`TASKS.md` T4.1's staleness note) to test directly.

## Summary

- Structural findings (`v6` = node-indexed flat array, `v7` = unidentified, `v8` = reverse-lookup map)
  are unchanged and reconfirmed against this corpus.
- **New:** where track number is fully populated within a group (M4A-only groups), it is the exact
  within-group sort key for `ALBUM.v6`/`ARTIST.v6` — 4/4 confirmed, though the applicable population is
  small (78 of 1287 records are M4A).
- **New, distinguishing `ALLSONG.v6` from the hierarchical categories:** on a multi-disc M4A album,
  `ALLSONG.v6` keeps discs as separate contiguous blocks while `ALBUM.v6`/`ARTIST.v6` interleave by track
  number across discs — the four `v6` arrays do **not** always share one identical canonical order, only
  a broadly similar one, refining the previous corpus's "all four `v6` arrays share one order" claim.
- Group order (cross-group) is confirmed to loosely, not exactly, track case-insensitive alphabetical
  order in every category, with a fresh, more complete set of match percentages across all four
  categories (previously only reported in detail for `ALLSONG.v6`).
- General within-group order (the majority case, no track-number coverage) remains a genuine negative
  result — no LIB-decodable key reproduces it. Likely candidate: exFAT timestamps, needs raw filesystem
  access to test, out of scope for LIB-only analysis.
