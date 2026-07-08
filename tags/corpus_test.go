package tags

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkdlabs/wolfgangmp3/lib"
)

// deviceMusicRoot is where the real WMP01 card's Music/ folder is mounted
// on this development machine (spec-adjacent testdata, not committed to the
// repo). Tests in this file are skipped entirely if it isn't present, since
// CI and other machines won't have the physical card mounted.
const deviceMusicRoot = "/run/media/tom/ABCC-BE14/Music"

const musicLIBPath = "../testdata/device-2026-07-08/MUSIC.LIB"

// handPicked cross-references specific MUSIC.LIB record indices (ground
// truth, decoded by the existing lib package) against specific real files
// on the card, chosen and manually verified rather than joined
// automatically — see T4.2 in TASKS.md for why: LIB records carry no
// filename, so any automatic join is a heuristic guess, whereas these are
// eyeballed matches (title/artist/album all corroborate the same song).
type handPickedCase struct {
	record int
	path   string // relative to deviceMusicRoot
}

var handPicked = []handPickedCase{
	// --- MP3, ID3v2.3, mix of Latin-1/UTF-16 fields ---
	{3, "10,000 Maniacs/MTV Unplugged [Live]/03 Candy Everybody Wants.mp3"},
	{4, "10,000 Maniacs/MTV Unplugged [Live]/08 Gold Rush Brides.mp3"},
	{10, "10,000 Maniacs/MTV Unplugged [Live]/01 These Are Days.mp3"},
	{20, "Sonique/Hear My Cry/12 Learn To Forget.mp3"},
	{100, "Seal/Crazy [Single]/08 Crazy (Chick On My Tip Mix).mp3"},
	{300, `Oasis/(What's The Story) Morning Glory_/03 Wonderwall.mp3`},
	{500, "Various Artists/Tribute To Eric Clapton/04 sunshine of your love.mp3"},

	// --- MP3, ID3v1 only (no ID3v2 header at all) — see readID3v1's doc
	// comment for the Title-vs-filename quirk this surfaced.
	{1599, "Wilki & Robert Gawlinski/Najwieksze Przeboje/Wilki - Cherman.mp3"},
	{1608, "Wilki & Robert Gawlinski/Najwieksze Przeboje/Wilki - Czy Czujesz Czasem Co Czuje Ja.mp3"},

	// --- M4A / MP4 atoms ---
	{867, "The Black Eyed Peas/Elephunk/1-01 Hands Up.m4a"},
	{878, "The Black Eyed Peas/Elephunk/1-14 Where Is The Love_.m4a"},
	{1422, "Wilhelm Kempff/Complete Beethoven Edition, Vol. 5 [Disc 8]/8-03 Piano Sonata #28 In A, Op.101; Iii. Adagio, Ma Non Troppo, Con Affetto, Allegro.m4a"},

	// --- FLAC / Vorbis comments ---
	{746, "Soundtrack/Various Artists - Dead Presidents/08. Curtis Mayfield - If There's Hell Below.flac"},
	{749, "Soundtrack/Various Artists - Dead Presidents/01. Sly & the Family Stone - If You Want Me to Stay.flac"},
	{830, "album/Aerosmith - Nine Lives/01. Aerosmith - Nine Lives.flac"},
}

// truncationLimit returns the approximate max stored character count for a
// field (spec §4.1), used only to sanity-check *why* a mismatch occurred,
// not as a hard gate (the real gate is the prefix check).
func truncationLimit(field string, enc lib.Encoding) int {
	if strings.HasPrefix(field, "title") {
		field = "title"
	}
	utf16Limits := map[string]int{"title": 26, "artist": 12, "album": 12, "genre": 16}
	latin1Limits := map[string]int{"title": 55, "artist": 27, "album": 27, "genre": 35}
	if enc == lib.EncodingUTF16 {
		return utf16Limits[field]
	}
	return latin1Limits[field]
}

// assertPrefixConsistent checks that got (the untruncated tag value, freshly
// read from the file) and stored (the LIB's possibly-truncated value) are
// prefix-consistent: the device can only ever have truncated a full value
// down, never altered its content, so stored must be a prefix of got
// (allowing exact equality when nothing was truncated).
func assertPrefixConsistent(t *testing.T, field string, record int, got, stored string, enc lib.Encoding) {
	t.Helper()
	if stored == got {
		return
	}
	if strings.HasPrefix(got, stored) {
		t.Logf("record %d: %s truncated by device storage (limit ~%d chars, %s): stored %q, full %q",
			record, field, truncationLimit(field, enc), enc, stored, got)
		return
	}
	t.Errorf("record %d: %s mismatch: file tag reads %q, MUSIC.LIB stored %q (not a prefix)",
		record, field, got, stored)
}

