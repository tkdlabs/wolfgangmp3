package lib

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// corpusDir points at the real device capture used as ground truth for
// every test in this file (see TASKS.md, LIB_FORMAT_SPEC.md). This is a
// 1287-track library the card owner curated down to purchased/self-ripped
// content only; an earlier, larger capture used during initial
// reverse-engineering has been deleted (see LIB_FORMAT_SPEC.md §0).
const corpusDir = "../testdata/device-2026-07-11"

func readCorpus(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(corpusDir, name))
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return data
}

func parseCorpus(t *testing.T, name string) *File {
	t.Helper()
	f, err := Parse(readCorpus(t, name))
	if err != nil {
		t.Fatalf("parsing %s: %v", name, err)
	}
	return f
}

// --- T1.1: container reader -------------------------------------------------

func TestT1_1_RecordCounts(t *testing.T) {
	want := map[string]uint16{
		"MUSIC.LIB":   1287,
		"PICTURE.LIB": 95,
		"EBOOK.LIB":   0,
		"M3U.LIB":     12,
		"VIDEO.LIB":   0,
		"AUDIBLE.LIB": 0,
		"USERPL1.PL":  0,
		"USERPL2.PL":  0,
		"USERPL3.PL":  0,
	}
	for name, count := range want {
		t.Run(name, func(t *testing.T) {
			f := parseCorpus(t, name)
			if f.Header.RecordCount != count {
				t.Errorf("RecordCount = %d, want %d", f.Header.RecordCount, count)
			}
		})
	}
}

func TestT1_1_MarkerPresent(t *testing.T) {
	for _, name := range corpusFiles {
		t.Run(name, func(t *testing.T) {
			data := readCorpus(t, name)
			if data[MarkerOffset] != 0x55 || data[MarkerOffset+1] != 0xAA {
				t.Errorf("marker at 0x1FE = %02x %02x, want 55 AA", data[MarkerOffset], data[MarkerOffset+1])
			}
		})
	}
}

func TestT1_1_ParsesAllCorpusFilesWithoutError(t *testing.T) {
	for _, name := range corpusFiles {
		t.Run(name, func(t *testing.T) {
			_ = parseCorpus(t, name)
		})
	}
}

func TestT1_1_OnlyLiveSlotsAreRecords(t *testing.T) {
	// MUSIC.LIB has 5998 total slots but only RecordCount are live; the
	// parser must not go hunting for FF FE prefixes past RecordCount.
	f := parseCorpus(t, "MUSIC.LIB")
	if len(f.Records) != int(f.Header.RecordCount) {
		t.Fatalf("len(Records) = %d, want %d (RecordCount)", len(f.Records), f.Header.RecordCount)
	}
}

// --- T1.2: text field decoder ------------------------------------------------

func TestT1_2_MusicRecord862Text(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	r := f.Records[862]
	if got, want := r.Title.Value, "03 Candy Everybody Wants.m"; got != want {
		t.Errorf("Title = %q, want %q", got, want)
	}
	if got, want := r.Artist.Value, "10,000 Maniacs"; got != want {
		t.Errorf("Artist = %q, want %q", got, want)
	}
	if got, want := r.Album.Value, "MTV Unplugged [Live]"; got != want {
		t.Errorf("Album = %q, want %q", got, want)
	}
	if got, want := r.Genre.Value, "Miscellaneous"; got != want {
		t.Errorf("Genre = %q, want %q", got, want)
	}
}

func TestT1_2_TitleAlwaysUTF16(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	for i, r := range f.Records {
		if r.Title.Encoding != EncodingUTF16 {
			t.Fatalf("record %d: Title.Encoding = %v, want UTF-16 (spec: true for every record in the corpus)", i, r.Title.Encoding)
		}
	}
}

// --- T1.3: record + trailer decoder ------------------------------------------

func TestT1_3_MusicRecord862Trailer(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	tr := f.Records[862].Trailer
	if tr.DirCluster != 64335 {
		t.Errorf("DirCluster = %d, want 64335", tr.DirCluster)
	}
	if tr.DirentOffset != 448 {
		t.Errorf("DirentOffset = %d, want 448", tr.DirentOffset)
	}
	if tr.Prev != 861 {
		t.Errorf("Prev = %d, want 861", tr.Prev)
	}
	if tr.Next != 863 {
		t.Errorf("Next = %d, want 863", tr.Next)
	}
}

