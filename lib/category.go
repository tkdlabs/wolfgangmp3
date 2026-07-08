package lib

import (
	"bytes"
	"encoding/binary"
)

// CategoryEntrySize is the size, in bytes, of one category descriptor table
// entry: 8-byte name + 10 uint16 values (spec §3.2). Earlier drafts of the
// spec (v1) assumed a 16-byte name, which swallowed the first four uint16
// fields — see spec §11 errata. This implementation uses 8 bytes.
const CategoryEntrySize = 28

// categorySlotCount is the fixed number of 28-byte slots the category
// table occupies. The spec (§3.2) describes entries as "running until a
// zero name byte", but AUDIBLE.LIB disproves that as a *parsing* rule: it
// has "BOOK" at slot 0, an all-zero (blank) slot at slot 1, and "AUTHOR" at
// slot 2 — a populated entry follows a blank one. The table is a fixed set
// of positional slots (empirically 17, filling the region up to the "55
// AA" marker with 18 bytes to spare), not a packed list that terminates at
// the first empty entry.
const categorySlotCount = (CategoryTableEnd - HeaderSize) / CategoryEntrySize

// Category is one entry of the category descriptor table (spec §3.2).
//
// Counts, NodePages and SortPages are three parallel triples plus a spare
// (v9, unused, not exposed):
//   - Counts[i]    = entry count for browse level i (v0..v2)
//   - NodePages[i] = 512-byte page offset of the node table for level i (v3..v5)
//   - SortPages[i] = 512-byte page offset of a sort array (v6..v8)
//
// Slot is the entry's fixed position (0-based) within the category table.
// Populated categories are not necessarily contiguous from slot 0 — see
// categorySlotCount.
type Category struct {
	Name      string
	Slot      int
	Counts    [3]uint16
	NodePages [3]uint16
	SortPages [3]uint16
}

func (c Category) encode() []byte {
	b := make([]byte, CategoryEntrySize)
	copy(b[0:8], c.Name)
	for i := 0; i < 3; i++ {
		binary.LittleEndian.PutUint16(b[8+2*i:], c.Counts[i])
	}
	for i := 0; i < 3; i++ {
		binary.LittleEndian.PutUint16(b[14+2*i:], c.NodePages[i])
	}
	for i := 0; i < 3; i++ {
		binary.LittleEndian.PutUint16(b[20+2*i:], c.SortPages[i])
	}
	// v9 (bytes 26:28) is unused, always 0.
	return b
}

// decodeCategoryTable parses the category descriptor table occupying file
// bytes [HeaderSize:CategoryTableEnd) as categorySlotCount fixed-position
// 28-byte slots (see categorySlotCount doc), returning only the populated
// (non-zero-name) ones, each tagged with its slot position. USERPL*.PL has
// no category table at all, which this handles naturally: every slot is
// zero, yielding an empty slice.
func decodeCategoryTable(region []byte) []Category {
	var cats []Category
	for slot := 0; slot < categorySlotCount; slot++ {
		off := slot * CategoryEntrySize
		if region[off] == 0 {
			continue
		}
		name := string(bytes.TrimRight(region[off:off+8], "\x00"))
		c := Category{Name: name, Slot: slot}
		for i := 0; i < 3; i++ {
			c.Counts[i] = binary.LittleEndian.Uint16(region[off+8+2*i:])
		}
		for i := 0; i < 3; i++ {
			c.NodePages[i] = binary.LittleEndian.Uint16(region[off+14+2*i:])
		}
		for i := 0; i < 3; i++ {
			c.SortPages[i] = binary.LittleEndian.Uint16(region[off+20+2*i:])
		}
		cats = append(cats, c)
	}
	return cats
}

// encodeCategoryTable builds the full [HeaderSize:CategoryTableEnd) region:
// category entries placed at their fixed slot positions, zero padding
// elsewhere, and the "55 AA" marker in the final two bytes (spec §3.3).
func encodeCategoryTable(cats []Category) []byte {
	region := make([]byte, CategoryTableEnd-HeaderSize)
	for _, c := range cats {
		off := c.Slot * CategoryEntrySize
		copy(region[off:off+CategoryEntrySize], c.encode())
	}
	// Marker sits at absolute offset MarkerOffset, i.e. relative to this
	// region at MarkerOffset-HeaderSize.
	markerOff := MarkerOffset - HeaderSize
	region[markerOff] = 0x55
	region[markerOff+1] = 0xAA
	return region
}
