# `LIB_FORMAT_SPEC.md` — history, errata, and investigation notes

This file preserves the revision history, superseded theories, and experiment narratives that
were removed from the current format specification to keep [`../LIB_FORMAT_SPEC.md`](../LIB_FORMAT_SPEC.md)
reading as a specification. Current normative facts live in the spec; this file is background.

---

## 1. Provenance and test-fixture notes

- The published corpus `testdata/device-2026-07-11/` is a complete capture of all 10 index files
  from one physical 64 GB WMP01-class device, after the card owner pruned the library to 1287
  tracks (1047 MP3, 78 M4A, 162 FLAC) of purchased/self-ripped content.
- An earlier, larger capture (1772 tracks, taken 2026-07-08 before that cleanup) was used during
  initial reverse-engineering and was later deleted — including from repository history — because
  it contained tracks of unverifiable provenance. Every example in the spec was re-derived
  against the published corpus.
- The card's root directory has five entries with corrupted/unreadable filenames (`ls` fails on
  them with garbled short names). They were still present after the library prune and are
  tracked by T0.3.
- Version lineage: v1 had several load-bearing errors (see §2 below); v2 was dated 2026-07-08;
  v2.1 (2026-12-30) resolved settled open questions in place; v2.2 (2026-12-30) moved the
  revision history, dated notes, superseded theories, and long experiment narratives here.

### Card capacity / fake-capacity filesystem finding (2026-07-08, T0.1)

`f3probe` confirms the physical card is genuine — usable size matches announced size, 58.24 GB,
no fake-capacity flash. However the exFAT filesystem's own `VolumeLength` field claims
122,847,232 sectors (62.9 GB), about 380 MB more than physically exists past the partition start.
The kernel truncates `/dev/sda1` to the real size at partition-scan time, logging
`p1 size ... extends beyond EOD, truncated`. Likely cause: the OEM formatting tool assumed a
fixed nominal capacity for "64 GB"-class cards rather than querying true usable capacity.

Verified harmless on this card: the allocation bitmap shows the highest cluster ever allocated
is 131,216, against a true physical capacity of 476,848 clusters — all real data sits at ~27% of
true capacity, nowhere near the missing tail. `testdata/card.img` (captured via plain `dd`, which
naturally stops where the kernel truncates) is a complete capture of every real file on the card
despite being shorter than the filesystem's own declared `VolumeLength`. See
`testdata/card-geometry.txt` for full numbers. Readers must treat true `ClusterCount` as 476,848,
not the BPB's stated 479,744.

### `card.img` staleness note

`card.img` was captured 2026-07-08, before the library was pruned to its current 1287-track state
(`MUSIC.LIB` in the published corpus is from 2026-07-11) — the raw filesystem image and the
published LIB files are from different points in the card's history. The BPB/capacity findings
are unaffected (they describe volume structure, not content), but `card.img` should not be used
as the source for `(cluster, offset)` → file resolution against the published `MUSIC.LIB` until
re-captured against the current library state; they disagree on principle, not because of a bug.
`TestT4_1` passes against the 07-08 image (1,772/1,772 records resolve) and the walker has been
running against the live card in the sync workflow since July/August 2026.

---

## 2. Errata against v1

| v1 claim | Reality |
|---|---|
| §2.2 category name is 16 bytes | It is 8 bytes; four `uint16`s were being swallowed |
| §2.3 `55 AA` at `0x1FE` is not a marker, do not use | It is present in all 10 files; v1's disproof looked at the wrong offset |
| §2.4 a slot is a record iff it starts `FF FE` | Only slots `< record_count` are live; 244 stale `FF FE` slots exist in the first corpus |
| §3.2 stale-slot count matched real record count | Only slots `< record_count` are live; record count and index-zone start page shift with library content (published corpus: 1287 records, index zone at page 645) |
| §6 "file size in 512-byte sectors" (disproven), then "storage location pointer" | Correct: exFAT directory cluster + dirent byte offset |
| §6 category values are "ID ranges chaining across categories" | Counts + 512-byte page offsets, in three parallel triples |
| §4 M3U records appear twice, a duplicate copy | A whole-file duplicate at `0x20000` appeared once but did not reproduce in the second corpus (§4 below) |
| §8 #8 PICTURE/EBOOK/VIDEO/AUDIBLE are untested, assume nothing | All four use the identical container; all parse cleanly |
| §8 #1 does the firmware trust a pre-built LIB? | **Yes.** It regenerates only when the file is absent |
| §5 USERPL capacity 104 slots | 102 record slots (104 × 256 includes the 512-byte header page) |