func TestT1_3_PrevNextChainVisitsAllRecordsExactlyOnce(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	n := int(f.Header.RecordCount)

	if f.Records[0].Trailer.Prev != 0xFFFF {
		t.Errorf("record 0 Prev = %#x, want 0xFFFF", f.Records[0].Trailer.Prev)
	}

	visited := make([]bool, n)
	cur := 0
	count := 0
	for count < n+1 {
		if cur == n {
			// tail sentinel: Next == record_count terminates the chain.
			break
		}
		if cur < 0 || cur >= n {
			t.Fatalf("chain left valid range at step %d: cur=%d", count, cur)
		}
		if visited[cur] {
			t.Fatalf("record %d visited twice while walking Next chain", cur)
		}
		visited[cur] = true
		count++
		cur = int(f.Records[cur].Trailer.Next)
	}
	if count != n {
		t.Fatalf("Next chain visited %d records, want %d", count, n)
	}
	for i, v := range visited {
		if !v {
			t.Fatalf("record %d never visited by Next chain", i)
		}
	}
}

func TestT1_3_DirentOffsetsAreMultiplesOf32(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	for i, r := range f.Records {
		if r.Trailer.DirentOffset%32 != 0 {
			t.Fatalf("record %d: DirentOffset = %d, not a multiple of 32", i, r.Trailer.DirentOffset)
		}
	}
}

func TestT1_3_FormatTagTally(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	tally := map[string]int{}
	for _, r := range f.Records {
		tally[r.FormatTag]++
	}
	want := map[string]int{"MP3": 1047, "M4A": 78, "FLA": 162}
	for tag, count := range want {
		if tally[tag] != count {
			t.Errorf("tally[%q] = %d, want %d", tag, tally[tag], count)
		}
	}
	total := tally["MP3"] + tally["M4A"] + tally["FLA"]
	if total != 1287 {
		t.Errorf("MP3+M4A+FLA = %d, want 1287", total)
	}
}

// --- T1.4: index zone decoder -------------------------------------------------

func TestT1_4_IndexZoneStartPage(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	n := int(f.Header.RecordCount)
	startPage := (512 + 256*n + 511) / 512
	if startPage != 645 {
		t.Fatalf("computed index zone start page = %d, want 645", startPage)
	}
	var allsong *Category
	for i := range f.Categories {
		if f.Categories[i].Name == "ALLSONG" {
			allsong = &f.Categories[i]
		}
	}
	if allsong == nil {
		t.Fatal("ALLSONG category not found")
	}
	if int(allsong.SortPages[0]) != startPage {
		t.Errorf("ALLSONG SortPages[0] = %d, want %d (computed index zone start)", allsong.SortPages[0], startPage)
	}
}

// TestT1_4_SortArrays checks what is actually verifiable about MUSIC.LIB's
// sort arrays against the real corpus. What's there (verified directly
// against the category table's SortPages pointers and file contents):
//
//   - 11 sort arrays total, all u16[record_count] (2 for ALLSONG, 3 each for
//     ALBUM/ARTIST/GENRE — see decodeIndexZone's doc comment).
//   - The first two arrays in every category (SortPages[0], SortPages[1])
//     ARE exact permutations of 0..record_count-1. That is 8 arrays, and
//     it's the specific claim spec §6.1 makes.
//   - The third array, present for ALBUM/ARTIST/GENRE (not ALLSONG), is
//     NOT a permutation: e.g. ALBUM's takes exactly as many distinct
//     values as the album count, each repeated as many times as that album
//     has songs — this is the v8 record-to-node reverse map, see spec §6.1.
func TestT1_4_SortArrays(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	n := int(f.Header.RecordCount)

	total := 0
	permutations := 0
	for _, ci := range f.IndexZone.Categories {
		for i, sa := range ci.SortArrays {
			total++
			if len(sa.Order) != n {
				t.Fatalf("%s sort array (page %d): length %d, want %d", ci.Category, sa.Page, len(sa.Order), n)
			}
			isPermutation := func() bool {
				seen := make([]bool, n)
				for _, v := range sa.Order {
					if int(v) >= n || seen[v] {
						return false
					}
					seen[v] = true
				}
				return true
			}()
			if i < 2 {
				// SortPages[0], SortPages[1]: confirmed permutations.
				if !isPermutation {
					t.Errorf("%s sort array %d (page %d): not a permutation of 0..%d", ci.Category, i, sa.Page, n-1)
				} else {
					permutations++
				}
			} else {
				// SortPages[2]: confirmed NOT a permutation (distinct
				// value count == that category's album count).
				if isPermutation {
					t.Errorf("%s sort array %d (page %d): unexpectedly a permutation", ci.Category, i, sa.Page)
				}
			}
		}
	}
	if total != 11 {
		t.Fatalf("found %d sort arrays in MUSIC.LIB, want 11", total)
	}
	if permutations != 8 {
		t.Fatalf("found %d permutation sort arrays, want 8 (2 per category x 4 categories)", permutations)
	}
}

