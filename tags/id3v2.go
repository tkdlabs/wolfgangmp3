package tags

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
)

// readID3v2 parses an ID3v2.2/2.3/2.4 header and its frames, looking for
// TIT2 (title), TPE1 (artist), TALB (album), TCON (genre), TRCK (track
// number). Audio frame data itself is never decoded — only frames whose IDs
// we care about are read into memory; everything else is skipped by length.
//
// ID3v2.2 uses 3-character frame IDs and 3-byte sizes ("TT2", "TP1", "TAL",
// "TCO", "TRK" for the same fields) — it is supported on a best-effort
// basis for the frame IDs we care about, but is far less common in the
// wild than 2.3/2.4 and gets less testing here.
func readID3v2(r io.Reader) (Tags, error) {
	var t Tags

	hdr := make([]byte, 10)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return t, fmt.Errorf("tags: reading ID3v2 header: %w", err)
	}
	if string(hdr[0:3]) != "ID3" {
		return t, errors.New("tags: not an ID3v2 file (missing \"ID3\" magic)")
	}
	majorVersion := hdr[3]
	flags := hdr[5]
	tagSize := synchsafeUint32(hdr[6:10])

	// Skip the extended header if present (2.3/2.4 bit 6 of flags).
	body := make([]byte, tagSize)
	if _, err := io.ReadFull(r, body); err != nil {
		return t, fmt.Errorf("tags: reading ID3v2 tag body (%d bytes): %w", tagSize, err)
	}

	pos := 0
	if flags&0x40 != 0 {
		if len(body) < 4 {
			return t, errors.New("tags: ID3v2 extended header truncated")
		}
		var extSize uint32
		if majorVersion >= 4 {
			extSize = synchsafeUint32(body[0:4])
		} else {
			extSize = beUint32(body[0:4])
		}
		pos += int(extSize)
		if majorVersion < 4 {
			// In 2.3 the extended header size field does not include
			// itself; in 2.4 it does. Guard against a nonsensical
			// negative/huge skip either way.
			pos += 4
		}
		if pos > len(body) {
			return t, errors.New("tags: ID3v2 extended header size exceeds tag body")
		}
	}

	switch {
	case majorVersion == 2:
		parseID3v22Frames(body[pos:], &t)
	case majorVersion == 3, majorVersion == 4:
		parseID3v2Frames(body[pos:], majorVersion, &t)
	default:
		return t, fmt.Errorf("tags: unsupported ID3v2 major version %d", majorVersion)
	}

	return t, nil
}

// readMP3 dispatches an .mp3 file to ID3v2 if present, falling back to the
// older, fixed-128-byte ID3v1(.1) trailer at end-of-file otherwise. The
// real-world corpus this reader was validated against contains one 21-track
// album with no ID3v2 tag at all — only ID3v1 — so this fallback is not
// theoretical: without it, Read would simply fail on those files. See
// readID3v1's doc comment for the quirk this surfaced in the device's own
// stored records.
func readMP3(f io.ReadSeeker) (Tags, error) {
	var probe [3]byte
	if _, err := io.ReadFull(f, probe[:]); err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return Tags{}, fmt.Errorf("tags: probing MP3 header: %w", err)
	}
	if string(probe[:]) == "ID3" {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return Tags{}, err
		}
		return readID3v2(f)
	}
	return readID3v1(f)
}

