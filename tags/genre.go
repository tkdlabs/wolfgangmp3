package tags

import (
	"strconv"
	"strings"
)

// id3v1Genres is the standard 0-indexed ID3v1 genre list (with the common
// Winamp extensions past 79), used to resolve:
//   - MP4 "gnre" genre-ID atoms (a big-endian uint16 index into this table,
//     1-based per the MP4 spec — index 1 == genre 0 "Blues").
//   - ID3v2 TCON frames using the legacy "(N)" or "(N)FreeformText" format,
//     which some ID3v2.3 taggers still emit for backward compatibility with
//     ID3v1-only readers.
var id3v1Genres = [...]string{
	"Blues", "Classic Rock", "Country", "Dance", "Disco", "Funk", "Grunge",
	"Hip-Hop", "Jazz", "Metal", "New Age", "Oldies", "Other", "Pop", "R&B",
	"Rap", "Reggae", "Rock", "Techno", "Industrial", "Alternative", "Ska",
	"Death Metal", "Pranks", "Soundtrack", "Euro-Techno", "Ambient",
	"Trip-Hop", "Vocal", "Jazz+Funk", "Fusion", "Trance", "Classical",
	"Instrumental", "Acid", "House", "Game", "Sound Clip", "Gospel",
	"Noise", "Alternative Rock", "Bass", "Soul", "Punk", "Space",
	"Meditative", "Instrumental Pop", "Instrumental Rock", "Ethnic",
	"Gothic", "Darkwave", "Techno-Industrial", "Electronic", "Pop-Folk",
	"Eurodance", "Dream", "Southern Rock", "Comedy", "Cult", "Gangsta",
	"Top 40", "Christian Rap", "Pop/Funk", "Jungle", "Native American",
	"Cabaret", "New Wave", "Psychedelic", "Rave", "Showtunes", "Trailer",
	"Lo-Fi", "Tribal", "Acid Punk", "Acid Jazz", "Polka", "Retro",
	"Musical", "Rock & Roll", "Hard Rock",
	// Winamp extensions:
	"Folk", "Folk-Rock", "National Folk", "Swing", "Fast Fusion", "Bebop",
	"Latin", "Revival", "Celtic", "Bluegrass", "Avantgarde", "Gothic Rock",
	"Progressive Rock", "Psychedelic Rock", "Symphonic Rock", "Slow Rock",
	"Big Band", "Chorus", "Easy Listening", "Acoustic", "Humour", "Speech",
	"Chanson", "Opera", "Chamber Music", "Sonata", "Symphony", "Booty Bass",
	"Primus", "Porn Groove", "Satire", "Slow Jam", "Club", "Tango",
	"Samba", "Folklore", "Ballad", "Power Ballad", "Rhythmic Soul",
	"Freestyle", "Duet", "Punk Rock", "Drum Solo", "A Cappella",
	"Euro-House", "Dance Hall",
}

func id3v1GenreName(id int) string {
	if id >= 0 && id < len(id3v1Genres) {
		return id3v1Genres[id]
	}
	return ""
}

// resolveTCONGenre handles the legacy ID3v2 TCON format "(N)" or
// "(N)FreeformText", where N is an index into the ID3v1 genre list. Plain
// freeform text (no parens) is returned unchanged. "(RX)"/"(CR)" special
// values (remix/cover) are passed through as-is since they aren't genre
// names.
func resolveTCONGenre(s string) string {
	if !strings.HasPrefix(s, "(") {
		return s
	}
	close := strings.IndexByte(s, ')')
	if close < 0 {
		return s
	}
	inner := s[1:close]
	rest := s[close+1:]
	n, err := strconv.Atoi(inner)
	if err != nil {
		return s // "(RX)", "(CR)", or malformed — leave as-is
	}
	name := id3v1GenreName(n)
	if name == "" {
		return s
	}
	if rest != "" {
		return rest // freeform text after the numeric reference wins
	}
	return name
}