func TestT1_4_NodeTableCounts(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	want := map[string][]int{
		"ALBUM":  {73},
		"ARTIST": {254, 324},
		"GENRE":  {22, 312, 336},
	}
	for _, ci := range f.IndexZone.Categories {
		w, ok := want[ci.Category]
		if !ok {
			continue
		}
		if len(ci.NodeTables) != len(w) {
			t.Fatalf("%s: %d node tables, want %d", ci.Category, len(ci.NodeTables), len(w))
		}
		for i, nt := range ci.NodeTables {
			if len(nt.Entries) != w[i] {
				t.Errorf("%s table %d: %d entries, want %d", ci.Category, i, len(nt.Entries), w[i])
			}
		}
	}
}

func TestT1_4_SiblingChainsAcyclicAndComplete(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	for _, ci := range f.IndexZone.Categories {
		for ti, nt := range ci.NodeTables {
			n := len(nt.Entries)
			if n == 0 {
				continue
			}
			visited := make([]bool, n)
			// Find a head (Prev == 0xFFFF) to start from.
			head := -1
			for i, e := range nt.Entries {
				if e.Prev == 0xFFFF {
					head = i
					break
				}
			}
			if head == -1 {
				t.Fatalf("%s table %d: no head (Prev==0xFFFF) found", ci.Category, ti)
			}
			cur := head
			count := 0
			for count < n {
				if cur < 0 || cur >= n {
					t.Fatalf("%s table %d: sibling chain left valid range", ci.Category, ti)
				}
				if visited[cur] {
					t.Fatalf("%s table %d: node %d visited twice via sibling chain (cycle)", ci.Category, ti, cur)
				}
				visited[cur] = true
				count++
				next := nt.Entries[cur].Next
				if next == 0xFFFF {
					break
				}
				cur = int(next)
			}
			for i, v := range visited {
				if !v {
					t.Fatalf("%s table %d: node %d never reached via sibling chain", ci.Category, ti, i)
				}
			}
		}
	}
}

func TestT1_4_AlbumLevelCountsSumToRecordCount(t *testing.T) {
	f := parseCorpus(t, "MUSIC.LIB")
	sum := 0
	for _, ci := range f.IndexZone.Categories {
		for _, nt := range ci.NodeTables {
			for _, e := range nt.Entries {
				if e.Level == 1 {
					sum += int(e.Count)
				}
			}
		}
	}
	// Each category's level-1 (album) table's counts individually sum to
	// RecordCount; summing across categories multiplies that by the
	// number of categories with a level-1 table (ALBUM, ARTIST, GENRE = 3).
	perCategory := map[string]int{}
	for _, ci := range f.IndexZone.Categories {
		s := 0
		for _, nt := range ci.NodeTables {
			for _, e := range nt.Entries {
				if e.Level == 1 {
					s += int(e.Count)
				}
			}
		}
		if s > 0 {
			perCategory[ci.Category] = s
		}
	}
	for cat, s := range perCategory {
		if s != int(f.Header.RecordCount) {
			t.Errorf("%s: sum(count) over level-1 nodes = %d, want %d", cat, s, f.Header.RecordCount)
		}
	}
	if len(perCategory) == 0 {
		t.Fatal("no category had a level-1 node table")
	}
}

