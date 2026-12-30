# WOLFANG/CocoBear-family MP3 Player — Index File Format Specification

**Version 2.2** (2026-12-30). Reverse-engineered from device captures, with partial
vendor-SDK cross-validation (§12); not officially documented.

**Applies to:** `MUSIC.LIB`, `M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`, `VIDEO.LIB`,
`AUDIBLE.LIB`, `USERPL*.PL` on the microSD card of WMP01-class devices (also sold as CocoBear,
Yoton, and other rebrands — believed to share one OEM firmware). The device reports as
`D-Wave 2GB MP4 Player / AK1025 MP3/MP4 Player` over USB.

## 0. Reference corpus and device

Most values and examples below are grounded in `testdata/device-2026-07-11/`, a complete capture
of all 10 index files from one physical device (64 GB card): a 1287-track library (1047 MP3, 78
M4A, 162 FLAC). An earlier 1772-track capture was used during initial reverse-engineering and
then deleted; see [`docs/spec-history.md`](docs/spec-history.md) for provenance.

The reference card uses **exFAT** (MBR partition type `0x07`, partition start LBA 32768). The
published BPB gives 512-byte sectors and 256 sectors/cluster (131,072-byte / 128 KiB clusters).
The filesystem's declared cluster count is 479,744, but the card's true physical capacity is
**476,848 clusters**; readers must treat a cluster `>= 476,848` as an error, not resolve it.
Full geometry and capacity findings are in `testdata/card-geometry.txt`; the test image
`testdata/card.img` predates the published 1287-track corpus and should not be used against it
for coordinate checks.

---

## 1. Confidence key

- 🟢 **Confirmed** — verified against the full 1287-record corpus or across all 10 files;
  predictions check out exactly.
- 🟡 **Probable** — consistent with all evidence, but derived from a narrow slice.
- 🔴 **Speculative** — a working guess; needs a dedicated test.

---

## 2. The two facts that shape everything

### 2.1 The firmware trusts an existing LIB file 🟢

Deleting a `.LIB` file causes the firmware to regenerate it; leaving it in place causes the
firmware to use it as-is, even when audio files have been added or removed. The device does not
re-scan on its own. A hand-generated LIB is therefore authoritative: the device displays and
plays whatever records and index the file contains.

### 2.2 A record contains no path. It contains exFAT coordinates. 🟢

A `MUSIC.LIB` record stores Title, Artist, Album, Genre, a format tag — and **no filename and no
path**. The firmware locates audio data by jumping directly to an exFAT **directory cluster +
byte offset of the file's directory entry set** (`cluster_no` at `0x9C`, `dir_entry` at `0xA0`).

Evidence from the corpus:

- All 1287 `0xA0` values are multiples of 32 (the exFAT directory-entry size) and unique within
  each directory cluster.
- Offsets `0x9C`/`0xA0` yield 91 distinct cluster values against 90 audio-bearing directories.
- Consecutive entry offsets step by 96, 128, 160, or 320 bytes, matching exFAT entry-set
  arithmetic: `2 + ceil(name_len / 15)` entries of 32 bytes (File entry, Stream Extension, then
  15-UTF-16-unit Name entries). `03 Candy Everybody Wants.mp3` (28 chars) occupies 4 entries =
  128 bytes, exactly the step between consecutive `10,000 Maniacs` records.
- The root-level file `TEST Music.MP3` reports cluster **4**, matching exFAT's reserved clusters
  (2 = Allocation Bitmap, 3 = Up-case Table, 4 = Root Directory).

Consequences for writers:

1. **A generator cannot work from the mounted filesystem alone.** It must read the raw exFAT
   structures to learn each file's directory entry location. Mount APIs do not expose this.
2. **Any operation that rewrites directory entries silently invalidates the index.** Entry sets
   are contiguous and variable length, so renaming one file shifts every subsequent entry in that
   directory. Deletions, `fsck.exfat` repairs, defragmentation, and host metadata writes
   (`.DS_Store`, `System Volume Information`) all qualify.
3. **A stale record can crash playback.** A record pointing at a replaced/deleted entry or the
   middle of a Name-entry run has no validation field to catch it. For generated files, a
   missing/misaligned `dir_layer_info` chain (§5.2) is confirmed to fault playback; whether stale
   dirent coordinates alone explain reported device hangs is still unconfirmed.

---

