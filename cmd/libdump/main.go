// Command libdump prints or dumps the contents of a WOLFANG/CocoBear .LIB
// or .PL index file.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tkdlabs/wolfgangmp3/lib"
)

func main() {
	jsonOut := flag.Bool("json", false, "emit records as JSON")
	tree := flag.Bool("tree", false, "print the GENRE -> ARTIST -> ALBUM hierarchy from the index zone")
	reencodeOut := flag.String("reencode", "", "re-encode eligible UTF-16 text fields to Latin-1 (spec §9b / T2.1) and write the result to this path; never overwrites the input")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: %s [--json | --tree | --reencode <out-file.LIB>] <file.LIB|file.PL>\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()

	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	path := flag.Arg(0)

	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "libdump: %v\n", err)
		os.Exit(1)
	}

	f, err := lib.Parse(data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "libdump: %v\n", err)
		os.Exit(1)
	}

	switch {
	case *reencodeOut != "":
		reencode(f, path, *reencodeOut)
	case *jsonOut:
		dumpJSON(f)
	case *tree:
		dumpTree(f)
	default:
		dumpSummary(f)
	}
}

// reencode runs the T2.1 in-place field re-encoder (lib.ReencodeToLatin1)
// and writes the result to outPath. It refuses to write over inPath, since
// this is meant to be a safe, non-destructive operation - the caller always
// keeps the original.
func reencode(f *lib.File, inPath, outPath string) {
	inAbs, err1 := filepath.Abs(inPath)
	outAbs, err2 := filepath.Abs(outPath)
	if err1 == nil && err2 == nil && inAbs == outAbs {
		fmt.Fprintf(os.Stderr, "libdump: --reencode output path must not be the input file (%s)\n", inPath)
		os.Exit(2)
	}

	changes := lib.ReencodeToLatin1(f)

	byField := map[lib.FieldKind]int{}
	for _, c := range changes {
		byField[c.Field]++
	}
	fmt.Fprintf(os.Stderr, "libdump: re-encoded %d fields across %d records to Latin-1:\n", len(changes), len(f.Records))
	for _, k := range []lib.FieldKind{lib.FieldTitle, lib.FieldArtist, lib.FieldAlbum, lib.FieldGenre} {
		if n := byField[k]; n > 0 {
			fmt.Fprintf(os.Stderr, "libdump:   %-6s : %d\n", k, n)
		}
	}

	out := f.Serialize()
	if err := os.WriteFile(outPath, out, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "libdump: writing %s: %v\n", outPath, err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "libdump: wrote %s (%d bytes)\n", outPath, len(out))
}

// jsonRecord is a flattened, JSON-friendly view of lib.Record.
type jsonRecord struct {
	Index        int    `json:"index"`
	Title        string `json:"title"`
	TitleEnc     string `json:"title_encoding"`
	Artist       string `json:"artist"`
	ArtistEnc    string `json:"artist_encoding"`
	Album        string `json:"album"`
	AlbumEnc     string `json:"album_encoding"`
	Genre        string `json:"genre"`
	GenreEnc     string `json:"genre_encoding"`
	FormatTag    string `json:"format_tag"`
	TrackNumber  uint16 `json:"track_number"`
	DirCluster   uint32 `json:"dir_cluster"`
	DirentOffset uint32 `json:"dirent_offset"`
	Prev         uint16 `json:"prev"`
	Next         uint16 `json:"next"`
}

func toJSONRecord(i int, r lib.Record) jsonRecord {
	return jsonRecord{
		Index:        i,
		Title:        r.Title.Value,
		TitleEnc:     r.Title.Encoding.String(),
		Artist:       r.Artist.Value,
		ArtistEnc:    r.Artist.Encoding.String(),
		Album:        r.Album.Value,
		AlbumEnc:     r.Album.Encoding.String(),
		Genre:        r.Genre.Value,
		GenreEnc:     r.Genre.Encoding.String(),
		FormatTag:    r.FormatTag,
		TrackNumber:  r.Trailer.TrackNumber,
		DirCluster:   r.Trailer.DirCluster,
		DirentOffset: r.Trailer.DirentOffset,
		Prev:         r.Trailer.Prev,
		Next:         r.Trailer.Next,
	}
}