// --- T1.5: byte-exact re-serializer -------------------------------------------

var corpusFiles = []string{
	"MUSIC.LIB",
	"M3U.LIB",
	"PICTURE.LIB",
	"EBOOK.LIB",
	"VIDEO.LIB",
	"AUDIBLE.LIB",
	"USERPL1.PL",
	"USERPL2.PL",
	"USERPL3.PL",
}

func TestT1_5_ByteExactRoundTrip(t *testing.T) {
	for _, name := range corpusFiles {
		t.Run(name, func(t *testing.T) {
			orig := readCorpus(t, name)
			f, err := Parse(orig)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			out := f.Serialize()
			if len(out) != len(orig) {
				t.Fatalf("Serialize produced %d bytes, want %d", len(out), len(orig))
			}
			if !bytes.Equal(out, orig) {
				// Find and report the first diverging byte and a small
				// window around it, since this is the single most
				// important failure mode in the whole task.
				for i := range orig {
					if orig[i] != out[i] {
						lo := i - 8
						if lo < 0 {
							lo = 0
						}
						hi := i + 8
						if hi > len(orig) {
							hi = len(orig)
						}
						t.Fatalf("byte mismatch at offset 0x%x: orig=%x got=%x (context orig=% x got=% x)",
							i, orig[i], out[i], orig[lo:hi], out[lo:hi])
					}
				}
			}
		})
	}
}

// TestT1_5_DivergenceOnlyPermittedInTail double-checks the shape of the
// claim above by construction: Serialize() never derives anything past the
// record table from decoded fields, it only ever copies File.Tail
// verbatim. So if TestT1_5_ByteExactRoundTrip passes, any hypothetical
// future divergence after a code change could only appear in the header,
// category table or record regions we do reconstruct field-by-field — this
// test just documents/pins that invariant with a direct comparison.
func TestT1_5_DivergenceOnlyPermittedInTail(t *testing.T) {
	name := "MUSIC.LIB"
	orig := readCorpus(t, name)
	f, err := Parse(orig)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	recordTableEnd := CategoryTableEnd + RecordSize*int(f.Header.RecordCount)
	if !bytes.Equal(f.Tail, orig[recordTableEnd:]) {
		t.Fatalf("File.Tail does not match orig[%#x:] verbatim", recordTableEnd)
	}
}

// TestT1_5_ByteExactRoundTripAllCorpora is the generalized form of
// TestT1_5_ByteExactRoundTrip: rather than pinning to one hardcoded
// directory, it discovers every testdata/device-* directory present and
// round-trips every .LIB/.PL file found in each. This is what actually
// answers "does the format understanding generalize, or did we just memorize
// one file" — see TASKS.md T3.0's concern about single-sample validation.
// It will pick up any further captures automatically.
func TestT1_5_ByteExactRoundTripAllCorpora(t *testing.T) {
	entries, err := os.ReadDir("../testdata")
	if err != nil {
		t.Fatalf("reading testdata: %v", err)
	}
	found := 0
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "device-") {
			continue
		}
		dir := filepath.Join("../testdata", e.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("reading %s: %v", dir, err)
		}
		for _, f := range files {
			ext := strings.ToUpper(filepath.Ext(f.Name()))
			if ext != ".LIB" && ext != ".PL" {
				continue // skip MUSICBMK.BMK and similar: different, undocumented format
			}
			found++
			path := filepath.Join(dir, f.Name())
			t.Run(filepath.Join(e.Name(), f.Name()), func(t *testing.T) {
				orig, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("reading %s: %v", path, err)
				}
				parsed, err := Parse(orig)
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				out := parsed.Serialize()
				if !bytes.Equal(out, orig) {
					t.Fatalf("%s: round-trip mismatch (recordCount=%d, %d bytes)", path, parsed.Header.RecordCount, len(orig))
				}
			})
		}
	}
	if found == 0 {
		t.Fatal("no testdata/device-* corpora found")
	}
	t.Logf("round-tripped %d files across all discovered device-* corpora", found)
}

func TestMain(m *testing.M) {
	if _, err := os.Stat(corpusDir); err != nil {
		fmt.Fprintf(os.Stderr, "corpus directory %s not found: %v\n", corpusDir, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}
