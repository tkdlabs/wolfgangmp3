# WOLFANG/CocoBear-family MP3 Player — Index File Format Specification

**Version 2** (2026-07-08). Supersedes v1, which contained several load-bearing errors — see §11.

**Status: reverse-engineered from samples, NOT vendor-documented.**

**Applies to:** `MUSIC.LIB`, `M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`, `VIDEO.LIB`, `AUDIBLE.LIB`, `USERPL*.PL` on the microSD card of WMP01-class devices (also sold as CocoBear, Yoton, and other rebrands — believed to share one OEM firmware). Device reports as `D-Wave 2GB MP4 Player / AK1025 MP3/MP4 Player` over USB.

Derived from a complete capture of all 10 index files off one physical device (64 GB card), archived at `testdata/device-2026-07-11/` — a 1287-track library the card owner curated down to only purchased/self-ripped content. An earlier, larger capture (1772 tracks, taken 2026-07-08 before that cleanup) was used during initial reverse-engineering but has since been deleted, including from this repository's history, because it contained tracks of unverifiable provenance; every example in this document has been re-derived against the published corpus. **Nothing here is vendor-confirmed.**

**The reference card is formatted exFAT**, MBR partition type `0x07`, single partition starting at LBA 32768 (58.6 GiB). Whether the firmware also accepts FAT32 is untested — see §10.9. Everything in §2.2 and §5.2 is stated in exFAT terms.

**Card capacity note (2026-07-08, T0.1):** `f3probe` confirms the physical card is genuine — usable size matches announced size, 58.24 GB, no fake-capacity flash. However the exFAT filesystem's own `VolumeLength` field claims 122,847,232 sectors (62.9 GB), about 380 MB more than physically exists past the partition start. The kernel truncates `/dev/sda1` to the real size at partition-scan time, logging `p1 size ... extends beyond EOD, truncated`. Likely cause: the OEM formatting tool assumed a fixed nominal capacity for "64 GB"-class cards rather than querying true usable capacity. **Verified harmless**: the exFAT allocation bitmap shows the highest cluster ever allocated on the card is 131,216, against a true physical capacity of 476,848 clusters — all real data sits at ~27% of true capacity, nowhere near the missing tail. `testdata/card.img` (captured via plain `dd`, which naturally stops where the kernel truncates) is a **complete** capture of every real file on the card despite being shorter than the filesystem's own declared `VolumeLength`. See `testdata/card-geometry.txt` for the full numbers. **T4.1's implementation must treat true `ClusterCount` as 476,848, not the BPB's stated 479,744** — a `(cluster, offset)` pair referencing anything at or above 476,848 points at media that doesn't physically exist and should be surfaced as an error, not silently resolved.

**Staleness note:** `card.img` was captured 2026-07-08, before the library was pruned to its current 1287-track state (`MUSIC.LIB` in the published corpus is from 2026-07-11) — the raw filesystem image and the published LIB files are from different points in the card's history. The BPB/capacity findings above (card geometry, the fake-capacity-shaped filesystem) are unaffected by this, since they're about the volume's structure, not its content. But **`card.img` should not be used as the source for T4.1's `(cluster, offset)` → file resolution against the published `MUSIC.LIB`** until it's re-captured against the current library state — the two would disagree on principle, not because of a bug.

---

## 1. Confidence key

- 🟢 **Confirmed** — verified against the full 1287-record corpus or across all 10 files; predictions check out exactly.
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
- Offsets `0x9C` (u32 cluster) and `0xA0` (u32 offset) yield 91 distinct cluster values against 90 audio-bearing directories on the card — expect roughly, not exactly, one-to-one, since a directory's own dirent set can span more than 32 bytes and directories can hold a size-varying mix of file types.
- All 1287 `0xA0` values are multiples of 32 (the exFAT directory-entry size) and are unique within each cluster group.
- The observed steps between consecutive offsets in a directory — 96, 128, 160, 320 — match exFAT's entry-set arithmetic exactly. An exFAT file occupies `2 + ceil(name_len / 15)` entries of 32 bytes: one File entry, one Stream Extension entry, then Name entries at 15 UTF-16 code units each. `03 Candy Everybody Wants.mp3` is 28 characters → `2 + 2 = 4` entries → **128 bytes**, which is precisely the step between consecutive `10,000 Maniacs` records in `MTV Unplugged [Live]`.
- The card's one remaining root-level test file (`TEST Music.MP3`) reports cluster **4**. This is the textbook exFAT layout: cluster 2 is the Allocation Bitmap, cluster 3 the Up-case Table, cluster 4 the Root Directory.

That last point is the strongest confirmation available that `0x9C` is a raw cluster number rather than a derived index — the value 4 is a specific, predictable consequence of exFAT's reserved-cluster convention, and it is not what FAT32 would produce.

**Consequences, all of them serious:**

1. **A generator cannot work from the mounted filesystem alone.** It must read the raw exFAT structures to learn where each file's directory entry set physically lives. The mount API does not expose this.
2. **Any operation that rewrites directory entries silently invalidates the whole index.** Entry sets are contiguous runs whose length depends on filename length, so renaming one file to a shorter name shifts every subsequent entry in that directory. Deletions, `fsck.exfat` repairs, defragmentation, and host OS metadata writes (`.DS_Store`, `System Volume Information`) all qualify.
3. 🟡 **This is a strong candidate explanation for the reported device hangs.** A stale record points the firmware at an offset that now holds a different file, a deleted entry, or the middle of a Name-entry run. There is no validation field to catch it (§7). A dangling pointer into an arbitrary cluster is exactly the shape of bug that hangs a small embedded player.

   The card's root directory has five entries with corrupted/unreadable filenames (`ls` fails on them with garbled short names) — still present after the library prune, so this predates and is unrelated to that cleanup. See task **T0.3**.

---

## 3. Container format (shared by all `.LIB` / `.PL` files) 🟢

All ten observed files share one schema. Build one generic container reader and specialize per file type.

