// Package tags reads Title/Artist/Album/Genre/TrackNumber metadata directly
// from audio files (MP3/ID3v2, M4A/MP4 atoms, FLAC/Vorbis comments) — the
// three formats MUSIC.LIB indexes (spec §5.1). This is prep work for T4.3's
// generator, which will need to build fresh LIB records from source file
// tags rather than from an existing LIB.
//
// Only the metadata container is parsed; no audio-frame-level decoding is
// performed for any format.
package tags

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
)

// Tags holds the subset of metadata MUSIC.LIB records care about (spec §5).
type Tags struct {
	Title       string
	Artist      string
	Album       string
	Genre       string
	TrackNumber *int
}

// Read reads Title/Artist/Album/Genre/TrackNumber from the audio file at
// path, dispatching to a format-specific parser by file extension.
func Read(path string) (Tags, error) {
	f, err := os.Open(path)
	if err != nil {
		return Tags{}, err
	}
	defer f.Close()

	ext := strings.ToLower(extOf(path))
	switch ext {
	case ".mp3":
		return readMP3(f)
	case ".m4a", ".mp4", ".m4b":
		return readMP4(f)
	case ".flac":
		return readFLAC(f)
	default:
		return sniffAndRead(f)
	}
}

// ReadFrom reads tags from an in-memory audio file. See ReadSeeker.
func ReadFrom(data []byte, ext string) (Tags, error) {
	return ReadSeeker(bytes.NewReader(data), ext)
}

// ReadSeeker reads tags from a seekable audio source, dispatching by ext (with
// or without a leading dot, case-insensitive); if ext is empty it sniffs by
// magic. This is the entry point the generator (T4.3) uses against a lazy
// exFAT file view (exfat.FileReader): the parsers read from the front and stop
// once they have the metadata (and readMP3 seeks to the last 128 bytes only for
// the ID3v1 fallback), so the whole audio file is never read.
func ReadSeeker(rs io.ReadSeeker, ext string) (Tags, error) {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "mp3":
		return readMP3(rs)
	case "m4a", "mp4", "m4b":
		return readMP4(rs)
	case "flac":
		return readFLAC(rs)
	default:
		var magic [12]byte
		n, _ := io.ReadFull(rs, magic[:])
		if _, err := rs.Seek(0, io.SeekStart); err != nil {
			return Tags{}, err
		}
		switch {
		case n >= 3 && string(magic[:3]) == "ID3":
			return readMP3(rs)
		case n >= 4 && string(magic[:4]) == "fLaC":
			return readFLAC(rs)
		case n >= 12 && string(magic[4:8]) == "ftyp":
			return readMP4(rs)
		default:
			return Tags{}, fmt.Errorf("tags: unrecognized file format")
		}
	}
}

func extOf(path string) string {
	i := strings.LastIndexByte(path, '.')
	if i < 0 {
		return ""
	}
	return path[i:]
}

// sniffAndRead is a fallback for files without a recognized extension: peek
// at the leading bytes and dispatch by magic instead.
func sniffAndRead(f *os.File) (Tags, error) {
	br := bufio.NewReader(f)
	head, err := br.Peek(12)
	if err != nil && err != io.EOF {
		return Tags{}, err
	}
	switch {
	case len(head) >= 3 && string(head[:3]) == "ID3":
		return readID3v2(br)
	case len(head) >= 4 && string(head[:4]) == "fLaC":
		return readFLAC(br)
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		return readMP4(br)
	default:
		return Tags{}, fmt.Errorf("tags: unrecognized file format")
	}
}