## 3. Container format (shared by all `.LIB` / `.PL` files) 🟢

All ten observed files share one schema. Build one generic container reader and specialize per
file type.

### 3.1 File header (`0x00`–`0x0F`)

```
0x00  8 bytes    ASCII magic, NUL-padded: content type ("MUSIC\0\0\0", "M3U\0\0\0\0\0",
                 "PICTURE\0", "EBOOK\0\0\0", "VIDEO\0\0\0", "AUDIBLE\0") or, for playlists,
                 the filename itself ("USERPL1\0").
0x08  u16 LE     record_count — number of live records.
0x0A  u16 LE     file_info_offset — page where records begin (1 for populated .LIB;
                 0 for USERPL*.PL). SDK name: plist_head_t field, §12.
0x0C  u16 LE     always 0
0x0E  u16 LE     always 0
```

`record_count` matches the physical card in the reference corpus:

| File | `record_count` | Contents on card |
|---|---|---|
| MUSIC.LIB | 1287 | 1047 mp3 + 78 m4a + 162 flac = **1287** ✓ |
| PICTURE.LIB | 95 | 94 jpg/png in `Music/` + `TEST.jpg` = **95** ✓ |
| EBOOK.LIB | 0 | none |
| M3U.LIB | 12 | 12 m3u ✓ |
| VIDEO.LIB | 0 | none ✓ |
| AUDIBLE.LIB | 0 | none ✓ |

`MUSIC.LIB` indexes **mp3, m4a and flac**, distinguished only by the per-record format tag
(§5.1).

### 3.2 Category descriptor table (`0x10`, 28-byte entries) 🟢

The region from `0x10` to `0x200` holds exactly **17 fixed slots** of 28 bytes (`17 × 28 = 476`;
the remaining 20 bytes are zero-padding before the `55 AA` marker at `0x1FE`, §3.3). Each slot:

```
+0   8 bytes    ASCII category name, NUL-padded (all-zero = empty slot)
+8   10 × u16   v0..v9 (below)
```

Each slot is either populated (nonzero name) or empty (all zero); **empty slots can appear
between populated ones**. Parse all 17 positions and skip empty ones — do not stop at the first
zero-name slot. Example: `AUDIBLE.LIB` has `BOOK` at slot 0, an empty slot 1, and `AUTHOR` at
slot 2.

Actual values from `MUSIC.LIB` (slots 0–3; slots 4–16 are empty in every corpus file):

| name | v0 | v1 | v2 | v3 | v4 | v5 | v6 | v7 | v8 | v9 |
|---|---|---|---|---|---|---|---|---|---|---|
| ALLSONG | 0 | 0 | 0 | 0 | 0 | 0 | 645 | 651 | 0 | 0 |
| ALBUM | 73 | 0 | 0 | 657 | 0 | 0 | 660 | 666 | 672 | 0 |
| ARTIST | 254 | 324 | 0 | 678 | 686 | 0 | 697 | 703 | 709 | 0 |
| GENRE | 22 | 312 | 336 | 715 | 716 | 726 | 737 | 743 | 749 | 0 |

Read as three parallel triples plus a spare:

- **`v0..v2`** — entry counts for up to three browse-hierarchy levels.
- **`v3..v5`** — 512-byte page offsets to the corresponding node tables (§6.2).
- **`v6..v8`** — 512-byte page offsets to song arrays (§6.1).
- **`v9`** — unused.

The number of populated levels is the browse depth the device offers:

| category | levels | meaning |
|---|---|---|
| ALLSONG | 0 tables, 2 song arrays | flat song list |
| ALBUM | 1 table (73 albums) | album → songs |
| ARTIST | 2 tables (254 artists, 324 artist-albums) | artist → album → songs |
| GENRE | 3 tables (22 genres, 312 genre-artists, 336 genre-artist-albums) | genre → artist → album → songs |

`M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`, `VIDEO.LIB` have a single `ALLFILE` category
(`AUDIBLE.LIB` calls it `BOOK`) with only `v6`/`v7` populated. `USERPL*.PL` has no category
table at all. Category slot position appears to carry a fixed per-category meaning (MUSIC uses
slots 0–3 contiguously; AUDIBLE uses 0 and 2); the exact rule is unconfirmed.

### 3.3 `55 AA` at `0x1FE` 🟢

