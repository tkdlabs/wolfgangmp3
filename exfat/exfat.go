// Package exfat is a minimal, read-only exFAT directory reader. Its sole job
// (spec §9, TASKS.md T4.1) is to walk the directory tree of an exFAT volume
// and report, for every file, the raw coordinates the WOLFANG firmware indexes
// by: the cluster of the directory that holds the file's entry set, and the
// byte offset of that entry set within the directory (spec §2.2).
//
// It is deliberately read-only and allocates nothing on the volume: no FAT
// writes, no bitmap. It reads a volume image (or block device) through an
// io.ReaderAt. exFAT specifics it must handle — the boot-sector BPB, the FAT,
// NoFatChain contiguous runs, and the File + Stream-Extension + Name entry-set
// triple — are all confined here so the generator above it can work purely in
// (path, cluster, offset) terms.
package exfat

import (
	"encoding/binary"
	"fmt"
	"io"
	"unicode/utf16"
)

// entrySize is the fixed size of one exFAT directory entry, in bytes.
const entrySize = 32

// Entry-set type bytes (the first byte of a 32-byte directory entry).
const (
	typeEndOfDir      = 0x00
	typeFileDirectory = 0x85
	typeStreamExt     = 0xC0
	typeFileName      = 0xC1
)

// BPB holds the fields of the exFAT boot-sector BIOS Parameter Block that the
// walker needs (spec §9). All are read from the volume's first sector.
type BPB struct {
	FatOffset              uint32 // in sectors, from volume start
	FatLength              uint32 // in sectors
	ClusterHeapOffset      uint32 // in sectors, from volume start
	ClusterCount           uint32 // total clusters (BPB's own value)
	FirstClusterOfRootDir  uint32
	BytesPerSectorShift    uint8
	SectorsPerClusterShift uint8
}

// BytesPerSector returns the volume's sector size.
func (b BPB) BytesPerSector() int { return 1 << b.BytesPerSectorShift }

// BytesPerCluster returns the volume's cluster size.
func (b BPB) BytesPerCluster() int {
	return 1 << (b.BytesPerSectorShift + b.SectorsPerClusterShift)
}

// Reader is a read-only exFAT volume.
//
// ClusterLimit is the number of clusters the walker will trust. It defaults to
// the BPB's ClusterCount, but the caller may lower it: on the reference card
// the BPB overstates true media capacity by ~380 MB (spec §0), and any resolved
// cluster at or above the true count points at media that does not physically
// exist and should be treated as an error, not silently followed.
type Reader struct {
	ra           io.ReaderAt
	BPB          BPB
	ClusterLimit uint32
}

// Open parses the boot sector and returns a Reader over the volume image. The
// image must begin at the exFAT volume (i.e. the partition, not the whole disk).
func Open(ra io.ReaderAt) (*Reader, error) {
	var boot [512]byte
	if _, err := ra.ReadAt(boot[:], 0); err != nil {
		return nil, fmt.Errorf("exfat: read boot sector: %w", err)
	}
	if string(boot[3:11]) != "EXFAT   " {
		return nil, fmt.Errorf("exfat: not an exFAT volume (OEM name %q)", boot[3:11])
	}
	b := BPB{
		FatOffset:              binary.LittleEndian.Uint32(boot[80:]),
		FatLength:              binary.LittleEndian.Uint32(boot[84:]),
		ClusterHeapOffset:      binary.LittleEndian.Uint32(boot[88:]),
		ClusterCount:           binary.LittleEndian.Uint32(boot[92:]),
		FirstClusterOfRootDir:  binary.LittleEndian.Uint32(boot[96:]),
		BytesPerSectorShift:    boot[108],
		SectorsPerClusterShift: boot[109],
	}
	if b.BytesPerSectorShift < 9 || b.BytesPerSectorShift > 12 {
		return nil, fmt.Errorf("exfat: implausible BytesPerSectorShift %d", b.BytesPerSectorShift)
	}
	return &Reader{ra: ra, BPB: b, ClusterLimit: b.ClusterCount}, nil
}