Other v1-era misconceptions corrected by the Go reader's byte-exact round-trip test (T1.5), not
by inspection: category descriptor name width, fixed-position category table with internal empty
slots (`AUDIBLE.LIB`: `BOOK` at slot 0, empty slot 1, `AUTHOR` at slot 2), and trusting
`record_count` instead of scanning for `FF FE` record prefixes.

---

## 3. Resolution timeline

- **2026-07-08 — corpus + initial findings:** first capture (1772 tracks); T0.1 imaging and
  capacity finding; T2.1 in-place re-encoder tested against live `MUSIC.LIB`; Title storage vs.
  display-width distinction discovered (see §5 below); Title-is-filename and MP4-`trkn`-only
  track-number findings (cross-checked with `ffprobe`).
- **2026-07-11 — current corpus:** second capture after library prune (1287 tracks); byte-exact
  round-trip verified across both corpora before the first was deleted; sort-key analysis
  (`docs/sort-keys.md`) — negative/partial result for the device's ordering key.
- **2026-07-12 — vendor SDK cross-validation and index fixes:** SDK `PD196_ATJ2127` provided
  struct typedefs and read-path disassembly. Corrected header field name
  (`file_info_offset`), record layout (`Genre` 28 bytes + separate `track_string`), trailer field
  names (`id3_tag_flag`/`flag`, `cluster_no`/`dir_entry`, `dir_layer_info`), node-table field
  names/semantics; resolved `v7` as inverse of `v6` and the exact device song-lookup formula;
  resolved tree traversal; confirmed bucketing bug also affects GENRE; `Reindex()` design and
  hardware test of clean-index approach.
- **2026-07-14 — `dir_layer_info` fully decoded:** byte-diffing generated records against a fresh
  firmware-rebuilt `MUSIC.LIB` decoded `0xA8`–`0xF0`, including the load-bearing `0xF0` depth
  field; confirmed playback on hardware. Also resolved the generator-case playback hang as an
  unresolvable `dir_layer_info`.
- **2026-07-31 — repo commit:** `wolfgangmp3` sync/generator code landed (exfat reader, generator,
  `wmp3gen`, `wolfgangmp3-sync-lib`).
- **July/August 2026 onward:** full generation + reindex sync workflow in daily on-device use with
  zero issues.
- **2026-12-30 — spec sweeps:** resolved remaining settled open questions (trailer constants,
  `v6`/`v7` table, `file_index` semantics, Genre limit, exFAT geometry); updated status docs;
  moved history/errata here and tightened the spec to Version 2.2.

### Resolved open questions (folded into the spec)

- **2026-07-12 — Genres field width/limit:** SDK `plist_f_info_t` showed `Genre` is 28 bytes
  (`0x70`–`0x8B`), not 36. The 8 bytes at `0x8C` are `track_string`. The old "~16 predicted, 12
  observed" anomaly was caused by the misattribution; storage budget is 12 UTF-16 / 27 Latin-1
  chars, same as Artist/Album.
- **2026-07-08 — exFAT geometry:** BPB captured: 512-byte sectors, 256 sectors/cluster =
  128 KiB clusters; corrected true ClusterCount 476,848 vs. BPB 479,744. Generalisation to other
  geometries is still untested (T4.1b/T3.0).
- **2026-07-14 — `dir_layer_info` (`0xAC`–`0xF0`, `0xAA`):** full decode; replaced the old
  "grandparent folder" guess for `0xB4`/`0xB8` and the old "format-correlated" guess for `0xAA`.
  `0xF0` = number of ancestor-directory pairs; fails to play if left 0. Leaf cursor pair is
  `(F + 32·audioOrd, 0)`; write cluster 0 and zero tail.
- **2026-07-12 — `v7`:** inverse permutation of `v6`; firmware resolves songs as
  `v6[v7[file_index] + i] & 0x1FFF`, skips `0xFFFF`, and uses record `file_index` as display
  record. Getting this wrong (`v7 = v6` or raw offset) causes scrambled song lists on hardware.
- **2026-12-30 — trailer bytes `0x98`/`0xA8`:** `0x98` is SDK-named `id3_tag_flag` + `flag`
  (both `0x01`), `0xA8` is constant `0x0004` first field of `dir_layer_info`; emitting these
  constants works on hardware.
- **2026-12-30 — `file_index` semantics:** corrected from "offset into v6" to representative
  record index `v6[start]` (display record; recover start via `v7`).
- **2026-12-30 — `cmd/libdump --tree`:** fixed after T1.6 correction (walk exactly `son_num`
  children from `son_offset`/`FirstChild`, resolve labels through `v6`); prints 22 genres at root.

---

## 4. Superseded theories and detailed investigation notes

