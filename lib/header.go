// Package lib implements a reader (and byte-exact re-serializer) for the
// WOLFANG/CocoBear-family MP3 player's .LIB/.PL index file format.
//
// The format is reverse-engineered, not vendor-documented. See
// LIB_FORMAT_SPEC.md in the repository root for the full specification and
// its confidence markers (confirmed / probable / speculative). This package
// follows that spec literally: fields marked speculative in the spec are
// exposed as opaque, explicitly-named "Unknown*" values here rather than
// being given invented semantics.
package lib

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// HeaderSize is the size, in bytes, of the fixed file header (spec §3.1).
const HeaderSize = 0x10

// CategoryTableEnd is the file offset at which the record table begins
// (spec §3.4). The category descriptor table (spec §3.2) occupies the
// region between HeaderSize and CategoryTableEnd, zero-padded, with the
// "55 AA" marker (spec §3.3) in its final two bytes.
const CategoryTableEnd = 0x200

// MarkerOffset is the file offset of the "55 AA" sanity marker (spec §3.3).
const MarkerOffset = 0x1FE

// RecordSize is the fixed size, in bytes, of one record slot (spec §3.4).
const RecordSize = 256

// Header is the 16-byte file header (spec §3.1).
type Header struct {
	// Magic is the ASCII content-type tag ("MUSIC", "M3U", "PICTURE",
	// "EBOOK", "VIDEO", "AUDIBLE") or, for playlists, the filename itself
	// ("USERPL1"). Trailing NULs are stripped.
	Magic string
	// RecordCount is the number of live records (spec §3.1, §3.4).
	RecordCount uint16
	// Version is always 1 for a populated .LIB, 0 for USERPL*.PL
	// (spec §3.1 marks this 🟡 "format version?").
	Version uint16
}

func decodeHeader(b []byte) (Header, error) {
	if len(b) < HeaderSize {
		return Header{}, fmt.Errorf("lib: header short read: %d bytes", len(b))
	}
	magic := string(bytes.TrimRight(b[0:8], "\x00"))
	recordCount := binary.LittleEndian.Uint16(b[8:10])
	version := binary.LittleEndian.Uint16(b[10:12])
	return Header{Magic: magic, RecordCount: recordCount, Version: version}, nil
}

func (h Header) encode() []byte {
	b := make([]byte, HeaderSize)
	copy(b[0:8], h.Magic)
	binary.LittleEndian.PutUint16(b[8:10], h.RecordCount)
	binary.LittleEndian.PutUint16(b[10:12], h.Version)
	// bytes 0x0C..0x0F are always 0 (spec §3.1).
	return b
}
