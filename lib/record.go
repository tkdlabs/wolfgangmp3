package lib

import (
	"bytes"
	"encoding/binary"
)

// Field offsets and widths within a 256-byte record (spec §5).
const (
	titleOff  = 0x00
	titleLen  = 56
	artistOff = 0x38
	artistLen = 28
	albumOff  = 0x54
	albumLen  = 28
	genreOff  = 0x70
	genreLen  = 36
	formatOff = 0x94
	formatLen = 4
	trailerOff = 0x98
	trailerLen = 104 // 0x98..0x100

	// dirLayerDepthOff is the byte offset, within UnknownBC (which starts at
	// record offset 0xBC), of the u16 layer-depth field at record offset 0xF0
	// (spec §5.2): the number of ancestor directories in the path chain.
	dirLayerDepthOff = 0xF0 - 0xBC
)

// Trailer is the 104-byte trailer of a record (spec §5.2).
//
// TrackNumber, DirCluster, DirentOffset, Prev and Next have confirmed (🟢)
// meanings. Unknown98 and UnknownA8 are near-constant fields with no
// established meaning (🔴); UnknownAA correlates loosely with format but is
// unexplained (🔴).
//
// UnknownAC onward is the `dir_layer_info` / pdir_layer_t of the vendor struct
// (spec §5.2, §12) — a directory-layer path chain, now fully decoded (2026-07-14
// against a fresh firmware capture): a top-down sequence of
// (dirent_offset, first_cluster) pairs, one per directory from the content root
// (`Music/`) down to the file's immediate parent, followed by a "leaf cursor"
// pair (F + 32·audioOrd, 0) where F is the file's own DirentOffset and audioOrd
// is its 1-based position among audio files in that directory. The chain
// occupies 0xAC onward as u32 LE pairs: pair 0 at UnknownAC/UnknownB0, pair 1 at
// UnknownB4/UnknownB8, the rest in UnknownBC. Build it with SetDirLayer. The
// struct keeps the raw split fields so reading the corpus still round-trips
// byte-exactly, including the firmware's occasional stale traversal residue in
// the leaf cursor's cluster slot and the uninitialized 0xE8..0xFF tail.
type Trailer struct {
	Unknown98    uint16
	TrackNumber  uint16
	DirCluster   uint32
	DirentOffset uint32
	Prev         uint16
	Next         uint16
	UnknownA8    uint16
	UnknownAA    uint16
	UnknownAC    uint32
	UnknownB0    uint32
	UnknownB4    uint32
	UnknownB8    uint32
	UnknownBC    [68]byte
}

// SetDirLayer writes the full directory-layer structure (pdir_layer_t, spec
// §5.2) from the path-chain pairs. pairs is the top-down chain from the content
// root to the file's parent, then the leaf cursor pair (see the Trailer doc);
// so the directory depth is len(pairs)-1. It sets three things, which is what a
// hand-built record needs for the device to PLAY it rather than crash to the
// menu (confirmed 2026-07-14: a zero depth field faults the firmware on select):
//   - the (offset, cluster) pairs from 0xAC (pair 0 at UnknownAC/B0, pair 1 at
//     UnknownB4/B8, the rest in UnknownBC);
//   - UnknownAA (0xAA) = the depth bitmask ((1<<depth)-1)<<8;
//   - the u16 depth at 0xF0.
// The pair region holds far more than the observed max of 5 pairs (depth 4), so
// pairs never reach the depth field; deeper input is clamped defensively.
func (t *Trailer) SetDirLayer(pairs [][2]uint32) {
	t.UnknownAC, t.UnknownB0 = 0, 0
	t.UnknownB4, t.UnknownB8 = 0, 0
	t.UnknownBC = [68]byte{}
	for i, p := range pairs {
		switch {
		case i == 0:
			t.UnknownAC, t.UnknownB0 = p[0], p[1]
		case i == 1:
			t.UnknownB4, t.UnknownB8 = p[0], p[1]
		default:
			off := (i - 2) * 8
			if off+8 > dirLayerDepthOff { // never overwrite the depth field
				break
			}
			binary.LittleEndian.PutUint32(t.UnknownBC[off:], p[0])
			binary.LittleEndian.PutUint32(t.UnknownBC[off+4:], p[1])
		}
	}
	depth := len(pairs) - 1
	if depth < 0 {
		depth = 0
	}
	t.UnknownAA = uint16(((1 << uint(depth)) - 1) << 8)
	binary.LittleEndian.PutUint16(t.UnknownBC[dirLayerDepthOff:], uint16(depth))
}