Bytes `0x1FE..0x1FF` are `55 AA` in all ten corpus files. Treat this as a valid container
sanity check. (It is also why `file(1)` identifies these as "DOS/MBR boot sector".)

### 3.4 Record table (`0x200`) 🟢

Fixed 256-byte slots. **Only slots `0 .. record_count-1` are live records.** Everything after is
either the index zone (§6) or leftover flash content.

| File | Size | Total slots | Live | Index zone |
|---|---|---|---|---|
| MUSIC.LIB | 1,536,000 | 5998 | 1287 | pages 645–754 |
| M3U.LIB | 1,485,312 | 5800 | 12 | pages 7–8 |
| PICTURE.LIB | 384,000 | 1498 | 95 | pages 49–50 |
| EBOOK.LIB | 384,000 | 1498 | 0 | none — empty category table |
| USERPL*.PL | 26,624 | 102 | 0 | — |

File sizes and total slot counts are fixed capacities, independent of live record count. Unused
slots are not zeroed: they may contain high-entropy garbage or stale records from an earlier,
larger library. **Trust `record_count`, never scan for record markers.** A freshly created
`USERPL*.PL` is clean `00`.

### 3.5 The `0x20000` header copy 🔴

An earlier capture contained a byte-identical duplicate of the 512-byte header (and record
region) at file offset `0x20000` (128 KiB) in five non-music files. This did **not** reproduce in
the current corpus, where that region is high-entropy flash garbage. Treat the duplicate as
unconfirmed; do not rely on it or assume it is part of the format.

---

## 4. String encoding 🟢

Each text field is independently either:

- **UTF-16LE with an `FF FE` BOM**, NUL-terminated, NUL-padded; or
- **plain single-byte ASCII/Latin-1**, NUL-terminated, NUL-padded.

Encoding comes from the source tag and is not normalized. Firmware-generated fallbacks
(`Unknown Artist`, `Unknown Album`, `Unknown Genre`) are Latin-1. In the corpus, Title is UTF-16
in all 1287 records; Artist/Album/Genre vary. A writer may choose either encoding per field;
Latin-1 roughly doubles the usable character budget.

### 4.1 Per-field limits 🟢

| Field | Offset | Bytes | Max chars (UTF-16) | Max chars (Latin-1) |
|---|---|---|---|---|
| Title | 0x00 | 56 | 26 | 55 |
| Artist | 0x38 | 28 | 12 | 27 |
| Album | 0x54 | 28 | 12 | 27 |
| Genre | 0x70 | 28 | 12 | 27 |

Widths are SDK-confirmed (§5, §12). Character limits follow from the encoding: UTF-16 uses a
2-byte BOM + 2 bytes/char + a 2-byte NUL (e.g. 56 bytes → 26 chars); Latin-1 uses 1 byte/char + a
1-byte NUL (e.g. 56 bytes → 55 chars). Truncation is silent.

### 4.1.1 Storage truncation and display-width limits are distinct 🟢

A field can be stored in full and still be truncated on-screen by a separate firmware/UI width
limit. For Title the display limit is shorter than the 26-char UTF-16 storage limit (observed in
the 23–25 character range); no storage-layer optimization can raise what is visible past that
ceiling. Example of the storage boundary: record 1 of `MUSIC.LIB` stores Title
`Eugene Ormandy - Ave Maria` — exactly 26 UTF-16 chars filling the 56-byte field (`2 BOM + 26×2
+ 2 NUL = 56`) — while the filename in `Music/` is `...Eugene Ormandy - Ave Maria.mp3`, missing
the `.mp3` extension past the ceiling (§5.0a). In-place text-byte edits preserve record ordering,
index, and playback/browse behavior.

---

## 5. Record layout (256 bytes) 🟢

Identical across `MUSIC.LIB`, `M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`.

```
0x00  56 bytes  Title           (title_string)
0x38  28 bytes  Artist          (artist_string; empty for non-music types)
0x54  28 bytes  Album           (album_string)
0x70  28 bytes  Genre           (gener_string)
0x8C   8 bytes  track_string, ASCII — separate field, not part of Genre
0x94   4 bytes  Format tag, ASCII (filename[4])
0x98 104 bytes  Trailer — see §5.2
```

Field widths and names are SDK-confirmed from `typedef plist_f_info_t` (§12): **Genre is 28
bytes** (`0x70`–`0x8B`), same as Artist/Album, and `0x8C` is the separate `track_string`. The
struct's defined fields run through offset `0xF1`; the rest of the 256-byte slot is trailer/garbage
(§5.2).