### 3.1 File header (`0x00`–`0x0F`)

```
0x00  8 bytes    ASCII magic, NUL-padded. Content type ("MUSIC\0\0\0", "M3U\0\0\0\0\0",
                 "PICTURE\0", "EBOOK\0\0\0", "VIDEO\0\0\0", "AUDIBLE\0") or, for playlists,
                 the filename itself ("USERPL1\0").
0x08  u16 LE     record_count — number of live records. 🟢
0x0A  u16 LE     file_info_offset — page where records begin (=1 for populated .LIB; 0 for USERPL*.PL). 🟢 SDK-corrected: NOT a "format version" (was 🟡). From `typedef plist_head_t`, §12.
0x0C  u16 LE     always 0
0x0E  u16 LE     always 0
```

`record_count` was verified against the physical card for every file:

| File | `record_count` | Reality on card |
|---|---|---|
| MUSIC.LIB | 1287 | 1047 mp3 + 78 m4a + 162 flac = **1287** ✓ |
| PICTURE.LIB | 95 | 94 jpg/png in `Music/` + `TEST.jpg` = **95** ✓ |
| EBOOK.LIB | 0 | none (ebooks removed in the same cleanup as the music library) |
| M3U.LIB | 12 | 12 m3u ✓ |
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
| ALLSONG | 0 | 0 | 0 | 0 | 0 | 0 | 645 | 651 | 0 | 0 |
| ALBUM | 73 | 0 | 0 | 657 | 0 | 0 | 660 | 666 | 672 | 0 |
| ARTIST | 254 | 324 | 0 | 678 | 686 | 0 | 697 | 703 | 709 | 0 |
| GENRE | 22 | 312 | 336 | 715 | 716 | 726 | 737 | 743 | 749 | 0 |

Read as three parallel triples plus a spare:

- **`v0..v2` = entry counts** for up to three levels of browse hierarchy.
- **`v3..v5` = 512-byte page offsets** to the corresponding node tables (§6.2).
- **`v6..v8` = 512-byte page offsets** to song sort arrays (§6.1).
- `v9` unused.

The number of populated levels *is* the browse depth the device offers:

| category | levels | meaning |
|---|---|---|
| ALLSONG | 0 tables, 2 sort arrays | flat song list |
| ALBUM | 1 table (73 albums) | album → songs |
| ARTIST | 2 tables (254 artists, 324 artist-albums) | artist → album → songs |
| GENRE | 3 tables (22 genres, 312 genre-artists, 336 genre-artist-albums) | genre → artist → album → songs |

`M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`, `VIDEO.LIB` have a single `ALLFILE` category (`AUDIBLE.LIB` calls it `BOOK`) with only `v6`/`v7` populated. `USERPL*.PL` has no category table at all.

### 3.3 `55 AA` at `0x1FE` 🟢

Present in **all ten files**, without exception.

> **v1 got this wrong** — §2.3 of v1 declared it "not a format marker, do not use for validation." The disproof it cites almost certainly examined offset `0x1FE` *within 256-byte record slots*, not the header page. Treat `55 AA` at file offset `0x1FE` as a valid sanity check. It is also why `file(1)` calls these "DOS/MBR boot sector."

### 3.4 Record table (`0x200`) 🟢

Fixed 256-byte slots. **Only slots `0 .. record_count-1` are live records.** Everything after is either the index zone (§6) or leftover flash content.

| File | Size | Total slots | Live | Index zone |
|---|---|---|---|---|
| MUSIC.LIB | 1,536,000 | 5998 | 1287 | pages 645–754 |
| M3U.LIB | 1,485,312 | 5800 | 12 | pages 7–8 |
| PICTURE.LIB | 384,000 | 1498 | 95 | pages 49–50 |
| EBOOK.LIB | 384,000 | 1498 | 0 | none — empty library, all category values zero |
| USERPL*.PL | 26,624 | 102 | 0 | — |

(File sizes and total slot counts are fixed capacity, unaffected by how many records are actually in use — see below. Only the live-record and index-zone columns change with library content.)

> **v1 got this wrong** too. v1 reported "2016 real records, index zone at slot ~2282." Those extra 244 `FF FE`-prefixed slots are **stale records from a previous, larger library** that the firmware never zeroed. A parser must trust `record_count`, not scan for the `FF FE` prefix.

Unused slots are not zeroed and contain high-entropy garbage from prior flash contents (Shannon entropy ~7.1–7.3/8). A freshly-created `USERPL*.PL` is clean `00`.

### 3.5 The `0x20000` header copy 🔴 (confidence downgraded — not reproducible)

In the original capture, `M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`, `VIDEO.LIB` and `AUDIBLE.LIB` each contained a byte-identical duplicate of their 512-byte header page at file offset `0x20000` (128 KiB), followed by a duplicate of their record region. `MUSIC.LIB` did not — with 1772 records its record region extended straight through `0x20000`. The original theory: a backup copy at a fixed 128 KiB offset, destroyed once a library exceeds ~510 records.

**This did not reproduce in the second corpus.** All five of those files were re-captured after the library reindex, and **none of them have a duplicate at `0x20000` anymore** — the region there is high-entropy garbage (Shannon entropy ~7.5–7.6/8, matching the "unused slot, leftover flash content" signature from §3.4), not a structured copy. This holds even for `VIDEO.LIB` and `AUDIBLE.LIB`, whose actual content (zero records, all-empty category table) is essentially unchanged between the two captures — so the *content* isn't what changed, something about *how this particular reindex was performed* is. Whether the backup write is conditional on something we haven't identified (how the reindex was triggered, wear-leveling, write history) or the original finding was itself a coincidence from one capture is now unclear. **Treat the `0x20000` duplicate as unconfirmed, not a reliable feature of the format.** See **T3.3**, which was already the task meant to test whether the firmware reads it — that question is now secondary to whether the duplicate is even reliably written in the first place.

---

## 4. String encoding 🟢

Each text field is independently either:

