// Command wolfgangmp3-sync-lib is the wrapper sdsync's post_process hooks
// call (sdsync repo, DESIGN.md §7) to regenerate MUSIC.LIB right after a
// sync: it reads the card's raw exFAT volume for each audio file's
// directory-cluster/offset coordinates (gen.GenerateMusicLib), then
// installs the result through the normal mount — never through a raw
// block write.
//
//	wolfgangmp3-sync-lib --device /dev/sda1 --mount /run/media/you/CARD --root Music
//
// Reading the raw device is legal while the card is still mounted, as long
// as nothing has written to it since the mount's last fsync — true right
// after a sync finishes, which is exactly when sdsync calls this. Reading
// the block device needs read permission on it (root, typically).
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tkdlabs/wolfgangmp3/exfat"
	"github.com/tkdlabs/wolfgangmp3/gen"
)

func main() {
	device := flag.String("device", "", "raw block device or exFAT image to read (read-only), e.g. /dev/sda1")
	mount := flag.String("mount", "", "the card's mount point to install MUSIC.LIB into")
	root := flag.String("root", "Music", "only index files under this top-level directory")
	flag.Parse()

	if *device == "" || *mount == "" {
		fmt.Fprintln(os.Stderr, "wolfgangmp3-sync-lib: --device and --mount are required")
		flag.Usage()
		os.Exit(2)
	}

	if err := run(*device, *mount, *root); err != nil {
		fmt.Fprintf(os.Stderr, "wolfgangmp3-sync-lib: %v\n", err)
		os.Exit(1)
	}
}

func run(device, mount, root string) error {
	img, err := os.Open(device)
	if err != nil {
		return fmt.Errorf("opening %s: %w", device, err)
	}
	defer img.Close()

	r, err := exfat.Open(img)
	if err != nil {
		return fmt.Errorf("reading exFAT volume: %w", err)
	}

	f, err := gen.GenerateMusicLib(r, gen.Options{Root: root})
	if err != nil {
		return fmt.Errorf("generating MUSIC.LIB: %w", err)
	}
	data := f.Serialize()
	fmt.Printf("wolfgangmp3-sync-lib: generated MUSIC.LIB — %d records, %d bytes\n", len(f.Records), len(data))

	if err := installAtomically(mount, "MUSIC.LIB", data); err != nil {
		return fmt.Errorf("installing MUSIC.LIB: %w", err)
	}
	fmt.Println("wolfgangmp3-sync-lib: installed MUSIC.LIB")
	return nil
}

// installAtomically writes data to a temp file in mount and renames it
// into place, so an interrupted write never leaves a truncated MUSIC.LIB
// visible under the real name — worse than a missing one, since the
// firmware trusts an existing index file rather than rebuilding it. The
// temp file and the rename both live in mount, so this never touches any
// other file's directory entry (DESIGN.md §7: only MUSIC.LIB's own dirent
// is created/replaced; nothing under Music/ is relocated).
func installAtomically(mount, name string, data []byte) error {
	tmp, err := os.CreateTemp(mount, "."+name+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // no-op once renamed away

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, filepath.Join(mount, name))
}
