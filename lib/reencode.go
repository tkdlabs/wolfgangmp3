package lib

// Package-level implementation of T2.1 (TASKS.md): an in-place field
// re-encoder for the encoding-optimization feature (spec §9b).
//
// Text fields (Title/Artist/Album/Genre — spec §4) are stored either as
// UTF-16LE with an "FF FE" BOM, or as plain Latin-1, copied verbatim from
// whatever the source tag used. UTF-16 costs roughly twice the bytes per
// character of Latin-1 for the same content, so a field that happens to be
// UTF-16-encoded but contains only Latin-1-representable characters is
// wasting roughly half its usable character budget. This file rewrites such
// fields to Latin-1 in place, without touching anything else in the record.

// FieldKind names which of a record's four text fields was re-encoded.
type FieldKind int

const (
	FieldTitle FieldKind = iota
	FieldArtist
	FieldAlbum
	FieldGenre
)

func (k FieldKind) String() string {
	switch k {
	case FieldTitle:
		return "Title"
	case FieldArtist:
		return "Artist"
	case FieldAlbum:
		return "Album"
	case FieldGenre:
		return "Genre"
	default:
		return "unknown"
	}
}

// FieldChange describes one field that was re-encoded from UTF-16 to
// Latin-1.
type FieldChange struct {
	RecordIndex int
	Field       FieldKind
	Value       string // decoded value; unchanged by the re-encode (lossless)
	OldBytes    int    // width of the field, i.e. bytes used before (fixed width, unchanged)
	OldUsed     int    // bytes actually used by the UTF-16 encoding: BOM + 2*runes + 2-byte NUL
	NewUsed     int    // bytes used by the new Latin-1 encoding: runes + 1-byte NUL
}

// fieldWidth returns the fixed byte width of the given field kind, per spec
// §4.1 / §5.
func fieldWidth(k FieldKind) int {
	switch k {
	case FieldTitle:
		return titleLen
	case FieldArtist:
		return artistLen
	case FieldAlbum:
		return albumLen
	case FieldGenre:
		return genreLen
	default:
		panic("lib: unknown FieldKind")
	}
}

// reencodeFieldToLatin1 attempts to rewrite tf from UTF-16 to Latin-1 in
// place. It only touches tf if all three conditions in T2.1 hold:
//
//  1. tf is currently UTF-16-encoded;
//  2. every rune in the decoded value is < U+0100 (representable in Latin-1);
//  3. the Latin-1 encoding, including its own NUL terminator, fits within
//     width bytes without truncating any character.
//
// If any condition fails, tf is left completely untouched. Returns whether
// a change was made, and (if so) the byte-usage figures for reporting.
func reencodeFieldToLatin1(tf *TextField, width int) (changed bool, oldUsed, newUsed int) {
	if tf.Encoding != EncodingUTF16 {
		return false, 0, 0
	}

	runes := []rune(tf.Value)
	for _, r := range runes {
		if r >= 0x100 {
			return false, 0, 0
		}
	}

	newUsed = len(runes) + 1 // content bytes + NUL terminator
	if newUsed > width {
		return false, 0, 0
	}

	// Bytes actually used by the old UTF-16 encoding: 2-byte BOM + 2 bytes
	// per rune + 2-byte NUL terminator (not counting trailing pad past the
	// terminator).
	oldUsed = 2 + 2*len(runes) + 2

	raw := make([]byte, width) // zero-initialized: NUL terminator + padding
	for i, r := range runes {
		raw[i] = byte(r)
	}

	tf.Raw = raw
	tf.Encoding = EncodingLatin1
	// tf.Value is unchanged - the re-encode is lossless by construction.

	return true, oldUsed, newUsed
}

// ReencodeToLatin1 walks every record in f and rewrites any Title/Artist/
// Album/Genre field that is currently UTF-16-encoded, contains only
// Latin-1-representable characters, and whose Latin-1 form (with its own
// NUL terminator) fits the field's fixed byte width without truncation.
//
// Fields that don't meet all three conditions are left byte-for-byte
// untouched - this function never truncates or partially re-encodes a
// field as a side effect. Everything outside the byte ranges of the fields
// actually changed - including the rest of each record's trailer and the
// whole Tail (index zone + garbage region) - is guaranteed unaffected,
// since this only mutates TextField.Raw/Encoding on the fields that
// qualify, and Record.encode() copies each field's Raw verbatim into its
// fixed-width slot.
//
// Returns the list of fields that were changed, in record order. len(...)
// on the result is the field-change count.
func ReencodeToLatin1(f *File) []FieldChange {
	var changes []FieldChange
	for i := range f.Records {
		r := &f.Records[i]
		fields := []struct {
			kind FieldKind
			tf   *TextField
		}{
			{FieldTitle, &r.Title},
			{FieldArtist, &r.Artist},
			{FieldAlbum, &r.Album},
			{FieldGenre, &r.Genre},
		}
		for _, fld := range fields {
			width := fieldWidth(fld.kind)
			changed, oldUsed, newUsed := reencodeFieldToLatin1(fld.tf, width)
			if !changed {
				continue
			}
			changes = append(changes, FieldChange{
				RecordIndex: i,
				Field:       fld.kind,
				Value:       fld.tf.Value,
				OldBytes:    width,
				OldUsed:     oldUsed,
				NewUsed:     newUsed,
			})
		}
	}
	return changes
}