### `0x20000` header/record copy

In the original capture, `M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`, `VIDEO.LIB` and `AUDIBLE.LIB`
each contained a byte-identical duplicate of their 512-byte header page at file offset `0x20000`
(128 KiB), followed by a duplicate of their record region. `MUSIC.LIB` did not — with 1772
records its record region extended straight through `0x20000`. Original theory: a backup copy at
a fixed 128 KiB offset, destroyed once a library exceeds ~510 records.

This did not reproduce in the second corpus: all five files were re-captured after the library
reindex, and none have a duplicate at `0x20000`; the region is high-entropy garbage (Shannon
entropy ~7.5–7.6/8). This held even for `VIDEO.LIB` and `AUDIBLE.LIB`, whose content barely
changed between captures, so the trigger (if any) was something about how that particular reindex
was performed. Treat the duplicate as unconfirmed, not a reliable format feature. T3.3 remains
the task to determine whether it is ever deliberately written or read.

### `0xB4`/`0xB8` "grandparent folder" theory and `0xAA` format correlation

The old theory read `0xB4`/`0xB8` as the artist folder one level above the file's folder, varying
per artist (supported early by two examples and by depth-2 files having `0x9C == 0xB8`). It did
not hold against the reorganized library: only 3 distinct `(b4, b8)` pairs existed across 1286
non-root records, `album/` and `compilation/` collapsed to the same pair, no depth-2 files
remained, and `0x9C == 0xB8` applied to zero records. `0xAA` correlated with format (M4A always
`0x0F00`) only because all M4A albums happened to sit at depth 4. Both fields are fully explained
by `dir_layer_info` (an ancestor-directory pair and the directory-depth bitmask respectively).

### Genre width anomaly

The pre-SDK layout treated `Genre` as 36 bytes, yielding a predicted ~16 UTF-16 chars versus 12
observed. The SDK `plist_f_info_t` showed `Genre` is 28 bytes (`0x70`–`0x8B`) and `0x8C` is a
separate 8-byte `track_string`; the anomaly disappeared.

### Sort arrays and `v6` ordering

Earlier drafts described `v6..v8` uniformly as "sort arrays per category"; T1.4b showed `v6`/`v7`
are permutations while `v8` is a reverse-lookup map. `v6`'s general ordering key remains
unidentified: group order loosely tracks case-insensitive, article-stripped name order (adjacent-
pair-correct rates: 95.6% `ALLSONG`, 89.6% `ARTIST`, 85.7% `ALBUM`, 73.9% `GENRE`), plausibly
because stored fields are truncated and the device sorted untruncated tags. Within-group order
matches no decodable record field beyond the M4A track-number case; it may be keyed on exFAT
timestamps outside the LIB record. A two-disc M4A album (`Journey`) interleaves discs by track in
`ALBUM.v6`/`ARTIST.v6` (`1-01, 2-01, 1-02, 2-02, …`) while `ALLSONG.v6` keeps each disc
contiguous. Details in `docs/sort-keys.md`; not needed by the clean-index writer.

### Node-membership bucketing bug narrative

Discovered 2026-07-12 from a live device report: selecting `The Black Eyed Peas` showed ~20
albums (really 3), and `The E.N.D. (Energy Never Dies)` was missing from root "Browse by Album",
reachable only via artist drill-down. Traced to `ALBUM.v8`: 10 of 73 albums merged into shared
buckets, the worst 135 songs across 10 albums (`The Lion King`, `The Chronicles`, `The Blues
Brothers`, `The Best Of`, `The 20/20 Experience`, `The Celtic Minstrel`, `The Futureheads [Bonus
Tracks]`, `The Best Of 1980-1990`, `The E.N.D. (Energy Never Dies)`, `The Best of`). Colliding
groups shared long name prefixes (`The `, `Hear`, `Radio Disney`), with observed common-prefix
lengths 4–18 chars, suggesting a hash/truncated form over a short prefix rather than fixed N.
Impure buckets were also observed in the original 1772-track corpus (57 of 85 ALBUM nodes); the
short-prefix mechanism itself was verified only against the 1287-track corpus. GENRE collisions
also confirmed (`'10s Alternative`/`'10s Pop`/`'10s Rock` collapse into `'10s Rock`). On the
corpus, `Reindex()` turns 73 album nodes (10 merged) into 92 clean nodes with zero collisions.

### Tree traversal bug and `cmd/libdump --tree`

