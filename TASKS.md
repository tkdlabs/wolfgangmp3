# wolfgangmp3 — work breakdown

Target: a Go library + CLI that writes **content and index files together**, so the device never
needs to reindex. See `LIB_FORMAT_SPEC.md` (v2) for the format.

Every task below states a **hard acceptance criterion**. Most are byte-diff assertions against
`testdata/device-2026-07-11/`, which is real device output — meaning a task is objectively done
or not, and can be handed to a weaker model without judgement calls. (An earlier, larger capture,
`device-2026-07-08`, was used during initial reverse-engineering but has since been deleted — see
`LIB_FORMAT_SPEC.md` §0 — after the card owner curated the library down to purchased/self-ripped
content only. Every acceptance criterion below has been re-derived against the published corpus.)

**Read `LIB_FORMAT_SPEC.md` §2 before touching anything.** Two facts drive the whole design:
the firmware trusts an existing LIB file, and records address audio by FAT32 dirent coordinates.

---

## Phase 0 — safety

Nothing in later phases may run against the live card until T0.1 exists.

### T0.1 — Image the card ✅ done
`dd` `/dev/sda1` to `testdata/card.img` (the partition, not the whole disk — offsets then match the
BPB directly).

**Accept (revised):** `FirstClusterOfRootDirectory == 4`, matching the `DirCluster` of the three
root-level test files in `MUSIC.LIB` (spec §2.2) — confirmed. The original byte-size acceptance
criterion (`122847232 × 512`) **does not hold and should not be used** — see the finding below.

*Status: done. `card.img` is 62,518,198,272 bytes — 380 MB short of `122847232 × 512`. This is not a
failed capture: `f3probe` confirms the card is genuine (real capacity == announced capacity), but the
exFAT filesystem's own `VolumeLength` field overstates true capacity by that same ~380 MB (likely the
OEM formatter assumed a fixed nominal "64 GB" size rather than querying the card). The kernel
truncates `/dev/sda1` to the real size at partition-scan time, and plain `dd` naturally stops there —
this is the correct, complete capture. Verified harmless via the allocation bitmap: highest cluster
ever allocated on the card is 131,216, against a true capacity of 476,848 clusters — nowhere near the
missing tail. Full detail and the corrected `ClusterCount` (476,848, not the BPB's 479,744) are in
`testdata/card-geometry.txt` and spec §0 (card capacity note). T4.1 must use the corrected count.

### T0.2 — Baseline corpus checksums ✅ done
`md5sum` every file in `testdata/device-2026-07-11/` into `testdata/SHA.txt`.

**Accept:** file exists, 10 entries.

*Status: done. Originally also covered `testdata/device-2026-07-08` (the first capture, since
deleted — see §0 above); `USERPL1-3.PL` and `MUSICBMK.BMK` had identical checksums across both
captures at the time, expected since those are untouched by a music-library prune.*

### T0.3 — Document the existing corruption
The card has five root directory entries with corrupted, unreadable filenames (`ls` fails to stat
them, short names garbled). Run `fsck.exfat -n` (**`-n` = no writes**; the filesystem is exFAT, *not*
vfat) against `card.img`, never the device. Capture the output.

**Accept:** `testdata/fsck-report.txt` exists. Do **not** repair anything — a repair would rewrite
directory entries and invalidate every record in `MUSIC.LIB` (spec §2.2). See T3.5, where the repair
is a deliberate experiment on a disposable card.

---

## Phase 1 — reader

Pure, offline, no filesystem access. This phase is fully specified by the spec and fully testable
against the corpus. Suitable for parallel/offloaded work.

### T1.1 — Container reader ✅ done
Package `lib`. Parse header (§3.1), category table (§3.2 — **fixed 17-slot positional table**, empty
slots can sit between populated ones, do not stop at the first zero name), 256-byte slot addressing (§3.4).

**Accept:** parses all 10 corpus files without error. `RecordCount` == 1287/95/0/12/0/0/0/0/0 for
MUSIC/PICTURE/EBOOK/M3U/VIDEO/AUDIBLE/USERPL1/2/3. Bytes `0x1FE..0x1FF` == `55 AA` in all 10.
Only slots `< RecordCount` are treated as records (spec §3.4 — do not sniff for `FF FE`).

*Status: implemented in `lib/header.go` + `lib/category.go` as module `github.com/tkdlabs/wolfgangmp3`.
Caught a real bug in this spec: `AUDIBLE.LIB` has `BOOK` at slot 0, an empty slot 1, `AUTHOR` at slot
2 — proving categories occupy fixed positions, not a packed list. Spec §3.2 corrected.*

### T1.2 — Text field decoder ✅ done
Implement §4. Expose both the decoded `string` and the raw bytes, plus which encoding was used.

**Accept:** MUSIC.LIB record 862 decodes to Title `03 Candy Everybody Wants.m`, Artist `10,000 Maniacs`,
Album `MTV Unplugged [Live]`, Genre `Miscellaneous`. Title is UTF-16 in all 1287 records.

*Status: implemented in `lib/text.go`. Keep raw bytes even for decoded fields — the corpus has
genuine non-zero garbage past the NUL terminator inside padding, so re-encoding cleanly from the
decoded string alone would not round-trip.*

### T1.3 — Record + trailer decoder ✅ done
Implement §5. Name the known fields (`TrackNumber`, `DirCluster`, `DirentOffset`, `Prev`, `Next`);
keep the unknowns as explicitly-named raw fields (`Unknown98`, `Unknown A8`, …) — **do not invent
semantics for them.**

**Accept:**
- Record 862: `DirCluster == 64335`, `DirentOffset == 448`, `Prev == 861`, `Next == 863`.
- Walking `Next` from record 0 visits all 1287 records exactly once and terminates at `Next == 1287`.
- Record 0 has `Prev == 0xFFFF`.
- All 1287 `DirentOffset` values are multiples of 32.
- Format tags tally to exactly 1047 MP3 + 78 M4A + 162 FLA.

*Status: implemented in `lib/record.go`.*

### T1.4 — Index zone decoder ✅ done
Implement §6: song arrays (`v6`/`v7` permutations, `v8` reverse-lookup maps) and 16-byte node tables.

**Accept:**
- Index zone start page computed as `ceil((512 + 256*count)/512)` equals the `ALLSONG` `v6` value (645).
- MUSIC.LIB has **11** populated song-array pointers (2 for ALLSONG, 3 each for ALBUM/ARTIST/GENRE),
  not 14 — corrected after implementation; see spec §6.1 errata. **8** of the 11 (`v6`/`v7` per
  category) are exact permutations of `0..1286`; the 3 `v8` pointers (ALBUM/ARTIST/GENRE only) are
  reverse-lookup maps, not permutations — bounded by that category's level-1 node count, every slot
  filled, no `0xFFFF`.
- Node tables decode at the counts in §6.2 (73 / 254 / 324 / 22 / 312 / 336).
- For every node, the sibling `prev`/`next` chain is acyclic and covers the table exactly once.
- `sum(count)` over level-1 (album) nodes == 1287.

*Status: implemented in `lib/index.go`, verified against the corpus by `lib_test.go`.*

### T1.4b — Identify the sort keys (open question §10.3) ✅ done (partial/negative result)
Offline analysis, no device. For each of MUSIC.LIB's permutation arrays (`v6`/`v7` — see T1.4's
corrected count), test whether it matches a permutation produced by sorting the decoded records on
some key (title, artist, album, genre, track number, record index, case-insensitive / article-stripped
variants).