func requireDeviceMounted(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(deviceMusicRoot); err != nil {
		t.Skipf("real device not mounted at %s, skipping corpus cross-check: %v", deviceMusicRoot, err)
	}
}

// TestT4_2_HandPickedCorpusCrossCheck reads real audio files' tags directly
// (this package) and compares them against the same songs' records as
// already decoded from the real device's MUSIC.LIB (the existing lib
// package) — the acceptance test for T4.2.
//
// Two things are asserted per record: Artist/Album/Genre/TrackNumber must
// be prefix-consistent with (or exactly, for TrackNumber, equal to) what
// this package's Read reports, and the *Title* field must be
// prefix-consistent with the file's own base name — not with any tag's
// title. See TestT4_2_TitleIsFilenameNotTag below for why: every one of
// these 15 records stores the filename as Title, never the tag's title.
func TestT4_2_HandPickedCorpusCrossCheck(t *testing.T) {
	requireDeviceMounted(t)

	data, err := os.ReadFile(musicLIBPath)
	if err != nil {
		t.Fatalf("reading corpus MUSIC.LIB: %v", err)
	}
	lf, err := lib.Parse(data)
	if err != nil {
		t.Fatalf("parsing corpus MUSIC.LIB: %v", err)
	}

	for _, c := range handPicked {
		c := c
		t.Run(c.path, func(t *testing.T) {
			if c.record >= len(lf.Records) {
				t.Fatalf("record index %d out of range (only %d records)", c.record, len(lf.Records))
			}
			rec := lf.Records[c.record]
			full := filepath.Join(deviceMusicRoot, c.path)

			tg, err := Read(full)
			if err != nil {
				t.Fatalf("reading tags from %s: %v", full, err)
			}

			// Title: LIB stores the filename (see the dedicated test
			// below), not the tag's title, so compare against the
			// base filename here instead of tg.Title.
			base := filepath.Base(c.path)
			assertPrefixConsistent(t, "title(=filename)", c.record, base, rec.Title.Value, rec.Title.Encoding)

			assertField := func(field, got, stored string, unknownFallback string) {
				if stored == unknownFallback && got == "" {
					t.Logf("record %d: %s absent in source tag, device fell back to %q", c.record, field, unknownFallback)
					return
				}
				assertPrefixConsistent(t, field, c.record, got, stored, fieldEncoding(rec, field))
			}
			assertField("artist", tg.Artist, rec.Artist.Value, "Unknown Artist")
			assertField("album", tg.Album, rec.Album.Value, "Unknown Album")
			assertField("genre", tg.Genre, rec.Genre.Value, "Unknown Genre")

			// TrackNumber: the device is confirmed (see
			// TestT4_2_ID3v2TRCKIgnoredForMP3Records) to source this
			// only from MP4 "trkn" atoms and from the legacy ID3v1
			// track byte — never from ID3v2 TRCK, even when present.
			// So for plain ID3v2 MP3s we expect the LIB's stored value
			// to stay 0xFFFF (absent) regardless of what the tag says;
			// for MP4 and ID3v1-tagged files we expect exact agreement.
			switch {
			case rec.Trailer.TrackNumber == 0xFFFF:
				if tg.TrackNumber != nil {
					t.Logf("record %d: file tag has track number %d but MUSIC.LIB stores none (expected — see the ID3v2 TRCK quirk)", c.record, *tg.TrackNumber)
				}
			default:
				if tg.TrackNumber == nil {
					t.Errorf("record %d: MUSIC.LIB stores track %d but file tag has none", c.record, rec.Trailer.TrackNumber)
				} else if *tg.TrackNumber != int(rec.Trailer.TrackNumber) {
					t.Errorf("record %d: track number mismatch: file tag %d, MUSIC.LIB %d", c.record, *tg.TrackNumber, rec.Trailer.TrackNumber)
				}
			}
		})
	}
}

func fieldEncoding(rec lib.Record, field string) lib.Encoding {
	switch field {
	case "artist":
		return rec.Artist.Encoding
	case "album":
		return rec.Album.Encoding
	case "genre":
		return rec.Genre.Encoding
	default:
		return rec.Title.Encoding
	}
}