### 5.0a Title is the filename, not the tag's title field 🟢

The firmware does **not** use the tag's title field (`TIT2` for ID3v2, `©nam` for MP4, `TITLE`
for Vorbis) for the record's Title. It stores **the filename instead**, truncated per §4.1.
Example: `Music/album/10,000 Maniacs/MTV Unplugged [Live]/03 Candy Everybody Wants.mp3` has
`TIT2 = "Candy Everybody Wants"`, but record 862 stores Title
`"03 Candy Everybody Wants.mp3"` (truncated to 26 UTF-16 chars). Confirmed across MP3/M4A/FLAC.

Writers must synthesize Title from each file's filename, never from tag data. Consequently,
controlling filenames controls on-device Titles.

### 5.0b Track number: only MP4 `trkn` is stored — ID3v2 `TRCK` is ignored 🟢

Across the current library, **all 78 M4A records** (MP4 `trkn`) have a populated `TrackNumber`;
**all 1209 MP3/FLAC records** have `0xFFFF`, regardless of whether their source tags contain
`TRCK`/`TRACKNUMBER`. The firmware reads track numbers only from MP4's binary `trkn` atom.
Writers should not derive MP3/FLAC track numbers from ID3v2 `TRCK`.

### 5.1 Format tag 🟢

`"MP3\0"` (1047), `"M4A\0"` (78), `"FLA\0"` (162) in `MUSIC.LIB`; `"M3U\0"` in `M3U.LIB`. FLAC is
truncated to three characters.

### 5.2 Trailer

| Offset | Type | Meaning | Conf |
|---|---|---|---|
| `0x98` | 2 × u8 | SDK-named `id3_tag_flag` (0x98) + `flag` (0x99); both `0x01` in all 1287 records (constant u16 `0x0101`) | 🟢 |
| `0x9A` | u16 | **Track number**; `0xFFFF` when absent / for all non-M4A records (§5.0b) | 🟢 |
| `0x9C` | u32 | **Cluster of the directory holding this file's dirent** (`cluster_no`) | 🟢 |
| `0xA0` | u32 | **Byte offset of the dirent within that directory** (`dir_entry`) | 🟢 |
| `0xA4` | u16 | `prev` record index; `0xFFFF` at head | 🟢 |
| `0xA6` | u16 | `next` record index; equals `record_count` at tail | 🟢 |
| `0xA8` | u16 | constant `0x0004`; first field of `dir_layer_info` | 🟢 |
| `0xAA` | u16 | **Directory-depth bitmask** `((1<<depth)-1)<<8`: `0x0700` (depth 3) / `0x0F00` (depth 4) / `0` (root) | 🟢 |
| `0xAC`–`0xEF` | u32 pairs | **Path chain** — top-down `(dirent_offset, first_cluster)` per ancestor directory from `Music/` to the file's parent, then a leaf cursor pair | 🟢 |
| `0xF0` | u16 | **Path-chain depth** — number of ancestor directories (= leading pairs); writers MUST set this | 🟢 |
| `0xF2`–`0xFF` | — | uninitialized garbage; write zeros | 🟢 |

Field names come from SDK `typedef plist_f_info_t` (§12): `0x98`/`0x99` are `id3_tag_flag` and
`flag`; `0x9C`/`0xA0` are `cluster_no`/`dir_entry`; from `0xA8` onward is a single 73-byte
`dir_layer_info` member (`pdir_layer_t`).

**`dir_layer_info` layout (`0xA8` onward):**

- `0xA8` u16 — constant `0x0004`.
- `0xAA` u16 — directory-depth bitmask `((1<<depth)-1) << 8`: `0x0700` for depth 3, `0x0F00`
  for depth 4, `0` for a root-level file.
- `0xAC` onward — top-down chain of `(dirent_offset, first_cluster)` u32-LE pairs, one per
  ancestor directory from the content root (`Music/`) down to the file's immediate parent,
  followed by one **leaf cursor pair** `(F + 32·audioOrd, 0)`, where `F` is the file's own
  `dir_entry` (`0xA0`) and `audioOrd` is the file's 1-based position among the *audio* files in
  its directory ordered by dirent offset. Pair 0 is at `0xAC`/`0xB0`, pair 1 at `0xB4`/`0xB8`,
  the rest run consecutively from `0xBC`; remaining pair slots are zero.
