# WOLFANG/CocoBear-family MP3 Player — Index File Format Specification

**Version 2** (2026-07-08). Supersedes v1, which contained several load-bearing errors — see §11.

**Status: reverse-engineered from samples, NOT vendor-documented.**

**Applies to:** `MUSIC.LIB`, `M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`, `VIDEO.LIB`, `AUDIBLE.LIB`, `USERPL*.PL` on the microSD card of WMP01-class devices (also sold as CocoBear, Yoton, and other rebrands — believed to share one OEM firmware). Device reports as `D-Wave 2GB MP4 Player / AK1025 MP3/MP4 Player` over USB.

Derived from a complete capture of all 10 index files off one physical device (64 GB card, 1772 indexed tracks), archived at `testdata/device-2026-07-08/`. **Nothing here is vendor-confirmed.**

**The reference card is formatted exFAT**, MBR partition type `0x07`, single partition starting at LBA 32768 (58.6 GiB). Whether the firmware also accepts FAT32 is untested — see §10.9. Everything in §2.2 and §5.2 is stated in exFAT terms.

**Card capacity note (2026-07-08, T0.1):** `f3probe` confirms the physical card is genuine — usable size matches announced size, 58.24 GB, no fake-capacity flash. However the exFAT filesystem's own `VolumeLength` field claims 122,847,232 sectors (62.9 GB), about 380 MB more than physically exists past the partition start. The kernel truncates `/dev/sda1` to the real size at partition-scan time, logging `p1 size ... extends beyond EOD, truncated`. Likely cause: the OEM formatting tool assumed a fixed nominal capacity for "64 GB"-class cards rather than querying true usable capacity. **Verified harmless**: the exFAT allocation bitmap shows the highest cluster ever allocated on the card is 131,216, against a true physical capacity of 476,848 clusters — all real data sits at ~27% of true capacity, nowhere near the missing tail. `testdata/card.img` (captured via plain `dd`, which naturally stops where the kernel truncates) is a **complete** capture of every real file on the card despite being shorter than the filesystem's own declared `VolumeLength`. See `testdata/card-geometry.txt` for the full numbers. **T4.1's implementation must treat true `ClusterCount` as 476,848, not the BPB's stated 479,744** — a `(cluster, offset)` pair referencing anything at or above 476,848 points at media that doesn't physically exist and should be surfaced as an error, not silently resolved.

---

## 1. Confidence key

- 🟢 **Confirmed** — verified against the full 1772-record corpus or across all 10 files; predictions check out exactly.
- 🟡 **Probable** — consistent with all evidence, but derived from a narrow slice.
- 🔴 **Speculative** — a working guess; needs a dedicated test.

---

## 2. The two facts that shape everything

Read these before anything else. They determine what a writer can and cannot do.

### 2.1 The firmware trusts an existing LIB file 🟢

Confirmed by the device owner: **deleting a `.LIB` file causes the firmware to regenerate it; leaving it in place causes the firmware to use it as-is**, even when audio files have been added or removed. The device does not re-scan on its own.

**Therefore a hand-generated LIB is authoritative.** The generator is not a convenience — it is the entire product. You can index whatever you want, in whatever order you want, with whatever titles you want, and the device will believe you.

### 2.2 A record contains no path. It contains exFAT coordinates. 🟢

A `MUSIC.LIB` record stores Title, Artist, Album, Genre, a format tag — and **no filename and no path**. The firmware locates the audio data by jumping straight to an exFAT **directory cluster + byte offset of the file's directory entry set**.

Evidence:
- Offsets `0x9C` (u32 cluster) and `0xA0` (u32 offset) yield 122 distinct cluster values against 108 mp3-bearing directories on the card.
- All 1772 `0xA0` values are multiples of 32 (the exFAT directory-entry size) and are unique within each cluster group.
- The observed steps between consecutive offsets in a directory — 96, 128, 160, 320 — match exFAT's entry-set arithmetic exactly. An exFAT file occupies `2 + ceil(name_len / 15)` entries of 32 bytes: one File entry, one Stream Extension entry, then Name entries at 15 UTF-16 code units each. `03 Candy Everybody Wants.mp3` is 28 characters → `2 + 2 = 4` entries → **128 bytes**, which is precisely the step between records 3 and 4.
- The three root-level test files all report cluster **4**. This is the textbook exFAT layout: cluster 2 is the Allocation Bitmap, cluster 3 the Up-case Table, cluster 4 the Root Directory. `Music/` is cluster 5, the next allocation.

That last point is the strongest confirmation available that `0x9C` is a raw cluster number rather than a derived index — the value 4 is a specific, predictable consequence of exFAT's reserved-cluster convention, and it is not what FAT32 would produce.

**Consequences, all of them serious:**

