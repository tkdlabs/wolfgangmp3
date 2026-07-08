package lib

import "unicode/utf16"

// Encoding identifies which of the two encodings (spec §4) a text field was
// stored in.
type Encoding int

const (
	// EncodingLatin1 is plain single-byte ASCII/Latin-1, NUL-terminated,
	// NUL-padded.
	EncodingLatin1 Encoding = iota
	// EncodingUTF16 is UTF-16LE with an "FF FE" BOM prefix, NUL-terminated,
	// NUL-padded.
	EncodingUTF16
)

func (e Encoding) String() string {
	switch e {
	case EncodingUTF16:
		return "UTF-16"
	case EncodingLatin1:
		return "Latin-1"
	default:
		return "unknown"
	}
}

// TextField is one decoded fixed-width text field (Title, Artist, Album,
// Genre — spec §4, §4.1).
//
// Raw holds the exact original bytes (fixed width per field), unmodified.
// It is kept separately from Value/Encoding — not collapsed into just the
// decoded string — for two reasons: callers need to know which encoding was
// detected for the encoding-optimization feature (spec §9b), and observed
// padding bytes past the NUL terminator are not reliably zero (leftover
// flash content), so exact re-serialization requires the raw bytes rather
// than a clean re-encode.
type TextField struct {
	Value    string
	Encoding Encoding
	Raw      []byte
}

// decodeTextField decodes one fixed-width text field per spec §4: either
// UTF-16LE with an "FF FE" BOM, or plain Latin-1, both NUL-terminated.
func decodeTextField(raw []byte) TextField {
	field := TextField{Raw: append([]byte(nil), raw...)}

	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		field.Encoding = EncodingUTF16
		var units []uint16
		for i := 2; i+1 < len(raw); i += 2 {
			u := uint16(raw[i]) | uint16(raw[i+1])<<8
			if u == 0 {
				break
			}
			units = append(units, u)
		}
		field.Value = string(utf16.Decode(units))
		return field
	}

	field.Encoding = EncodingLatin1
	end := 0
	for end < len(raw) && raw[end] != 0 {
		end++
	}
	runes := make([]rune, end)
	for i := 0; i < end; i++ {
		runes[i] = rune(raw[i]) // Latin-1 code point == byte value
	}
	field.Value = string(runes)
	return field
}
