package tags

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

// flacVorbisCommentBlockType is the FLAC metadata block type for a Vorbis
// comment block (the container FLAC uses for tags).
const flacVorbisCommentBlockType = 4

// readFLAC parses the FLAC metadata block sequence (magic "fLaC" followed
// by a run of type+length-prefixed blocks) looking for the VORBIS_COMMENT
// block. Audio frames (which start immediately after the last metadata
// block) are never reached.
func readFLAC(r io.Reader) (Tags, error) {
	var t Tags

	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return t, fmt.Errorf("tags: reading FLAC magic: %w", err)
	}
	if string(magic[:]) != "fLaC" {
		return t, errors.New("tags: not a FLAC file (missing \"fLaC\" magic)")
	}

	for {
		var hdr [4]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return t, fmt.Errorf("tags: reading FLAC metadata block header: %w", err)
		}
		last := hdr[0]&0x80 != 0
		blockType := hdr[0] & 0x7F
		length := int(hdr[1])<<16 | int(hdr[2])<<8 | int(hdr[3])

		if blockType == flacVorbisCommentBlockType {
			body := make([]byte, length)
			if _, err := io.ReadFull(r, body); err != nil {
				return t, fmt.Errorf("tags: reading FLAC VORBIS_COMMENT block: %w", err)
			}
			if err := parseVorbisComment(body, &t); err != nil {
				return t, err
			}
		} else {
			if _, err := io.CopyN(io.Discard, r, int64(length)); err != nil {
				return t, fmt.Errorf("tags: skipping FLAC metadata block (type %d, %d bytes): %w", blockType, length, err)
			}
		}

		if last {
			break
		}
	}

	return t, nil
}

// parseVorbisComment decodes a Vorbis comment block body: a length-prefixed
// vendor string, a 32-bit LE comment count, then that many length-prefixed
// "KEY=value" UTF-8 strings. Keys are matched case-insensitively per the
// Vorbis comment spec.
func parseVorbisComment(b []byte, t *Tags) error {
	pos := 0
	readLPString := func() (string, error) {
		if pos+4 > len(b) {
			return "", errors.New("tags: FLAC VORBIS_COMMENT truncated (length prefix)")
		}
		n := int(binary.LittleEndian.Uint32(b[pos : pos+4]))
		pos += 4
		if n < 0 || pos+n > len(b) {
			return "", errors.New("tags: FLAC VORBIS_COMMENT truncated (string body)")
		}
		s := string(b[pos : pos+n])
		pos += n
		return s, nil
	}

	if _, err := readLPString(); err != nil { // vendor string, unused
		return err
	}
	if pos+4 > len(b) {
		return errors.New("tags: FLAC VORBIS_COMMENT truncated (comment count)")
	}
	count := int(binary.LittleEndian.Uint32(b[pos : pos+4]))
	pos += 4

	for i := 0; i < count; i++ {
		kv, err := readLPString()
		if err != nil {
			return err
		}
		eq := strings.IndexByte(kv, '=')
		if eq < 0 {
			continue // malformed entry, no '=' — skip rather than fail the whole file
		}
		key := strings.ToUpper(kv[:eq])
		val := kv[eq+1:]

		switch key {
		case "TITLE":
			if t.Title == "" {
				t.Title = val
			}
		case "ARTIST":
			if t.Artist == "" {
				t.Artist = val
			}
		case "ALBUM":
			if t.Album == "" {
				t.Album = val
			}
		case "GENRE":
			if t.Genre == "" {
				t.Genre = val
			}
		case "TRACKNUMBER":
			if t.TrackNumber == nil {
				if n, ok := parseTrackNumber(val); ok {
					t.TrackNumber = &n
				}
			}
		}
	}
	return nil
}
