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
	reindexOut := flag.String("reindex", "", "rebuild the browse index with clean, collision-free album/artist grouping (spec §6.1) and write the result to this path; never overwrites the input")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: %s [--json | --tree | --reencode <out.LIB> | --reindex <out.LIB>] <file.LIB|file.PL>\n", os.Args[0])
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
	case *reindexOut != "":
		reindexCmd(f, path, *reindexOut)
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

// reindexCmd rebuilds the browse index (lib.File.Reindex) with clean,
// collision-free album/artist grouping and writes the result to outPath. Like
// reencode, it refuses to overwrite the input. The records — including their
// exFAT (cluster, dirent) coordinates — are preserved byte-for-byte; only the
// category table and index zone are rebuilt, so the output stays valid against
// the same card the input was captured from.
func reindexCmd(f *lib.File, inPath, outPath string) {
	inAbs, err1 := filepath.Abs(inPath)
	outAbs, err2 := filepath.Abs(outPath)
	if err1 == nil && err2 == nil && inAbs == outAbs {
		fmt.Fprintf(os.Stderr, "libdump: --reindex output path must not be the input file (%s)\n", inPath)
		os.Exit(2)
	}

	before := albumNodeCount(f)
	if err := f.Reindex(); err != nil {
		fmt.Fprintf(os.Stderr, "libdump: reindex: %v\n", err)
		os.Exit(1)
	}
	after := albumNodeCount(f)

	fmt.Fprintf(os.Stderr, "libdump: reindexed %d records; ALBUM nodes %d -> %d (clean, one node per distinct album)\n",
		len(f.Records), before, after)

	out := f.Serialize()
	if err := os.WriteFile(outPath, out, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "libdump: writing %s: %v\n", outPath, err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "libdump: wrote %s (%d bytes)\n", outPath, len(out))
}

// albumNodeCount returns the number of ALBUM level-1 nodes in the index zone,
// or 0 if the category/table is absent.
func albumNodeCount(f *lib.File) int {
	for _, ci := range f.IndexZone.Categories {
		if ci.Category == "ALBUM" && len(ci.NodeTables) > 0 {
			return len(ci.NodeTables[0].Entries)
		}
	}
	return 0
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
// index zone's node tables (spec §6.2). Node tables descend in level within a
// category (GENRE runs level 3 -> 2 -> 1); this walks parent -> child links
// starting from the level-3 (genre) table.
//
// Two things this deliberately gets right after the §6.2/T1.6 correction: a
// parent's children are its FirstChild plus (SonNum-1) hops along Next — NOT
// the whole-table Next chain, which runs on into unrelated parents' children —
// and a node's display name is resolved through the category's v6 array
// (FirstSong is a file_index into v6, not a direct record index).
func dumpTree(f *lib.File) {
	var genre *lib.CategoryIndex
	for i := range f.IndexZone.Categories {
		if f.IndexZone.Categories[i].Category == "GENRE" {
			genre = &f.IndexZone.Categories[i]
		}
	}
	if genre == nil || len(genre.NodeTables) != 3 || len(genre.SortArrays) == 0 {
		fmt.Fprintln(os.Stderr, "libdump: no GENRE category with 3 node table levels and a v6 array found")
		os.Exit(1)
	}

	genres, artists, albums := genre.NodeTables[0], genre.NodeTables[1], genre.NodeTables[2]
	v6 := genre.SortArrays[0].Order // file_index -> record index

	fmt.Printf("GENRE (%d):\n", len(genres.Entries))
	for gi, g := range genres.Entries {
		fmt.Printf("%s (%d)\n", nodeLabel(f, v6, g, func(r lib.Record) string { return r.Genre.Value }, "genre", gi), g.Count)
		walkChildren(artists.Entries, g, func(ai int, a lib.NodeEntry) {
			fmt.Printf("  %s (%d)\n", nodeLabel(f, v6, a, func(r lib.Record) string { return r.Artist.Value }, "artist", ai), a.Count)
			walkChildren(albums.Entries, a, func(bi int, b lib.NodeEntry) {
				fmt.Printf("    %s (%d songs)\n", nodeLabel(f, v6, b, func(r lib.Record) string { return r.Album.Value }, "album", bi), b.Count)
			})
		})
	}
}

// walkChildren visits exactly parent.SonNum children, starting at
// parent.FirstChild and following the Next sibling chain. Children are stored
// contiguously in table order, so bounding by SonNum keeps the walk within
// this one parent's children (spec §6.2, corrected 2026-07-12).
func walkChildren(entries []lib.NodeEntry, parent lib.NodeEntry, fn func(int, lib.NodeEntry)) {
	cur := int(parent.FirstChild)
	for i := 0; i < int(parent.SonNum); i++ {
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

// nodeLabel looks up a human label for a browse node. FirstSong is a
// file_index into the category's v6 array (spec §6.1); v6 maps it to a record
// index, whose Genre/Artist/Album field (matching the node's kind) is the
// label. Falls back to a bracketed index if anything is out of range.
func nodeLabel(f *lib.File, v6 []uint16, n lib.NodeEntry, field func(lib.Record) string, kind string, nodeIndex int) string {
	if int(n.FirstSong) < len(v6) {
		if rec := int(v6[n.FirstSong]); rec < len(f.Records) {
			if v := field(f.Records[rec]); v != "" {
				return v
			}
		}
	}
	return fmt.Sprintf("[%s#%d]", kind, nodeIndex)
}