1. **A generator cannot work from the mounted filesystem alone.** It must read the raw exFAT structures to learn where each file's directory entry set physically lives. The mount API does not expose this.
2. **Any operation that rewrites directory entries silently invalidates the whole index.** Entry sets are contiguous runs whose length depends on filename length, so renaming one file to a shorter name shifts every subsequent entry in that directory. Deletions, `fsck.exfat` repairs, defragmentation, and host OS metadata writes (`.DS_Store`, `System Volume Information`) all qualify.
3. 🟡 **This is a strong candidate explanation for the reported device hangs.** A stale record points the firmware at an offset that now holds a different file, a deleted entry, or the middle of a Name-entry run. There is no validation field to catch it (§7). A dangling pointer into an arbitrary cluster is exactly the shape of bug that hangs a small embedded player.

   The card in the current capture already shows five corrupted root directory entries (`ls` fails on `tracked_by_h33t_com.BMK`, `Info.BMK`, and three others). See task **T0.3**.

---

## 3. Container format (shared by all `.LIB` / `.PL` files) 🟢

All ten observed files share one schema. Build one generic container reader and specialize per file type.

### 3.1 File header (`0x00`–`0x0F`)

```
0x00  8 bytes    ASCII magic, NUL-padded. Content type ("MUSIC\0\0\0", "M3U\0\0\0\0\0",
                 "PICTURE\0", "EBOOK\0\0\0", "VIDEO\0\0\0", "AUDIBLE\0") or, for playlists,
                 the filename itself ("USERPL1\0").
0x08  u16 LE     record_count — number of live records. 🟢
0x0A  u16 LE     always 1 for populated .LIB; 0 for USERPL*.PL. 🟡 (format version?)
0x0C  u16 LE     always 0
0x0E  u16 LE     always 0
```

`record_count` was verified against the physical card for every file:

| File | `record_count` | Reality on card |
|---|---|---|
| MUSIC.LIB | 1772 | 1611 mp3 + 125 m4a + 36 flac = **1772** ✓ |
| PICTURE.LIB | 168 | 167 jpg in `Music/` + `TEST.jpg` = **168** ✓ |
| EBOOK.LIB | 5 | 5 txt ✓ |
| M3U.LIB | 4 | 4 m3u ✓ |
| VIDEO.LIB | 0 | none ✓ |
| AUDIBLE.LIB | 0 | none ✓ |

Note that `MUSIC.LIB` indexes **mp3, m4a and flac**, distinguished only by the per-record format tag (§5.1).

### 3.2 Category descriptor table (`0x10`, 28-byte entries) 🟢

> **v1 got this wrong** in two independent ways, both caught by the Go reader's byte-exact round-trip test (T1.5), not by inspection.

**Error 1 — the name field is 8 bytes, not 16.** The v1 assumption swallowed the first four `uint16`s of every entry, which is why §6 of v1 described the numbers as inexplicable "ID chaining across categories."

```
+0   8 bytes    ASCII category name, NUL-padded
+8   10 × u16   see below
```

**Error 2 — this is a fixed-position table, not a packed list that ends at the first zero name.** The region from `0x10` to `0x200` (the record table start) holds exactly **17 slots** of 28 bytes (`17 × 28 = 476`; the remaining 20 bytes are zero-padding up to the `55 AA` marker at `0x1FE`, §3.3 — verified identical across all 10 corpus files). Each of the 17 positions is either populated (nonzero name) or empty (all-zero name and values), and **empty slots can appear between populated ones.**

Proof: `AUDIBLE.LIB` has `BOOK` at slot 0, an **all-zero empty slot at slot 1**, then `AUTHOR` at slot 2. A parser that stops scanning at the first zero-name slot silently drops `AUTHOR`. A parser must read all 17 fixed positions and skip empty ones, never stop early.

🔴 The slot *index* a category occupies looks like it may be a fixed per-index meaning shared across file types (`MUSIC.LIB` populates slots 0–3 with ALLSONG/ALBUM/ARTIST/GENRE contiguously; `AUDIBLE.LIB` populates slots 0 and 2, leaving 1 empty) — as if slot 1 has a reserved meaning that doesn't apply to audiobooks. Unconfirmed; only one file in the corpus shows a gap.

Actual values from `MUSIC.LIB` (slots 0–3; slots 4–16 are empty in every corpus file):

| name | v0 | v1 | v2 | v3 | v4 | v5 | v6 | v7 | v8 | v9 |
|---|---|---|---|---|---|---|---|---|---|---|
| ALLSONG | 0 | 0 | 0 | 0 | 0 | 0 | 887 | 894 | 0 | 0 |
| ALBUM | 85 | 0 | 0 | 901 | 0 | 0 | 904 | 911 | 918 | 0 |
| ARTIST | 294 | 405 | 0 | 925 | 935 | 0 | 948 | 955 | 962 | 0 |
| GENRE | 29 | 418 | 455 | 969 | 970 | 984 | 999 | 1006 | 1013 | 0 |

