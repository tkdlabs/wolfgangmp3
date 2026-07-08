package tags

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// --- synthetic fixture builders ---------------------------------------------

func synchsafe(n uint32) [4]byte {
	var b [4]byte
	b[0] = byte((n >> 21) & 0x7F)
	b[1] = byte((n >> 14) & 0x7F)
	b[2] = byte((n >> 7) & 0x7F)
	b[3] = byte(n & 0x7F)
	return b
}

func id3v2Frame(id string, encByte byte, text string, utf16le bool) []byte {
	var payload []byte
	payload = append(payload, encByte)
	switch encByte {
	case 0x00, 0x03:
		payload = append(payload, []byte(text)...)
		payload = append(payload, 0)
	case 0x01:
		payload = append(payload, 0xFF, 0xFE)
		for _, r := range text {
			payload = append(payload, byte(r), byte(r>>8))
		}
		payload = append(payload, 0, 0)
	}
	var frame []byte
	frame = append(frame, []byte(id)...)
	size := synchsafe(uint32(len(payload)))
	frame = append(frame, size[:]...)
	frame = append(frame, 0, 0) // flags
	frame = append(frame, payload...)
	return frame
}

func buildID3v24(frames ...[]byte) []byte {
	var body []byte
	for _, f := range frames {
		body = append(body, f...)
	}
	var out []byte
	out = append(out, 'I', 'D', '3', 4, 0, 0)
	size := synchsafe(uint32(len(body)))
	out = append(out, size[:]...)
	out = append(out, body...)
	return out
}

func TestID3v24RoundTrip(t *testing.T) {
	data := buildID3v24(
		id3v2Frame("TIT2", 0x01, "Test Title", true),
		id3v2Frame("TPE1", 0x00, "Test Artist", false),
		id3v2Frame("TALB", 0x03, "Test Album", false),
		id3v2Frame("TCON", 0x00, "Rock", false),
		id3v2Frame("TRCK", 0x00, "7/12", false),
	)
	tmp := filepath.Join(t.TempDir(), "test.mp3")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		t.Fatal(err)
	}
	tg, err := Read(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if tg.Title != "Test Title" || tg.Artist != "Test Artist" || tg.Album != "Test Album" || tg.Genre != "Rock" {
		t.Fatalf("got %+v", tg)
	}
	if tg.TrackNumber == nil || *tg.TrackNumber != 7 {
		t.Fatalf("track number: got %v", tg.TrackNumber)
	}
}

func TestID3v23LegacyGenre(t *testing.T) {
	// ID3v2.3 frames use the same structure as 2.4 but plain (non-
	// synchsafe) sizes; build directly to exercise that path plus the
	// legacy "(N)" genre convention.
	frame := func(id string, encByte byte, text string) []byte {
		payload := append([]byte{encByte}, append([]byte(text), 0)...)
		var f []byte
		f = append(f, []byte(id)...)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(payload)))
		f = append(f, sz[:]...)
		f = append(f, 0, 0)
		f = append(f, payload...)
		return f
	}
	body := append(frame("TIT2", 0x00, "Legacy"), frame("TCON", 0x00, "(17)")...)
	var out []byte
	out = append(out, 'I', 'D', '3', 3, 0, 0)
	size := synchsafe(uint32(len(body)))
	out = append(out, size[:]...)
	out = append(out, body...)

	tmp := filepath.Join(t.TempDir(), "legacy.mp3")
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		t.Fatal(err)
	}
	tg, err := Read(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if tg.Genre != "Rock" { // genre 17 in the ID3v1 table
		t.Fatalf("genre: got %q", tg.Genre)
	}
	if tg.Title != "Legacy" {
		t.Fatalf("title: got %q", tg.Title)
	}
}

// --- MP4 ---------------------------------------------------------------

func mp4Atom(atomType string, body []byte) []byte {
	var out []byte
	var sz [4]byte
	binary.BigEndian.PutUint32(sz[:], uint32(8+len(body)))
	out = append(out, sz[:]...)
	out = append(out, []byte(atomType)...)
	out = append(out, body...)
	return out
}

func mp4DataAtom(dataType uint32, payload []byte) []byte {
	var body []byte
	var typ [4]byte
	binary.BigEndian.PutUint32(typ[:], dataType)
	body = append(body, typ[:]...)
	body = append(body, 0, 0, 0, 0) // locale
	body = append(body, payload...)
	return mp4Atom("data", body)
}

