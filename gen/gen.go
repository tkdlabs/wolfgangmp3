// Package gen builds a complete MUSIC.LIB offline (TASKS.md T4.3): it reads a
// card's raw exFAT volume to learn every audio file's directory coordinates,
// reads each file's tags, and assembles records plus a full browse index —
// with no on-device reindex. This is the payoff of the whole project (spec §9,
// goal a): copy audio onto the card through the mount, then generate the index
// here, so the slow USB transfer-mode rebuild is never needed.
package gen

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/tkdlabs/wolfgangmp3/exfat"
	"github.com/tkdlabs/wolfgangmp3/lib"
	"github.com/tkdlabs/wolfgangmp3/tags"
)

// DefaultCapacity is the fixed MUSIC.LIB file size the device allocates
// regardless of record count (spec §3.4). Generated files match it.
const DefaultCapacity = 1_536_000

// Options configures generation.
type Options struct {
	// Root limits generation to files under this slash-separated directory
	// (e.g. "Music"). Empty means the whole volume.
	Root string
	// Capacity is the total output file size in bytes; 0 uses DefaultCapacity.
	Capacity int
}

// formatTag maps a file extension to the record's 4-byte format tag (spec §5.1),
// and reports whether the extension is an indexed audio type.
func formatTag(ext string) (string, bool) {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "mp3":
		return "MP3", true
	case "m4a":
		return "M4A", true
	case "flac":
		return "FLA", true // truncated to three chars, as the device stores it
	default:
		return "", false
	}
}