func decodeTrailer(b []byte) Trailer {
	var t Trailer
	t.Unknown98 = binary.LittleEndian.Uint16(b[0x00:])
	t.TrackNumber = binary.LittleEndian.Uint16(b[0x02:])
	t.DirCluster = binary.LittleEndian.Uint32(b[0x04:])
	t.DirentOffset = binary.LittleEndian.Uint32(b[0x08:])
	t.Prev = binary.LittleEndian.Uint16(b[0x0C:])
	t.Next = binary.LittleEndian.Uint16(b[0x0E:])
	t.UnknownA8 = binary.LittleEndian.Uint16(b[0x10:])
	t.UnknownAA = binary.LittleEndian.Uint16(b[0x12:])
	t.UnknownAC = binary.LittleEndian.Uint32(b[0x14:])
	t.UnknownB0 = binary.LittleEndian.Uint32(b[0x18:])
	t.UnknownB4 = binary.LittleEndian.Uint32(b[0x1C:])
	t.UnknownB8 = binary.LittleEndian.Uint32(b[0x20:])
	copy(t.UnknownBC[:], b[0x24:0x24+68])
	return t
}

func (t Trailer) encode() []byte {
	b := make([]byte, trailerLen)
	binary.LittleEndian.PutUint16(b[0x00:], t.Unknown98)
	binary.LittleEndian.PutUint16(b[0x02:], t.TrackNumber)
	binary.LittleEndian.PutUint32(b[0x04:], t.DirCluster)
	binary.LittleEndian.PutUint32(b[0x08:], t.DirentOffset)
	binary.LittleEndian.PutUint16(b[0x0C:], t.Prev)
	binary.LittleEndian.PutUint16(b[0x0E:], t.Next)
	binary.LittleEndian.PutUint16(b[0x10:], t.UnknownA8)
	binary.LittleEndian.PutUint16(b[0x12:], t.UnknownAA)
	binary.LittleEndian.PutUint32(b[0x14:], t.UnknownAC)
	binary.LittleEndian.PutUint32(b[0x18:], t.UnknownB0)
	binary.LittleEndian.PutUint32(b[0x1C:], t.UnknownB4)
	binary.LittleEndian.PutUint32(b[0x20:], t.UnknownB8)
	copy(b[0x24:0x24+68], t.UnknownBC[:])
	return b
}

// Record is one 256-byte record slot (spec §5).
type Record struct {
	Title  TextField
	Artist TextField
	Album  TextField
	Genre  TextField

	// FormatTag is the decoded, NUL-trimmed format tag ("MP3", "M4A",
	// "FLA", "M3U" — spec §5.1). formatRaw holds the original 4 bytes for
	// exact re-serialization.
	FormatTag string
	formatRaw [formatLen]byte

	Trailer Trailer
}

func decodeRecord(b []byte) Record {
	var r Record
	r.Title = decodeTextField(b[titleOff : titleOff+titleLen])
	r.Artist = decodeTextField(b[artistOff : artistOff+artistLen])
	r.Album = decodeTextField(b[albumOff : albumOff+albumLen])
	r.Genre = decodeTextField(b[genreOff : genreOff+genreLen])
	copy(r.formatRaw[:], b[formatOff:formatOff+formatLen])
	r.FormatTag = string(bytes.TrimRight(r.formatRaw[:], "\x00"))
	r.Trailer = decodeTrailer(b[trailerOff : trailerOff+trailerLen])
	return r
}

func (r Record) encode() []byte {
	b := make([]byte, RecordSize)
	copy(b[titleOff:titleOff+titleLen], r.Title.Raw)
	copy(b[artistOff:artistOff+artistLen], r.Artist.Raw)
	copy(b[albumOff:albumOff+albumLen], r.Album.Raw)
	copy(b[genreOff:genreOff+genreLen], r.Genre.Raw)
	copy(b[formatOff:formatOff+formatLen], r.formatRaw[:])
	copy(b[trailerOff:trailerOff+trailerLen], r.Trailer.encode())
	return b
}
