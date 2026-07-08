package tags

import (
	"encoding/binary"
	"fmt"
	"io"
)

// readMP4 parses an MP4/M4A atom (box) tree looking for the iTunes-style
// metadata path moov/udta/meta/ilst/{©nam,©ART,©alb,©gen,gnre,trkn}. Only
// the atoms on or containing that path are recursed into; everything else
// (mdat, free, trak, ...) is skipped by length without being read into
// memory.
func readMP4(r io.Reader) (Tags, error) {
	var t Tags
	found := false

	err := walkAtoms(r, math64Max, func(atomType string, size int64, body io.Reader) error {
		if atomType != "moov" {
			return skipAtom(body, size)
		}
		return walkAtoms(body, size, func(atomType string, size int64, body io.Reader) error {
			if atomType != "udta" {
				return skipAtom(body, size)
			}
			return walkAtoms(body, size, func(atomType string, size int64, body io.Reader) error {
				if atomType != "meta" {
					return skipAtom(body, size)
				}
				// A "meta" atom is a full box: 4 bytes of
				// version+flags precede its children.
				if size < 4 {
					return skipAtom(body, size)
				}
				var vf [4]byte
				if _, err := io.ReadFull(body, vf[:]); err != nil {
					return err
				}
				return walkAtoms(body, size-4, func(atomType string, size int64, body io.Reader) error {
					if atomType != "ilst" {
						return skipAtom(body, size)
					}
					found = true
					return parseIlst(body, size, &t)
				})
			})
		})
	})
	if err != nil {
		return t, err
	}
	if !found {
		return t, nil // no iTunes metadata atom present; not an error
	}
	return t, nil
}

// math64Max is used as an effectively-unbounded size for the top-level atom
// walk, since we don't know the file's total length up front from an
// io.Reader alone.
const math64Max = int64(1) << 62

// walkAtoms reads a sequence of atoms (boxes) from r, up to limit bytes
// (math64Max meaning "until EOF"), calling fn for each with a reader scoped
// to exactly that atom's body. fn must fully consume or explicitly skip the
// body reader before returning, since walkAtoms advances by the declared
// atom size regardless of how much fn actually read.
func walkAtoms(r io.Reader, limit int64, fn func(atomType string, size int64, body io.Reader) error) error {
	var consumed int64
	for limit == math64Max || consumed < limit {
		var hdr [8]byte
		n, err := io.ReadFull(r, hdr[:])
		if err == io.EOF || (err == io.ErrUnexpectedEOF && n == 0) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("tags: reading MP4 atom header: %w", err)
		}
		consumed += 8

		size := int64(binary.BigEndian.Uint32(hdr[0:4]))
		atomType := string(hdr[4:8])

		headerLen := int64(8)
		switch size {
		case 1: // 64-bit extended size follows
			var ext [8]byte
			if _, err := io.ReadFull(r, ext[:]); err != nil {
				return fmt.Errorf("tags: reading MP4 64-bit atom size: %w", err)
			}
			consumed += 8
			size = int64(binary.BigEndian.Uint64(ext[:]))
			headerLen += 8
		case 0:
			// Size extends to EOF/end of parent — not expected for
			// any atom on the metadata path; skip is a no-op since
			// we don't know a bound, so just stop.
			return nil
		}

		bodySize := size - headerLen
		if bodySize < 0 {
			return fmt.Errorf("tags: MP4 atom %q has invalid size %d", atomType, size)
		}

		lr := &io.LimitedReader{R: r, N: bodySize}
		if err := fn(atomType, bodySize, lr); err != nil {
			return err
		}
		// Discard whatever fn left unread, so the stream position
		// lands exactly at the next atom's header.
		if _, err := io.Copy(io.Discard, lr); err != nil {
			return fmt.Errorf("tags: skipping remainder of MP4 atom %q: %w", atomType, err)
		}
		consumed += bodySize
	}
	return nil
}

func skipAtom(r io.Reader, size int64) error {
	_, err := io.CopyN(io.Discard, r, size)
	if err == io.EOF {
		return nil
	}
	return err
}

// parseIlst walks the ilst atom's children, each a fourcc-named container
// holding one or more "data" sub-atoms.
func parseIlst(r io.Reader, size int64, t *Tags) error {
	return walkAtoms(r, size, func(atomType string, size int64, body io.Reader) error {
		switch atomType {
		case "\xa9nam", "\xa9ART", "\xa9alb", "\xa9gen":
			val, err := readFirstDataAtomText(body, size)
			if err != nil {
				return err
			}
			switch atomType {
			case "\xa9nam":
				t.Title = val
			case "\xa9ART":
				t.Artist = val
			case "\xa9alb":
				t.Album = val
			case "\xa9gen":
				t.Genre = val
			}
			return nil
		case "gnre":
			// Genre ID enum (data type 0, a big-endian uint16 index
			// into the standard ID3v1 genre list), less common than
			// the freeform ©gen atom. Only used if ©gen was absent.
			if t.Genre == "" {
				id, err := readFirstDataAtomGenreID(body, size)
				if err == nil && id > 0 {
					// MP4 "gnre" is 1-based (index 1 == ID3v1
					// genre 0), unlike ID3v2's 0-based TCON.
					t.Genre = id3v1GenreName(id - 1)
				}
			}
			return nil
		case "trkn":
			n, err := readTrknTrackNumber(body, size)
			if err != nil {
				return err
			}
			if n > 0 {
				t.TrackNumber = &n
			}
			return nil
		default:
			return skipAtom(body, size)
		}
	})
}

// readDataAtomPayload reads the raw payload of the first "data" sub-atom
// inside a metadata item container (e.g. ©nam/data), returning its 4-byte
// type indicator (offset 0 of the data atom's own body, per the standard
// "data" box: version(1)+flags(3), then 4 bytes reserved, then payload) and
// payload bytes.
func readDataAtomPayload(r io.Reader, size int64) ([]byte, error) {
	var payload []byte
	err := walkAtoms(r, size, func(atomType string, size int64, body io.Reader) error {
		if atomType != "data" || payload != nil {
			return skipAtom(body, size)
		}
		if size < 8 {
			return skipAtom(body, size)
		}
		var hdr [8]byte // type-indicator(4, we only need low byte) + locale(4)
		if _, err := io.ReadFull(body, hdr[:]); err != nil {
			return err
		}
		buf := make([]byte, size-8)
		if _, err := io.ReadFull(body, buf); err != nil {
			return err
		}
		payload = buf
		return nil
	})
	return payload, err
}

func readFirstDataAtomText(r io.Reader, size int64) (string, error) {
	payload, err := readDataAtomPayload(r, size)
	if err != nil || payload == nil {
		return "", err
	}
	return string(payload), nil // data type 1 == UTF-8, per spec
}

func readFirstDataAtomGenreID(r io.Reader, size int64) (int, error) {
	payload, err := readDataAtomPayload(r, size)
	if err != nil || len(payload) < 2 {
		return 0, err
	}
	return int(binary.BigEndian.Uint16(payload[:2])), nil
}

func readTrknTrackNumber(r io.Reader, size int64) (int, error) {
	payload, err := readDataAtomPayload(r, size)
	if err != nil || len(payload) < 4 {
		return 0, err
	}
	// Layout: 2 bytes reserved/pad, 2 bytes track number, 2 bytes total
	// tracks, 2 bytes reserved (not all present in every encoder's output,
	// hence the len check above only requiring 4).
	return int(binary.BigEndian.Uint16(payload[2:4])), nil
}