- `0xF0` u16 — depth: number of ancestor-directory pairs (`len(chain) − 1`). A writer MUST set
  this; `0` crashes playback.

A generator must reproduce this chain to make a hand-built record play; getting it wrong crashes
playback to the main menu while leaving browse and folder-mode playback working (browse does not
walk this structure). For the leaf pair, some firmware-built records carry a stale cluster
residue from index-build traversal; writers should always write cluster `0` (the value used by
~91% of firmware records and confirmed to play). Bytes `0xF2`–`0xFF` are uninitialized garbage in
device files; write zeros.

**The `prev`/`next` chain is a real doubly-linked list.** Records 0…1286 link in slot order;
record 0 has `prev == 0xFFFF`; record 1286 has `next == 1287`.

---

## 6. The index zone 🟢

Begins at page `ceil((512 + 256 × record_count) / 512)` — immediately after the last record,
rounded up to a 512-byte page. For `MUSIC.LIB` that is page **645**, matching the `ALLSONG` `v6`
value. A page is 512 bytes; page *p* starts at byte `p × 512`.

### 6.1 Song arrays (`v6..v8`) 🟢

`v6..v8` are not uniformly sort arrays: `v6` and `v7` are `u16[record_count]` permutations, while
`v8` is a per-record node reverse-lookup.

**`v6` and `v7`:** verified byte-exact as permutations of `0..record_count-1` for all 11
populated pointers in `MUSIC.LIB`. Each occupies `ceil(record_count × 2 / 512)` pages (6 pages
for 1287 songs, matching pointer gaps 645→651, 660→666→672, 697→703→709, 737→743→749).

- **`v6` is structural:** every node in a category's node table(s) indexes into `v6`
  (`file_index`/`file_total`, §6.2). Within a group whose members all have real track numbers
  (M4A only in this corpus), `ALBUM.v6`/`ARTIST.v6` order is exactly ascending track number;
  `ALLSONG.v6` keeps each disc contiguous rather than interleaving. The general within-group
  sort order for non-(fully-track-numbered) groups is unresolved (§10.3).
- **`v7` is the inverse permutation of `v6`:** `v7[v6[i]] == i`. The descriptor field is
  `sort_index_offset`. The firmware lists a node's songs as
  **`song[i] = v6[ v7[file_index] + i ] & 0x1FFF`**, where `NodeEntry.file_index` is the record
  index at the start of the node's `v6` group (`v6[start]`), used both as the node's display
  record (`record[file_index]`) and, through `v7`, to recover the start offset
  (`v7[file_index] == start`). `bs_get_file_index_byno` skips `0xFFFF` (`PLIST_INVALID_INDEX`)
  entries and masks with `0x1FFF` (low 13 bits = record index; top 3 bits reserved).
- **Node membership is not determined simply by exact tag strings.** Device-generated files have
  a confirmed bucketing bug: albums/artists/genres sharing short name prefixes can merge (e.g.
  10 albums with 135 songs collapsed into one bucket). The exact hash is unknown and absent from
  the SDK; writers can bypass it by building a clean index grouped on exact decoded strings
  (`lib.File.Reindex`).
- **`v8` is a per-record reverse-lookup, not a permutation:** populated for `ALBUM`, `ARTIST`,
  `GENRE` (unpopulated for `ALLSONG`). Each is `u16[record_count]`, every slot filled (no
  `0xFFFF`), values bounded by that category's level-1 node count and covering every node
  (`ALBUM`: max 72 of 73; `ARTIST`: max 323 of 324; `GENRE`: max 335 of 336). `v8[record]` gives
  the level-1 browse node for that record, allowing "now playing → its album/artist-album" jumps
  without a tree walk.

Current source categories:

| category | v6 | v7 | v8 |
|---|---|---|---|
| ALLSONG | song order (shared, no tree) | inverse of v6 (record → position) | unpopulated |
| ALBUM | tree-indexed song order | inverse of v6 (record → position) | record → album-node reverse map |
| ARTIST | tree-indexed song order | inverse of v6 (record → position) | record → artist-album-node reverse map |
| GENRE | tree-indexed song order | inverse of v6 (record → position) | record → genre-artist-album-node reverse map |

