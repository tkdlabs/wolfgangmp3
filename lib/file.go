package lib

import "fmt"

// File is a fully parsed .LIB/.PL container (spec §3).
type File struct {
	Header     Header
	Categories []Category
	Records    []Record
	IndexZone  IndexZone

	// Tail holds every byte from the end of the record table to EOF,
	// verbatim: the index zone, any rounding gap before it, and the
	// leftover-flash "garbage" region past it (spec §3.4, §3.5, §6). It is
	// not reconstructed from decoded fields on Serialize — it is carried
	// through unchanged, which is what makes the round trip byte-exact
	// without requiring (or pretending to have) a complete understanding
	// of undocumented regions. IndexZone above is a read-only decoded view
	// into the parts of this same data that *are* understood.
	Tail []byte
}

// Parse decodes a .LIB/.PL container from raw bytes.
func Parse(data []byte) (*File, error) {
	if len(data) < CategoryTableEnd {
		return nil, fmt.Errorf("lib: file too short: %d bytes", len(data))
	}

	header, err := decodeHeader(data[:HeaderSize])
	if err != nil {
		return nil, err
	}

	cats := decodeCategoryTable(data[HeaderSize:CategoryTableEnd])

	recordTableEnd := CategoryTableEnd + RecordSize*int(header.RecordCount)
	if recordTableEnd > len(data) {
		return nil, fmt.Errorf("lib: record table (%d bytes) exceeds file size (%d bytes)", recordTableEnd, len(data))
	}

	records := make([]Record, header.RecordCount)
	for i := 0; i < int(header.RecordCount); i++ {
		off := CategoryTableEnd + i*RecordSize
		records[i] = decodeRecord(data[off : off+RecordSize])
	}

	indexZone := decodeIndexZone(data, cats, int(header.RecordCount))

	tail := append([]byte(nil), data[recordTableEnd:]...)

	return &File{
		Header:     header,
		Categories: cats,
		Records:    records,
		IndexZone:  indexZone,
		Tail:       tail,
	}, nil
}

// Serialize reconstructs the original byte stream. For all ten corpus
// files this reproduces the input to Parse byte-for-byte (see T1.5 in
// TASKS.md): the header, category table, every live record slot, and the
// entire index zone (carried in Tail, along with the trailing
// leftover-flash garbage past it).
func (f *File) Serialize() []byte {
	buf := make([]byte, 0, CategoryTableEnd+RecordSize*len(f.Records)+len(f.Tail))
	buf = append(buf, f.Header.encode()...)
	buf = append(buf, encodeCategoryTable(f.Categories)...)
	for _, r := range f.Records {
		buf = append(buf, r.encode()...)
	}
	buf = append(buf, f.Tail...)
	return buf
}
