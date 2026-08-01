# Reverse-engineering a $20 MP3 player's index format with Claude

I have a WOLFANG WMP01 — the kind of no-name MP3 player that shows up under a dozen different brand
names (CocoBear, Yoton, whatever the reseller feels like that week) with a 64 GB microSD slot and a
tiny screen. It's cheap, it plays music, and it has one deeply annoying property: every time you plug
it in and change anything on the SD card, it disappears for a while to "reindex," rebuilding a set of
files called `MUSIC.LIB`, `PICTURE.LIB`, and so on. Add fifty songs, wait two minutes. Rename one
folder, wait two minutes.

There's no documentation for this format anywhere. No vendor spec, no GitHub project with more than a
passing mention. So instead of opening a hex editor myself, I opened a Claude Code session, handed it
the files, and started asking questions. What follows is what Claude found — I supplied the device,
the physical access, the judgment calls, and the "does this actually work" testing; the sustained
byte-level analysis, the Go implementation, and most of the individual discoveries below are Claude's.

The whole thing — from a raw hex dump with zero documentation to a tested Go library, a write path
validated on real hardware, and a written specification detailed enough to catch its own mistakes —
happened inside roughly one to two 5-hour Claude session windows. I want to get into *what* was found,
but the pace it happened at is honestly the more interesting part, and I'll come back to that at the
end.

## Starting from a hex dump

The first real file — 1.5 MB, mostly zeroes — broke down fast under inspection. An 8-byte magic
string, a handful of `uint16`s, then something that looked like a table of short ASCII names
(`ALLSONG`, `ARTIST`, `GENRE`) each followed by more numbers, then a wall of 256-byte records
starting with a UTF-16 byte-order mark. That's the skeleton of pretty much every serialization format
that's ever existed, and Claude had it sketched out within the first few minutes of looking at the raw
bytes.

The details took longer, and several early guesses were simply wrong — which is exactly where things
got interesting. The category table entries looked like 16-byte names at first glance, plausible,
until a second real file made the numbers stop making sense. They were actually 8-byte names; four of
the following `uint16` fields had been misread as part of the name string. A boundary byte that looked
like a record separator in the first sample turned out to be ordinary leftover flash content once a
second sample showed different values in the same position. Claude caught both of these itself, later,
by writing a Go test that parses a file and re-serializes it, then diffing the result against the
original byte for byte — a mistaken field boundary doesn't just look wrong on inspection, it makes the
round-trip fail outright. That test became the project's actual correctness gate: static reading finds
plausible structure, but only round-tripping against real files catches whether the structure is
*right*.

## The container is generic — and so is the corruption

Once the container format was solid, a pattern emerged: every `.LIB` type — music, pictures,
playlists, ebooks — uses the exact same 256-byte-record scheme, just with different field semantics.
Good news for a parser: one generic reader handles all of them. Less good news: capacity is fixed
regardless of content. A library with one song and a library with two thousand songs are both
*exactly* the same file size — the difference is just how many of the fixed-size slots are "live"
versus leftover garbage from whatever was in that flash region before. A naive parser that scans for
what looks like a valid record instead of trusting an explicit record count will happily decode stale
ghosts from a library that existed months earlier — which is precisely the bug an early version of
this analysis had, before a second real capture exposed it.

## The part that actually matters: no filenames, no paths

The single biggest structural discovery took the longest to land, and it reshapes what a generator
for this format even has to do. A music record stores a title, artist, album, genre — and nothing
else that identifies *which file it is*. No path. No filename in most fields (the Title field, it
turns out, is populated from the filename, not from the ID3 tag — a separate surprise Claude
confirmed by independently re-reading the real ID3 tags with `ffprobe` and comparing). Instead, buried
in an unlabeled numeric trailer, sat a pair of 32-bit values that, after cross-referencing against
real directory listings, resolved to a raw filesystem cluster number and a byte offset within that
directory's entry table.

The device locates your music by jumping directly into the filesystem's own bookkeeping structures.
Confirming this meant realizing the target filesystem was exFAT rather than FAT32 — and once that
clicked, several previously-inexplicable numbers snapped into place at once: root-level files
consistently pointed at cluster 4, which is *exactly* where exFAT's spec says the root directory
lives once you account for the two clusters reserved ahead of it. That's not a coincidence a parser
could produce by accident; it's the signature of a real, raw filesystem pointer, and it's the kind of
detail that's easy to miss unless you're systematically asking "does this number mean something, or
is it noise" about every single field.

The consequence is uncomfortable: a generator for this format can't just write files onto a mounted
SD card and call it done. It has to read the raw exFAT directory structures to learn exactly where
each file's directory entry physically sits, because that's what the device actually indexes by. And
it means the reverse of that is also true — anything that rewrites directory entries on the host side
(a filesystem repair tool, certain kinds of file management, even some metadata writes) can silently
invalidate the entire library without touching a single audio file. That's a genuinely plausible
explanation for a class of freeze reports from other owners of this device family: a stale pointer
into a directory table that's since shifted underneath it.