func TestMP4RoundTrip(t *testing.T) {
	nam := mp4Atom("\xa9nam", mp4DataAtom(1, []byte("M4A Title")))
	art := mp4Atom("\xa9ART", mp4DataAtom(1, []byte("M4A Artist")))
	alb := mp4Atom("\xa9alb", mp4DataAtom(1, []byte("M4A Album")))
	gen := mp4Atom("\xa9gen", mp4DataAtom(1, []byte("Pop")))
	trkn := mp4Atom("trkn", mp4DataAtom(0, []byte{0, 0, 0, 3, 0, 12, 0, 0}))

	var ilstBody []byte
	ilstBody = append(ilstBody, nam...)
	ilstBody = append(ilstBody, art...)
	ilstBody = append(ilstBody, alb...)
	ilstBody = append(ilstBody, gen...)
	ilstBody = append(ilstBody, trkn...)
	ilst := mp4Atom("ilst", ilstBody)

	metaBody := append([]byte{0, 0, 0, 0}, ilst...)
	meta := mp4Atom("meta", metaBody)
	udta := mp4Atom("udta", meta)
	moov := mp4Atom("moov", udta)
	ftyp := mp4Atom("ftyp", []byte("M4A mp42isomM4A "))
	// A leading "mdat"-like blob to confirm skipping non-moov atoms works.
	mdat := mp4Atom("free", bytes.Repeat([]byte{0}, 100))

	var file []byte
	file = append(file, ftyp...)
	file = append(file, mdat...)
	file = append(file, moov...)

	tmp := filepath.Join(t.TempDir(), "test.m4a")
	if err := os.WriteFile(tmp, file, 0o644); err != nil {
		t.Fatal(err)
	}
	tg, err := Read(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if tg.Title != "M4A Title" || tg.Artist != "M4A Artist" || tg.Album != "M4A Album" || tg.Genre != "Pop" {
		t.Fatalf("got %+v", tg)
	}
	if tg.TrackNumber == nil || *tg.TrackNumber != 3 {
		t.Fatalf("track number: got %v", tg.TrackNumber)
	}
}

// --- FLAC ----------------------------------------------------------------

func flacVorbisCommentBlock(vendor string, comments []string, last bool) []byte {
	var body []byte
	appendLP := func(s string) {
		var n [4]byte
		binary.LittleEndian.PutUint32(n[:], uint32(len(s)))
		body = append(body, n[:]...)
		body = append(body, []byte(s)...)
	}
	appendLP(vendor)
	var count [4]byte
	binary.LittleEndian.PutUint32(count[:], uint32(len(comments)))
	body = append(body, count[:]...)
	for _, c := range comments {
		appendLP(c)
	}
	hdrByte := byte(flacVorbisCommentBlockType)
	if last {
		hdrByte |= 0x80
	}
	var out []byte
	out = append(out, hdrByte)
	out = append(out, byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
	out = append(out, body...)
	return out
}

func TestFLACRoundTrip(t *testing.T) {
	// A dummy STREAMINFO-shaped block first, to confirm skip-by-length
	// works, then the VORBIS_COMMENT block marked "last".
	dummy := append([]byte{0, 0, 0, 4}, []byte{1, 2, 3, 4}...)
	vc := flacVorbisCommentBlock("test-encoder", []string{
		"TITLE=FLAC Title",
		"artist=FLAC Artist", // lowercase key, must still match
		"ALBUM=FLAC Album",
		"GENRE=Ambient",
		"TRACKNUMBER=5",
	}, true)

	var file []byte
	file = append(file, []byte("fLaC")...)
	file = append(file, dummy...)
	file = append(file, vc...)

	tmp := filepath.Join(t.TempDir(), "test.flac")
	if err := os.WriteFile(tmp, file, 0o644); err != nil {
		t.Fatal(err)
	}
	tg, err := Read(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if tg.Title != "FLAC Title" || tg.Artist != "FLAC Artist" || tg.Album != "FLAC Album" || tg.Genre != "Ambient" {
		t.Fatalf("got %+v", tg)
	}
	if tg.TrackNumber == nil || *tg.TrackNumber != 5 {
		t.Fatalf("track number: got %v", tg.TrackNumber)
	}
}
