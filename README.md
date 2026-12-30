# wolfgangmp3

A Go library and CLI for the `.LIB` index file format used by WOLFANG WMP01-class MP3 players
(also sold as CocoBear, Yoton, and other rebrands — believed to share one OEM firmware; reports as
`D-Wave 2GB MP4 Player / AK1025 MP3/MP4 Player` over USB). The format is **undocumented and
reverse-engineered from real device output** — see [`LIB_FORMAT_SPEC.md`](LIB_FORMAT_SPEC.md) for
the full specification and evidence.

## Why

These devices index music via a set of binary `.LIB` files (`MUSIC.LIB`, `PICTURE.LIB`, `M3U.LIB`,
…) that the firmware builds by scanning the SD card. Two things make hand-generating these files
worthwhile instead of just letting the device reindex:

1. **The firmware trusts an existing `.LIB` file** — it only rebuilds one that's missing. A
   correctly-built file is authoritative, not just a cache.
2. **Records address audio by raw exFAT coordinates** (directory cluster + dirent byte offset), not
   by path or filename. This is fast for the firmware, but means the index silently breaks if
   anything on the host side rewrites directory entries — and it means a generator needs to read
   the raw filesystem, not just the mounted one.

The end goal is a tool that writes **content and index together in one pass**, so the device never
needs to do its own (slow) reindex — and, since the firmware doesn't care what the Artist/Album/Genre
labels actually mean, arbitrary browse hierarchies become possible: podcasts, LLM-generated audio,
task lists, anything organized as a three-level tree.

## Status

| Goal | What it is | Status |
|---|---|---|
| Reader | Parse every `.LIB`/`.PL` file, byte-exact round-trip | ✅ done ([`lib/`](lib/)) |
| (b) Encoding optimization | Re-encode UTF-16 fields to Latin-1 to roughly double the stored character budget | ✅ done |
| Tag reader | ID3v2, MP4 atoms, Vorbis comments | ✅ done ([`tags/`](tags/)) |
| (a) Full generator | Build `MUSIC.LIB` from a raw exFAT read + tags, with a clean collision-free browse index | ✅ done — [`gen/`](gen/), [`exfat/`](exfat/), [`cmd/wmp3gen`](cmd/wmp3gen), [`cmd/wolfgangmp3-sync-lib`](cmd/wolfgangmp3-sync-lib); in on-device use since July/August 2026 |
| Reindex | Rebuild a `MUSIC.LIB` index zone with exact-string grouping, bypassing the firmware's album/artist collision bug | ✅ done — `lib.File.Reindex`, `libdump --reindex`; in on-device use since July/August 2026 |

See [`TASKS.md`](TASKS.md) for the full, dependency-ordered task breakdown, including what's
blocked on hardware (a verified-genuine spare SD card) versus what's runnable right now.

## Usage

```sh
go build ./...
go test ./...

# Inspect a real .LIB file
go run ./cmd/libdump --json MUSIC.LIB
go run ./cmd/libdump --tree MUSIC.LIB       # GENRE → ARTIST → ALBUM browse hierarchy

# Re-encode UTF-16 fields to Latin-1 where lossless (goal b)
go run ./cmd/libdump --reencode out.LIB MUSIC.LIB

# Rebuild the browse index with clean, collision-free grouping
go run ./cmd/libdump --reindex out.LIB MUSIC.LIB

# Generate MUSIC.LIB from a card's raw exFAT volume (read-only walk; never writes raw blocks)
go run ./cmd/wmp3gen --image /dev/sda1 --root Music --out MUSIC.LIB

# Post-sync wrapper called by sdsync: generate and atomically install MUSIC.LIB via the mount
go run ./cmd/wolfgangmp3-sync-lib --device /dev/sda1 --mount /run/media/you/CARD --root Music
```

## Package layout

- **`lib/`** — the container format: header, category table, records, index zone (sort arrays +
  browse-tree node tables). `Parse` → `Serialize` round-trips every known byte exactly; this is the
  correctness gate the whole project depends on. Also contains `Reindex()` (clean index rebuild),
  `ReencodeToLatin1()` (T2.1), and `NewMusicFile()`.
- **`tags/`** — reads ID3v2 (mp3), MP4 atoms (m4a), and Vorbis comments (flac) directly from audio
  files, used by the generator to build fresh records (and cross-checked against device output).
- **`exfat/`** — read-only exFAT volume walker yielding each file's raw `(DirCluster, DirentOffset)`
  coordinates plus path info; never writes to the volume.
- **`gen/`** — builds a complete, indexed `MUSIC.LIB` from a raw exFAT volume + tags.
- **`cmd/libdump/`** — CLI built on `lib/`: JSON dump, browse-tree view, T2.1 re-encoder, and reindex.
- **`cmd/wmp3gen/`** — generate `MUSIC.LIB` offline from an image or block device (read-only).
- **`cmd/wolfgangmp3-sync-lib/`** — post-sync wrapper for sdsync: generate and atomically install
  `MUSIC.LIB` through the card's mount point (never writes raw blocks).

## Test data

`testdata/device-2026-07-11/` is a complete, real capture of all ten index files from a physical
device — the ground truth every test in this repo is verified against. It's a small library (1287
tracks worth of metadata; no actual audio) curated to only purchased/self-ripped content.

`testdata/card.img` (a full raw exFAT image of the SD card, used by the exFAT/generator tests) is
intentionally not published — it's 58 GB and mostly irrelevant to the format itself. See
[`TASKS.md`](TASKS.md) T0.1/T4.1 if you're extending this project and need to regenerate one.

## Format confidence

The spec marks every claim 🟢 confirmed, 🟡 probable, or 🔴 speculative. Nothing here is
vendor-documented — it's derived entirely from real device output, cross-checked against a second,
independently-generated capture where possible, and revised in place (with an errata log) whenever
new evidence contradicted an earlier finding. Read [`LIB_FORMAT_SPEC.md`](LIB_FORMAT_SPEC.md) §0
before trusting any of it on hardware you care about.

## License

Not yet decided.
