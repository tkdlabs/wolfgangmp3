package lib

import (
	"fmt"
	"sort"
	"strings"
)

// Reindex rebuilds a MUSIC.LIB-style file's browse index — the category
// descriptor table (spec §3.2) and the entire index zone: node tables and
// v6/v7/v8 sort arrays (spec §6) — from scratch, purely from f.Records.
//
// Why this exists: the device's own indexer groups songs into album/artist
// nodes with a buggy key that collides on shared name prefixes, so unrelated
// albums merge into one browse entry (spec §6.1, confirmed against the
// corpus). Because the firmware trusts an existing LIB and never rebuilds one
// that's present (spec §2.1) — and because the read/UI path was shown by
// disassembly to render the stored grouping without re-hashing it — a
// hand-built index is authoritative. Reindex groups by the *exact* decoded
// Genre/Artist/Album strings, one node per distinct value, so the collision
// cannot occur: it replaces the writer that has the bug rather than trying to
// reproduce the bug.
//
// Grouping is exact; ordering is a deliberate choice, not a reproduction of
// the device's (unidentified — spec §10.3) sort key: groups are ordered
// case-insensitively by name, and songs within a leaf keep record order.
//
// What is NOT yet certain and should be validated on hardware before trusting
// on a primary card (see TASKS.md T4.5): v7's purpose is unidentified (spec
// §6.1) — it is emitted equal to v6, a valid permutation, on the theory that
// the browse path (which only ever indexes through v6) ignores it; and the
// device has only been confirmed to accept hand-edited *records*, not a
// hand-built *index zone* (spec §4.1.1). Reindex preserves the file's total
// length, writing the fresh index zone at the same page the device would and
// zero-filling the remaining capacity.
func (f *File) Reindex() error {
	rc := len(f.Records)
	if rc == 0 {
		return fmt.Errorf("lib: Reindex: no records")
	}
	if rc > 0xFFFF {
		return fmt.Errorf("lib: Reindex: %d records exceeds u16 index space", rc)
	}

	// Key extractors, top level first. Each category groups on a prefix of
	// [Genre, Artist, Album]; the leaf (last key) is always the album level
	// (spec §6.2: "Level-1 nodes are always albums").
	album := func(r Record) string { return r.Album.Value }
	artist := func(r Record) string { return r.Artist.Value }
	genre := func(r Record) string { return r.Genre.Value }

	allsong := buildCategory("ALLSONG", f.Records, nil)
	albumCat := buildCategory("ALBUM", f.Records, []keyFunc{album})
	artistCat := buildCategory("ARTIST", f.Records, []keyFunc{artist, album})
	genreCat := buildCategory("GENRE", f.Records, []keyFunc{genre, artist, album})

	built := []*builtCategory{allsong, albumCat, artistCat, genreCat}

	// Lay the index zone out page by page, immediately after the record
	// table rounded up to a page boundary (spec §6). Assign each region's
	// start page as we go, and collect the Category descriptors.
	recordTableEnd := CategoryTableEnd + RecordSize*rc
	startPage := ceilDiv(recordTableEnd, PageSize)

	var indexBytes []byte
	page := startPage
	emit := func(b []byte) uint16 {
		p := uint16(page)
		indexBytes = append(indexBytes, b...)
		pages := ceilDiv(len(b), PageSize)
		pad := pages*PageSize - len(b)
		indexBytes = append(indexBytes, make([]byte, pad)...)
		page += pages
		return p
	}

	slotOf := f.originalSlots()
	cats := make([]Category, 0, 4)
	for _, bc := range built {
		c := Category{Name: bc.name, Slot: slotOf(bc.name)}
		// Node tables (v3..v5), top level first.
		for i, lvl := range bc.levels {
			c.Counts[i] = uint16(len(lvl))
			c.NodePages[i] = emit(encodeNodes(lvl))
		}
		// Sort arrays (v6..v8). v6 and v7 always present; v8 only when the
		// category has a node hierarchy (ALLSONG has none).
		c.SortPages[0] = emit(encodeU16s(bc.v6))
		c.SortPages[1] = emit(encodeU16s(bc.v7)) // v7 = inverse permutation of v6
		if bc.v8 != nil {
			c.SortPages[2] = emit(encodeU16s(bc.v8))
		}
		cats = append(cats, c)
	}

	// Splice the fresh index zone into a length-preserving Tail: the rounding
	// gap between the record table and startPage, then the index zone, then
	// zero-fill out to the original capacity.
	gap := startPage*PageSize - recordTableEnd
	newTail := make([]byte, len(f.Tail))
	if gap+len(indexBytes) > len(newTail) {
		return fmt.Errorf("lib: Reindex: index zone (%d bytes) does not fit in file capacity (%d bytes of tail)",
			gap+len(indexBytes), len(newTail))
	}
	copy(newTail[gap:], indexBytes)

	f.Categories = cats
	f.Tail = newTail
	f.IndexZone = decodeIndexZone(f.Serialize(), cats, rc)
	return nil
}