// TestT4_2_TitleIsFilenameNotTag documents and locks in a real finding from
// building this cross-check: MUSIC.LIB's Title field is populated from the
// audio file's *filename*, not from any tag's title (ID3v2 TIT2, MP4
// ©nam, or Vorbis TITLE) — confirmed across all three formats. Record 3
// ("10,000 Maniacs" - Candy Everybody Wants) is the clearest example: its
// ID3v2 TIT2 frame reads "Candy Everybody Wants", but MUSIC.LIB stores "03
// Candy Everybody Wants.m" — the filename "03 Candy Everybody Wants.mp3"
// truncated at the 26-char UTF-16 storage limit (spec §4.1), track number
// and extension included. This was not previously documented anywhere in
// LIB_FORMAT_SPEC.md or TASKS.md.
func TestT4_2_TitleIsFilenameNotTag(t *testing.T) {
	requireDeviceMounted(t)

	data, err := os.ReadFile(musicLIBPath)
	if err != nil {
		t.Fatalf("reading corpus MUSIC.LIB: %v", err)
	}
	lf, err := lib.Parse(data)
	if err != nil {
		t.Fatalf("parsing corpus MUSIC.LIB: %v", err)
	}

	rec := lf.Records[3]
	full := filepath.Join(deviceMusicRoot, "10,000 Maniacs/MTV Unplugged [Live]/03 Candy Everybody Wants.mp3")
	tg, err := Read(full)
	if err != nil {
		t.Fatalf("reading tags: %v", err)
	}

	if tg.Title != "Candy Everybody Wants" {
		t.Fatalf("expected the file's real ID3v2 TIT2 title to be %q, got %q — has the fixture changed?", "Candy Everybody Wants", tg.Title)
	}
	wantStoredTitle := "03 Candy Everybody Wants.m" // filename truncated to 26 UTF-16 chars
	if rec.Title.Value != wantStoredTitle {
		t.Fatalf("MUSIC.LIB record 3 title: got %q, want %q (filename-derived) — Title-is-filename finding may no longer hold", rec.Title.Value, wantStoredTitle)
	}
	if strings.HasPrefix(rec.Title.Value, tg.Title) || rec.Title.Value == tg.Title {
		t.Fatalf("expected MUSIC.LIB's title to NOT match the tag's title (that's the point of this test) — got stored=%q tag=%q", rec.Title.Value, tg.Title)
	}
}

// TestT4_2_ID3v2TRCKIgnoredForMP3Records documents a second real finding:
// of the plain-ID3v2 MP3s sampled here, every one has a populated TRCK
// frame in its actual ID3v2 tag, yet MUSIC.LIB stores 0xFFFF (absent) for
// every one of them. Track numbers only make it into MUSIC.LIB from MP4
// "trkn" atoms (all 125 M4A records have one) and from the legacy ID3v1
// track byte (the one 21-track ID3v1-only MP3 album in this corpus) — never
// from ID3v2 TRCK. This matches spec §5.2's "1626 of 1772 have no track
// number" figure: 1626 = 1772 - 125 (M4A) - 21 (ID3v1 MP3s) = 1626 exactly.
func TestT4_2_ID3v2TRCKIgnoredForMP3Records(t *testing.T) {
	requireDeviceMounted(t)

	data, err := os.ReadFile(musicLIBPath)
	if err != nil {
		t.Fatalf("reading corpus MUSIC.LIB: %v", err)
	}
	lf, err := lib.Parse(data)
	if err != nil {
		t.Fatalf("parsing corpus MUSIC.LIB: %v", err)
	}

	withTRCK := 0
	stillAbsentInLIB := 0
	for _, c := range handPicked {
		if !strings.HasSuffix(strings.ToLower(c.path), ".mp3") {
			continue
		}
		rec := lf.Records[c.record]
		full := filepath.Join(deviceMusicRoot, c.path)
		raw, err := os.ReadFile(full)
		if err != nil {
			t.Fatalf("reading %s: %v", full, err)
		}
		if len(raw) < 3 || string(raw[:3]) != "ID3" {
			continue // the ID3v1-only Wilki files are a separate, expected-populated case
		}
		if !strings.Contains(string(raw[:min(4096, len(raw))]), "TRCK") {
			continue
		}
		withTRCK++
		if rec.Trailer.TrackNumber == 0xFFFF {
			stillAbsentInLIB++
		}
	}
	if withTRCK == 0 {
		t.Fatal("expected at least one sampled ID3v2 MP3 with a TRCK frame — sample may have changed")
	}
	if stillAbsentInLIB != withTRCK {
		t.Errorf("of %d sampled ID3v2 MP3s with a TRCK frame, only %d show up absent (0xFFFF) in MUSIC.LIB — the 'ID3v2 TRCK is ignored' finding may no longer hold universally", withTRCK, stillAbsentInLIB)
	}
	t.Logf("%d/%d sampled ID3v2-tagged MP3s have a real TRCK frame that MUSIC.LIB nonetheless stores as absent", stillAbsentInLIB, withTRCK)
}