func dumpJSON(f *lib.File) {
	out := make([]jsonRecord, len(f.Records))
	for i, r := range f.Records {
		out[i] = toJSONRecord(i, r)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintf(os.Stderr, "libdump: %v\n", err)
		os.Exit(1)
	}
}

func dumpSummary(f *lib.File) {
	fmt.Printf("Magic: %s\n", f.Header.Magic)
	fmt.Printf("RecordCount: %d\n", f.Header.RecordCount)
	fmt.Printf("Version: %d\n", f.Header.Version)
	fmt.Printf("Categories:\n")
	for _, c := range f.Categories {
		fmt.Printf("  %-10s slot=%-2d counts=%v nodePages=%v sortPages=%v\n",
			c.Name, c.Slot, c.Counts, c.NodePages, c.SortPages)
	}
	fmt.Printf("Records: %d\n", len(f.Records))
	for i, r := range f.Records {
		if i >= 10 {
			fmt.Printf("  ... (%d more)\n", len(f.Records)-10)
			break
		}
		fmt.Printf("  [%d] %-30q artist=%q album=%q genre=%q format=%s\n",
			i, r.Title.Value, r.Artist.Value, r.Album.Value, r.Genre.Value, r.FormatTag)
	}
}

// dumpTree prints the GENRE -> ARTIST -> ALBUM hierarchy decoded from the
// index zone's node tables (spec §6.2). Node tables descend in level
// within a category (GENRE runs level 3 -> 2 -> 1); this walks parent ->
// child links starting from the level-3 (genre) table.
func dumpTree(f *lib.File) {
	var genre *lib.CategoryIndex
	for i := range f.IndexZone.Categories {
		if f.IndexZone.Categories[i].Category == "GENRE" {
			genre = &f.IndexZone.Categories[i]
		}
	}
	if genre == nil || len(genre.NodeTables) != 3 {
		fmt.Fprintln(os.Stderr, "libdump: no GENRE category with 3 node table levels found")
		os.Exit(1)
	}

	genres, artists, albums := genre.NodeTables[0], genre.NodeTables[1], genre.NodeTables[2]

	fmt.Printf("GENRE (%d):\n", len(genres.Entries))
	for gi, g := range genres.Entries {
		fmt.Printf("%s (%d)\n", nodeLabel(f, g, func(r lib.Record) string { return r.Genre.Value }, "genre", gi), g.Count)
		walkSiblings(artists.Entries, int(g.FirstChild), func(ai int, a lib.NodeEntry) {
			fmt.Printf("  %s (%d)\n", nodeLabel(f, a, func(r lib.Record) string { return r.Artist.Value }, "artist", ai), a.Count)
			walkSiblings(albums.Entries, int(a.FirstChild), func(bi int, b lib.NodeEntry) {
				fmt.Printf("    %s (%d songs)\n", nodeLabel(f, b, func(r lib.Record) string { return r.Album.Value }, "album", bi), b.Count)
			})
		})
	}
}

// walkSiblings follows the Prev/Next doubly-linked sibling list (spec
// §6.2) starting at the given node index, invoking fn for each node in
// order. It stops after visiting len(entries) nodes as a defensive bound
// against a malformed/cyclic chain.
func walkSiblings(entries []lib.NodeEntry, start int, fn func(int, lib.NodeEntry)) {
	if start < 0 || start >= len(entries) {
		return
	}
	cur := start
	for i := 0; i < len(entries); i++ {
		if cur < 0 || cur >= len(entries) {
			return
		}
		fn(cur, entries[cur])
		next := entries[cur].Next
		if next == 0xFFFF {
			return
		}
		cur = int(next)
	}
}

// nodeLabel looks up a human label for a browse node using its FirstSong
// record and the given field accessor (Genre/Artist/Album, matching the
// node's kind), falling back to a bracketed index if the record is
// unavailable.
func nodeLabel(f *lib.File, n lib.NodeEntry, field func(lib.Record) string, kind string, nodeIndex int) string {
	if int(n.FirstSong) < len(f.Records) {
		if v := field(f.Records[n.FirstSong]); v != "" {
			return v
		}
	}
	return fmt.Sprintf("[%s#%d]", kind, nodeIndex)
}