- **UTF-16LE with an `FF FE` BOM**, NUL-terminated, NUL-padded; or
- **plain single-byte ASCII/Latin-1**, NUL-terminated, NUL-padded.

The encoding is copied verbatim from the source tag and is not normalized. Firmware-generated fallbacks (`Unknown Artist`, `Unknown Album`, `Unknown Genre`) are always Latin-1. In the captured corpus the Title field is UTF-16 in **all 1287** records, while Artist/Album/Genre vary.

A writer has free choice of encoding per field. **Latin-1 roughly doubles the usable character budget**, which is the entire basis of the encoding-optimization feature (§9).

### 4.1 Per-field limits 🟡

| Field | Offset | Bytes | Max chars (UTF-16) | Max chars (Latin-1) |
|---|---|---|---|---|
| Title | 0x00 | 56 | 26 🟢 | ~55 🔴 |
| Artist | 0x38 | 28 | ~12 🟡 | ~27 🔴 |
| Album | 0x54 | 28 | ~12 🟡 | ~27 🔴 |
| Genre | 0x70 | 36 | ~16 predicted, 12 observed 🔴 | ~35 🔴 |

Truncation is silent. The Genre discrepancy is unresolved — it may be display-layer truncation stacked on storage truncation. See **T2.2** for the systematic boundary test; §4.1.1 below already gives one confirmed real-world data point for Title.

### 4.1.1 Storage truncation and a separate screen-width limit are confirmed distinct 🟢

Established by a live on-device test, 2026-07-08 (after running the T2.1 re-encoder and writing the result back to the card), against three real library records that titled the same song at different filename lengths. That specific library state has since been superseded (§0), so the illustrative songs from that test are no longer part of the published corpus — but the finding itself is a firmware/UI behavior, not a fact about any particular track, and remains valid: a title can be **stored in full** (well under the 56-byte/26-character ceiling) and still be **cut on-screen**, because the device has its own screen-width limit for Title, independent of and shorter than the storage limit — observed in the 23–25 character range. No amount of storage-layer optimization, re-encoding or otherwise, can raise what's visible past that ceiling; it's a firmware/UI constraint outside this library's reach.

That same test was also the first real confirmation that a hand-modified `MUSIC.LIB` (structure-preserving, only text bytes changed) plays back correctly on real hardware — records, index zone, and browse behavior all unaffected by the encoding change, consistent with §2.1's "firmware trusts the file" claim.

A fresh, statically-verifiable example of the *storage* side alone (no live playback needed — checked directly against the published corpus): record 1 of `MUSIC.LIB` stores Title as `Eugene Ormandy - Ave Maria`, exactly 26 UTF-16 characters, filling the 56-byte field with zero bytes to spare (`2 BOM + 26×2 + 2 NUL = 56`). The real file is `Music/compilation/VA - Play Classical Christmas/Eugene Ormandy - Ave Maria.mp3` — per §5.0a, Title is the filename, and the stored value is missing exactly the `.mp3` extension, four characters past the 26-char ceiling. Clean, exact confirmation of the storage-layer truncation boundary. **T2.2** remains the right task for redoing the live screen-width boundary test against the current library.

**Follow-up playback pass, same session (2026-07-08, against the library state at the time — since superseded, §0), confirmed this further.** The specific records cited below no longer correspond to the published corpus; the findings are firmware/format behavior, not tied to those particular tracks:

- Playback verified across all three format tags (§5.1): an MP3 whose Artist field contained a genuinely non-ASCII Latin-1 character (`í`, U+00ED — both played and displayed correctly, the strongest single confirmation that the re-encoder's byte-level Latin-1 handling, not just plain-ASCII fields, is sound on real hardware), an M4A, and a FLAC. All played correctly.
- Artist → Album → song browse verified via two independent paths, including one deliberately chosen at the tail end of the record `Prev`/`Next` chain (the edge case most likely to break if the chain were disturbed). Both resolved to the correct album and track list with no missing, duplicate, or misordered entries, despite hundreds of the library's Artist and Album fields having changed encoding (§9). This confirms the ARTIST node table (§6.2) and its `v6`/`v8` arrays (§6.1) are unaffected by an in-place text re-encode — expected, since T2.1 only rewrites `TextField.Raw`/`Encoding`, never touches record ordering or trailer/index bytes, but this was the first time that guarantee had been checked against the real device rather than only the T1.5 byte-diff test.

---

## 5. Record layout (256 bytes) 🟢

Identical across `MUSIC.LIB`, `M3U.LIB`, `PICTURE.LIB`, `EBOOK.LIB`.

```
0x00  56 bytes  Title           (title_string)
0x38  28 bytes  Artist          (artist_string; empty for non-music types)
0x54  28 bytes  Album           (album_string)
0x70  28 bytes  Genre           (gener_string) — 28, NOT 36; see SDK note
0x8C   8 bytes  track_string, ASCII — a separate field, not part of Genre
0x94   4 bytes  Format tag, ASCII (filename[4])
0x98 104 bytes  Trailer — see §5.2
```

**✅ SDK-corrected (2026-07-12).** From `typedef plist_f_info_t` (§12): **Genre is 28 bytes** (0x70–0x8B), the same width as Artist/Album — not 36. The 8 bytes at **0x8C are a separate `track_string`** (ASCII track number), previously misattributed to the tail of the Genre field. This resolves the "Genre ~16 predicted, 12 observed" anomaly in §4.1: the real storage ceiling is the 28-byte field (~13 UTF-16 / ~27 Latin-1 chars), and there was never an extra 8 bytes of Genre. The struct's defined fields run to offset 241 (0xF1); the 256-byte slot's remaining bytes are the garbage tail (§5.2).

### 5.0a Title is the filename, not the tag's title field 🟢

Confirmed 2026-07-08 by independently re-reading the source file's real ID3v2/MP4/Vorbis tags (via `ffprobe`, cross-checked against the project's own new `tags` package) and comparing to what `MUSIC.LIB` actually stores. The device's firmware does **not** use the tag container's title field (`TIT2` for ID3v2, `©nam` for MP4, `TITLE` for Vorbis) to populate the record's Title. It stores **the filename instead**, truncated per §4.1.