### 6.2 Node tables (`v3..v5`)

Entries are **16 bytes each**, rounded up to whole 512-byte pages. Verified page arithmetic:

| table | count | bytes | pages | pointer gap |
|---|---|---|---|---|
| ALBUM level 1 | 73 | 1168 | 3 | 657→660 ✓ |
| ARTIST level 2 | 254 | 4064 | 8 | 678→686 ✓ |
| ARTIST level 1 | 324 | 5184 | 11 | 686→697 ✓ |
| GENRE level 3 | 22 | 352 | 1 | 715→716 ✓ |
| GENRE level 2 | 312 | 4992 | 10 | 716→726 ✓ |
| GENRE level 1 | 336 | 5376 | 11 | 726→737 ✓ |

Node layout:

```
+0x0  u8   flag, always 0x01
+0x1  u8   level: 3 = genre, 2 = artist, 1 = album
+0x2  u16  son_num — number of child nodes (0 at album/leaf level)
+0x4  u16  file_total — songs under this node
+0x6  u16  file_index — representative record index v6[start], also the node's display record
+0x8  u16  son_offset — first child in the next level's table
+0xA  u16  parent — index in the parent-level table (0xFFFF at top level)
+0xC  u16  prev sibling (0xFFFF at head)
+0xE  u16  next sibling (0xFFFF at tail)
```

Field names/semantics come from SDK `typedef plist_tree_t` (§12). The `level` field descends
within a category: `ARTIST`'s first table is level 2 and its second level 1; `GENRE` runs
3 → 2 → 1; level-1 nodes are always albums.

Traversal: a parent's children are exactly `son_offset` through `son_offset + son_num − 1`,
following the `next` chain (children are stored contiguously in table order). `parent` indexes
the parent-level table. Validated against the corpus: every one of the 324 ARTIST level-1 album
nodes has a `parent` correctly indexing its level-2 artist node; `v8` grouping is an equivalent
cross-check.

---

## 7. Validation and checksums 🟡

No checksum, CRC, or per-record validation field has been identified. Every byte of the header,
category table, record, and index zone has either a confirmed meaning or a confirmed-constant
value, leaving no obvious place for a checksum. Current conclusion: **the format is
unvalidated** and the firmware trusts what it reads — consistent with §2.1 and the playback
crash mode in §5.2. A direct firmware validation test remains open.

### 7.1 Fake-capacity filesystem hang hypothesis 🟡

The reference card's exFAT volume declares ~380 MB more capacity than the physical media
(479,744 claimed clusters vs. 476,848 real; see §0 and `testdata/card-geometry.txt`). A cheap
firmware exFAT driver that trusts these fields without checking the SD controller could misbehave
once data approaches the phantom tail. This is **not** observed on the reference card (~27% of
true capacity used) and remains an unconfirmed risk for other cards filled near capacity; see
[`docs/spec-history.md`](docs/spec-history.md) for the full hypothesis and repair procedure.

---

## 8. `M3U.LIB` and `USERPL*.PL`

- `M3U.LIB` indexes `.m3u` files present on the card: single `ALLFILE` category, 12 records
  matching the 12 `.m3u` files in the reference corpus.
- `USERPL*.PL` are the device's "Playlist 1/2/3." Magic is the filename. Empty sample shown:
  `record_count = 0`, `0x0A = 0`, no category table, all 102 slots clean `00`. No populated
  sample is in the corpus; an on-device playlist should be captured to settle playlist-record
  semantics.

---

## 9. Writer workflow constraints

Two writer operations are relevant:

- **(b) In-place encoding optimization:** rewrite fields stored as UTF-16 to Latin-1 when lossless
  and non-truncating, preserving every other byte (record ordering and index untouched).
- **(a) Offline generation:** build records and a complete `MUSIC.LIB` (with a clean index)
  from the card contents with no on-device reindex.

Because of §2.2, generation needs raw exFAT directory coordinates. The safe design never writes
raw blocks:

1. Copy content onto the mounted filesystem normally.
2. Unmount/flush.
3. Open the block device **read-only**, parse the exFAT directory tree, and collect
   `(path, cluster, dirent_offset)` for every audio file.
4. Build the LIB file(s) in memory.
5. Remount and write the LIB through the filesystem.