// clusterByteOffset returns the byte offset within the image of the first byte
// of the given cluster's data. Cluster numbering starts at 2 (clusters 0 and 1
// are reserved and have no on-disk data), so the heap's first data cluster is 2.
func (r *Reader) clusterByteOffset(cluster uint32) int64 {
	sector := int64(r.BPB.ClusterHeapOffset) + (int64(cluster)-2)<<r.BPB.SectorsPerClusterShift
	return sector << r.BPB.BytesPerSectorShift
}

// validCluster reports whether cluster is a usable data cluster.
func (r *Reader) validCluster(cluster uint32) bool {
	return cluster >= 2 && cluster < r.ClusterLimit
}

// fatNext returns the successor of cluster in the FAT chain, or an error if the
// entry is out of range. 0xFFFFFFFF marks end-of-chain; 0xFFFFFFF7 marks a bad
// cluster.
func (r *Reader) fatNext(cluster uint32) (uint32, error) {
	off := int64(r.BPB.FatOffset)<<r.BPB.BytesPerSectorShift + int64(cluster)*4
	var buf [4]byte
	if _, err := r.ra.ReadAt(buf[:], off); err != nil {
		return 0, fmt.Errorf("exfat: read FAT entry %d: %w", cluster, err)
	}
	return binary.LittleEndian.Uint32(buf[:]), nil
}

// clusterChain returns the ordered clusters of a data run beginning at first.
// If noFatChain is set the run is contiguous and numClusters clusters long;
// otherwise the FAT is followed until the end-of-chain marker. numClusters may
// be 0 (unknown, e.g. the root directory), in which case the FAT is followed.
func (r *Reader) clusterChain(first uint32, noFatChain bool, numClusters int) ([]uint32, error) {
	if !r.validCluster(first) {
		return nil, fmt.Errorf("exfat: first cluster %d out of range [2,%d)", first, r.ClusterLimit)
	}
	if noFatChain {
		out := make([]uint32, numClusters)
		for i := range out {
			c := first + uint32(i)
			if !r.validCluster(c) {
				return nil, fmt.Errorf("exfat: contiguous run cluster %d out of range", c)
			}
			out[i] = c
		}
		return out, nil
	}
	var out []uint32
	c := first
	for {
		out = append(out, c)
		next, err := r.fatNext(c)
		if err != nil {
			return nil, err
		}
		if next == 0xFFFFFFFF {
			break
		}
		if next == 0xFFFFFFF7 || !r.validCluster(next) {
			return nil, fmt.Errorf("exfat: FAT chain from %d hit invalid cluster %#x", first, next)
		}
		c = next
		if len(out) > int(r.ClusterLimit) {
			return nil, fmt.Errorf("exfat: FAT chain from %d exceeds volume (cycle?)", first)
		}
	}
	return out, nil
}

// readClusters reads and concatenates the data of the given clusters.
func (r *Reader) readClusters(clusters []uint32) ([]byte, error) {
	cs := r.BPB.BytesPerCluster()
	buf := make([]byte, len(clusters)*cs)
	for i, c := range clusters {
		if _, err := r.ra.ReadAt(buf[i*cs:(i+1)*cs], r.clusterByteOffset(c)); err != nil {
			return nil, fmt.Errorf("exfat: read cluster %d: %w", c, err)
		}
	}
	return buf, nil
}

// File is one file or subdirectory discovered by Walk.
type File struct {
	Path         string // slash-separated path from the volume root
	IsDir        bool
	FirstCluster uint32
	Size         uint64
	NoFatChain   bool

	// DirCluster is the first cluster of the directory that contains this
	// entry set; DirentOffset is the byte offset of the entry set's File
	// (0x85) entry within that directory (spec §2.2). These are the two
	// values a MUSIC.LIB record stores at 0x9C and 0xA0.
	DirCluster   uint32
	DirentOffset uint32
}

// dirEntrySet is a parsed File + StreamExtension + Name entry set.
type dirEntrySet struct {
	name         string
	isDir        bool
	firstCluster uint32
	dataLength   uint64
	noFatChain   bool
	direntOffset uint32 // byte offset of the 0x85 entry within the directory
}

