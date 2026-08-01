package lib

import (
	"fmt"
	"unicode/utf16"
)

// genreStoreLen is the real storage width of the Genre field, 28 bytes — the
// vendor struct (plist_f_info_t, spec §5) confirms 0x70..0x8B is Genre and the
// 8 bytes at 0x8C are a separate track_string. (The reader tolerates the older
// 36 for round-tripping; the writer must not spill into track_string.)
const genreStoreLen = 28

// EncodeTextField encodes a string into a fixed-width MUSIC.LIB text field of
// byteWidth bytes (spec §4): Latin-1 when every rune fits losslessly (which
// roughly doubles the usable character budget), otherwise UTF-16LE with an
// "FF FE" BOM. Both are NUL-terminated and NUL-padded, and silently truncated
// to fit. The returned TextField's Value reflects what was actually stored
// (i.e. post-truncation), so a caller sees exactly what the device will show.
func EncodeTextField(s string, byteWidth int) TextField {
	return decodeTextField(encodeTextRaw(s, byteWidth))
}

func encodeTextRaw(s string, byteWidth int) []byte {
	raw := make([]byte, byteWidth)

	latin1 := true
	for _, r := range s {
		if r > 0xFF {
			latin1 = false
			break
		}
	}

	if latin1 {
		// One byte per rune, leaving at least one trailing NUL.
		n := 0
		for _, r := range s {
			if n >= byteWidth-1 {
				break
			}
			raw[n] = byte(r)
			n++
		}
		return raw
	}

	// UTF-16LE: 2-byte BOM, then code units, leaving a 2-byte NUL terminator.
	raw[0] = 0xFF
	raw[1] = 0xFE
	n := 2
	for _, u := range utf16.Encode([]rune(s)) {
		if n+2 > byteWidth-2 {
			break
		}
		raw[n] = byte(u)
		raw[n+1] = byte(u >> 8)
		n += 2
	}
	return raw
}

// NewMusicRecord builds one MUSIC.LIB record from decoded field values, a
// format tag ("MP3"/"M4A"/"FLA"), an optional track number, and a Trailer
// carrying the file's exFAT coordinates and chain fields. Text fields are
// encoded and truncated per spec §4/§4.1; the format tag is written verbatim.
func NewMusicRecord(title, artist, album, genre, format string, tr Trailer) Record {
	r := Record{
		Title:     EncodeTextField(title, titleLen),
		Artist:    EncodeTextField(artist, artistLen),
		Album:     EncodeTextField(album, albumLen),
		Genre:     EncodeTextField(genre, genreStoreLen),
		FormatTag: format,
		Trailer:   tr,
	}
	copy(r.formatRaw[:], format)
	return r
}

// NewMusicFile assembles a complete MUSIC.LIB from records and builds its
// browse index (Reindex). capacity is the total file size in bytes — the
// device allocates a fixed capacity (1,536,000 for MUSIC.LIB) regardless of
// record count, so pass that to match, leaving room for the index zone and the
// unused tail. The records must already carry their Prev/Next chain and exFAT
// coordinates; Reindex builds the category table, node tables and v6/v7/v8.
func NewMusicFile(records []Record, capacity int) (*File, error) {
	recordTableEnd := CategoryTableEnd + RecordSize*len(records)
	if recordTableEnd > capacity {
		return nil, fmt.Errorf("lib: %d records (%d bytes) do not fit in capacity %d bytes",
			len(records), recordTableEnd, capacity)
	}
	f := &File{
		Header: Header{
			Magic:       "MUSIC",
			RecordCount: uint16(len(records)),
			Version:     1,
		},
		Records: records,
		Tail:    make([]byte, capacity-recordTableEnd),
	}
	if err := f.Reindex(); err != nil {
		return nil, err
	}
	return f, nil
}