Step 3 needs an exFAT reader handling the boot sector/BPB, Allocation Bitmap, `NoFatChain`
contiguous runs, and File + Stream Extension + Name entry sets. It does not need the up-case table
unless matching filenames by hash. See README for the reference implementation (`exfat/`, `gen/`,
`lib/`, `cmd/wmp3gen`, `cmd/wolfgangmp3-sync-lib`).

---

## 10. Remaining open questions

Unresolved items retain their historical numbering. Resolved questions and investigation notes
are in [`docs/spec-history.md`](docs/spec-history.md).

### 10.3 Exact `v6` within-group ordering 🟡

`v7` is resolved as the inverse of `v6` (§6.1). `v6` ordering is partially understood: within
groups where all members have track numbers (M4A), order is ascending track number; general
group/within-group ordering remains unidentified (see `docs/sort-keys.md`). Not required for
generation — a clean index can choose its own deterministic order.

### 10.5 `0x20000` header/record copy 🔴

Whether the duplicate at `0x20000` is ever deliberately written, and whether the firmware reads
it, is unconfirmed; it did not reproduce in the current corpus (§3.5).

### 10.6 Behaviour above 6000 records 🔴

`MUSIC.LIB` has 5998 usable slots minus index-zone pages (true capacity depends on index-zone
size); behavior beyond that is untested.

### 10.7 `record_count` trust / re-derivation 🔴

Whether the firmware trusts header `record_count` or re-derives it (and whether a shrinking
library must zero vacated slots) is untested.

### 10.8 `PICTURE.LIB` location semantics 🟡

`PICTURE.LIB` indexes files inside `Music/` (94 of 95 entries are album art). Whether the device
cares about their location is untested.

### 10.9 FAT32 support 🔴

The reference card is exFAT; whether the firmware accepts FAT32 at all is untested. FAT32
dirent semantics would require a second reader backend.

### 10.11 Exact ALBUM/ARTIST/GENRE bucketing hash 🟡

The device's index builder merges groups sharing short name prefixes (§6.1); the exact function
is unknown and not present in the SDK. A clean index built from exact decoded strings sidesteps
it.

### 10.12 Title display-width boundary 🟡

The exact on-screen Title width limit is observed around 23–25 characters (§4.1.1); the exact
boundary has not been pinned down with test vectors.

---

## 11. Revision history and errata

Version history, v1 errata, superseded theories, and experimental notes are kept separately in
[`docs/spec-history.md`](docs/spec-history.md).

---

## 12. Vendor SDK cross-validation (Actions US212A / ATJ2127)

The device belongs to the Actions Semiconductor US212A/ATJ2127 platform. A leaked vendor SDK
([`Suber/PD196_ATJ2127`](https://github.com/Suber/PD196_ATJ2127)) contains matching read/browse
structs and code in source plus unstripped MIPS16e objects with DWARF debug info.

Confirmed directly from vendor code/typedefs:

- `eh_module_sub.c` writes `55 AA` at `0x1FE` (§3.3), copies the 8-byte filename magic (§3.1),
  and emits `FF FE` + UTF-16LE in `mbyte_to_wchar` (§4).
- `plist_head_t` confirms `file_info_offset` at `0x0A` (§3.1).
- `plist_f_info_t` confirms `cluster_no`@`0x9C`, `dir_entry`@`0xA0` (§2.2), `Genre` as 28 bytes
  plus separate `track_string` at `0x8C` (§5), and trailer field names/`dir_layer_info` identity
  (§5.2).
- `plist_tree_t` confirms node field names/semantics (`son_num`, `parent`, `file_total`,
  `file_index`, `son_offset`, `level`) and exact parent/child traversal (§6.2).
- Disassembly of the read/browse path (`bs_get_object_index`, `bs_get_file_index_byno`) confirms
  the `v7` inverse-permutation lookup, `0xFFFF` skipping, and `0x1FFF` masking (§6.1), and shows
  that the read path does **no re-hashing** — it renders the stored grouping as-is.
- The SDK contains **no index builder**: exhaustive search found only read/browse, folder
  scanning, and MTP code. The device bucketing bug is therefore not statically recoverable from
  the SDK. The only hash in the SDK (`makeHash`, base-37 Horner over 73 bytes mod 2039, in the
  MTP library) is unrelated to browsing.

Writer consequence: because the device trusts the stored grouping, a clean index built on exact
decoded strings is authoritative and does not need to reproduce the firmware's bucketing hash.