Read as three parallel triples plus a spare:

- **`v0..v2` = entry counts** for up to three levels of browse hierarchy.
- **`v3..v5` = 512-byte page offsets** to the corresponding node tables (§6.2).
- **`v6..v8` = 512-byte page offsets** to song sort arrays (§6.1).
- `v9` unused.

The number of populated levels *is* the browse depth the device offers:

| category | levels | meaning |
|---|---|---|
| ALLSONG | 0 tables, 2 sort arrays | flat song list |
| ALBUM | 1 table (85 albums) | album → songs |
| ARTIST | 2 tables (294 artists, 405 artist-albums) | artist → album → songs |
| GENRE | 3 tables (29 genres, 418 genre-artists, 455 genre-artist-albums) | genre → artist → album → songs |

`M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`, `VIDEO.LIB` have a single `ALLFILE` category (`AUDIBLE.LIB` calls it `BOOK`) with only `v6`/`v7` populated. `USERPL*.PL` has no category table at all.

### 3.3 `55 AA` at `0x1FE` 🟢

Present in **all ten files**, without exception.

> **v1 got this wrong** — §2.3 of v1 declared it "not a format marker, do not use for validation." The disproof it cites almost certainly examined offset `0x1FE` *within 256-byte record slots*, not the header page. Treat `55 AA` at file offset `0x1FE` as a valid sanity check. It is also why `file(1)` calls these "DOS/MBR boot sector."

### 3.4 Record table (`0x200`) 🟢

Fixed 256-byte slots. **Only slots `0 .. record_count-1` are live records.** Everything after is either the index zone (§6) or leftover flash content.

| File | Size | Total slots | Live | Index zone |
|---|---|---|---|---|
| MUSIC.LIB | 1,536,000 | 5998 | 1772 | pages 887–1019 |
| M3U.LIB | 1,485,312 | 5800 | 4 | pages 3–4 |
| PICTURE.LIB | 384,000 | 1498 | 168 | pages 85–86 |
| EBOOK.LIB | 384,000 | 1498 | 5 | pages 4–5 |
| USERPL*.PL | 26,624 | 102 | 0 | — |

> **v1 got this wrong** too. v1 reported "2016 real records, index zone at slot ~2282." Those extra 244 `FF FE`-prefixed slots are **stale records from a previous, larger library** that the firmware never zeroed. A parser must trust `record_count`, not scan for the `FF FE` prefix.

Unused slots are not zeroed and contain high-entropy garbage from prior flash contents (Shannon entropy ~7.1–7.3/8). A freshly-created `USERPL*.PL` is clean `00`.

### 3.5 The `0x20000` header copy 🟡

`M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`, `VIDEO.LIB` and `AUDIBLE.LIB` each contain a **byte-identical duplicate of their 512-byte header page at file offset `0x20000`** (128 KiB), followed by a duplicate of their record region.

`MUSIC.LIB` does not — with 1772 records its record region extends to byte 454,144, straight through `0x20000`.

🔴 Best explanation: the firmware writes a backup copy at a fixed 128 KiB offset, and **any library exceeding 510 records destroys its own backup.** Whether the firmware ever reads the backup is unknown. See **T3.3**.

---

## 4. String encoding 🟢

Each text field is independently either:

- **UTF-16LE with an `FF FE` BOM**, NUL-terminated, NUL-padded; or
- **plain single-byte ASCII/Latin-1**, NUL-terminated, NUL-padded.

The encoding is copied verbatim from the source tag and is not normalized. Firmware-generated fallbacks (`Unknown Artist`, `Unknown Album`, `Unknown Genre`) are always Latin-1. In the captured corpus the Title field is UTF-16 in **all 1772** records, while Artist/Album/Genre vary.

A writer has free choice of encoding per field. **Latin-1 roughly doubles the usable character budget**, which is the entire basis of the encoding-optimization feature (§9).

### 4.1 Per-field limits 🟡

| Field | Offset | Bytes | Max chars (UTF-16) | Max chars (Latin-1) |
|---|---|---|---|---|
| Title | 0x00 | 56 | 26 🟢 | ~55 🔴 |
| Artist | 0x38 | 28 | ~12 🟡 | ~27 🔴 |
| Album | 0x54 | 28 | ~12 🟡 | ~27 🔴 |
| Genre | 0x70 | 36 | ~16 predicted, 12 observed 🔴 | ~35 🔴 |

Truncation is silent. The Genre discrepancy is unresolved — it may be display-layer truncation stacked on storage truncation. See **T2.2** for the systematic boundary test; §4.1.1 below already gives one confirmed real-world data point for Title.

### 4.1.1 Storage truncation and display truncation are confirmed separate 🟢

Live on-device test, 2026-07-08, after running the T2.1 re-encoder (§9) and writing the result back to the card. Three real library records, all titling the same song:

| stored title | chars stored | hit the 56-byte ceiling? | shown on device |
|---|---|---|---|
| `01 - 10cc - I'm Not In Love` | 26 (storage-truncated — the untruncated ID3 tag is 27 chars, one over budget) | **yes**, exactly (`2 BOM + 26×2 + 2 NUL = 56`) | `01 - 10cc - I'm Not In L` |
| `01-06- Im Not In Love.mp3` | 25, stored in full | no — 31 bytes of headroom left in the 56-byte field | `01-06- Im Not In Love.mp` (24 chars — **cut despite being fully stored**) |
| `06 I'm Not In Love.mp3` | 22, stored in full | no | shown in full |

The middle row proves the two truncation layers are independent: T2.1 re-encoded that title to Latin-1 and it is verifiably 100% present in the file (`0x00`–`0x18` of the record, confirmed by direct byte inspection), yet the device still displays only 24 of its 25 characters. **The device has its own screen-width limit for Title, separate from and shorter than the 26-character storage limit**, somewhere in the 23–25 character range (24 chars showed fully elsewhere in the library; 25 got cut by one). No amount of storage-layer optimization — re-encoding, or even a from-scratch generator — can raise what's visible past this ceiling. It is a firmware/UI constraint, out of reach of this library entirely.

Practical consequence for the writer (§9): T2.1's win is real but bounded — it recovers storage headroom, and for any title under roughly ~24 characters the full string will actually render. Longer titles remain screen-truncated no matter how they're encoded. Only a title *already at or past the 26-char storage ceiling* (like the `10cc` example's first row) sees no benefit at all from re-encoding, since those extra characters were already lost before the tool ever ran.

This same on-device test is the first real confirmation that a hand-modified `MUSIC.LIB` (structure-preserving, only text bytes changed) plays back correctly — records, index zone, and browse behavior all appear unaffected by the encoding change, consistent with §2.1's "firmware trusts the file" claim holding under something closer to a real write than the read-only analysis so far.

**Follow-up playback pass, same session, confirms this further:**

- Playback verified across all three format tags (§5.1): `Los Del Río – Macarena` (MP3), `The Black Eyed Peas – Hands Up` (M4A), `Curtis Mayfield` (FLAC). All play correctly.
- `Los Del Río`'s re-encoded Artist field contains a genuinely non-ASCII Latin-1 character (`í`, U+00ED) and both plays and displays correctly — the strongest single confirmation that the re-encoder's byte-level Latin-1 handling (not just plain-ASCII fields) is sound on real hardware, not just in the round-trip test.
- Artist → Album → song browse verified via two independent paths: `Hugh Laurie` (records 1759–1771, the tail end of the 1772-record `Prev`/`Next` chain — the edge case most likely to break if the chain were disturbed) and `The Black Eyed Peas`. Both resolve to the correct album and track list with no missing, duplicate, or misordered entries, despite ~600 of the library's Artist fields and ~601 Album fields having changed encoding (§9). This confirms the ARTIST node table (§6.2) and its `v6`/`v8` arrays (§6.1) are unaffected by an in-place text re-encode — expected, since T2.1 only rewrites `TextField.Raw`/`Encoding`, never touches record ordering or trailer/index bytes, but this is the first time that guarantee has been checked against the real device rather than only the T1.5 byte-diff test.

---

## 5. Record layout (256 bytes) 🟢

Identical across `MUSIC.LIB`, `M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`.

```
0x00  56 bytes  Title
0x38  28 bytes  Artist    (empty for non-music types)
0x54  28 bytes  Album
0x70  36 bytes  Genre
0x94   4 bytes  Format tag, ASCII
0x98 104 bytes  Trailer — see §5.2
```

### 5.0a Title is the filename, not the tag's title field 🟢

Confirmed 2026-07-08 by independently re-reading the source file's real ID3v2/MP4/Vorbis tags (via `ffprobe`, cross-checked against the project's own new `tags` package) and comparing to what `MUSIC.LIB` actually stores. The device's firmware does **not** use the tag container's title field (`TIT2` for ID3v2, `©nam` for MP4, `TITLE` for Vorbis) to populate the record's Title. It stores **the filename instead**, truncated per §4.1.

Example, byte-verified: `10,000 Maniacs/MTV Unplugged [Live]/03 Candy Everybody Wants.mp3` has `TIT2 = "Candy Everybody Wants"` (`ffprobe` confirms this exactly — no track number, no extension). The stored Title in `MUSIC.LIB` record 3 is `"03 Candy Everybody Wants.mp3"` (truncated to 26 UTF-16 chars, §2.7) — the filename, not the tag. Verified consistent across a 15-file sample spanning MP3/M4A/FLAC.