## A scare that turned out to be informative

Midway through, imaging the SD card for offline analysis produced a file 380 MB shorter than it
should have been. That's the exact shape of a symptom this project had already seen once: counterfeit
flash that reports a fake capacity. Two separate spare cards bought for testing had already failed
that check outright.

This time the card itself checked out as genuine — real capacity matched what it announced. What
didn't match was the *filesystem's own metadata*, which claimed slightly more space than physically
existed, almost certainly because whatever tool formatted these devices at the factory assumed a
round nominal number instead of asking the controller what was actually there. Claude worked through
this live, cross-checking the kernel's own partition warnings against the filesystem's boot sector and
the actual allocation bitmap before concluding it was harmless in this specific case — the real data
on the card sat at about a quarter of true capacity, nowhere near the phantom region. But it's a
second, completely independent explanation for device hangs, distinct from the stale-index theory
above: fill a card close enough to its labeled capacity and a firmware that doesn't double-check the
filesystem's own numbers against the hardware could plausibly wander off the edge of real media.

Neither theory is confirmed yet. Both are documented as open, falsifiable hypotheses rather than
conclusions — Claude was consistently conservative about this throughout, marking every claim in the
spec as confirmed, probable, or speculative rather than letting a good story get ahead of the evidence.

## What's still a mystery

Not everything resolved. The index also carries several arrays whose job is clearly to support
alphabetical browsing — but the exact sort key producing that order resisted every test: title,
artist, album, genre, track number, in every case-sensitivity and punctuation-handling variant tried.
One array turned out to have no identifiable purpose at all — a valid, distinct permutation of every
song in the library, referenced by nothing else in the file, doing nothing detectable.

One real win came when Claude redid that same analysis from scratch against a second, later capture
of the library: for a subset of files with reliable track-number tags, the order within an album
turned out to be exactly ascending track number — including correctly interleaving a two-disc release
by track across both discs. Small, but real, and it only showed up because the second dataset happened
to contain the kind of test case the first one didn't. That's the same lesson as the very first bug,
recurring at a much later stage of the project: a second independent sample doesn't just confirm old
findings, it finds new things the first sample couldn't.

## Turning the tool on my own library

Somewhere in the middle of this, the parsed metadata turned into an unplanned side project. I asked
Claude to look for anything in my own music library that clearly wasn't a personal CD rip or purchase
— leftover text files, telltale folder-naming patterns, that kind of thing — alongside anything with
missing tracks that had gone unnoticed for years. It built a reasonably thorough audit out of data it
had already had to fully understand for entirely unrelated reasons, and I spent an evening actually
cleaning the library up based on it. Not a reverse-engineering finding, but the kind of payoff that
shows up once a data format stops being a black box.

## Where this leaves things

The read side of this format — parsing every field, round-tripping every byte back to an identical
file, verified against two independently-generated real captures — is done and tested. A narrow write
feature (re-encoding text fields to a more compact form, entirely in place) works and is verified on
real hardware. The full write path — generating a complete, valid index from a track list without
ever touching the device's own indexer — is the next milestone, gated on exactly the raw-filesystem
work the path-chain discovery made necessary.

## On doing this with Claude

I want to be specific about what the split of labor actually looked like, because "AI reverse-engineered
my MP3 player" undersells the parts that still needed a human and oversells the parts that didn't.

I did the things that need a body: plugging the device in, running `sudo dd` to image the card,
physically playing tracks back to confirm the write path actually worked, deciding when a destructive
test was worth the risk versus not. Claude did the sustained, detail-tracking work that's tedious for
a person and is exactly where an agent is strong: parsing hex by hand across dozens of records, writing
Go code and the tests to check it, catching its own mistakes via round-trip diffing rather than asking
me to eyeball a hex dump, and — when two independent investigations were both well-defined and
independent of each other (the audio tag reader, and the sort-key statistical analysis) — running them
as parallel background agents instead of doing them one after another.

The thing that actually mattered most for correctness wasn't any single clever insight, it was
process: build a byte-exact round-trip test early, and treat "does this survive contact with a second,
different real file" as the bar for calling anything confirmed. That's a very mechanical, very
checkable discipline, and it's exactly the kind of discipline that's easy to talk about but tedious to
actually sustain by hand across an entire undocumented binary format. Having an agent that would
actually do it, consistently, file after file, field after field, without getting bored or skipping a
step, is the real story here — a weekend-sized reverse-engineering project done to this level of
rigor, inside a session or two, rather than the week or two of evenings it would otherwise have taken.
