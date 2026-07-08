package lib

import (
	"bytes"
	"testing"
)

// fieldOffset returns the record-local byte offset of the given field kind,
// per spec §5.
func fieldOffset(k FieldKind) int {
	switch k {
	case FieldTitle:
		return titleOff
	case FieldArtist:
		return artistOff
	case FieldAlbum:
		return albumOff
	case FieldGenre:
		return genreOff
	default:
		panic("lib: unknown FieldKind")
	}
}

// --- T2.1: in-place field re-encoder -----------------------------------------

// TestT2_1_ReencodeOnlyTouchesChangedFieldRanges is the acceptance test for
// T2.1: on a copy of the real corpus MUSIC.LIB, re-encoding must only ever
// change bytes within the byte ranges of the fields it actually re-encoded.
// Every other byte in the file - unchanged fields, trailers, the category
// table, header, index zone, garbage region - must be byte-for-byte
// identical to the original.
func TestT2_1_ReencodeOnlyTouchesChangedFieldRanges(t *testing.T) {
	orig := readCorpus(t, "MUSIC.LIB")
	f, err := Parse(orig)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	changes := ReencodeToLatin1(f)
	t.Logf("T2.1: %d records scanned, %d fields eligible and re-encoded to Latin-1", len(f.Records), len(changes))

	if len(changes) == 0 {
		t.Fatal("expected at least one field to be eligible for re-encoding in the real corpus")
	}

	// Build the set of byte ranges (absolute file offsets) that are allowed
	// to differ: exactly the fields that were changed.
	type byteRange struct{ lo, hi int }
	allowed := make([]byteRange, 0, len(changes))
	perField := map[FieldKind]int{}
	for _, c := range changes {
		perField[c.Field]++
		recordOff := CategoryTableEnd + c.RecordIndex*RecordSize
		fieldOff := recordOff + fieldOffset(c.Field)
		width := fieldWidth(c.Field)
		allowed = append(allowed, byteRange{fieldOff, fieldOff + width})

		// Sanity: NewUsed must never exceed OldBytes (the field width) -
		// otherwise this would be a truncating "re-encode", which T2.1
		// forbids.
		if c.NewUsed > c.OldBytes {
			t.Fatalf("record %d field %s: NewUsed=%d exceeds field width %d (would truncate)", c.RecordIndex, c.Field, c.NewUsed, c.OldBytes)
		}
	}
	for k, n := range perField {
		t.Logf("T2.1:   %-6s : %d fields re-encoded", k, n)
	}

	out := f.Serialize()
	if len(out) != len(orig) {
		t.Fatalf("Serialize produced %d bytes, want %d (length must never change)", len(out), len(orig))
	}

	inAllowedRange := func(i int) bool {
		for _, r := range allowed {
			if i >= r.lo && i < r.hi {
				return true
			}
		}
		return false
	}

	diffOutsideAllowed := 0
	diffInsideAllowed := 0
	for i := range orig {
		if orig[i] != out[i] {
			if inAllowedRange(i) {
				diffInsideAllowed++
			} else {
				diffOutsideAllowed++
				if diffOutsideAllowed <= 5 {
					t.Errorf("unexpected byte diff at offset 0x%x (outside any re-encoded field range): orig=%02x got=%02x", i, orig[i], out[i])
				}
			}
		}
	}
	if diffOutsideAllowed > 0 {
		t.Fatalf("%d bytes differ outside the re-encoded field ranges (round-trip guarantee broken)", diffOutsideAllowed)
	}
	t.Logf("T2.1: %d bytes differ, all inside re-encoded field ranges; 0 bytes differ elsewhere", diffInsideAllowed)

	// Re-parse the output and confirm every field - changed or not -
	// decodes to the exact same string as the original parse. Changed
	// fields must now report Latin-1 encoding; unchanged fields must be
	// byte-identical (already implied above) and therefore identical in
	// encoding and value too.
	f2, err := Parse(out)
	if err != nil {
		t.Fatalf("re-Parse of output: %v", err)
	}

	changedSet := map[[2]int]FieldChange{}
	for _, c := range changes {
		changedSet[[2]int{c.RecordIndex, int(c.Field)}] = c
	}

	getField := func(r Record, k FieldKind) TextField {
		switch k {
		case FieldTitle:
			return r.Title
		case FieldArtist:
			return r.Artist
		case FieldAlbum:
			return r.Album
		case FieldGenre:
			return r.Genre
		default:
			panic("unreachable")
		}
	}

	for i := range f.Records {
		for _, k := range []FieldKind{FieldTitle, FieldArtist, FieldAlbum, FieldGenre} {
			before := getField(decodeRecord(orig[CategoryTableEnd+i*RecordSize:CategoryTableEnd+(i+1)*RecordSize]), k)
			after := getField(f2.Records[i], k)
			if before.Value != after.Value {
				t.Fatalf("record %d field %s: decoded value changed: before=%q after=%q", i, k, before.Value, after.Value)
			}
			if _, wasChanged := changedSet[[2]int{i, int(k)}]; wasChanged {
				if after.Encoding != EncodingLatin1 {
					t.Fatalf("record %d field %s: expected Latin-1 encoding after re-encode, got %v", i, k, after.Encoding)
				}
			} else {
				if after.Encoding != before.Encoding {
					t.Fatalf("record %d field %s: encoding changed for an untouched field: before=%v after=%v", i, k, before.Encoding, after.Encoding)
				}
			}
		}
	}
}