// GenerateMusicLib walks the exFAT volume r and returns a complete MUSIC.LIB
// File. Every audio file (mp3/m4a/flac) under opts.Root becomes a record whose
// coordinates come from the raw directory tree and whose Artist/Album/Genre
// come from its tags; the browse index is built by lib.Reindex.
func GenerateMusicLib(r *exfat.Reader, opts Options) (*lib.File, error) {
	capacity := opts.Capacity
	if capacity == 0 {
		capacity = DefaultCapacity
	}
	rootPrefix := strings.Trim(opts.Root, "/")

	// Collect audio files and the directory tree (folder path -> its own entry
	// coordinates), in one walk.
	type audioFile struct {
		f exfat.File
	}
	var audio []audioFile
	folderOwn := map[string]exfat.File{} // dir path -> the folder's own entry
	err := r.Walk(func(f exfat.File) error {
		if f.IsDir {
			folderOwn[f.Path] = f
			return nil
		}
		if rootPrefix != "" && !underRoot(f.Path, rootPrefix) {
			return nil
		}
		if _, ok := formatTag(path.Ext(f.Path)); ok {
			audio = append(audio, audioFile{f})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("gen: walk: %w", err)
	}
	if len(audio) == 0 {
		return nil, fmt.Errorf("gen: no audio files found under %q", opts.Root)
	}

	// The leaf pair of each record's path chain (spec §5.2) encodes the file's
	// 1-based position among the audio files in its own directory, ordered by
	// directory-entry offset (the physical on-disk order the firmware counts in).
	// Compute it before choosing slot order, since it must not depend on it.
	audioOrd := map[string]int{} // file path -> 1-based audio ordinal in its dir
	byDir := map[uint32][]exfat.File{}
	for _, a := range audio {
		byDir[a.f.DirCluster] = append(byDir[a.f.DirCluster], a.f)
	}
	for _, files := range byDir {
		sort.Slice(files, func(i, j int) bool { return files[i].DirentOffset < files[j].DirentOffset })
		for i, f := range files {
			audioOrd[f.Path] = i + 1
		}
	}

	// Deterministic slot order: by path. Any order is valid (the index is built
	// to match), but a stable one keeps output reproducible.
	sort.Slice(audio, func(i, j int) bool { return audio[i].f.Path < audio[j].f.Path })

	records := make([]lib.Record, len(audio))
	for i, a := range audio {
		rec, err := buildRecord(r, a.f, folderOwn, audioOrd[a.f.Path], i, len(audio))
		if err != nil {
			return nil, fmt.Errorf("gen: %s: %w", a.f.Path, err)
		}
		records[i] = rec
	}

	return lib.NewMusicFile(records, capacity)
}

func underRoot(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+"/")
}

// buildRecord assembles one record from a file's coordinates and tags.
func buildRecord(r *exfat.Reader, f exfat.File, folderOwn map[string]exfat.File, audioOrd, index, total int) (lib.Record, error) {
	format, _ := formatTag(path.Ext(f.Path))

	// Read tags through a lazy file view so only the metadata region is read
	// off the card, not the whole (multi-MB) audio file.
	fr, err := r.OpenFile(f)
	if err != nil {
		return lib.Record{}, fmt.Errorf("open file: %w", err)
	}
	tg, err := tags.ReadSeeker(fr, path.Ext(f.Path))
	if err != nil {
		// A file with no/unreadable tags still gets a record; the device falls
		// back to "Unknown" fields, so mirror that rather than failing.
		tg = tags.Tags{}
	}

	artist := orUnknown(tg.Artist, "Unknown Artist")
	album := orUnknown(tg.Album, "Unknown Album")
	genre := orUnknown(tg.Genre, "Unknown Genre")

	// Title is the filename (spec §5.0a), NOT the tag's title field.
	title := path.Base(f.Path)

	tr := lib.Trailer{
		Unknown98:    0x0101,
		TrackNumber:  0xFFFF,
		DirCluster:   f.DirCluster,
		DirentOffset: f.DirentOffset,
		UnknownA8:    0x0004,
	}
	// Track number: MP4 trkn only (spec §5.0b); ID3v2 TRCK is ignored for MP3.
	// (UnknownAA is the directory-depth bitmask, set by SetDirLayer below — the
	// apparent "M4A => 0x0F00" correlation was just that M4A albums sit at depth
	// 4; it tracks directory depth, not format.)
	if format == "M4A" && tg.TrackNumber != nil && *tg.TrackNumber >= 0 && *tg.TrackNumber <= 0xFFFE {
		tr.TrackNumber = uint16(*tg.TrackNumber)
	}

	// Record-level doubly-linked list in slot order (spec §5.2): record 0 has
	// Prev 0xFFFF; the last record's Next equals the record count.
	if index == 0 {
		tr.Prev = 0xFFFF
	} else {
		tr.Prev = uint16(index - 1)
	}
	tr.Next = uint16(index + 1) // for the last record this is total, as observed

	// Directory-layer path chain (spec §5.2, pdir_layer_t, fully decoded
	// 2026-07-14): a top-down (dirent_offset, first_cluster) pair per ancestor
	// directory from the content root down to the file's parent, then a leaf
	// cursor pair (F + 32·audioOrd, 0). Reproducing this is what makes the
	// device play a hand-built record instead of crashing to the menu — a
	// zeroed/misaligned chain leaves the firmware unable to resolve the file's
	// directory context on select. See lib.Trailer / SetDirLayer.
	var pairs [][2]uint32
	for _, dir := range ancestorDirs(f.Path) {
		d, ok := folderOwn[dir]
		if !ok {
			return lib.Record{}, fmt.Errorf("ancestor directory %q not found in tree", dir)
		}
		pairs = append(pairs, [2]uint32{d.DirentOffset, d.FirstCluster})
	}
	pairs = append(pairs, [2]uint32{f.DirentOffset + 32*uint32(audioOrd), 0}) // leaf cursor
	tr.SetDirLayer(pairs)

	return lib.NewMusicRecord(title, artist, album, genre, format, tr), nil
}

// ancestorDirs returns a file's ancestor directories top-down, from the
// top-level content folder (e.g. "Music") down to the file's immediate parent.
func ancestorDirs(p string) []string {
	var dirs []string
	for d := path.Dir(p); d != "." && d != "/" && d != ""; d = path.Dir(d) {
		dirs = append([]string{d}, dirs...)
	}
	return dirs
}

func orUnknown(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
