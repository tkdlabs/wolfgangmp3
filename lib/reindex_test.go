package lib

import (
	"os"
	"testing"
)

// TestReindexCleanGrouping rebuilds the corpus MUSIC.LIB's browse index and
// verifies (a) it re-parses with every Phase-1 invariant intact, and (b) the
// album/artist bucketing collisions (spec §6.1) are gone: every level-1
// (album) node now contains exactly one distinct Album string.
func TestReindexCleanGrouping(t *testing.T) {
	data, err := os.ReadFile("../testdata/device-2026-07-11/MUSIC.LIB")
	if err != nil {
		t.Skipf("corpus not present: %v", err)
	}
	f, err := Parse(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	rc := len(f.Records)

	if err := f.Reindex(); err != nil {
		t.Fatalf("reindex: %v", err)
	}

	// Must survive a round trip through Serialize/Parse unchanged in length
	// and re-decode cleanly.
	out := f.Serialize()
	if len(out) != len(data) {
		t.Fatalf("reindex changed file length: got %d want %d", len(out), len(data))
	}
	g, err := Parse(out)
	if err != nil {
		t.Fatalf("re-parse reindexed file: %v", err)
	}
	if len(g.Records) != rc {
		t.Fatalf("record count changed: %d != %d", len(g.Records), rc)
	}

	catByName := map[string]CategoryIndex{}
	for _, ci := range g.IndexZone.Categories {
		catByName[ci.Category] = ci
	}

	// --- Invariant: sum of level-1 (album) node Counts == record count, for
	// every hierarchical category (spec §6.2). ---
	for _, name := range []string{"ALBUM", "ARTIST", "GENRE"} {
		ci := catByName[name]
		leaf := ci.NodeTables[len(ci.NodeTables)-1] // level-1 table is last
		var total int
		for _, n := range leaf.Entries {
			if n.Level != 1 {
				t.Errorf("%s: leaf table has non-album node level=%d", name, n.Level)
			}
			total += int(n.Count)
		}
		if total != rc {
			t.Errorf("%s: level-1 Count sum = %d, want %d", name, total, rc)
		}
	}

	// --- Invariant: parent/child linkage is consistent (the thing spec §6.2
	// / T1.6 got wrong). For ARTIST, every album node's Parent indexes a real
	// artist node, and that artist's FirstChild+SonNum window covers it. ---
	art := catByName["ARTIST"]
	artists, albums := art.NodeTables[0], art.NodeTables[1]
	for ai, a := range albums.Entries {
		if int(a.Parent) >= len(artists.Entries) {
			t.Fatalf("ARTIST album node %d has bad Parent %d", ai, a.Parent)
		}
		p := artists.Entries[a.Parent]
		if ai < int(p.FirstChild) || ai >= int(p.FirstChild)+int(p.SonNum) {
			t.Errorf("ARTIST album node %d not within parent %d child window [%d,%d)",
				ai, a.Parent, p.FirstChild, int(p.FirstChild)+int(p.SonNum))
		}
	}

	// --- The point of the whole exercise: no impure album buckets. Group the
	// re-indexed records by ALBUM's v8 (record -> album-node) and confirm each
	// bucket holds exactly one distinct Album string. ---
	alb := catByName["ALBUM"]
	var v8 SortArray
	for _, sa := range alb.SortArrays {
		v8 = sa // v8 is the third/last sort array
	}
	bucket := map[uint16]map[string]bool{}
	for r := 0; r < rc; r++ {
		node := v8.Order[r]
		if bucket[node] == nil {
			bucket[node] = map[string]bool{}
		}
		bucket[node][g.Records[r].Album.Value] = true
	}
	impure := 0
	for _, albums := range bucket {
		if len(albums) > 1 {
			impure++
		}
	}
	if impure != 0 {
		t.Errorf("reindex produced %d impure album buckets; want 0", impure)
	}
	t.Logf("reindexed %d records: %d album nodes, %d artist nodes, 0 collisions",
		rc, len(alb.NodeTables[0].Entries), len(artists.Entries))
}

// TestReindexDeviceFormula checks the reindexed index against the *firmware's
// actual* song-resolution formula, recovered by disassembling
// bs_get_object_index / bs_get_file_index_byno: a node's display name is
// record[file_index], and its songs are v6[ v7[file_index] + i ] for i in
// [0,Count). This is a stronger guard than internal consistency — it is exactly
// what the device does — and it is what catches the v7 = v6 / file_index = offset
// bugs that made real hardware render scrambled, cross-contaminated song lists.
func TestReindexDeviceFormula(t *testing.T) {
	data, err := os.ReadFile("../testdata/device-2026-07-11/MUSIC.LIB")
	if err != nil {
		t.Skipf("corpus not present: %v", err)
	}
	f, err := Parse(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := f.Reindex(); err != nil {
		t.Fatalf("reindex: %v", err)
	}
	g, err := Parse(f.Serialize())
	if err != nil {
		t.Fatalf("re-parse: %v", err)
	}

	field := map[string]func(Record) string{
		"ALBUM":  func(r Record) string { return r.Album.Value },
		"ARTIST": func(r Record) string { return r.Artist.Value },
		"GENRE":  func(r Record) string { return r.Genre.Value },
	}
	for _, ci := range g.IndexZone.Categories {
		get := field[ci.Category]
		if get == nil || len(ci.NodeTables) == 0 || len(ci.SortArrays) < 2 {
			continue
		}
		v6 := ci.SortArrays[0].Order
		v7 := ci.SortArrays[1].Order

		// v7 must be the exact inverse of v6.
		for i, v := range v6 {
			if int(v) >= len(v7) || int(v7[v]) != i {
				t.Fatalf("%s: v7 is not the inverse of v6 at i=%d (v6[i]=%d, v7[v6[i]]=%d)",
					ci.Category, i, v, v7[v])
			}
		}

		// Every leaf (album-level) node must resolve, via the device formula, to
		// songs that all share the node's own field value.
		leaf := ci.NodeTables[len(ci.NodeTables)-1]
		for k, n := range leaf.Entries {
			want := get(g.Records[n.FirstSong]) // name = record[file_index]
			start := int(v7[n.FirstSong])       // v6 start = v7[file_index]
			for i := 0; i < int(n.Count); i++ {
				rec := v6[start+i] & 0x1fff
				if got := get(g.Records[rec]); got != want {
					t.Errorf("%s leaf node %d: song %d is %q, want %q (device formula mismatch)",
						ci.Category, k, i, got, want)
					break
				}
			}
		}
	}
}