Example, byte-verified: `Music/album/10,000 Maniacs/MTV Unplugged [Live]/03 Candy Everybody Wants.mp3` has `TIT2 = "Candy Everybody Wants"` (`ffprobe` confirms this exactly — no track number, no extension). The stored Title in `MUSIC.LIB` record 862 is `"03 Candy Everybody Wants.mp3"` (truncated to 26 UTF-16 chars, §2.7) — the filename, not the tag. Verified consistent across a 15-file sample spanning MP3/M4A/FLAC.

**This is the single most important correction for the generator (T4.3):** it must synthesize Title from each file's filename, never from the source tag's title field. Building Title from the ID3/MP4/Vorbis title tag instead would produce records the firmware's own indexer would never have produced, and (per the general caution in §7) an unverified deviation like that is exactly the kind of thing that should be tested on a spare card before trusting on a primary library.

Corollary: because the firmware reads the *filename* for Title, a generator that controls filenames controls what's displayed — this is directly useful for goal (a)'s arbitrary-hierarchy ambition (§9), since a generated file's on-disk name becomes the on-device Title with no further tag manipulation needed.

### 5.0b Track number: only MP4 `trkn` makes it into the LIB — ID3v2 `TRCK` is dropped 🟢

Confirmed the same way, same session, and independently re-checked against the current corpus: record 862's real tag has `track=3` (`ffprobe`), but its `MUSIC.LIB` `TrackNumber` field at `0x9A` reads `0xFFFF` (absent). Across the whole current library, **all 78 M4A records** (`trkn` atom) have a populated `TrackNumber`; **all 1209 non-M4A records — every MP3 and FLAC — have none**, `0xFFFF` exceptionlessly, regardless of whether their source tag has a real `TRCK`/`TRACKNUMBER` value. `1287 − 78 = 1209`, matching exactly.

**The firmware's MP3/FLAC indexer appears to ignore track-number tags entirely**, reading track numbers only from MP4's binary `trkn` atom. (An earlier capture of this library also had one legacy ID3v1(.1)-only MP3 album whose track bytes survived into the LIB — that album is no longer part of the current library, so this document can no longer independently demonstrate the ID3v1 path; the M4A-only pattern above remains exact and exceptionless across all 1287 current records.)

### 5.1 Format tag 🟢

`"MP3\0"` (1047), `"M4A\0"` (78), `"FLA\0"` (162) in `MUSIC.LIB`; `"M3U\0"` in `M3U.LIB`. Note FLAC is truncated to three characters.

### 5.2 Trailer

| Offset | Type | Meaning | Conf |
|---|---|---|---|
| `0x98` | u16 | `0x0101`, constant across all 1287 records | 🔴 |
| `0x9A` | u16 | **Track number**; `0xFFFF` when the source tag has none, or (§5.0b) always for non-M4A (1209 of 1287) | 🟢 |
| `0x9C` | u32 | **Cluster of the directory holding this file's dirent** | 🟢 |
| `0xA0` | u32 | **Byte offset of the dirent within that directory** | 🟢 |
| `0xA4` | u16 | `prev` record index; `0xFFFF` at head | 🟢 |
| `0xA6` | u16 | `next` record index; equals `record_count` at tail | 🟢 |
| `0xA8` | u16 | `0x0004`, constant | 🔴 |
| `0xAA` | u16 | **Directory-depth bitmask** `((1<<depth)-1)<<8` — `0x0700` (depth 3) / `0x0F00` (depth 4) / `0` (root). See decoded note below. | 🟢 |
| `0xAC`–`0xEF` | u32 pairs | **Path chain** — top-down `(dirent_offset, first_cluster)` per ancestor dir from `Music/` to the file's parent, then a leaf cursor pair. See decoded note below. | 🟢 |
| `0xF0` | u16 | **Path-chain depth** — number of ancestor directories (= number of leading pairs). This is the field a writer MUST set; a zero here crashes playback. | 🟢 |
| `0xF2`–`0xFF` | — | garbage / uninitialized | 🟢 |

**✅ SDK-partial-correction (2026-07-12), from `typedef plist_f_info_t` (§12):** the u16 at `0x98` is actually two u8 fields — `id3_tag_flag` (0x98) and `flag` (0x99) — not a single `0x0101` u16. `0x9C`/`0xA0` are confirmed by name as `cluster_no`/`dir_entry` (the exFAT coordinates — independent vendor confirmation of §2.2). Everything from **`0xA8` onward is a single 73-byte `dir_layer_info` member** (`pdir_layer_t`), i.e. the "path chain" of §5.2's `0xAC`/`0xB0`/`0xB4`/`0xB8` is one directory-layer buffer in the vendor struct — its *identity* as a directory-path structure was vendor-confirmed here; the sub-field layout is now fully decoded, see below.

**✅ `dir_layer_info` FULLY DECODED + HARDWARE-CONFIRMED (2026-07-14).** Decoded by generating a MUSIC.LIB offline and byte-diffing every record against a *fresh* firmware-rebuilt MUSIC.LIB for the same card (delete the file → device regenerates → the on-disk result is the ground-truth oracle for these fields). **This is what a generator must reproduce to make the device _play_ a hand-built record; getting it wrong crashes playback to the main menu while leaving browse and folder-mode playback working** (browse never walks this structure, so a broken chain looks fine until you press play). The `0xA8`-onward `pdir_layer_t` is:

- **`0xA8` u16** — constant `0x0004`.
- **`0xAA` u16** — directory-depth bitmask `((1<<depth)-1) << 8`: `0x0700` for depth 3, `0x0F00` for depth 4, `0` for a root-level file. (This is why §5.2 previously read it as format-correlated: every M4A album on the card happens to sit at depth 4. It tracks *directory depth*, not format.)
- **`0xAC` onward — a top-down chain of `(dirent_offset, first_cluster)` u32-LE pairs**, one per ancestor directory from the content root `Music/` down to the file's immediate parent, followed by one **leaf cursor pair** `(F + 32·audioOrd, 0)` where `F` is the file's own `dir_entry` (`0xA0`) and `audioOrd` is the file's 1-based position among the *audio* files in its directory, ordered by dirent offset. Pair 0 is at `0xAC`/`0xB0`, pair 1 at `0xB4`/`0xB8`, the rest run consecutively from `0xBC`. The remaining pair slots up to the depth field are zero.
- **`0xF0` u16 — the depth**: the number of ancestor-directory pairs (`= len(chain) − 1`). **A writer MUST set this**; the device reads it to know how many layers to walk, and a `0` here is the field whose omission crashed the generated file even when the pairs themselves were byte-exact.

**Leaf-cursor cluster and residue:** the leaf pair's cluster is `0` on ~1175/1287 firmware records; the other ~111 (in large single-cluster album dirs) carry a *stale* cluster left over from an earlier-visited directory during the firmware's own index build — pure traversal residue. A generator should always write `0` there (the value the firmware uses for 91% of records, and confirmed to play). `0xF2`–`0xFF` past the struct is uninitialized garbage (sometimes leftover `55 AA`); write zeros. Implemented in `lib.Trailer.SetDirLayer` + `gen.buildRecord`; validated byte-exact against fresh firmware on every clean record and confirmed playing on real hardware 2026-07-14. This resolves the §2.2 / §10 device-hang hypothesis for the generator's case: the hang on a stale/hand-built index is the firmware faulting on an unresolvable `dir_layer_info`.

The `0xB4`/`0xB8` and `0xAA` speculation in the rest of this section (below) is **superseded** by the decode above and kept only for history.

**The `prev`/`next` chain is a real doubly-linked list.** Records 0…1286 link in slot order; record 0 has `prev == 0xFFFF`; record 1286 has `next == 1287`.