// readDir reads the directory whose first cluster is firstCluster and returns
// its entry sets. dataLength/noFatChain describe the directory's own allocation
// (as recorded in its parent's stream-extension entry); pass dataLength 0 and
// noFatChain false for the root directory, which is always FAT-chained and
// whose length is discovered by reading to the end-of-directory marker.
func (r *Reader) readDir(firstCluster uint32, dataLength uint64, noFatChain bool) ([]dirEntrySet, error) {
	cs := r.BPB.BytesPerCluster()
	numClusters := 0
	if dataLength > 0 {
		numClusters = int((dataLength + uint64(cs) - 1) / uint64(cs))
	}
	clusters, err := r.clusterChain(firstCluster, noFatChain, numClusters)
	if err != nil {
		return nil, err
	}
	data, err := r.readClusters(clusters)
	if err != nil {
		return nil, err
	}

	var sets []dirEntrySet
	for off := 0; off+entrySize <= len(data); {
		e := data[off:]
		switch e[0] {
		case typeEndOfDir:
			return sets, nil
		case typeFileDirectory:
			secondary := int(e[1])
			// Entry set is 1 (File) + 1 (Stream) + (secondary-1) Name entries.
			need := (secondary + 1) * entrySize
			if off+need > len(data) {
				return nil, fmt.Errorf("exfat: entry set at %d overruns directory", off)
			}
			set, err := parseEntrySet(data[off:off+need], secondary)
			if err != nil {
				return nil, err
			}
			set.direntOffset = uint32(off)
			sets = append(sets, set)
			off += need
		default:
			// Any other entry (allocation bitmap 0x81, up-case 0x82, volume
			// label 0x83, or a deleted entry with the high type bit cleared)
			// occupies exactly one slot. It must be stepped over, not skipped
			// for offset purposes — the firmware's DirentOffset counts every
			// slot, live or not (spec §9, T4.1).
			off += entrySize
		}
	}
	return sets, nil
}

// parseEntrySet decodes a File (0x85) + Stream Extension (0xC0) + Name (0xC1…)
// triple. buf must hold exactly the (secondary+1) entries of the set.
func parseEntrySet(buf []byte, secondary int) (dirEntrySet, error) {
	var s dirEntrySet
	if buf[0] != typeFileDirectory {
		return s, fmt.Errorf("exfat: entry set does not start with File entry")
	}
	attrs := binary.LittleEndian.Uint16(buf[4:])
	s.isDir = attrs&0x10 != 0 // FILE_ATTR_DIRECTORY

	stream := buf[entrySize:]
	if stream[0] != typeStreamExt {
		return s, fmt.Errorf("exfat: entry set second entry is %#x, want stream extension", stream[0])
	}
	flags := stream[1]
	s.noFatChain = flags&0x02 != 0 // NoFatChain
	nameLen := int(stream[3])
	s.firstCluster = binary.LittleEndian.Uint32(stream[20:])
	s.dataLength = binary.LittleEndian.Uint64(stream[24:])

	// Name entries: 15 UTF-16 code units each, concatenated to NameLength.
	units := make([]uint16, 0, nameLen)
	for i := 2; i <= secondary && len(units) < nameLen; i++ {
		ne := buf[i*entrySize:]
		if ne[0] != typeFileName {
			return s, fmt.Errorf("exfat: entry set entry %d is %#x, want file name", i, ne[0])
		}
		for j := 0; j < 15 && len(units) < nameLen; j++ {
			units = append(units, binary.LittleEndian.Uint16(ne[2+j*2:]))
		}
	}
	s.name = string(utf16.Decode(units))
	return s, nil
}

// Walk traverses the whole directory tree depth-first, calling fn for every
// file and subdirectory with its full path and raw coordinates. Returning an
// error from fn stops the walk and returns that error.
func (r *Reader) Walk(fn func(File) error) error {
	return r.walk(r.BPB.FirstClusterOfRootDir, 0, false, "", fn)
}