// readID3v1 reads the legacy fixed-size 128-byte ID3v1 tag from the last
// 128 bytes of the file ("TAG" + 30-byte Title + 30-byte Artist + 30-byte
// Album + 4-byte Year + 30-byte Comment + 1-byte Genre ID). ID3v1.1 overlays
// a track number onto the comment field: byte 28 of the comment (index 125
// of the tag, 0-based) is zero and byte 29 (index 126) holds the track
// number.
//
// Real corpus quirk: the one 21-track album in the test corpus lacking
// ID3v2 (see readMP3) has its Artist/Album/Genre/TrackNumber match this
// ID3v1 tag exactly, but the device's stored *Title* is the filename
// ("Wilki - Cherman.mp3"), not the ID3v1 title field ("Cherman") — the
// original generator (or firmware) evidently falls back to the filename for
// Title specifically when there's no ID3v2 TIT2 frame, while still reading
// Artist/Album/Genre/Track from ID3v1. This reader deliberately returns the
// ID3v1 Title field, not the filename, since Read's contract is "read the
// tag," not "replicate this device's undocumented fallback behavior" — a
// caller building a from-scratch generator (T4.3) should decide explicitly
// whether it wants filename-fallback semantics.
func readID3v1(f io.ReadSeeker) (Tags, error) {
	var t Tags

	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return t, err
	}
	if size < 128 {
		return t, errors.New("tags: file too short for ID3v1 tag and no ID3v2 header present")
	}
	if _, err := f.Seek(size-128, io.SeekStart); err != nil {
		return t, err
	}
	buf := make([]byte, 128)
	if _, err := io.ReadFull(f, buf); err != nil {
		return t, fmt.Errorf("tags: reading ID3v1 tag: %w", err)
	}
	if string(buf[0:3]) != "TAG" {
		return t, errors.New("tags: no ID3v2 header and no ID3v1 trailer present")
	}

	trim := func(b []byte) string {
		return strings.TrimRight(strings.TrimRight(string(b), "\x00"), " ")
	}
	t.Title = trim(buf[3:33])
	t.Artist = trim(buf[33:63])
	t.Album = trim(buf[63:93])
	genreID := int(buf[127])
	if name := id3v1GenreName(genreID); name != "" {
		t.Genre = name
	}

	comment := buf[97:127]
	if comment[28] == 0 && comment[29] != 0 {
		n := int(comment[29])
		t.TrackNumber = &n
	}

	return t, nil
}

// synchsafeUint32 decodes a 4-byte big-endian "synchsafe" integer: each byte
// contributes only its low 7 bits (ID3v2's way of avoiding accidental
// frame-sync patterns in size fields).
func synchsafeUint32(b []byte) uint32 {
	return uint32(b[0])<<21 | uint32(b[1])<<14 | uint32(b[2])<<7 | uint32(b[3])
}

func beUint32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// parseID3v2Frames handles ID3v2.3 and ID3v2.4 frames: 4-char ID, 4-byte
// size (plain big-endian in 2.3, synchsafe in 2.4), 2-byte flags.
func parseID3v2Frames(body []byte, majorVersion byte, t *Tags) {
	pos := 0
	for pos+10 <= len(body) {
		id := string(body[pos : pos+4])
		if id == "\x00\x00\x00\x00" {
			break // padding reached
		}
		var size uint32
		if majorVersion >= 4 {
			size = synchsafeUint32(body[pos+4 : pos+8])
		} else {
			size = beUint32(body[pos+4 : pos+8])
		}
		pos += 10
		if pos+int(size) > len(body) {
			break // truncated/corrupt frame, stop rather than read garbage
		}
		frameData := body[pos : pos+int(size)]
		pos += int(size)

		applyFrame(id, frameData, t)
	}
}

// parseID3v22Frames handles the older ID3v2.2 layout: 3-char ID, 3-byte
// big-endian size, no frame flags.
func parseID3v22Frames(body []byte, t *Tags) {
	pos := 0
	for pos+6 <= len(body) {
		id := string(body[pos : pos+3])
		if id == "\x00\x00\x00" {
			break
		}
		size := uint32(body[pos+3])<<16 | uint32(body[pos+4])<<8 | uint32(body[pos+5])
		pos += 6
		if pos+int(size) > len(body) {
			break
		}
		frameData := body[pos : pos+int(size)]
		pos += int(size)

		// Map 2.2's 3-char IDs onto the 2.3/2.4 4-char names we key on.
		var id4 string
		switch id {
		case "TT2":
			id4 = "TIT2"
		case "TP1":
			id4 = "TPE1"
		case "TAL":
			id4 = "TALB"
		case "TCO":
			id4 = "TCON"
		case "TRK":
			id4 = "TRCK"
		default:
			continue
		}
		applyFrame(id4, frameData, t)
	}
}

