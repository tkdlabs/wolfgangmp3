# MUSIC.LIB sort-array key identification (T1.4b)

Offline analysis of `testdata/device-2026-07-08/MUSIC.LIB` (1772 records). Method: parsed the
header, category table, all 1772 records (Title/Artist/Album/Genre/Track), and the pages pointed
to by `v6`/`v7`/`v8` for every category; then tried to reproduce each array by sorting the decoded
records on candidate keys (title, artist, album, genre, track number; case-sensitive and
case-insensitive; with and without leading-article stripping; and combinations of the above).
Script and intermediate data live in the scratchpad and are not checked in — this document is the
deliverable.

## Correction to the task premise: there are 11 pointers, not 14

The category table gives `v6..v8` per category, but **ALLSONG's `v8` is `0`** (unpopulated) —
consistent with ALLSONG having "0 tables, 2 sort arrays" per spec §3.2. So the real inventory is:

| category | populated slots |
|---|---|
| ALLSONG | v6, v7 (2) |
| ALBUM | v6, v7, v8 (3) |
| ARTIST | v6, v7, v8 (3) |
| GENRE | v6, v7, v8 (3) |

**Total: 11**, not 14.

## Finding 1 (confirmed): the `v8` slots are not sort arrays at all

Spec §6.1 assumes all of `v6..v8` are `u16[1772]` permutations. That holds for `v6`/`v7` in every
category, but **`ALBUM.v8`, `ARTIST.v8`, `GENRE.v8` are not permutations** — each is a
`u16[1772]` array with heavy duplication, values bounded by that category's level-1 node count
(max value 84 for ALBUM's 85 nodes, 404 for ARTIST's 405 nodes, 454 for GENRE's 455 nodes), and
every one of the 1772 slots is filled (no `0xFFFF`/missing marker).

This is a **reverse lookup: `v8[record_index]` = the level-1 node (album / artist-album /
genre-artist-album) that record belongs to** — i.e. "which browse node do I jump to if the user is
looking at this song and hits 'go to album'." Example: record 3 (`10,000 Maniacs` / `MTV Unplugged
[Live]`) and every other record whose Album decodes to `MTV Unplugged [Live]` all read the same
`ALBUM.v8` value.

This should be corrected in `LIB_FORMAT_SPEC.md` §6.1 — it is not "2–3 sort arrays" per category,
it is "2 sort arrays + (for hierarchical categories) 1 record→node index."

## Finding 2 (confirmed): `v6` is the node tree's own song-order array

For ALBUM/ARTIST/GENRE, every node in every level of that category's node table(s) has a
`first_song`/`count` pair (spec §6.2) that indexes directly into **`v6`**, not `v7` or `v8`.
Verified directly: e.g. ALBUM node 0 (`first_song=301, count=12`) — `ALBUM.v6[301:313]` decodes to
exactly 12 records whose Album field is `Best of Brit` (truncated `Best of British...`). This is
strong, direct, byte-level confirmation that **`v6` is "the" flat song array the device walks when
you drill into a node**, for all three hierarchical categories.

Caveat: this "album grouping" is not perfectly 1:1 with the *Album tag string*. Roughly 60% of the
85 ALBUM nodes bundle more than one distinct Album string into a single node/bucket (e.g. node 14,
`count=60`, contains songs from four unrelated albums — `Dreamboats And Petticoats`, `Elephunk`,
`Find Your Way`, `Forrest Gump` — confirmed not a directory/cluster artifact, since the four
sub-groups sit in four different exFAT clusters). So node membership in the ALBUM/ARTIST/GENRE
trees is **not simply "same decoded Album/Artist/Genre string"** — some other device-internal
grouping/bucketing rule is in play that this analysis could not identify from the LIB fields alone.

`ALLSONG.v6` (which has no node table of its own — ALLSONG is a flat category) shares the exact
same per-group song ordering as `ALBUM.v6`/`ARTIST.v6`/`GENRE.v6` for every group checked (verified
byte-for-byte on the 25-song "Bastille – All This Bad Blood" block, which appears as one
contiguous, identically-ordered run in all four `v6` arrays). So all four `v6` arrays draw on one
shared canonical per-group song ordering, and `ALLSONG.v6` is additionally grouped that same way
even without a node table backing it.

## Finding 3 (unresolved): neither the group order nor the within-group order matches any tested key

Two sub-questions, both open:

**a) What determines the order of groups (which album/artist/genre block comes first)?**
Loosely correlates with case-insensitive name ordering — e.g. `ALLSONG.v6`'s group boundaries are
~95% consistent with ascending case-insensitive Title (1686 of 1771 adjacent pairs in the right
order) — but no exact match. Likely explanation: Artist (28 bytes) and Album (28 bytes) truncate
tag values that are longer in the original source, so the encoder's true sort key (the untruncated
string) isn't recoverable from the stored, truncated field.

**b) What determines the order of songs *within* one group?**
Not ascending record index, not ascending exFAT `DirentOffset`/`DirCluster` (checked directly on
the Bastille block — both are scrambled relative to the `v6` order), and not any Title/Artist/Track
ordering. Since every song in a small group shares the same Album/Artist/Genre, no decodable field
in the record differentiates them, and Track is `0xFFFF` (absent) for the vast majority of
untagged-track songs in the corpus. This sub-order likely originates outside the LIB record
entirely — e.g. the source files' exFAT creation/modification timestamps, which are only available
from a raw card image (`card.img`, T0.1), not from `MUSIC.LIB` alone. Out of scope for this
LIB-only analysis.

## Result table

| Array | Type | Status | Evidence |
|---|---|---|---|
| `ALLSONG.v6` | permutation | **No exact key match.** Structural role: shared canonical browse order (see Finding 2/3) | Best single-field candidate: case-insensitive Title, 136/1772 positions differ, 1686/1771 adjacent pairs correctly ordered |
| `ALLSONG.v7` | permutation | **No match found** | Best candidate (case-insensitive Title) still 1768/1772 positions differ — effectively uncorrelated with every tested key |
| `ALBUM.v6` | permutation | **Confirmed structural role**: indexed by `ALBUM` node table's `first_song`/`count` (all levels). No tag-field key reproduces it exactly — see Finding 2 caveat | Node 0 (`Best of Brit`, 12 songs) reproduces exactly; ~40% of the 85 nodes are impure (mix multiple Album strings) |
| `ALBUM.v7` | permutation | **No match found** | Not referenced by the node table; best candidate 1768/1772 diffs |
| `ALBUM.v8` | **not a permutation** | **Confirmed**: per-record reverse map to its ALBUM level-1 node index | Values bounded 0–84 (85 nodes); every record whose Album is `MTV Unplugged [Live]` shares one value |
| `ARTIST.v6` | permutation | **Confirmed structural role**: indexed by both ARTIST node tables' `first_song`/`count` | Level-1 (405 artist-album nodes): 344/405 blocks single-artist-consistent; level-2 (294 artist nodes): 244/294 |
| `ARTIST.v7` | permutation | **No match found** | Not referenced by either node table; best candidate 1769/1772 diffs |
| `ARTIST.v8` | **not a permutation** | **Confirmed**: per-record reverse map to its ARTIST level-1 (artist-album) node index | Values bounded 0–404 (405 nodes) |
| `GENRE.v6` | permutation | **Confirmed structural role**: indexed by GENRE level-1 node table's `first_song`/`count` | 415/455 blocks single-consistent |
| `GENRE.v7` | permutation | **No match found** | Not referenced by any GENRE node table; best candidate 1767/1772 diffs |
| `GENRE.v8` | **not a permutation** | **Confirmed**: per-record reverse map to its GENRE level-1 (genre-artist-album) node index | Values bounded 0–454 (455 nodes) |

## Summary

- **3 of 11** pointers (`ALBUM.v8`, `ARTIST.v8`, `GENRE.v8`) are not sort arrays at all — they are
  per-record reverse-lookup maps to a browse-tree node index. `LIB_FORMAT_SPEC.md` §6.1 should be
  corrected.
- **4 of 11** (`ALBUM.v6`, `ARTIST.v6`, `GENRE.v6`, and by shared-ordering evidence `ALLSONG.v6`)
  have a confirmed **structural** role — the flat song array the node tables' `first_song`/`count`
  address into, and (for `ALLSONG.v6`) the same canonical ordering reused without its own node
  table — but the actual **sort key** producing that canonical order (both the group order and the
  within-group order) could not be identified from any of Title, Artist, Album, Genre, Track
  Number, or combinations thereof, case-sensitive or -insensitive, article-stripped or not.
- **4 of 11** (`ALLSONG.v7`, `ALBUM.v7`, `ARTIST.v7`, `GENRE.v7`) are confirmed valid, distinct
  permutations with **no identified purpose or key** — not referenced by any node table, not equal
  to each other or to any `v6` array, and uncorrelated with every candidate key tried.

This is a genuine negative/partial result per the task's own acceptance criterion. The most likely
next step for closing the remaining gap is **not** more key-guessing on the LIB file alone, but
pulling the exFAT directory timestamps for the 1772 files from a raw card image (blocked on T0.1)
and testing those as the missing ordering key.