**This is the single most important correction for the generator (T4.3):** it must synthesize Title from each file's filename, never from the source tag's title field. Building Title from the ID3/MP4/Vorbis title tag instead would produce records the firmware's own indexer would never have produced, and (per the general caution in §7) an unverified deviation like that is exactly the kind of thing that should be tested on a spare card before trusting on a primary library.

Corollary: because the firmware reads the *filename* for Title, a generator that controls filenames controls what's displayed — this is directly useful for goal (a)'s arbitrary-hierarchy ambition (§9), since a generated file's on-disk name becomes the on-device Title with no further tag manipulation needed.

### 5.0b Track number: only ID3v1 and MP4 `trkn` make it into the LIB — ID3v2 `TRCK` is dropped 🟢

Confirmed the same way, same session. Of 7 sampled real MP3s with a populated ID3v2 `TRCK` frame, **all 7** show `TrackNumber = 0xFFFF` (absent) in their `MUSIC.LIB` record — independently verified for record 3 (`ffprobe` shows `track=3`; the record's trailer `TrackNumber` field at `0x9A` reads `0xFFFF`). By contrast, all 125 M4A records (`trkn` atom) have a populated `TrackNumber`, and at least one legacy ID3v1(.1)-only MP3 album (no ID3v2 header at all, just the 128-byte trailer) also has track numbers preserved.

This resolves the "1626 of 1772 have no track number" observation in §5.2: `1772 − 125 (M4A) − 21 (the one ID3v1-only album) = 1626`, matching exactly. **The firmware's MP3 indexer appears to ignore `TRCK` entirely**, reading track numbers only from ID3v1(.1)'s legacy trailer format and from MP4's binary `trkn` atom — never from modern ID3v2 frames. Unconfirmed whether this generalizes beyond the sampled files, but the pattern was exact and exceptionless across the sample.

### 5.1 Format tag 🟢

`"MP3\0"` (1611), `"M4A\0"` (125), `"FLA\0"` (36) in `MUSIC.LIB`; `"M3U\0"` in `M3U.LIB`. Note FLAC is truncated to three characters.

### 5.2 Trailer

| Offset | Type | Meaning | Conf |
|---|---|---|---|
| `0x98` | u16 | `0x0101`, constant across all 1772 records | 🔴 |
| `0x9A` | u16 | **Track number**; `0xFFFF` when the source tag has none (1626 of 1772) | 🟢 |
| `0x9C` | u32 | **Cluster of the directory holding this file's dirent** | 🟢 |
| `0xA0` | u32 | **Byte offset of the dirent within that directory** | 🟢 |
| `0xA4` | u16 | `prev` record index; `0xFFFF` at head | 🟢 |
| `0xA6` | u16 | `next` record index; equals `record_count` at tail | 🟢 |
| `0xA8` | u16 | `0x0004`, constant | 🔴 |
| `0xAA` | u16 | `0x0F00` (1288) / `0x0700` (481) / `0` (3 root files) | 🔴 |
| `0xAC` | u32 | `96` for all 1769 subdirectory files | 🟡 |
| `0xB0` | u32 | `5` for all 1769 subdirectory files | 🟡 |
| `0xB4` | u32 | per-directory constant | 🟡 |
| `0xB8` | u32 | per-directory constant | 🟡 |
| `0xBC`… | u32 | per-directory constant, then zeros | 🔴 |
| `0xE8`–`0xFF` | — | garbage / uninitialized | 🟢 |

**The `prev`/`next` chain is a real doubly-linked list.** Records 0…1771 link in slot order; record 0 has `prev == 0xFFFF`; record 1771 has `next == 1772`.

**`0xAC` onward is a path chain.** 🟡 The evidence:

- `0xB0 == 5` for every one of the 1769 files under `Music/`, and `0xAC == 96`. Cluster 5 is `Music/`; offset 96 is `Music/`'s own dirent offset within the root directory.
- `0xB4` is the dirent offset of the *artist* folder within `Music/` — `0` for `10,000 Maniacs` (alphabetically first), `384` for `OneRepublic`.
- `0xB8` is the artist folder's own cluster.
- The 98 records where `0x9C == 0xB8` are **exactly** the 98 audio files that sit directly in `Music/<artist>/` with no album subfolder.

So the trailer appears to encode `(dirent_offset, cluster)` pairs for each path component from the root down, with the file's own coordinates hoisted to `0x9C`/`0xA0`. Note that `0xB0 == 5` is consistent with `Music/` being the first allocation after exFAT's reserved clusters 2–4 (§2.2). The exact pair ordering past `0xB8` is not yet pinned down; **T4.1** will settle it, because regenerating these fields byte-exactly from a card image is a pass/fail test against 1772 known-good answers.

`0xAA` correlates with format but not cleanly (all m4a and flac are `0x0F00`; mp3 splits 1127/481). 🔴 Unknown.

---

## 6. The index zone 🟢

Begins at page `ceil((512 + 256 × record_count) / 512)` — i.e. immediately after the last record, rounded up to a 512-byte page. For `MUSIC.LIB` that is page **887**, exactly the `ALLSONG` `v6` value. A page is 512 bytes; page *p* starts at byte `p × 512`.

### 6.1 Song arrays (`v6..v8`) 🟢

> **Corrected by T1.4b analysis** (`docs/sort-keys.md`) — `v6..v8` are **not uniformly sort-array pointers.** There are two distinct kinds, and which kind applies depends on position, not category:

**`v6` and `v7` are `u16[record_count]` permutations** — verified byte-exact as exact permutations of `0..record_count-1` for all 11 populated pointers in `MUSIC.LIB`. Each occupies `ceil(record_count × 2 / 512)` pages — 7 pages for 1772 songs, matching the gap between consecutive pointers (887→894, 904→911→918, 948→955→962, 999→1006→1013).

- **`v6` is confirmed structural**: every node in a category's node table(s) (§6.2) has `first_song`/`count` fields that index directly into `v6`, not `v7`. Verified byte-exact: `ALBUM` node 0 (`first_song=301, count=12`) — `ALBUM.v6[301:313]` decodes to exactly 12 records whose Album is `Best of Brit` (truncated `Best of British...`). `ALLSONG` has no node table of its own but its `v6` reuses the identical per-group song ordering as the other three categories' `v6` arrays (verified on a 25-song contiguous block). So all four `v6` arrays share one canonical per-group song ordering — `ALLSONG.v6` piggybacks on it without needing a tree behind it.
- **The sort key producing that canonical order is still unresolved** 🔴, for both the group order and the within-group order. Group order loosely tracks case-insensitive name ordering (~95% of adjacent pairs correct on `ALLSONG.v6`) but not exactly — plausibly because the stored Artist/Album/Genre fields are truncated (§4.1) and the true sort used the untruncated tag. Within-group order matches none of record index, exFAT `DirentOffset`/`DirCluster`, or any decodable tag field; it may be keyed on the source files' exFAT timestamps, which live outside the LIB record entirely and need a raw card image (T0.1) to test.
- **`v7` has no identified purpose.** Confirmed to be a valid, distinct permutation in every category, not referenced by any node table, not matching any tested sort key, not equal to any other array. Genuinely unresolved.
- **Node membership is not simply "same tag string."** ~60% of ALBUM's 85 nodes bundle more than one distinct Album string into a single node (e.g. one node with 60 songs spans four unrelated albums, confirmed to span four different exFAT clusters, so it isn't a directory artifact). Whatever the device's real bucketing rule is, it isn't decodable from the LIB fields alone.