// originalSlots returns a function giving each category its slot position from
// the file's existing category table, falling back to the conventional
// ALLSONG=0/ALBUM=1/ARTIST=2/GENRE=3 order (spec §3.2) for categories not
// already present.
func (f *File) originalSlots() func(string) int {
	existing := map[string]int{}
	for _, c := range f.Categories {
		existing[c.Name] = c.Slot
	}
	def := map[string]int{"ALLSONG": 0, "ALBUM": 1, "ARTIST": 2, "GENRE": 3}
	return func(name string) int {
		if s, ok := existing[name]; ok {
			return s
		}
		return def[name]
	}
}

type keyFunc func(Record) string

// builtCategory is one category's rebuilt index: its node tables (levels[0] is
// the top level, the last is the album/leaf level) and its sort arrays. v8 is
// nil for a flat category (ALLSONG).
//
// The three sort arrays and how the firmware uses them together (recovered by
// disassembling bs_get_object_index / bs_get_file_index_byno in the vendor SDK
// and verified against the corpus):
//   - v6 (file_index_offset): record indices grouped by node in display order.
//   - v7 (sort_index_offset): the INVERSE permutation of v6, i.e. v7[v6[i]] = i.
//   - v8 (index_parent_offset): record -> its level-1 (album) node index.
//
// A node's file_index (NodeEntry.FirstSong) is the record index at the start of
// its v6 group — v6[start] — used directly as the node's display record AND, via
// v7, to recover the v6 start: the firmware lists a node's songs as
// v6[ v7[file_index] + i ] = v6[start + i]. Setting file_index to the raw offset
// or v7 = v6 (both earlier mistakes) makes the firmware read scrambled songs.
type builtCategory struct {
	name   string
	levels [][]NodeEntry
	v6     []uint16
	v7     []uint16
	v8     []uint16
}

