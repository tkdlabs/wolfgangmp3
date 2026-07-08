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
)

// Trailer is the 104-byte trailer of a record (spec §5.2).
//
// Only TrackNumber, DirCluster, DirentOffset, Prev and Next have confirmed
// (🟢) meanings. Unknown98 and UnknownA8 are near-constant fields with no
// established meaning (🔴); UnknownAA correlates loosely with format but is
// unexplained (🔴); UnknownAC/UnknownB0/UnknownB4/UnknownB8 are believed to
// be part of a "path chain" of (dirent_offset, cluster) pairs (🟡, spec
// §5.2) but the exact pair ordering past UnknownB8 is not pinned down.
// UnknownBC is the raw, unstructured remainder (0xBC..0xFF), which includes
// the explicitly-garbage/uninitialized region 0xE8..0xFF (spec §5.2) — it
// is kept as opaque bytes rather than subdivided, since the spec does not
// commit to a field layout there ("per-directory constant, then zeros").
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
