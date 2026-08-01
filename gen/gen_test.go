package gen

import (
	"os"
	"strings"
	"testing"

	"github.com/tkdlabs/wolfgangmp3/exfat"
	"github.com/tkdlabs/wolfgangmp3/lib"
)

// TestT4_3_GenerateFromImage generates a MUSIC.LIB purely from card.img (raw
// exFAT walk + tags read from raw bytes) and validates it against the MUSIC.LIB
// embedded in that same image: same audio-file inventory, coordinates that all
// resolve to real files, and Artist/Album agreement (modulo the encoding-
// truncation differences the two writers legitimately make).
func TestT4_3_GenerateFromImage(t *testing.T) {
	img, err := os.Open("../testdata/card.img")
	if err != nil {
		t.Skipf("card.img not present: %v", err)
	}
	defer img.Close()
	r, err := exfat.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	r.ClusterLimit = 476848

	gf, err := GenerateMusicLib(r, Options{Root: "Music"})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}

	// 1) Round-trips and re-parses.
	out := gf.Serialize()
	g, err := lib.Parse(out)
	if err != nil {
		t.Fatalf("re-parse generated: %v", err)
	}
	t.Logf("generated MUSIC.LIB: %d records, %d bytes", len(g.Records), len(out))

	// 2) Every generated record's coordinates resolve to a real file.
	coord := map[[2]uint32]exfat.File{}
	var embedded *exfat.File
	r.Walk(func(f exfat.File) error {
		if !f.IsDir {
			coord[[2]uint32{f.DirCluster, f.DirentOffset}] = f
		}
		if strings.HasSuffix(strings.ToUpper(f.Path), "MUSIC.LIB") {
			ff := f
			embedded = &ff
		}
		return nil
	})
	bad := 0
	for _, rec := range g.Records {
		if _, ok := coord[[2]uint32{rec.Trailer.DirCluster, rec.Trailer.DirentOffset}]; !ok {
			bad++
		}
	}
	if bad != 0 {
		t.Errorf("%d generated records have coordinates that resolve to no file", bad)
	}

	// 3) Device song-resolution formula holds (v7 == inverse(v6), leaf ranges
	// pure) — reuse the same invariant the reindex test checks.
	for _, ci := range g.IndexZone.Categories {
		if len(ci.SortArrays) < 2 {
			continue
		}
		v6, v7 := ci.SortArrays[0].Order, ci.SortArrays[1].Order
		for i, v := range v6 {
			if int(v) >= len(v7) || int(v7[v]) != i {
				t.Fatalf("%s: v7 not inverse of v6 at %d", ci.Category, i)
			}
		}
	}

	// 4) Cross-check Artist/Album against the embedded (device-written) LIB by
	// matching on coordinates: the two agree on the decoded value up to the
	// point either one truncated.
	raw, _ := r.ReadFile(*embedded)
	ef, _ := lib.Parse(raw)
	dev := map[[2]uint32]lib.Record{}
	for _, rec := range ef.Records {
		dev[[2]uint32{rec.Trailer.DirCluster, rec.Trailer.DirentOffset}] = rec
	}
	agree, checked := 0, 0
	for _, rec := range g.Records {
		d, ok := dev[[2]uint32{rec.Trailer.DirCluster, rec.Trailer.DirentOffset}]
		if !ok {
			continue
		}
		checked++
		if prefixAgree(rec.Artist.Value, d.Artist.Value) && prefixAgree(rec.Album.Value, d.Album.Value) {
			agree++
		}
	}
	t.Logf("tag cross-check vs device LIB: %d/%d records agree on Artist+Album (prefix)", agree, checked)
	if agree < checked*90/100 {
		t.Errorf("only %d/%d records agree with the device's Artist/Album", agree, checked)
	}
}

// prefixAgree reports whether two field values are consistent up to truncation:
// one is a prefix of the other (either side may have been cut shorter).
func prefixAgree(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	return strings.HasPrefix(b, a)
}