The old "downgrade" — following `first_child` walked into unrelated parents' children and parent
read `0` — was caused by mislabelling node fields: `son_num` was treated as parent (yielding 0)
and `+0xA` treated as reserved, while child walks were bounded by whole-table size instead of
`son_num`. With SDK field names corrected, traversal is exact and validated: all 324 ARTIST
level-1 nodes have a `parent` indexing their level-2 node, and children are `son_offset` plus
`son_num-1` hops along `next`. `libdump --tree` was rewritten accordingly.

### Storage truncation vs. display-width experiment (2026-07-08)

A live on-device test ran the T2.1 re-encoder against `MUSIC.LIB` and observed playback on three
records that titled the same song at different filename lengths. That library state was later
superseded by the prune, so those illustrative tracks are no longer in the published corpus, but
the firmware/UI findings remain: a Title stored in full (well under 26 UTF-16 chars) can display
truncated on-screen — observed in the 23–25 char range — because the screen-width limit is
independent of storage. The same session confirmed a structure-preserving hand-modified
`MUSIC.LIB` plays correctly (records, index zone, browse unaffected), including all three format
tags (MP3 with non-ASCII Latin-1 `í` artist worked), and Artist → Album → song browse worked via
two paths including the tail end of the `Prev`/`Next` chain. Static corpus check: record 1 stores
`Eugene Ormandy - Ave Maria` (exactly 26 UTF-16 chars, 2 BOM + 26×2 + 2 NUL = 56 bytes), while the
filename has `.mp3` truncated off.

### `M3U.LIB` duplicate claim

v1 described each M3U record appearing twice at slots 0–3 and 512–515; this was a manifestation
of the unconfirmed `0x20000` whole-file duplicate (which does not appear in the current corpus's
`M3U.LIB`).

### Fake-capacity filesystem hang hypothesis (full note)

Distinct from §2.2 dirent staleness: the reference card's exFAT volume declares ~380 MB more
capacity than physically exists (479,744 clusters claimed vs. 476,848 real). A desktop kernel
detects and truncates this (`p1 size ... extends beyond EOD, truncated`), but a cheap embedded
firmware driver that trusts the volume's declared fields could address nonexistent sectors once
data approaches the phantom tail — potentially causing hangs, wraparound, or garbage reads. On
the reference card this is latent, not observed: highest allocated cluster is 131,216 (~27% of
true capacity, ~45 GB headroom). It remains a plausible explanation for other users' reports on
near-full "64 GB" cards. If ever needed, the fix is a destructive-but-safe backup →
repartition/reformat to corrected size → restore → delete `.LIB` files so firmware reindexes.
Not undertaken on the reference card; see T3.7. Full geometry in `testdata/card-geometry.txt`.

### Implementation status notes (from old §9)

Both writer milestones are implemented and in daily on-device use since July/August 2026 with
zero issues. Encoding optimization: `lib.ReencodeToLatin1` / `libdump --reencode` (T2.1).
Offline generation: `exfat/` + `gen.GenerateMusicLib` + `lib.NewMusicFile` (calling
`(*File).Reindex`), wrapped by `cmd/wmp3gen` and `cmd/wolfgangmp3-sync-lib` (T4.1/T4.3/T4.5);
raw exFAT walking is read-only and generated `MUSIC.LIB` is installed atomically through the
mount. Arbitrary-hierarchy API (T4.4) is not yet exposed as a manifest, though stored
Genre/Artist/Album labels are arbitrary strings that `Reindex` groups verbatim.

### Vendor SDK recovery methodology

The device is Actions Semiconductor US212A/ATJ2127 family — established not from its USB
descriptor (which advertises a bogus "AK1025"; see TASKS T3.9) but from matching the leaked SDK
[`Suber/PD196_ATJ2127`](https://github.com/Suber/PD196_ATJ2127) in vendor source and compiled
objects. The SDK ships the media-library read/browse layer as C source plus unstripped MIPS16e
objects (`psp_rel/lib/lib_enhanced/*.o`, `.../mtp_lib/*`) carrying DWARF debug info. Struct
layouts were read from typedefs (`plist_f_info_t`, `plist_tree_t`, `plist_head_t`,
`userpl_head_t`) via `pyelftools`; read-path disassembly used `mipsel-linux-gnu-objdump`
(objects are little-endian MIPS16e, which capstone cannot decode). `eh_module_sub.c` writes
`55 AA` at bytes 510/511, copies the 8-byte filename magic, and `mbyte_to_wchar` emits `FF FE` +
UTF-16LE. The SDK contains no index-builder code; `makeHash` in the MTP library is base-37 Horner
over fixed 73 bytes mod 2039 and unrelated to browsing.

### Root corruption / hardware experiments

The five root-level entries with corrupted unreadable filenames predate and are unrelated to the
library prune; do not repair them on a card whose LIB points at those entries (see T0.3, T3.5).