func applyFrame(id string, data []byte, t *Tags) {
	switch id {
	case "TIT2":
		t.Title = decodeID3Text(data)
	case "TPE1":
		t.Artist = decodeID3Text(data)
	case "TALB":
		t.Album = decodeID3Text(data)
	case "TCON":
		t.Genre = resolveTCONGenre(decodeID3Text(data))
	case "TRCK":
		if n, ok := parseTrackNumber(decodeID3Text(data)); ok {
			t.TrackNumber = &n
		}
	}
}

// decodeID3Text decodes an ID3v2 text frame's payload: the first byte is an
// encoding indicator (0x00 Latin-1, 0x01 UTF-16 with BOM, 0x02 UTF-16BE
// without BOM (2.4 only), 0x03 UTF-8 (2.4 only)), followed by the text
// itself, which may be NUL-terminated.
func decodeID3Text(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	enc := data[0]
	body := data[1:]

	switch enc {
	case 0x00: // ISO-8859-1 / Latin-1
		body = trimNulLatin1(body)
		runes := make([]rune, len(body))
		for i, b := range body {
			runes[i] = rune(b)
		}
		return trimTextTrailingNul(string(runes))

	case 0x01: // UTF-16 with BOM (LE or BE)
		return decodeUTF16WithBOM(body)

	case 0x02: // UTF-16BE, no BOM (2.4 only)
		units := bytesToUint16BE(body)
		return trimTextTrailingNul(string(utf16.Decode(units)))

	case 0x03: // UTF-8 (2.4 only)
		return trimTextTrailingNul(string(trimNulLatin1(body)))

	default:
		// Unknown encoding byte: best-effort Latin-1 fallback.
		body = trimNulLatin1(body)
		runes := make([]rune, len(body))
		for i, b := range body {
			runes[i] = rune(b)
		}
		return trimTextTrailingNul(string(runes))
	}
}

func trimNulLatin1(b []byte) []byte {
	// Strip a single trailing NUL terminator if present, but keep any
	// internal content (multi-value text frames use NUL as a separator;
	// we only care about the first value here).
	if i := indexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

func indexByte(b []byte, c byte) int {
	for i, v := range b {
		if v == c {
			return i
		}
	}
	return -1
}

func trimTextTrailingNul(s string) string {
	return strings.TrimRight(s, "\x00")
}

func decodeUTF16WithBOM(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	var units []uint16
	if b[0] == 0xFF && b[1] == 0xFE {
		units = bytesToUint16LE(b[2:])
	} else if b[0] == 0xFE && b[1] == 0xFF {
		units = bytesToUint16BE(b[2:])
	} else {
		// No BOM despite the encoding byte claiming one; assume LE.
		units = bytesToUint16LE(b)
	}
	// Stop at the first NUL code unit (terminator).
	for i, u := range units {
		if u == 0 {
			units = units[:i]
			break
		}
	}
	return string(utf16.Decode(units))
}

func bytesToUint16LE(b []byte) []uint16 {
	n := len(b) / 2
	units := make([]uint16, n)
	for i := 0; i < n; i++ {
		units[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return units
}

func bytesToUint16BE(b []byte) []uint16 {
	n := len(b) / 2
	units := make([]uint16, n)
	for i := 0; i < n; i++ {
		units[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
	}
	return units
}

// parseTrackNumber parses ID3v2's TRCK / MP4's freeform track text, which
// is often "N" or "N/M" (current/total). Only N is returned.
func parseTrackNumber(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}