**`v8`, where populated, is a different structure entirely: a per-record reverse-lookup, not a sort array.** Confirmed for `ALBUM.v8`, `ARTIST.v8`, `GENRE.v8` (all three hierarchical categories; `ALLSONG.v8` is unpopulated, `0` — consistent with ALLSONG being a flat category with no node table). Each is `u16[record_count]`, every slot filled (no `0xFFFF`), values bounded by that category's level-1 node count (max 84 of 85 ALBUM nodes, 404 of 405 ARTIST nodes, 454 of 455 GENRE nodes) — i.e. `v8[record_index]` gives the level-1 browse node that record belongs to, letting the firmware jump straight from "now playing this song" to "show me its album/artist-album/genre-artist-album" without a tree walk.

So the real inventory, corrected from the "2–3 sort arrays per category" in earlier drafts:

| category | v6 | v7 | v8 |
|---|---|---|---|
| ALLSONG | canonical song order (shared, no tree) | unresolved permutation | unpopulated |
| ALBUM | tree-indexed song order | unresolved permutation | record → album-node reverse map |
| ARTIST | tree-indexed song order | unresolved permutation | record → artist-album-node reverse map |
| GENRE | tree-indexed song order | unresolved permutation | record → genre-artist-album-node reverse map |

### 6.2 Node tables (`v3..v5`)

`v0..v2` entries of **16 bytes each**, rounded up to whole pages. Verified against the page arithmetic in every case:

| table | count | bytes | pages | pointer gap |
|---|---|---|---|---|
| ALBUM level 1 | 85 | 1360 | 3 | 901→904 ✓ |
| ARTIST level 2 | 294 | 4704 | 10 | 925→935 ✓ |
| ARTIST level 1 | 405 | 6480 | 13 | 935→948 ✓ |
| GENRE level 3 | 29 | 464 | 1 | 969→970 ✓ |
| GENRE level 2 | 418 | 6688 | 14 | 970→984 ✓ |
| GENRE level 1 | 455 | 7280 | 15 | 984→999 ✓ |

Node layout:

```
+0x0  u8   tag, always 0x01
+0x1  u8   level: 3 = genre, 2 = artist, 1 = album
+0x2  u16  parent node index (0xFFFF at top level)
+0x4  u16  count — number of children (or songs, at level 1)
+0x6  u16  first_song — index into the record table
+0x8  u16  first_child — index into the next level's table
+0xA  u16  0xFFFF
+0xC  u16  prev sibling (0xFFFF at head)
+0xE  u16  next sibling
```

Note the `level` field descends within a category: `ARTIST`'s first table is level 2 and its second is level 1; `GENRE` runs 3 → 2 → 1. Level-1 nodes are always albums. The sibling `prev`/`next` fields form the same doubly-linked-list idiom used by records.

---

## 7. Validation and checksums 🟡

No checksum, CRC, or magic-per-record field has been identified. Every byte of the header, category table, record, and index zone now has either a confirmed meaning or a confirmed-constant value, leaving nowhere obvious for a checksum to hide.

**Tentative conclusion: the format is unvalidated.** The firmware trusts what it reads, which is consistent with §2.1 and with §2.2's hang hypothesis. This is good news for a writer and bad news for a corrupted card. Confirm via **T3.2** before relying on it.

### 7.1 A second, independent hang hypothesis: fake-capacity-shaped filesystems on genuine media 🟡

Discovered 2026-07-08 while imaging the reference card for T0.1 (see `testdata/card-geometry.txt`). Distinct from §2.2's dirent-staleness hypothesis — this one is about the filesystem's own declared size, not about directory-entry coordinates going stale.

**The finding:** `f3probe` confirms the reference card's physical media is genuine — real capacity matches announced capacity, 58.24 GB, no counterfeit flash. But the exFAT filesystem written to it declares a `VolumeLength`/`ClusterCount` corresponding to **~380 MB more than the card physically has** (479,744 clusters claimed vs. 476,848 that actually exist past the partition start). The Linux kernel detects and truncates this automatically at partition-scan time (`p1 size ... extends beyond EOD, truncated`) — but a full desktop OS kernel doing careful capacity verification is not the same class of software as a cheap embedded MP3 player's storage stack. The likely origin: the OEM formatting tool assumed a fixed nominal size for "64 GB"-class cards (e.g. `2^36` bytes) rather than querying the card's true controller-reported capacity, and built the exFAT volume to that assumption regardless of what the specific card actually has.

**Why this could hang a device that a desktop OS would just handle gracefully:** if the player's own exFAT driver trusts the volume's self-declared capacity fields without independently cross-checking them against the SD controller, then once real data usage grows enough to need clusters in that nonexistent tail region, the firmware will attempt to address sectors that don't physically exist. How the SD controller responds to an out-of-range request is implementation-specific — silent wraparound onto real, unrelated data; a bus transaction that never completes; garbage read back where valid data was expected — and several of those failure modes would present externally as exactly the kind of freeze reported for this device family.

**Why this is a *latent* risk on the reference card, not a demonstrated cause of anything observed so far:** the exFAT allocation bitmap shows the highest cluster ever allocated on the card is 131,216 — about 27% of the real 476,848-cluster capacity. There is roughly 45 GB of real headroom before usage would approach the missing tail. This mechanism cannot explain any hang already experienced on this specific card in its current state. It remains a plausible explanation for **other users'** reports, particularly anyone who filled a "64 GB"-labeled card close to its nominal capacity — exactly the kind of usage pattern a dedicated music player invites. If field reports of freezing correlate with near-full cards specifically (as opposed to correlating with recent directory reorganization, which would point to §2.2 instead), that would be a strong discriminator between the two hypotheses.

**Fix, if ever needed:** shrink the MBR partition entry and the exFAT `VolumeLength`/`ClusterCount` fields to the true physical capacity, so no filesystem driver can ever be told more space exists than really does. exFAT has no mature in-place shrink tool (unlike e.g. `ntfsresize`), so the realistic procedure is destructive-but-safe: back up everything (already effectively done via `card.img` + the `Music/` tree), repartition and reformat to the corrected size, restore all files, delete the `.LIB` files so the firmware regenerates its own index (§2.1). Not undertaken on the reference card — not urgent given the current 27%-of-capacity usage, and a full reformat is not something to do casually on a primary library. See **T3.7**.

---

## 8. `M3U.LIB` and `USERPL*.PL`

- `M3U.LIB` indexes `.m3u` files present on the card. Single `ALLFILE` category, 4 records matching the 4 `.m3u` files. It carries the `0x20000` duplicate described in §3.5, which is what v1 described as "each record appearing twice, at slot 0–3 and again at slot 512–515."
- `USERPL*.PL` are the device's own "Playlist 1/2/3." Magic is the filename. `record_count = 0`, `0x0A = 0`, no category table, all 102 slots clean `00`. **No populated sample exists.** Creating one on-device is **T3.4**.

---

## 9. Library scope

Two goals, in order:

**(b) Encoding optimization** — first milestone. Detect fields stored as UTF-16 that would fit losslessly in Latin-1, and rewrite them in place to roughly double the visible character budget. Needs only the reader plus a narrow in-place field writer. No FAT32 access. No index-zone regeneration.

**(a) Offline generation** — the real goal. Given a set of files to place on the card, write both the content and a complete, correct `MUSIC.LIB` in one pass, with no on-device reindex. This unlocks arbitrary structure: podcasts, LLM-generated audio, tasks-to-listen-to, custom browse hierarchies that have nothing to do with real artists or albums.

Because §2.1 says the firmware trusts the file, the Artist/Album/Genre fields are just *labels on a tree we control*. `GENRE → ARTIST → ALBUM → songs` can equally be `Show → Season → Episode`, or `Priority → Project → Task`.

**The architectural constraint from §2.2:** the generator must know each file's exFAT dirent coordinates. The safe design is to never write raw blocks:

1. Copy content onto the mounted filesystem normally.
2. Unmount, flush.
3. Open the block device **read-only**, parse the exFAT directory tree, and collect `(path, cluster, dirent_offset)` for every file.
4. Build the LIB files in memory.
5. Remount and write them through the filesystem.

Raw writes are never required. Raw *reads* are, and they need root (or a `dd` image).

Step 3 needs a real exFAT reader: boot sector / BPB, the Allocation Bitmap, `NoFatChain` contiguous-cluster handling, and the File + Stream Extension + Name entry-set triple. It does **not** need the up-case table unless we start matching filenames by hash. See **T4.1**.

---

## 10. Remaining open questions

1. 🔴 **Trailer bytes `0x98`, `0xA8`, `0xAA`.** Constant or near-constant. Copying observed values is safe; understanding them is not required for a working writer.
2. 🔴 **The exact `(cluster, offset)` pair ordering past `0xB8`.** Resolved by T4.1's byte-exact regeneration test.
3. 🔴 **Which sort key each of the 2–3 sort arrays per category uses.** Resolvable by sorting the decoded records and comparing permutations (**T1.4b**) — pure offline work, no device needed.
4. 🔴 **Genre field's effective character limit** (§4.1). Needs the boundary test in T2.2.
5. 🔴 **Whether the `0x20000` backup is ever read**, and what happens to a >510-record library that has destroyed it (§3.5).
6. 🔴 **Behaviour above 6000 records** in `MUSIC.LIB` (5998 usable slots, minus index-zone pages — the true cap is lower and depends on index-zone size).
7. 🔴 **Whether the firmware re-derives `record_count`** or trusts the header. Determines whether a shrinking library must zero the vacated slots.
8. 🟡 **`PICTURE.LIB` also indexes files inside `Music/`** (167 of its 168 entries are album art). Whether the device cares about their location is untested.
9. 🔴 **Does the firmware accept a FAT32 card at all?** The reference card is exFAT. If FAT32 is also supported, the trailer's location semantics almost certainly differ (FAT32 dirents are 8.3 + LFN chains, not exFAT entry sets), and a generator would need two backends. Cheap to test on a spare card: format FAT32, add three tracks, delete `MUSIC.LIB`, see whether it rebuilds. See **T3.6**.
10. 🔴 **exFAT cluster size on the reference card is unknown** — it needs the BPB from `card.img` (**T0.1**). It affects nothing in the LIB format itself, but T4.1's directory walker must handle whatever it is, and a spare card formatted at a different cluster size is the check that T4.1 is not overfitted to one geometry.

---

## 11. Errata against v1

| v1 claim | Reality |
|---|---|
| §2.2 category name is 16 bytes | It is 8 bytes; four `uint16`s were being swallowed |
| §2.3 `55 AA` at `0x1FE` is not a marker, do not use | It is present in all 10 files; v1's disproof looked at the wrong offset |
| §2.4 a slot is a record iff it starts `FF FE` | Only slots `< record_count` are live; 244 stale `FF FE` slots exist |
| §3.2 2016 records, index zone at slot ~2282 | 1772 records, index zone at page 887 (slot 1772) |
| §6 "file size in 512-byte sectors" (disproven), then "storage location pointer" | Correct: it is an exFAT directory cluster + dirent byte offset |
| §6 category values are "ID ranges chaining across categories" | They are counts + 512-byte page offsets, in three parallel triples |
| §4 M3U records appear twice, a duplicate copy | The whole file is duplicated at `0x20000`, header included |
| §8 #8 PICTURE/EBOOK/VIDEO/AUDIBLE are untested, assume nothing | All four use the identical container; all parse cleanly |
| §8 #1 does the firmware trust a pre-built LIB? | **Yes.** It regenerates only when the file is absent |
| §5 USERPL capacity 104 slots | 102 record slots (104 × 256 includes the 512-byte header page) |