// buildCategory groups records into a browse hierarchy keyed on the given
// functions (top level first, album/leaf last) and produces the node tables
// plus the v6 song-order and v8 record→leaf-node reverse map. With no keys it
// produces a flat category: v6 in record order, no node tables, no v8.
func buildCategory(name string, records []Record, keys []keyFunc) *builtCategory {
	bc := &builtCategory{name: name}

	if len(keys) == 0 {
		bc.v6 = make([]uint16, len(records))
		for i := range records {
			bc.v6[i] = uint16(i)
		}
		bc.v7 = inversePermutation(bc.v6)
		return bc
	}

	bc.levels = make([][]NodeEntry, len(keys))
	bc.v8 = make([]uint16, len(records))
	leaf := len(keys) - 1

	recs := make([]int, len(records))
	for i := range records {
		recs[i] = i
	}

	var recurse func(recs []int, depth int, parent uint16) []int
	recurse = func(recs []int, depth int, parent uint16) []int {
		var idxs []int
		for _, g := range groupByKey(records, recs, keys[depth]) {
			ni := len(bc.levels[depth])
			node := NodeEntry{
				Tag:    0x01,
				Level:  uint8(len(keys) - depth), // leaf => 1 (album), up to len(keys)
				Parent: parent,
			}
			bc.levels[depth] = append(bc.levels[depth], node) // reserve the slot
			idxs = append(idxs, ni)

			if depth == leaf {
				// file_index is the representative RECORD index (v6[start]),
				// not the offset — it names the node and, via v7, locates its
				// songs. g.recs[0] is the record about to land at v6[start].
				node.FirstSong = uint16(g.recs[0])
				node.Count = uint16(len(g.recs))
				node.FirstChild = 0xFFFF
				for _, r := range g.recs {
					bc.v8[r] = uint16(ni)
					bc.v6 = append(bc.v6, uint16(r))
				}
			} else {
				node.FirstChild = uint16(len(bc.levels[depth+1]))
				children := recurse(g.recs, depth+1, uint16(ni))
				node.SonNum = uint16(len(children))
				first := children[0]
				node.FirstSong = bc.levels[depth+1][first].FirstSong
				var total uint16
				for _, c := range children {
					total += bc.levels[depth+1][c].Count
				}
				node.Count = total
			}
			bc.levels[depth][ni] = node // write back the filled node
		}
		return idxs
	}
	recurse(recs, 0, 0xFFFF)

	// v7 is the inverse permutation of v6 (see builtCategory doc): the firmware
	// looks up a node's v6 start as v7[file_index] where file_index = v6[start].
	bc.v7 = inversePermutation(bc.v6)

	// Sibling chain: a plain doubly-linked list over each level table in
	// table order (spec §6.2, confirmed against the corpus), heads/tails
	// capped with 0xFFFF.
	for _, lvl := range bc.levels {
		for i := range lvl {
			if i == 0 {
				lvl[i].Prev = 0xFFFF
			} else {
				lvl[i].Prev = uint16(i - 1)
			}
			if i == len(lvl)-1 {
				lvl[i].Next = 0xFFFF
			} else {
				lvl[i].Next = uint16(i + 1)
			}
		}
	}
	return bc
}

// group is one bucket of records sharing an exact key value.
type group struct {
	key  string
	recs []int
}

// groupByKey buckets recs (indices into records) by the exact key string,
// returning the buckets ordered case-insensitively by key with the exact
// string as tiebreak, each bucket keeping its members in record order.
func groupByKey(records []Record, recs []int, key keyFunc) []group {
	byKey := map[string][]int{}
	var order []string
	for _, r := range recs {
		k := key(records[r])
		if _, seen := byKey[k]; !seen {
			order = append(order, k)
		}
		byKey[k] = append(byKey[k], r)
	}
	sort.SliceStable(order, func(i, j int) bool {
		li, lj := strings.ToLower(order[i]), strings.ToLower(order[j])
		if li != lj {
			return li < lj
		}
		return order[i] < order[j]
	})
	out := make([]group, len(order))
	for i, k := range order {
		out[i] = group{key: k, recs: byKey[k]}
	}
	return out
}

func encodeNodes(nodes []NodeEntry) []byte {
	b := make([]byte, 0, len(nodes)*NodeEntrySize)
	for _, n := range nodes {
		b = append(b, n.encode()...)
	}
	return b
}

func encodeU16s(vs []uint16) []byte {
	b := make([]byte, len(vs)*2)
	for i, v := range vs {
		b[2*i] = byte(v)
		b[2*i+1] = byte(v >> 8)
	}
	return b
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }

// inversePermutation returns the inverse of p, where p is a permutation of
// 0..len(p)-1: result[p[i]] = i. This is the firmware's v7 (sort_index_offset),
// which maps a node's representative record index back to its start offset in v6.
func inversePermutation(p []uint16) []uint16 {
	inv := make([]uint16, len(p))
	for i, v := range p {
		inv[int(v)] = uint16(i)
	}
	return inv
}