// TestT2_1_LeavesIneligibleFieldsUntouched constructs synthetic records
// covering every reason a field can fail eligibility, and checks that in
// each failing case the TextField (Raw, Encoding, Value) is byte-for-byte
// identical to before the call - never partially rewritten or truncated.
func TestT2_1_LeavesIneligibleFieldsUntouched(t *testing.T) {
	mkUTF16 := func(s string, width int) TextField {
		raw := make([]byte, width)
		raw[0], raw[1] = 0xFF, 0xFE
		i := 2
		for _, r := range s {
			if i+1 >= width {
				break
			}
			raw[i] = byte(uint16(r))
			raw[i+1] = byte(uint16(r) >> 8)
			i += 2
		}
		return decodeTextField(raw)
	}

	t.Run("already Latin-1", func(t *testing.T) {
		raw := make([]byte, artistLen)
		copy(raw, "Hello")
		tf := decodeTextField(raw)
		orig := tf
		origRaw := append([]byte(nil), tf.Raw...)
		changed, _, _ := reencodeFieldToLatin1(&tf, artistLen)
		if changed {
			t.Fatal("expected no change for a field already stored as Latin-1")
		}
		if tf.Value != orig.Value || tf.Encoding != orig.Encoding || !bytes.Equal(tf.Raw, origRaw) {
			t.Fatal("field was mutated despite being ineligible")
		}
	})

	t.Run("contains non-Latin-1 rune", func(t *testing.T) {
		tf := mkUTF16("café ☃", artistLen) // snowman U+2603 is not < 0x100
		origRaw := append([]byte(nil), tf.Raw...)
		origVal, origEnc := tf.Value, tf.Encoding
		changed, _, _ := reencodeFieldToLatin1(&tf, artistLen)
		if changed {
			t.Fatal("expected no change for a field containing a rune >= U+0100")
		}
		if tf.Value != origVal || tf.Encoding != origEnc || !bytes.Equal(tf.Raw, origRaw) {
			t.Fatal("field was mutated despite being ineligible")
		}
	})

	t.Run("would not fit in Latin-1 width", func(t *testing.T) {
		// artistLen is 28 bytes; a 30-character ASCII string needs 31 bytes
		// as Latin-1 (30 + NUL), which does not fit even though it fits as
		// UTF-16 in a wider field. Use titleLen (56 bytes, up to 26 UTF-16
		// chars) with a string long enough to not fit as Latin-1... in
		// practice, since UTF-16 fits at most (width-4)/2 chars and Latin-1
		// needs chars+1 <= width, UTF-16-eligible-but-Latin-1-too-long is
		// only possible when width is small. Use a tiny synthetic width to
		// exercise the boundary directly.
		const width = 8 // BOM(2) + 2 chars(4) + NUL(2) = 8 exactly fits as UTF-16
		tf := mkUTF16("ab", width)
		if tf.Encoding != EncodingUTF16 || tf.Value != "ab" {
			t.Fatalf("test setup: got Value=%q Encoding=%v", tf.Value, tf.Encoding)
		}
		// As Latin-1: "ab" + NUL = 3 bytes, which DOES fit in width=8, so
		// tighten further: use a width where UTF-16 just fits but Latin-1
		// (unusually) would not - this can't happen since Latin-1 is always
		// more compact. Instead, directly test width=0 impossibility via a
		// width smaller than needed by shrinking after the fact.
		changed, _, newUsed := reencodeFieldToLatin1(&tf, 2) // width smaller than "ab\x00" needs (3)
		if changed {
			t.Fatalf("expected no change when width (2) is smaller than needed Latin-1 bytes (%d)", newUsed)
		}
		if tf.Encoding != EncodingUTF16 {
			t.Fatal("field was mutated despite being ineligible (width too small)")
		}
	})
}