func (r *Reader) walk(dirCluster uint32, dirLen uint64, dirNoFatChain bool, prefix string, fn func(File) error) error {
	sets, err := r.readDir(dirCluster, dirLen, dirNoFatChain)
	if err != nil {
		return fmt.Errorf("exfat: reading directory at cluster %d (%q): %w", dirCluster, prefix, err)
	}
	for _, s := range sets {
		path := s.name
		if prefix != "" {
			path = prefix + "/" + s.name
		}
		f := File{
			Path:         path,
			IsDir:        s.isDir,
			FirstCluster: s.firstCluster,
			Size:         s.dataLength,
			NoFatChain:   s.noFatChain,
			DirCluster:   dirCluster,
			DirentOffset: s.direntOffset,
		}
		if err := fn(f); err != nil {
			return err
		}
		if s.isDir {
			if err := r.walk(s.firstCluster, s.dataLength, s.noFatChain, path, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

// OpenFile returns a lazy, seekable, read-only view over a file's logical
// bytes. It resolves the cluster chain once, then reads clusters from the
// volume on demand (caching the most recent one), so a consumer that only
// touches part of the file — e.g. a tag parser reading the ID3/FLAC/MP4 header
// at the front, or the ID3v1 tag in the last 128 bytes — never causes the whole
// file to be read. This is what keeps generation from reading gigabytes of
// audio when it only needs kilobytes of metadata.
func (r *Reader) OpenFile(f File) (*FileReader, error) {
	cs := r.BPB.BytesPerCluster()
	numClusters := int((f.Size + uint64(cs) - 1) / uint64(cs))
	var clusters []uint32
	if numClusters > 0 {
		var err error
		clusters, err = r.clusterChain(f.FirstCluster, f.NoFatChain, numClusters)
		if err != nil {
			return nil, err
		}
	}
	return &FileReader{r: r, clusters: clusters, size: int64(f.Size), cacheIdx: -1}, nil
}

// FileReader is an io.ReadSeeker (and io.ReaderAt) over one file's contents,
// reading clusters lazily. Not safe for concurrent use.
type FileReader struct {
	r        *Reader
	clusters []uint32
	size     int64
	pos      int64
	cacheIdx int    // index into clusters currently held in cache, or -1
	cache    []byte // one cluster of data
}

// Size returns the file's length in bytes.
func (fr *FileReader) Size() int64 { return fr.size }

func (fr *FileReader) cluster(i int) ([]byte, error) {
	if fr.cacheIdx == i {
		return fr.cache, nil
	}
	cs := fr.r.BPB.BytesPerCluster()
	if fr.cache == nil {
		fr.cache = make([]byte, cs)
	}
	if _, err := fr.r.ra.ReadAt(fr.cache, fr.r.clusterByteOffset(fr.clusters[i])); err != nil {
		fr.cacheIdx = -1
		return nil, err
	}
	fr.cacheIdx = i
	return fr.cache, nil
}

// ReadAt implements io.ReaderAt over the file's logical bytes.
func (fr *FileReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("exfat: negative offset")
	}
	cs := int64(fr.r.BPB.BytesPerCluster())
	n := 0
	for n < len(p) {
		if off+int64(n) >= fr.size {
			return n, io.EOF
		}
		abs := off + int64(n)
		ci := int(abs / cs)
		within := int(abs % cs)
		data, err := fr.cluster(ci)
		if err != nil {
			return n, err
		}
		avail := int(cs) - within
		if last := int(fr.size - int64(ci)*cs); last < avail {
			avail = last
		}
		m := copy(p[n:], data[within:within+avail])
		n += m
	}
	return n, nil
}

// Read implements io.Reader.
func (fr *FileReader) Read(p []byte) (int, error) {
	n, err := fr.ReadAt(p, fr.pos)
	fr.pos += int64(n)
	return n, err
}

// Seek implements io.Seeker.
func (fr *FileReader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = fr.pos + offset
	case io.SeekEnd:
		abs = fr.size + offset
	default:
		return 0, fmt.Errorf("exfat: invalid whence %d", whence)
	}
	if abs < 0 {
		return 0, fmt.Errorf("exfat: negative seek position")
	}
	fr.pos = abs
	return abs, nil
}

// ReadFile returns the full contents of a file discovered by Walk.
func (r *Reader) ReadFile(f File) ([]byte, error) {
	if f.Size == 0 {
		return nil, nil
	}
	cs := r.BPB.BytesPerCluster()
	numClusters := int((f.Size + uint64(cs) - 1) / uint64(cs))
	clusters, err := r.clusterChain(f.FirstCluster, f.NoFatChain, numClusters)
	if err != nil {
		return nil, err
	}
	data, err := r.readClusters(clusters)
	if err != nil {
		return nil, err
	}
	return data[:f.Size], nil
}
