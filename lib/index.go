package lib

import "encoding/binary"

// PageSize is the size, in bytes, of one index-zone page (spec §6).
const PageSize = 512

// NodeEntrySize is the size, in bytes, of one index-zone node table entry
// (spec §6.2).
const NodeEntrySize = 16

// SortArray is one song/node sort array (spec §6.1): a permutation of
// record (or, for the third slot of a category, node) indices in some
// browse order. Which sort key each array corresponds to is not identified
// in the spec (§10.3) — see T1.4b.
type SortArray struct {
	Page  uint16
	Order []uint16
}

// NodeEntry is one 16-byte index-zone node (spec §6.2): a genre, artist or
// album browse node, plus doubly-linked sibling pointers.
//
// Field names and offsets are taken from the vendor SDK's own DWARF debug
// info (typedef plist_tree_t in the Actions US212A/ATJ2127 objects), which
// corrects two mislabels in LIB_FORMAT_SPEC.md §6.2: the u16 at +2 is
// SonNum (child-node count), not the parent index; and the u16 at +0xA is
// Parent (the real parent-table index), not a constant 0xFFFF "reserved"
// field. Reading those two the spec's way is exactly what made §6.2/T1.6
// tree traversal walk into unrelated nodes — validated against the corpus:
// every level-1 album node's Parent correctly indexes its level-2 artist
// node, and a parent's children are FirstChild + (SonNum-1) hops along the
// Next sibling chain.
type NodeEntry struct {
	Tag        uint8  // flag, always 0x01                              [+0]
	Level      uint8  // 3 = genre, 2 = artist, 1 = album               [+1]
	SonNum     uint16 // number of child nodes; 0 at album (leaf) level [+2]
	Count      uint16 // file_total: songs under this node              [+4]
	FirstSong  uint16 // file_index: index into this category's v6 array[+6]
	FirstChild uint16 // son_offset: first child in next-level table    [+8]
	Parent     uint16 // parent index in parent-level table; 0xFFFF top [+10]
	Prev       uint16 // prev sibling, 0xFFFF at head                   [+12]
	Next       uint16 // next sibling                                   [+14]
}

// NodeTable is one browse-hierarchy level's node table (spec §6.2).
type NodeTable struct {
	Page    uint16
	Entries []NodeEntry
}

// CategoryIndex holds the decoded sort arrays and node tables for one
// category (spec §6).
type CategoryIndex struct {
	Category   string
	NodeTables []NodeTable
	SortArrays []SortArray
}

// IndexZone is the decoded index zone (spec §6): sort arrays and node
// tables for every category, keyed by category in file order.
//
// This is a read-only *view* into the file's raw bytes. The index zone
// contains pages that are not accounted for by any category pointer (gaps
// of several pages between some categories' tables, observed directly
// against the corpus — not documented in the spec) — rather than guess at
// their structure, File keeps the entire index zone (and everything after
// it) as an opaque, byte-exact pass-through region (see File.Tail) and only
// exposes the parts it actually understands here.
type IndexZone struct {
	Categories []CategoryIndex
}

func (n NodeEntry) encode() []byte {
	b := make([]byte, NodeEntrySize)
	b[0] = n.Tag
	b[1] = n.Level
	binary.LittleEndian.PutUint16(b[2:], n.SonNum)
	binary.LittleEndian.PutUint16(b[4:], n.Count)
	binary.LittleEndian.PutUint16(b[6:], n.FirstSong)
	binary.LittleEndian.PutUint16(b[8:], n.FirstChild)
	binary.LittleEndian.PutUint16(b[10:], n.Parent)
	binary.LittleEndian.PutUint16(b[12:], n.Prev)
	binary.LittleEndian.PutUint16(b[14:], n.Next)
	return b
}

func decodeSortArray(data []byte, page uint16, length int) SortArray {
	off := int(page) * PageSize
	order := make([]uint16, length)
	for i := 0; i < length; i++ {
		order[i] = binary.LittleEndian.Uint16(data[off+2*i:])
	}
	return SortArray{Page: page, Order: order}
}

func decodeNodeTable(data []byte, page uint16, count int) NodeTable {
	off := int(page) * PageSize
	entries := make([]NodeEntry, count)
	for i := 0; i < count; i++ {
		b := data[off+NodeEntrySize*i:]
		entries[i] = NodeEntry{
			Tag:        b[0],
			Level:      b[1],
			SonNum:     binary.LittleEndian.Uint16(b[2:]),
			Count:      binary.LittleEndian.Uint16(b[4:]),
			FirstSong:  binary.LittleEndian.Uint16(b[6:]),
			FirstChild: binary.LittleEndian.Uint16(b[8:]),
			Parent:     binary.LittleEndian.Uint16(b[10:]),
			Prev:       binary.LittleEndian.Uint16(b[12:]),
			Next:       binary.LittleEndian.Uint16(b[14:]),
		}
	}
	return NodeTable{Page: page, Entries: entries}
}

// decodeIndexZone decodes the sort arrays and node tables pointed to by
// each category's descriptor (spec §6.1, §6.2), reading directly from the
// full original file buffer.
//
// All sort arrays (SortPages[0..2]) are u16[recordCount]. The first two are
// confirmed exact permutations of 0..recordCount-1 (spec §6.1, verified
// against the corpus: MUSIC.LIB pages 887 and 894). The third, when
// present (ALBUM/ARTIST/GENRE but not ALLSONG), is *not* a permutation: it
// takes only as many distinct values as that category's level-1 (album)
// node count, each value repeated as many times as that album has songs —
// i.e. it looks like a per-song "which album" back-reference, though the
// precise ordering/grouping it uses is not pinned down here. Which sort key
// each array represents at all remains an open question (spec §10.3,
// TASKS.md T1.4b) — this package makes no further claim about their
// semantics beyond what's verified above.
func decodeIndexZone(data []byte, cats []Category, recordCount int) IndexZone {
	var zone IndexZone
	for _, c := range cats {
		var ci CategoryIndex
		ci.Category = c.Name

		for i := 0; i < 3; i++ {
			if c.NodePages[i] != 0 {
				nt := decodeNodeTable(data, c.NodePages[i], int(c.Counts[i]))
				ci.NodeTables = append(ci.NodeTables, nt)
			}
		}

		for i := 0; i < 3; i++ {
			if c.SortPages[i] == 0 {
				continue
			}
			ci.SortArrays = append(ci.SortArrays, decodeSortArray(data, c.SortPages[i], recordCount))
		}

		zone.Categories = append(zone.Categories, ci)
	}
	return zone
}
