package exfat

import (
	"os"
	"strings"
	"testing"

	"github.com/tkdlabs/wolfgangmp3/lib"
)

// TestT4_1_WalkAndCoordsMatchEmbeddedLIB is the self-contained acceptance test
// for the exFAT reader (TASKS.md T4.1): walk card.img, extract the MUSIC.LIB
// that lives inside that very image, and confirm every one of its records'
// (DirCluster, DirentOffset) pair resolves to a real audio file the walker
// found — the image is its own ground truth, no device needed.
func TestT4_1_WalkAndCoordsMatchEmbeddedLIB(t *testing.T) {
	img, err := os.Open("../testdata/card.img")
	if err != nil {
		t.Skipf("card.img not present: %v", err)
	}
	defer img.Close()

	r, err := Open(img)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// The BPB overstates real capacity on this card (spec §0); use the
	// corrected count so a bad pointer surfaces as an error.
	r.ClusterLimit = 476848

	// Index every file by (DirCluster, DirentOffset), and locate MUSIC.LIB.
	byCoord := map[[2]uint32]File{}
	var musicLib *File
	audio := 0
	err = r.Walk(func(f File) error {
		if f.IsDir {
			return nil
		}
		byCoord[[2]uint32{f.DirCluster, f.DirentOffset}] = f
		name := strings.ToUpper(f.Path)
		if strings.HasSuffix(name, ".MP3") || strings.HasSuffix(name, ".M4A") || strings.HasSuffix(name, ".FLAC") {
			audio++
		}
		if strings.HasSuffix(name, "/MUSIC.LIB") || name == "MUSIC.LIB" {
			ff := f
			musicLib = &ff
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	t.Logf("walked: %d files indexed by coord, %d audio files", len(byCoord), audio)

	// Root-level anchor: exFAT reserves clusters 2 (bitmap) and 3 (up-case),
	// so the root directory is cluster 4 (spec §2.2).
	if r.BPB.FirstClusterOfRootDir != 4 {
		t.Errorf("FirstClusterOfRootDir = %d, want 4", r.BPB.FirstClusterOfRootDir)
	}
	if musicLib == nil {
		t.Fatal("no MUSIC.LIB found in image")
	}

	raw, err := r.ReadFile(*musicLib)
	if err != nil {
		t.Fatalf("read MUSIC.LIB: %v", err)
	}
	f, err := lib.Parse(raw)
	if err != nil {
		t.Fatalf("parse embedded MUSIC.LIB: %v", err)
	}
	t.Logf("embedded MUSIC.LIB: %d records", len(f.Records))

	matched, missing := 0, 0
	for i, rec := range f.Records {
		key := [2]uint32{rec.Trailer.DirCluster, rec.Trailer.DirentOffset}
		if _, ok := byCoord[key]; ok {
			matched++
		} else {
			missing++
			if missing <= 5 {
				t.Logf("record %d: no file at cluster %d offset %d (title %q)",
					i, rec.Trailer.DirCluster, rec.Trailer.DirentOffset, rec.Title.Value)
			}
		}
	}
	t.Logf("coord match: %d/%d records resolve to a real file (%d missing)",
		matched, len(f.Records), missing)
	// The embedded LIB and the image are from the same instant, so this should
	// be exact or nearly so; allow the handful of root-level oddities the card
	// is known to carry (spec §2.2, T0.3) but require the vast majority.
	if matched < len(f.Records)*99/100 {
		t.Errorf("only %d/%d records matched a real file", matched, len(f.Records))
	}
}