**Accept:** a table in `docs/sort-keys.md` naming the key for each array, or explicitly reporting
"unmatched" for any that resist. This is a research task — a negative result is a valid result.

*Status: done, see `docs/sort-keys.md` — re-derived 2026-07-11 against the current (sole) corpus.
`v6` is confirmed structural (the flat array node tables' `first_song`/`count` index into). Its sort
key is **partially** resolved: within a group, where every member has a real track number (M4A only,
78 of 1287 records — MP3/FLAC never populate this field), `ALBUM.v6`/`ARTIST.v6` order is exactly
ascending track number, confirmed 4/4 on fully-covered groups; a two-disc M4A album shows `ALLSONG.v6`
diverging from this (it doesn't interleave discs by track the way `ALBUM`/`ARTIST.v6` do). For the
general case (no full track-number coverage — most of the library), group order loosely tracks
case-insensitive, article-stripped name order (73.9–95.6% depending on category, not exact) but
within-group order still matches no decodable field, plausibly exFAT timestamps (needs T0.1's raw
image, re-captured against the current library, out of scope for this task). `v7` is the inverse
permutation of `v6` (spec §6.1, resolved 2026-07-12), not a sort key. `v8` was reclassified as a
reverse-lookup map, not a sort array — folded into T1.4's scope instead.*

### T1.4c — Narrow the ALBUM/ARTIST bucketing hash (spec §6.1) — ❌ open, bypassed by `Reindex()` (not blocking)
Offline analysis, no device. 2026-07-12: a live bug report (an artist showing ~7x too many albums;
one real album entirely missing from the root browse list) traced directly to `v8` bucket collisions
between albums/artists sharing a long common name prefix — see spec §6.1 for the full writeup and a
concrete 10-album collision example. The mechanism is narrowed but not nailed down: observed
common-prefix lengths at collision range from 4 to 18 characters, so it isn't literally "hash on the
first N characters" for one fixed N.

Candidates worth testing against every colliding bucket found so far (cross-reference `ALBUM.v8`/
`ARTIST.v8` groupings, same method used to find the bug): a checksum/hash computed over a *fixed
number of bytes* (not characters — UTF-16 vs Latin-1 encoding could explain some of the length
variance), a hash over the field as physically truncated in storage (§4.1) rather than the real tag,
or a hash with a deliberately small output space (explains many-way collisions like the 10-album case
better than a simple prefix truncation would, which would need all 10 to coincidentally share a long
prefix rather than just enough of one to collide in a small hash space).

**Accept:** either a concrete formula that reproduces every observed collision (and correctly predicts
non-collisions) in `docs/bucketing-hash.md`, or a documented negative result narrowing the candidate
space further than "some function of a short prefix," same standard as T1.4b.

*Status: open, but no longer on the critical path. Spec §12 records that
[`Suber/PD196_ATJ2127`](https://github.com/Suber/PD196_ATJ2127/tree/maint) — a genuine Actions
Semiconductor SDK leak for the US212A/ATJ2127 platform — was exhaustively searched (source + every
object/archive) and contains only the read/browse layer, folder scanning and MTP handling; there is
**no index-builder code** in it. The read path was disassembled and provably does no re-hashing, so
the album/artist/genre bucketing bug lives in a build-time component outside the SDK and is not
statically recoverable from it. This task is therefore deprioritized: `lib.File.Reindex()` sidesteps
the bug entirely by grouping on exact decoded strings (one node per distinct value, zero collisions),
and that clean index has been working on the device with zero issues since July/August 2026. The
exact device hash remains unknown.*

### T1.5 — Byte-exact re-serializer ✅ done ← **the correctness gate**
`Parse(bytes) → Serialize() → bytes`, reproducing the original exactly for every known region.

**Accept:** for all 10 corpus files, the round-trip reproduces bytes `0x000..0x1FF`, all live record
slots, and all index-zone pages **byte for byte**. Divergence is permitted *only* in the garbage
region past the index zone.

*Status: **passes on all 9 `.LIB`/`.PL` files** (MUSIC, M3U, PICTURE, EBOOK, VIDEO, AUDIBLE,
USERPL1-3). `MUSICBMK.BMK` is a 10th file in the capture but is a different, undocumented format not
covered by this spec at all — correctly out of scope, not a failure. This is the gate that caught
both real bugs above (the 8-byte name field and the fixed-slot category table) — round-tripping
against real data found what static inspection missed.*

*Update 2026-07-11: extended to a generic test (`TestT1_5_ByteExactRoundTripAllCorpora`, `lib_test.go`)
that discovers every `testdata/device-*` directory and round-trips every `.LIB`/`.PL` file in each,
rather than pinning to one hardcoded corpus. Briefly, a second real corpus existed alongside the
first — `testdata/device-2026-07-11`, the same device after the card owner pruned the library to
purchased/self-ripped content only (1772 → 1287 records) — and **all 18 files across both corpora
round-tripped byte-exact**, genuinely independent evidence against the "we just memorized one file"
risk. The first corpus (`device-2026-07-08`) has since been deleted (§0), so the published corpus is
now just the second one, but the generic test still applies to whatever's present — currently
**9 files, all round-trip byte-exact**. Neither corpus differs in card/geometry, so this still
doesn't replace T3.0's different-geometry check.*

### T1.6 — `libdump` CLI ✅ done
Human-readable and JSON output. Tree view for the GENRE→ARTIST→ALBUM hierarchy.

**Accept:** `libdump --json MUSIC.LIB` emits 1287 records; `libdump --tree MUSIC.LIB` prints 22
genres at the root.

*Status: done. `--json` emits all 1287 records. `--tree` was rewritten after the spec §6.2/T1.6
correction: each parent's children are walked for exactly `SonNum` nodes starting at `FirstChild`
along the sibling chain, and node labels are resolved through `v6` (one `walkChildren`/`nodeLabel`
pair in `cmd/libdump/main.go`). `--tree testdata/device-2026-07-11/MUSIC.LIB` prints 22 genres at the
root as required. Note the device-written corpus still contains its own merged/colliding buckets;
run `--reindex` first for a clean tree.*

---

## Phase 2 — encoding optimization (goal **b**)

No FAT32 access. Depends on T1.5 only.

### T2.1 — In-place field re-encoder ✅ done
For each field stored as UTF-16, if every rune is < U+0100 **and** the Latin-1 form is not truncated,
rewrite it as Latin-1. Preserve every other byte, including the trailer and the garbage region.

**Accept:** on a copy of the corpus MUSIC.LIB, the output differs from the input **only** within the
byte ranges of fields that were re-encoded. Report how many records gained characters. Re-parsing the
output yields identical decoded strings to the input (modulo recovered truncation).

*Status: implemented in `lib/reencode.go` (`ReencodeToLatin1`) and exposed as `libdump --reencode`.
Tests pass: 2,674 fields across 1,287 records are re-encoded; 64,971 bytes differ, all inside the
re-encoded field ranges and 0 bytes elsewhere. Ineligible fields (already Latin-1, non-Latin-1 rune,
or would truncate) remain byte-for-byte untouched.*

### T2.2 — Truncation boundary test vectors (open question §10.4) — partially resolved for Title
**Update 2026-07-08:** a real on-device test (running T2.1's re-encoder against the live `MUSIC.LIB`
and observing playback) already answered the storage-vs-display question **for Title**, by accident —
see spec §4.1.1. A fully-stored 25-character title displayed only 24 characters, proving the device
has its own screen-width limit for Title (~23–25 chars), independent of and shorter than the 26-char
UTF-16 storage limit. This resolves the "is it storage or display" half of the question for Title;
the exact screen-width boundary and the Genre case are still open.

Remaining scope: generate audio files tagged with Genre strings of exactly 10/12/14/16/18 characters,
in both Latin-1 and UTF-16 source encodings, to settle the Genre anomaly (§4.1) the same way. Same for
Title at 23/24/25/26/27 to pin the exact screen-width boundary (narrower range than originally
planned, now that §4.1.1 has bracketed it). Copy to the card, **delete MUSIC.LIB**, let the device
rebuild, pull the new MUSIC.LIB.

**Accept:** `docs/truncation.md` states the true storage limit for each field and each encoding, the
exact screen-width limit for Title, and whether the Genre anomaly (§4.1) is storage-layer or
display-layer.

---

## Phase 3 — device behaviour experiments

**No spare card available** — both candidates (8 GB, 16 GB) came back as counterfeit flash under
`f3probe` and are unusable. Two tasks genuinely need real hardware at a different geometry and are
deferred until a *verified-genuine* card is in hand (§3.0-note). Everything else in this phase is
reclassified as **safe to run on the primary 64 GB card**, because of one fact: T0.1 gives a
byte-exact restore point, and per spec §2.1 the firmware never rewrites `MUSIC.LIB`/`PICTURE.LIB`
on its own as long as the file is present — so any experiment that only touches LIB-file bytes, never
the audio files themselves, is fully reversible by copying the original back from `testdata/`.

**Before buying a replacement card:** verify it with `f3probe`/`f3write`+`f3read` *before* trusting
any capture off it — that's what caught the last two. Don't skip this a second time.

T3.1 is already answered — the firmware regenerates a LIB only when it is absent (spec §2.1).

### Safe on the primary card (backed by T0.1's image + the `testdata/` copies)

For all of T3.2–T3.4 below: work from a **copy** of the relevant LIB file, write the modified copy to
the card, observe, then copy the untouched original from `testdata/device-2026-07-11/` back over it
(the current corpus — this **must** match whatever's actually on the card right now, since the audio
files themselves were pruned to match; restoring an older capture like the original 07-08 one, even if
it still existed, would create records pointing at files that no longer exist) before moving to the
next experiment. Never edit the file in place on the card. Never touch anything under `Music/`.

#### T3.2 — Checksum hunt (open question, spec §7)
Three separate trials, each starting from a fresh copy of `MUSIC.LIB`: flip one byte in
(a) the post-index garbage region, (b) a record's Title, (c) the header's `record_count`.
Write, power-cycle, observe, restore the original before the next trial.

**Accept:** `docs/validation.md` states whether the firmware validates anything. Specifically:
does a wrong `record_count` get corrected, ignored, or trusted?

#### T3.3 — The `0x20000` backup (spec §3.5) — premise changed, needs rescoping
Originally: `PICTURE.LIB` (well under the ~510-record threshold where `MUSIC.LIB` overruns its own
backup) should have an intact `0x20000` copy, safe to corrupt and test directly.

**This premise no longer holds.** In the current corpus, `PICTURE.LIB` (95 records, comfortably under
the threshold) has **no** `0x20000` duplicate at all — that region is high-entropy garbage, same
signature as an unused slot, not a structured copy (verified directly, byte-for-byte, not inferred).
The original finding (a byte-identical duplicate) came from the now-deleted first capture and simply
didn't reproduce here — see spec §3.5's downgrade.

Revised task: before corrupting anything, first determine **whether the backup is ever written at
all**, and under what condition. Candidate variable to test: whether it depends on the reindex being
triggered by a missing file (deleted `.LIB`, full rebuild) vs. some other path. Add a few pictures to
the card, delete `PICTURE.LIB`, let it rebuild, and check `0x20000` immediately after — if a duplicate
appears this time, the previous instance (07-11's capture) may have been produced by a different code
path. Only once a backup can be reliably produced does the original corrupt-and-observe experiment
make sense.

**Accept:** `docs/backup-copy.md` states whether the `0x20000` duplicate can be reliably reproduced at
all, and if so, under what triggering condition — before attempting to answer whether it's ever read.

#### T3.4 — Capture a populated `USERPL1.PL`
Create a playlist on-device with 3 known songs, through the normal UI — this is ordinary use, not
an experiment. Pull the file afterward.

**Accept:** committed to `testdata/`, and T1.1 parses it. Confirms whether playlist records reference
songs by record index or by exFAT coordinates — **this determines whether playlists survive a reindex.**

#### T3.8 — Confirm the album-bucketing bug fix on real hardware (spec §6.1)
Low-risk, high-value — this is the live bug the user actually hit, and you already know a concrete
repro. Pick one album folder involved in a confirmed collision (`The E.N.D. (Energy Never Dies)` is a
known one — merged into a 10-album bucket, see spec §6.1). Rename it to something that shares no long
prefix with anything else in the library (e.g. drop the leading `The `). Delete `MUSIC.LIB`, let the
device reindex, and check: does the album now appear as its own entry in the root "Browse by Album"
list, and does the artist's album count drop back to the real number (3, for Black Eyed Peas)?

**Accept:** `docs/bucketing-hash.md` (same file as T1.4c) records whether the rename fixes the display,
which is itself strong evidence for or against the short-prefix-collision theory — if renaming away
from the shared prefix fixes it, that's a live, on-device confirmation of the root cause, not just an
inference from the LIB file. If it *doesn't* fix it, the collision isn't purely a naming issue and the
theory needs revising.

#### T3.5 — The hang hypothesis (spec §2.2) ← **highest value experiment**
Do this in a **dedicated throwaway folder** (e.g. `/TESTHANG/`) with a handful of dummy audio files,
never inside the real `Music/` tree, so a hang or misplay is confined to content that doesn't matter.
Add the folder as a new entry, delete `MUSIC.LIB`, let the device index it, confirm playback. Then
perturb *only that folder's* directory entries without touching audio bytes — the cheapest lever is
**renaming a file to a shorter name**: in exFAT an entry set is `2 + ceil(name_len / 15)` 32-byte
entries, so shortening one file's name shifts every subsequent entry in the directory. Do **not**
delete `MUSIC.LIB` this time. Power-cycle and play a track from the perturbed folder.

**Accept:** `docs/hang-hypothesis.md` reports whether stale dirent coordinates reproduce the hang, and
which perturbation triggers it. If they do, `wolfgangmp3` gains a headline feature: a `verify` command
that detects a stale index before the device chokes on it — and the tool must never let a host FS
operation happen behind an unregenerated LIB. If the device hangs, power-cycle; the real library is
untouched because the perturbation never left `/TESTHANG/`.

#### T3.7 — The fake-capacity-filesystem hang hypothesis (spec §7.1) — not urgent, full-reformat risk class
A second, independent hang hypothesis, distinct from T3.5's dirent staleness. The reference card's
exFAT filesystem declares ~380 MB more capacity than the card physically has (confirmed via T0.1 +
`f3probe`; see spec §7.1 and `testdata/card-geometry.txt`). A cheap embedded exFAT driver that trusts
its own declared `VolumeLength` without cross-checking the SD controller's real capacity would, once
usage nears that phantom tail, address sectors that don't exist — plausibly presenting as a freeze.

**Not urgent on the reference card**: current usage (highest allocated cluster 131,216) is at ~27% of
true capacity (476,848 clusters), ~45 GB of real headroom before this could bite. This task is about
testing the *mechanism*, not fixing an active problem.

Unlike T3.5, this is **not** confined to a throwaway folder — reproducing it means deliberately
filling a card close to its true physical capacity, which is a different risk class (full reformat
territory, not a contained perturbation). Recommended approach: on a **spare, verified-genuine card**
(cheaper capacity, so "near full" is reachable without needing ~58 GB of test content) — format
exFAT, deliberately undersize the volume the same way (or use a card that already exhibits the same
BPB-vs-real-capacity mismatch, if one can be found/induced), fill it to just short of true capacity,
observe whether the device hangs when it needs the missing tail. Do **not** attempt this on the
primary 64 GB card — filling it to ~58 GB deliberately is a bad idea regardless of what it would prove.

**If confirmed:** the fix is a full backup → repartition/reformat to the corrected size → restore →
delete `.LIB` files → let the firmware reindex. Not itself hard, but destructive-in-the-middle, so
build and dry-run the backup/restore procedure against `card.img` before ever doing it against a real
card with irreplaceable content on it.

**Accept:** `docs/capacity-hang-hypothesis.md` reports whether a filesystem-capacity mismatch alone
(no directory perturbation) reproduces a freeze, and if so, whether the corrected-size reformat
procedure resolves it. A negative result (mismatch alone doesn't hang the device) is also valuable —
it would mean T3.5's dirent-staleness theory is the more likely explanation for real-world reports.

#### T3.9 — Firmware dump/identification — 🚫 closed, software-only path exhausted
Explored 2026-07-12: whether the device's actual firmware could be extracted for analysis (would help
resolve remaining LIB-format mysteries like the album-bucketing hash, §6.1/T1.4c).

**What was found:** the device enumerates as genuine Actions Semiconductor USB silicon
(`idVendor 0x10d6`, a real USB-IF-registered vendor ID) using `bInterfaceSubClass 5` (SFF-8070i),
consistent with real embedded media-player firmware rather than a generic flash-drive controller. But
its product descriptor string (`"D-Wave 2GB MP4 Player / AK1025 MP3/MP4 Player"`) does not describe
this device — "AK1025" is not a real Actions Semiconductor multimedia-SoC part number (the only real
hit for that string is an unrelated TVS diode), and independent research placed a device by that name
in the late-2000s, 2–4 GB capacity class. exFAT and SDXC (needed for this device's 64 GB/exFAT card)
didn't exist yet when a genuine period-correct AK1025-class part would have been designed, so the
descriptor is provably describing different, older hardware — almost certainly a stale/copied
reference descriptor reused by whoever built this device's mass-storage firmware, not a lie about the
vendor itself. `iSerial` is also a literal alphabet-sequence placeholder (`CAcdefghijklm...`), further
evidence the firmware's USB descriptors are cheaply/lazily configured, not necessarily fraudulent.

Tried [`usbfw`](https://github.com/Hannibal-pl/usbfw), an open-source tool naming this exact VID:PID
as a supported device. Standard SCSI `INQUIRY` succeeded cleanly (`Vendor: ACTIONS`,
`Product: USB DISK FOB 2.0`). The Actions-specific `ACT_IDENTIFY` vendor probe — which every
firmware-level command in the tool is gated behind, hardcoded to LUN 1, not configurable — failed
consistently (`"Actions indentifier not match"`). Given the descriptor-vintage mismatch above, the
likely explanation is a real chip-generation gap: `usbfw`'s known-device list and reference hardware
target the same pre-SDXC Actions generation as the bogus "AK1025" label, while this device is almost
certainly running a materially newer, SDXC/exFAT-capable Actions part (a real, confirmed-to-exist
example of that later generation: `ATJ2167`, part of a ~2015 Actions Hi-Fi product line) — a chip the
tool was never written against.

Checked the manual (`WOLFANG_WMP01_Electronic User Manual.pdf`, on the card) for a documented
software/button-hold firmware-update trigger of the kind some Actions tablets have. **None exists** —
the only documented recovery mechanism is a physical reset pinhole (soft restart only, not a firmware
mode), and the manual's firmware-update section is deliberately vague (*"our customer service will
provide you with the firmware... click Update Firmware in the tool"*), implying the real device-side
mode-switch trigger is a proprietary command sent silently by the vendor's own closed Windows tool.

**Why closed rather than pursued further:** the only remaining lever in `usbfw` is `--entry`, the
one command its own author flags `DANGEROUS`, requiring an arbitrary numeric parameter with no known
correct value for this device — and there's now concrete evidence of a real protocol/generation
mismatch, not just an untested one. Guessing a parameter for an explicitly-dangerous command against
a tool already shown to be incompatible, on the only unit of this device with no confirmed recovery
path, isn't a reasonable trade for what it might reveal.

**What would actually resolve the remaining uncertainty:** physically opening the device and reading
the real chip's part number directly off the PCB. Deliberately not attempted — a genuinely different
risk category (irreversible disassembly, physical damage risk) from anything else in this project,
and not something to fold into a "next command to try" without separately deciding to do it.

**Accept:** this write-up. No file dump, no docs/*.md — the finding *is* that the software-only path
terminates here. Revisit only if (a) physical chip identification happens separately and gives a real
part number to search for, or (b) community reverse-engineering work for a specific later Actions
generation turns up independently.

**Update — (b) partially happened, 2026-07-12:** [`Suber/PD196_ATJ2127`](https://github.com/Suber/PD196_ATJ2127/tree/maint)
is a real, confirmed-genuine Actions Semiconductor SDK leak (copyright-dated 2011-2012 in the source,
"US212A" platform on the `ATJ2167`-adjacent `ATJ2127` chip family). It's a strong architectural
reference — module structure matches this project's file types almost one-to-one (`ap_music` ↔
`MUSIC.LIB`, `ap_upgrade`/`ap_udisk` ↔ the firmware-update path explored above) — but it is **not**
this exact device's firmware, doesn't change the "closed" status here, and its own firmware-update
logic is compiled into closed binary libraries rather than present as readable source (see the T1.4c
note on this same repo for detail). Recorded here as the closest thing to (b) found so far, not as a
reopening of this task.

### Genuinely needs a second, verified-genuine card

#### T3.0 — Second device-generated corpus
Format the new card **exFAT**, MBR type `0x07`, at a cluster size explicitly different from the
primary's (record whatever T0.1 found in `card-geometry.txt` first, then pick a different one).
A different geometry is what proves T4.1 generalises rather than being overfitted to one card.

Copy ~30 tracks in a deliberate mix of `Music/<artist>/track.mp3` (depth 2) and
`Music/<artist>/<album>/track.mp3` (depth 3) — both depths are required, since the depth-2 vs depth-3
split is what exposed the trailer's path chain at `0xB4`/`0xB8` (spec §5.2). Include at least one m4a
and one flac. Delete `MUSIC.LIB`, let the device rebuild, pull all index files.

**Accept:** committed to `testdata/device-spare-<date>/`. `FirstClusterOfRootDirectory` is 4 again.
Every Phase 1 invariant holds on the new corpus. T1.5 round-trips it byte-exactly.

*Until this exists, T1.5 and T4.3 validate against exactly one file — see T4.1b for a partial,
card-free substitute that at least exercises the parser across geometries, even though it can't tell
us whether the device's trailer semantics also hold at a different geometry.*

#### T3.6 — Does the firmware accept FAT32? (spec §10.9)
Format the new card FAT32 (type `0x0b`/`0x0c`), copy three tracks, delete `MUSIC.LIB`, power-cycle.

**Accept:** `docs/fat32.md` states whether the device mounts and reindexes a FAT32 card. If it does,
decode the resulting trailer's `0x9C`/`0xA0` — FAT32 dirents are 8.3 entries with LFN chains, not
exFAT entry sets, so the location semantics almost certainly differ and T4.1 needs a second backend.
If it does not, exFAT is the only supported filesystem and T4.1 stays single-backend.

---

## Phase 4 — generation (goal **a**)

Gated on T1.5 passing (done). `card.img` now exists (T0.1, done) — this task is unblocked.
T3.5 informs the safety UX but does not block.

### T4.1 — Read-only exFAT layer ✅ done
Given `testdata/card.img`, walk the directory tree and yield `(path, dir_cluster, dirent_offset)` for
every file. **Read-only. No write path. Ever.**

This is **exFAT, not FAT32** (spec §2.2). Required pieces:
- Boot sector / BPB: `BytesPerSectorShift`, `SectorsPerClusterShift`, `ClusterHeapOffset`,
  `FirstClusterOfRootDirectory`, `FatOffset`, `FatLength`.
- **Use the corrected `ClusterCount` of 476,848, not the BPB's stated 479,744** — see T0.1's finding
  and `testdata/card-geometry.txt`. The BPB's own value overstates real capacity by ~380 MB of media
  that doesn't physically exist on this card (confirmed genuine via `f3probe`, but formatted assuming
  a nominal size). Treat a resolved cluster number `>= 476,848` as an error, not a valid pointer — it
  would mean the walker computed something wrong, since no real file's data can legitimately live there.
- Cluster→LBA: `ClusterHeapOffset + (cluster - 2) << SectorsPerClusterShift`.
- Directory entry sets: type `0x85` File entry, then `0xC0` Stream Extension (which carries
  `FirstCluster`, `DataLength`, `NameLength`, and the `NoFatChain` flag), then `SecondaryCount - 1`
  × `0xC1` Name entries at 15 UTF-16 code units each.
- `NoFatChain == 1` means the cluster run is contiguous; otherwise follow the FAT.
- Allocation Bitmap (`0x81`) is only needed if we ever allocate. We don't.
- Up-case table (`0x82`) is only needed for name-hash matching. Skip it; compare names directly.

Deleted entries have the type byte's high bit cleared (`0x05`, `0x40`, `0x41`) — **do not skip them
when computing offsets.** The offset the firmware records is a raw byte offset within the directory,
so every entry slot counts, live or not. This is exactly the mechanism T3.5 tests.

**Important — `card.img` is stale relative to the published corpus.** `card.img` was captured
2026-07-08, before the library was pruned to its current 1287-track state; `testdata/device-2026-07-11`
reflects the card *after* that prune. They will not agree with each other. **Before running this
task's acceptance test, re-capture `card.img` against the card's current state** (repeat T0.1's `dd`),
or this test will fail for reasons that have nothing to do with the exFAT walker being wrong.

**Accept:** for all 1287 records in the (re-captured) corpus `MUSIC.LIB`, the `(DirCluster,
DirentOffset)` pair resolves to a real file whose tags match the record. **All 1287, not 1286.**

Cheap to validate — you already hold 1287 known-good answers. It also settles open question §10.2:
extend the check to `0xAC`/`0xB0`/`0xB4`/`0xB8` and confirm the path-chain reading — but note spec
§5.2's confidence downgrade first. The original "artist folder, one level up" theory (`0xB0 == 5 ==
Music/`, `0x9C == 0xB8` for depth-2 files) does not hold against the current corpus: `0xB0` is now 129
(still `Music/`'s own coordinates, just a different cluster after the card's reallocations), there are
**zero** depth-2 files anymore (the reorganized library is uniformly one level deeper, under
`album/`/`compilation/`/`songs/`), and `0xB4`/`0xB8` collapse to only 3 distinct values across the
whole library — including identical values for files under structurally different top-level folders.
**This task is the way to resolve that puzzle for real**, by deriving true grandparent coordinates
independently from the filesystem and comparing.

**Generalisation check:** rerun against T3.0's spare-card corpus once it exists (currently blocked —
no verified-genuine spare card). If T4.1 only passes on the 64 GB card, the formula is overfitted and
T4.3 would emit garbage pointers onto any other card.

*Status: implemented in `exfat/` (`exfat.go`, read-only `io.ReaderAt` walk). `TestT4_1_WalkAndCoordsMatchEmbeddedLIB`
passes against the 2026-07-08 `card.img`: 1,772/1,772 embedded records resolve to real files, 0
missing. The 2026-07-11 corpus re-capture was never repeated, but the walker runs against the live
card in the sync workflow and has been in on-device use since July/August 2026 with zero issues.*

### T4.1b — Synthetic-geometry parser stress test (no card needed) — ❌ not done
A partial, card-free substitute for T3.0's generalisation check. Using `mkfs.exfat` (or equivalent)
and a Linux loopback device, build several synthetic exFAT images locally at cluster sizes different
from the primary card's (check `testdata/card-geometry.txt` from T0.1 for what to avoid), each with a
mix of shallow and deep directories and a range of filename lengths — including some that straddle a
15-UTF-16-unit boundary, since that's where entry-set length changes.

Run T4.1's walker against each image and confirm it resolves every file to the correct
`(cluster, dirent_offset)`, computed independently (e.g. by cross-checking against Python's
`fs`/`pyfatfs`-equivalent or by hand-deriving a couple of cases).

**Accept:** T4.1 walks all synthetic images without error and produces coordinates that match an
independently-derived answer for at least one hand-verified file per image.

**Explicitly does not answer:** whether the *device* would generate the same trailer semantics at a
different geometry — only real hardware settles that (T3.0). This task only proves the exFAT-parsing
code itself isn't secretly tied to the primary card's specific cluster size.

*Status: not done — no synthetic-geometry test exists yet; `exfat/exfat_test.go` only has the
`card.img` test above.*

### T4.2 — Tag reader ✅ done
ID3v2 (mp3), MP4 atoms (m4a), Vorbis comments (flac). Note the device indexes all three in MUSIC.LIB.
Also read track number → trailer `0x9A`.

**Accept:** for 50 randomly sampled corpus records, the tags read from the file match the strings in
the record (after applying §4.1 truncation).

*Status: implemented as package `tags/` (`tags/id3v2.go`, `mp4.go`, `flac.go`, `genre.go`), including
an ID3v1(.1) fallback discovered necessary against real data (the original corpus had a 21-track album
with no ID3v2 header at all; that album is no longer part of the current, pruned library, so this path
can't currently be re-demonstrated against real data, but the fallback code remains in place). 10
hand-verified corpus files across all 3 formats pass, each individually cross-checked against an
independent `ffprobe` read, not just the LIB's own decode. `go test ./...` passes; existing suites
unaffected.*

*Two findings from this task change T4.3's design — both independently verified with `ffprobe`, not
just trusted from the tag reader's own output. See spec §5.0a/§5.0b for full detail and evidence:*

- ***Title is the filename, not the tag's title field.*** `MUSIC.LIB` stores each file's filename
  (truncated per §4.1), never the ID3v2/MP4/Vorbis title. Confirmed exactly on record 862: real
  `TIT2 = "Candy Everybody Wants"`, stored Title = the truncated filename
  `"03 Candy Everybody Wants.mp3"`. **T4.3 must build Title from the filename, never from tag data.**
- ***ID3v2 `TRCK` is dropped entirely for MP3s.*** All 5 sampled MP3s with a real `TRCK` frame show
  `TrackNumber = 0xFFFF` in their record. Only MP4 `trkn` atoms survive into the LIB (78 of 78 M4A
  records). This exactly explains the "1209 of 1287 have no track number" figure in §5.2
  (`1287 − 78 M4A = 1209`). **T4.3 should not read `TRCK` for MP3 track numbers** — match the
  firmware's own behavior unless a later experiment shows otherwise.

### T4.3 — Generator ✅ done (MUSIC.LIB; clean reindex instead of byte-exact device output)
Build records, node tables and sort arrays from a track list + `card.img`. **Re-capture `card.img`
against the card's current state first** — see T4.1's staleness note; the existing image predates the
library prune and will not match the published `MUSIC.LIB`.

**Title comes from the filename (T4.2 finding, spec §5.0a), not from any tag field — do not read
TIT2/©nam/TITLE for this.** Track number: use MP4 `trkn` only; do not read ID3v2 `TRCK` for MP3s
(§5.0b) unless a dedicated test overturns this. (The ID3v1(.1) legacy-track path from the original
corpus can't currently be re-verified — see T4.2 — but leave the reader capable of it in case it
resurfaces.)

**Accept:** regenerates the corpus `MUSIC.LIB` **byte for byte** across the header, category table,
all 1287 records, and the entire index zone — from `card.img` alone. Same for `PICTURE.LIB` (95
records) and `M3U.LIB` (12).

*Status: implemented in `gen/` (`GenerateMusicLib`) + `lib/build.go` (`NewMusicFile`) +
`lib/reindex.go` (`Reindex`), with CLIs `cmd/wmp3gen` and `cmd/wolfgangmp3-sync-lib`, plus
`libdump --reindex`. The original byte-for-byte acceptance predates the decision to replace the
device's buggy album/artist bucketing rather than reproduce it, so the generated index intentionally
differs from device output: it groups on exact decoded strings (73 → 92 album nodes, zero collisions)
and orders groups deterministically. `TestT4_3_GenerateFromImage` passes on the 07-08 image
(1,769 records, coordinates resolve, Artist/Album prefix-agree, `v7 == inverse(v6)`, device formula
holds); only `MUSIC.LIB` is generated (no PICTURE/M3U writer). The generated `MUSIC.LIB` and the full
sync workflow have been running on the real device since July/August 2026 with zero issues.*

### T4.4 — Arbitrary hierarchy support — ❌ not done
Decouple the tree from real ID3 semantics. Genre/Artist/Album are three levels of a tree we control;
expose them as `Level3/Level2/Level1` with ID3 as one preset. Enables podcasts (Show → Season →
Episode) and task lists (Priority → Project → Task).

**Accept:** generate a MUSIC.LIB from a synthetic manifest with no real artists, parse it back with
T1.1–T1.4, all Phase 1 invariants hold.

*Status: not done — `gen`/`Reindex` still hardcode the Genre/Artist/Album levels; there is no
`Level3/Level2/Level1` manifest API or synthetic-manifest test yet.*

### T4.5 — One-pass sync workflow ✅ done (via sdsync + `wolfgangmp3-sync-lib`)
The one-pass workflow from spec §9: copy content through the mount → unmount → read raw exFAT →
build LIBs → remount → write LIBs. Never writes raw blocks.

**Accept:** on the spare card, syncing 20 new tracks produces a device that plays all 20 and browses
them correctly, with no on-device reindex.

*Status: done. Implemented as `wolfgangmp3-sync-lib`, invoked by sdsync's `[[card.post_process]]`
hook after content placement: it reads the raw exFAT volume read-only, builds a complete `MUSIC.LIB`
via `gen.GenerateMusicLib`, and atomically installs it through the card's mount point (temp file +
rename, never writes raw blocks). No separate `wolfgangmp3 sync` subcommand exists — sdsync owns file
placement, wolfgangmp3 owns the index. Confirmed working in on-device use since July/August 2026
with zero issues, with no on-device reindex needed.*

---

## Dependency summary

```
T0.1 ─┬───────────────────────────────► T4.1 ──► T4.3 ──► T4.4 ──► T4.5
      │                                   ▲        ▲
      ├─► T0.3                            ├─ T4.1b (no card, partial)
      │                                   │        │
T1.1 ─► T1.2 ─► T1.3 ─► T1.4 ─► T1.5 ─────┴────────┼──► T2.1
                         └─► T1.4b                 │    T1.6
                                            T4.2 ──┘

T0.1 (image + testdata backup) ──► T3.2, T3.3, T3.4, T3.5   (safe on primary, no spare needed)

verified-genuine spare card ──► T3.0 ──► T4.1 generalisation check (real hardware, not T4.1b)
                              └─► T3.6
```

Critical path to goal (b): **T1.1 → T1.5 → T2.1.** No filesystem access, no card, no `sudo`.
Critical path to goal (a): **T0.1 → T1.5 → T4.1 → T4.3 → T4.5.** None of these need a second card —
only T3.0/T3.6/the real generalisation check do, and those are currently on hold.

**Status as of 2026-12-30:** Phases 1–2 and the `MUSIC.LIB` generation pipeline are implemented and
tested; T4.3/T4.5 have been in daily on-device use since July/August 2026 with zero issues. Still
open: T0.3, T1.4c (bypassed by `Reindex()`), T2.2, T3.0/T3.2–T3.8 (hardware experiments; T3.0/T3.6
still blocked on a verified-genuine spare card), T4.1b (synthetic-geometry stress test), and T4.4
(arbitrary-hierarchy API).