**`0xAC`/`0xB0` are a path-chain fragment, confirmed: `Music/`'s own coordinates.** `0xB0 == 129` for every one of the 1286 subdirectory files, and `0xAC == 576` — consistent with `Music/`'s own `(cluster, dirent_offset)` within the root directory. (In the original, pre-cleanup capture these read `0xB0 == 5, 0xAC == 96` — different values, because the card's directory allocations shifted after the library was rewritten, but the *role* — "this is `Music/`'s own location" — is the same in both captures, which is itself a useful confirmation that these fields aren't fixed magic numbers, just whatever `Music/`'s coordinates happen to be at capture time.)

**`0xB4`/`0xB8` — 🔻 confidence downgraded by this second corpus.** The original theory (v1 of this section) was: these are the dirent offset/cluster of the artist folder one level above the file's own containing folder, varying per artist — supported at the time by two examples (`10,000 Maniacs` at one value, `OneRepublic` at a visibly different one) and by the fact that files with no album subfolder had `0x9C == 0xB8`.

That theory does **not** hold cleanly against the reorganized library. The current card groups everything under three top-level content folders — `Music/album/`, `Music/compilation/`, `Music/songs/`, each holding artist/album subfolders one level down — and by the original theory, a file under `album/` and a file under `compilation/` should show *different* `0xB4`/`0xB8` (they're different folders, at different clusters). They don't: `Eugene Ormandy - Ave Maria.mp3` (`Music/compilation/VA - Play Classical Christmas/…`) and `Ed Sheeran` (`Music/album/Ed Sheeran - X/…`) — genuinely different folders, confirmed via the mounted filesystem — both show `b4=0, b8=130`. Only **3 distinct `(b4, b8)` pairs exist across all 1286 non-root records**, not one per artist/album folder as the original theory predicted, and not even one per top-level content folder (`album/` and `compilation/` collapse to the same pair; `songs/` gets its own). Also newly confirmed: `0x9C == 0xB8` (the "depth-2, no album subfolder" case) now applies to **zero** records — expected, since the reorganized library is uniformly one level deeper than before.

**Open question, genuinely unresolved:** whether `0xB4`/`0xB8` track something coarser than "immediate grandparent folder" (e.g. some higher, shared ancestor, or an artifact of whatever tool did the reorganization), or whether the field means something other than a literal directory-tree position. **T4.1**'s raw exFAT reader is the right tool to resolve this for real — it can independently derive every file's true grandparent coordinates from the filesystem and check them against `0xB4`/`0xB8` directly, rather than guessing from LIB-file evidence alone.

`0xAA` correlates with format but not cleanly (M4A is always `0x0F00`; MP3/FLAC splits across both values). 🔴 Unknown.

---

## 6. The index zone 🟢

Begins at page `ceil((512 + 256 × record_count) / 512)` — i.e. immediately after the last record, rounded up to a 512-byte page. For `MUSIC.LIB` that is page **645**, exactly the `ALLSONG` `v6` value. A page is 512 bytes; page *p* starts at byte `p × 512`.

### 6.1 Song arrays (`v6..v8`) 🟢

> **Corrected by T1.4b analysis** (`docs/sort-keys.md`) — `v6..v8` are **not uniformly sort-array pointers.** There are two distinct kinds, and which kind applies depends on position, not category:

**`v6` and `v7` are `u16[record_count]` permutations** — verified byte-exact as exact permutations of `0..record_count-1` for all 11 populated pointers in `MUSIC.LIB`. Each occupies `ceil(record_count × 2 / 512)` pages — 6 pages for 1287 songs, matching the gap between consecutive pointers (645→651, 660→666→672, 697→703→709, 737→743→749).

- **`v6` is confirmed structural**: every node in a category's node table(s) (§6.2) has `first_song`/`count` fields that index directly into `v6`, not `v7`. Verified byte-exact: `ALBUM` node 0 (`first_song=1215, count=10`) — `ALBUM.v6[1215:1225]` decodes to exactly 10 records whose Album is `Ultimate Dolly Parton` (a clean, single-album node — no truncation ambiguity in this particular example). `ALLSONG` has no node table of its own but its `v6` **usually** reuses the identical per-group song ordering as the other three categories' `v6` arrays — verified on the library's 25-record `Bastille` block, present as one contiguous run, in the same song order, in **all four** `v6` arrays. This is not exceptionless, though (see below): a two-disc M4A album shows `ALLSONG.v6` diverging from the other three.
- **Within-group order, partially resolved: ascending track number, where track number is populated.** 🟢 For every group where all members have a real (non-`0xFFFF`) `TrackNumber` — per §5.0b that means every member is an M4A record, since MP3/FLAC never populate this field — `ALBUM.v6` and `ARTIST.v6`'s order within that group is **exactly** ascending track number (4 of 4 fully-covered multi-member groups confirmed). A two-disc M4A album (`Journey`) makes the mechanism visible directly: `ALBUM.v6`/`ARTIST.v6` interleave the two discs by track number (`1-01, 2-01, 1-02, 2-02, …`), while `ALLSONG.v6` for the same group keeps each disc as a separate contiguous run instead of interleaving — a genuine, reproducible difference between `ALLSONG.v6` and the hierarchical categories' `v6` arrays, refining the "all four share one order" claim above. Only a narrow slice of the library qualifies (78 of 1287 records are M4A, and a group additionally needs ≥2 fully-tagged members), so this doesn't resolve the general case.
- **General within-group order (the majority, no full track-number coverage) is still unresolved** 🔴. Group order (which album/artist/genre block comes first) loosely tracks case-insensitive, article-stripped name ordering but not exactly (adjacent-pair-correct rates: 95.6% `ALLSONG`, 89.6% `ARTIST`, 85.7% `ALBUM`, 73.9% `GENRE`) — plausibly because the stored Artist/Album/Genre fields are truncated (§4.1) and the true sort used the untruncated tag. Within-group order (beyond the track-number case above) matches none of record index, exFAT `DirentOffset`/`DirCluster`, or any decodable tag field; it may be keyed on the source files' exFAT timestamps, which live outside the LIB record entirely and need a raw card image (T0.1, re-captured against the current library — see `TASKS.md` T4.1's staleness note) to test. See `docs/sort-keys.md` for the full writeup, re-derived 2026-07-11 against the current corpus.
- **`v7` is the INVERSE permutation of `v6`. ✅ RESOLVED 2026-07-12** (was "no identified purpose"). Recovered by disassembling the vendor SDK's `bs_get_object_index` and `bs_get_file_index_byno`, and verified byte-exact against the corpus for all four categories (`v7[v6[i]] == i` for every `i`). In the descriptor it is `sort_index_offset` (§3.2's `v7` slot). The firmware lists a browse node's songs as **`song[i] = v6[ v7[file_index] + i ] & 0x1FFF`**, where `file_index` (`NodeEntry.file_index`, §6.2) is the **record index** at the start of the node's `v6` group (i.e. `v6[start]`), used *both* as the node's display record (`record[file_index]`) and, through `v7`, to recover the `v6` start offset (`v7[file_index] == start`). So the two arrays are a value↔position pair: `v6` maps position→record, `v7` maps record→position. `bs_get_file_index_byno` additionally skips `0xFFFF` (`PLIST_INVALID_INDEX`) entries and masks results with `0x1FFF` (low 13 bits = record index; the top 3 bits are reserved flag space, unused in the corpus). This is the mechanism `(*File).Reindex()` (`lib/reindex.go`) must and does reproduce — getting it wrong (`v7 = v6`, or `file_index` = raw offset) makes the device render scrambled, cross-contaminated song lists even though the file is internally self-consistent (observed on hardware 2026-07-12).
- **Node membership is not simply "same tag string" — confirmed to be a real, user-visible bug, and the bucketing rule is now substantially narrowed.** 🟢 Discovered 2026-07-12 from a live device report: selecting `The Black Eyed Peas` as an artist showed roughly 20 albums (the artist has 3 real ones), and `The E.N.D. (Energy Never Dies)` didn't appear at all in the root "Browse by Album" list, only reachable via the artist drill-down. Traced directly against `ALBUM.v8` (§6.1): 10 of the current corpus's 73 albums are merged into buckets shared with unrelated albums, one particularly severe — 135 songs across **10 different real albums** (`The Lion King`, `The Chronicles`, `The Blues Brothers`, `The Best Of`, `The 20/20 Experience`, `The Celtic Minstrel`, `The Futureheads [Bonus Tracks]`, `The Best Of 1980-1990`, `The E.N.D. (Energy Never Dies)`, `The Best of`) collapsed into one bucket. Every colliding pair/group found shares a long common prefix of the album name (`The ` for the ten-way collision above; `Hear` for `Hear My Cry`/`Heart In Motion`; `Radio Disney` for two different Radio Disney compilations; similarly for the `ARTIST.v8` case that produced the original bug report). **This strongly suggests the bucketing key is a hash or truncated form of the name computed over a short prefix**, not the full string — short enough that unrelated names sharing their first few words collide — though the exact function isn't pinned down (observed common-prefix lengths at collision range from 4 to 18 characters, so it isn't simply "first N characters" for a fixed N). See **T6.1** for narrowing this further, and **T6.2** for the live on-device fix-confirmation test (rename to break the prefix match, verify the album reappears distinctly).

  This is not a bug in any specific library's content. Impure/merged album buckets were already independently observed in the original, now-deleted 1772-track corpus (documented there as "57 of ALBUM's 85 nodes bundle more than one distinct Album string"), so the general phenomenon is confirmed across two separate real libraries — the specific "short-prefix collision" mechanism above is new this session and has only been directly tested against the current 1287-track corpus, not re-verified against the deleted one. It's a limitation in the device firmware's own bucketing algorithm, most visible on libraries with enough songs that prefix collisions become likely.

**`v8`, where populated, is a different structure entirely: a per-record reverse-lookup, not a sort array.** Confirmed for `ALBUM.v8`, `ARTIST.v8`, `GENRE.v8` (all three hierarchical categories; `ALLSONG.v8` is unpopulated, `0` — consistent with ALLSONG being a flat category with no node table). Each is `u16[record_count]`, every slot filled (no `0xFFFF`), values bounded by that category's level-1 node count and using every node at least once (ALBUM: max 72 of 73 nodes; ARTIST: max 323 of 324; GENRE: max 335 of 336) — i.e. `v8[record_index]` gives the level-1 browse node that record belongs to, letting the firmware jump straight from "now playing this song" to "show me its album/artist-album/genre-artist-album" without a tree walk.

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
+0x4  u16  file_total — songs under this node (count)
+0x6  u16  file_index — index into this category's v6 array (NOT the record table)
+0x8  u16  son_offset — first child in the next level's table
+0xA  u16  parent — index in the parent-level table (0xFFFF at top level)
+0xC  u16  prev sibling (0xFFFF at head)
+0xE  u16  next sibling (0xFFFF at tail)
```

**✅ SDK-corrected (2026-07-12).** Field names and semantics above are from the vendor SDK's own DWARF debug info (`typedef plist_tree_t` in the Actions US212A/ATJ2127 objects — see §12). This corrects two mislabels in earlier drafts of this section: the u16 at **+0x2 is `son_num`** (child count), not the parent index; and the u16 at **+0xA is `parent`** (the real parent-table index), not a constant-`0xFFFF` "reserved" field. Two more renames for accuracy: +0x4 is `file_total` (was "count"), +0x6 is `file_index` — an index into that category's **v6 sort array**, not a direct record index (resolve a node's songs as `v6[file_index : file_index+file_total]`).

Note the `level` field descends within a category: `ARTIST`'s first table is level 2 and its second is level 1; `GENRE` runs 3 → 2 → 1. Level-1 nodes are always albums.

**✅ Tree traversal RESOLVED (was 🔴, 2026-07-12).** The earlier "downgrade" — that following `first_child` walked into unrelated parents' children, and the parent field read `0` — was entirely a consequence of the two mislabels above: the old reader took `son_num` as the parent (hence the bogus `0`) and treated `+0xA` as reserved, so it never had the real parent pointer, and it bounded child walks by the *whole* table instead of `son_num`. With the corrected fields, traversal is exact and validated against the corpus: **every one of the 324 `ARTIST` level-1 (album) nodes has a `parent` that correctly indexes its level-2 (artist) node, and a parent's children are exactly `son_offset` + (`son_num`−1) hops along the `next` chain** (children are stored contiguously in table order). `cmd/libdump --tree` walks it this way and is no longer broken. `v8` grouping remains an equally valid cross-check.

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

- `M3U.LIB` indexes `.m3u` files present on the card. Single `ALLFILE` category, 12 records matching the 12 `.m3u` files (mostly rip-tool artifacts alongside real audio — see §3.5's now-unconfirmed `0x20000` duplicate, which does not appear in this corpus's copy of `M3U.LIB`). This is what v1 originally (and wrongly) described as "each record appearing twice, at slot 0–3 and again at slot 512–515."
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

1. 🔴 **Trailer bytes `0x98`, `0xA8`.** Constant or near-constant. Copying observed values is safe; understanding them is not required for a working writer. (`0xAA` — RESOLVED 2026-07-14: it is the directory-depth bitmask, part of `dir_layer_info`, §5.2.)
2. ✅ **RESOLVED 2026-07-14 — what `0xB4`/`0xB8` (and all of `0xAC`…`0xF0`) track:** they are the `dir_layer_info` path chain — a top-down `(dirent_offset, first_cluster)` pair per ancestor directory, plus a leaf cursor and a depth field at `0xF0`. Fully decoded and hardware-confirmed; see §5.2. The old "grandparent folder" theory below in §5.2 is superseded. The depth field `0xF0` is load-bearing — a writer that leaves it `0` crashes playback.
3. 🔴 **Which sort key each of the 2–3 sort arrays per category uses.** Resolvable by sorting the decoded records and comparing permutations (**T1.4b**) — pure offline work, no device needed. Already attempted once (`docs/sort-keys.md`) with a negative result for the group/within-group order; the `v6`-vs-`v7` structural split it found is now folded into §6.1 directly.
4. 🔴 **Genre field's effective character limit** (§4.1). Needs the boundary test in T2.2.
5. 🔴 **Whether the `0x20000` copy is ever deliberately written, and whether it's ever read.** Downgraded from "backup, confidence 🟡" to "unconfirmed, confidence 🔴" — see §3.5. The second corpus shows no trace of it at all, in files whose content barely changed between captures, which undercuts the original "backup" theory more than it confirms a >510-record failure mode.
6. 🔴 **Behaviour above 6000 records** in `MUSIC.LIB` (5998 usable slots, minus index-zone pages — the true cap is lower and depends on index-zone size).
7. 🔴 **Whether the firmware re-derives `record_count`** or trusts the header. Determines whether a shrinking library must zero the vacated slots.
8. 🟡 **`PICTURE.LIB` also indexes files inside `Music/`** (94 of its 95 entries are album art). Whether the device cares about their location is untested.
9. 🔴 **Does the firmware accept a FAT32 card at all?** The reference card is exFAT. If FAT32 is also supported, the trailer's location semantics almost certainly differ (FAT32 dirents are 8.3 + LFN chains, not exFAT entry sets), and a generator would need two backends. Cheap to test on a spare card: format FAT32, add three tracks, delete `MUSIC.LIB`, see whether it rebuilds. See **T3.6**.
10. 🔴 **exFAT cluster size on the reference card is unknown** — it needs the BPB from `card.img` (**T0.1**). It affects nothing in the LIB format itself, but T4.1's directory walker must handle whatever it is, and a spare card formatted at a different cluster size is the check that T4.1 is not overfitted to one geometry.
11. 🔴 **The exact ALBUM/ARTIST bucketing hash — highest priority, confirmed live bug, not just a curiosity.** Narrowed to "a hash or truncated form of the name computed over a short-ish prefix" (§6.1) from a real 2026-07-12 device report, but the exact function isn't pinned down — observed collision prefix lengths range 4–18 characters. This is the most actionable open question in this document: it directly causes visible, user-facing browse corruption (wrong album counts, albums missing from the root list) on any sufficiently large real library, independent of anything a generator does. See **T1.4c** (offline, narrow the formula) and **T3.8** (on-device, confirm a rename-based fix). `(*File).Reindex()` sidesteps the hash by grouping on exact decoded strings, and `cmd/libdump --tree` is fixed (bounded child walks + `v6` label resolution — T1.6); both have been in on-device use since July/August 2026 with zero issues.

---

## 11. Errata against v1

| v1 claim | Reality |
|---|---|
| §2.2 category name is 16 bytes | It is 8 bytes; four `uint16`s were being swallowed |
| §2.3 `55 AA` at `0x1FE` is not a marker, do not use | It is present in all 10 files; v1's disproof looked at the wrong offset |
| §2.4 a slot is a record iff it starts `FF FE` | Only slots `< record_count` are live; 244 stale `FF FE` slots exist |
| §3.2 stale-slot count matched real record count | Only slots `< record_count` are live; the record count and index-zone start page shift with library content (published corpus: 1287 records, index zone at page 645) |
| §6 "file size in 512-byte sectors" (disproven), then "storage location pointer" | Correct: it is an exFAT directory cluster + dirent byte offset |
| §6 category values are "ID ranges chaining across categories" | They are counts + 512-byte page offsets, in three parallel triples |
| §4 M3U records appear twice, a duplicate copy | The whole file *can be* duplicated at `0x20000`, header included — but this did not reproduce in the second corpus (§3.5), so treat it as unconfirmed rather than a reliable feature |
| §8 #8 PICTURE/EBOOK/VIDEO/AUDIBLE are untested, assume nothing | All four use the identical container; all parse cleanly |
| §8 #1 does the firmware trust a pre-built LIB? | **Yes.** It regenerates only when the file is absent |
| §5 USERPL capacity 104 slots | 102 record slots (104 × 256 includes the 512-byte header page) |

---

## 12. Vendor SDK cross-validation (Actions US212A / ATJ2127)

Added 2026-07-12. The device is an Actions Semiconductor **US212A-platform (ATJ21xx family)**
part — established not from its USB descriptor (which advertises a bogus "AK1025"; see TASKS.md
T3.9) but because the `.LIB` format matches the Actions `PD196_ATJ2127` SDK leak
([`github.com/Suber/PD196_ATJ2127`](https://github.com/Suber/PD196_ATJ2127)) in **vendor source
and compiled objects**. This gives several claims in this spec independent, non-reverse-engineered
confirmation, and corrected three fields (all flagged "✅ SDK-corrected" inline above).

**How the layout was recovered.** The SDK ships the media-library **read/browse** layer as C
source plus unstripped MIPS16e objects (`psp_rel/lib/lib_enhanced/*.o`, `.../mtp_lib/*`) that carry
full **DWARF debug info**. The record/node/header struct layouts here are read directly from those
typedefs (`plist_f_info_t`, `plist_tree_t`, `plist_head_t`, `userpl_head_t`) — member names, byte
offsets and sizes — via `pyelftools`; disassembly (for the read-path proof below) uses
`mipsel-linux-gnu-objdump` (the objects are little-endian MIPS16e, which capstone cannot decode).

**What is confirmed directly from vendor code, not inference:**

- `eh_module_sub.c` writes `55 AA` at bytes 510/511 (§3.3), copies the 8-byte filename as the magic
  (§3.1), and its `mbyte_to_wchar` emits the `FF FE` + UTF-16LE encoding (§4).
- `plist_f_info_t` confirms `cluster_no`@0x9C and `dir_entry`@0xA0 as the exFAT coordinates (§2.2).
- The node-table (`plist_tree_t`) field corrections in §6.2 are validated against the corpus:
  parent/child linkage is now exact.

**What the SDK does NOT contain: the index *builder*.** An exhaustive search of the SDK (source +
every object/archive) found only the read/browse layer, folder scanning, and MTP (Windows-sync)
object handling. There is **no code that constructs the ALBUM/ARTIST/GENRE node tree** — so the
album/artist/genre **bucketing bug (§6.1) is a build-time bug in a component outside this SDK** and
is not statically recoverable from it. The read/browse path was disassembled and provably does **no
re-hashing** — it renders whatever grouping the LIB already encodes. The only hash in the firmware is
`makeHash` in the MTP library (base-37 Horner over a fixed 73 bytes, mod 2039); it is unrelated to
browsing and does not explain the shared-prefix collisions.

**Consequence for goal (a).** Because the read path trusts the stored grouping, a hand-built index
is authoritative and sidesteps the bucketing bug entirely — no need to reproduce the firmware's hash.
`(*File).Reindex()` (`lib/reindex.go`) does exactly this: it rebuilds the category table, node tables
and v6/v7/v8 arrays by grouping on the **exact** decoded Genre/Artist/Album strings, one node per
distinct value. On the corpus this turns the device's 73 album nodes (10 merged) into 92 clean nodes
with zero collisions. **Confirmed 2026-07-12 that the collision also affects GENRE**: the device
merges genres sharing a prefix (e.g. `'10s Alternative` / `'10s Pop` / `'10s Rock` collapse into one
`'10s Rock` bucket); the re-index separates them correctly. `v7` is the inverse permutation of `v6`
(§6.1), and the full generator/sync pipeline building hand-built index zones has been working on the
real device since July/August 2026 with zero issues (TASKS.md T4.3/T4.5).
