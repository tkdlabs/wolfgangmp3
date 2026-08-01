// Command wmp3gen generates a MUSIC.LIB offline from a card's raw exFAT volume
// (TASKS.md T4.3), so the device never has to run its slow reindex.
//
// Workflow (spec §9): copy audio onto the card through the normal mount, then
// point wmp3gen at the card's raw block device (read-only) and write the
// resulting MUSIC.LIB back onto the card through the mount. wmp3gen only ever
// READS the raw volume — it never writes raw blocks.
//
//	sudo wmp3gen --image /dev/sda1 --root Music --out MUSIC.LIB
//	cp MUSIC.LIB /run/media/you/CARD/MUSIC.LIB   # via the mount
//
// No dd/whole-card copy is needed: wmp3gen reads only the bytes it touches —
// the boot sector, the FAT, the directory tree, and each file's small tag
// region — a few hundred MB at most, not the whole card. (A dd image also
// works as --image if you prefer a stable snapshot; it is not required.)
// Reading the block device needs read permission on it (root).
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/tkdlabs/wolfgangmp3/exfat"
	"github.com/tkdlabs/wolfgangmp3/gen"
)

func main() {
	image := flag.String("image", "", "path to a read-only exFAT image or block device (the card partition, e.g. /dev/sda1)")
	root := flag.String("root", "Music", "only index files under this top-level directory (empty = whole volume)")
	out := flag.String("out", "MUSIC.LIB", "output path for the generated MUSIC.LIB")
	clusterLimit := flag.Uint("cluster-limit", 0, "override the trusted cluster count (0 = use the BPB's value; set to the true count on fake-capacity cards, spec §0)")
	flag.Parse()

	if *image == "" {
		fmt.Fprintln(os.Stderr, "wmp3gen: --image is required")
		flag.Usage()
		os.Exit(2)
	}

	img, err := os.Open(*image)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wmp3gen: %v\n", err)
		os.Exit(1)
	}
	defer img.Close()

	r, err := exfat.Open(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wmp3gen: %v\n", err)
		os.Exit(1)
	}
	if *clusterLimit != 0 {
		r.ClusterLimit = uint32(*clusterLimit)
	}

	f, err := gen.GenerateMusicLib(r, gen.Options{Root: *root})
	if err != nil {
		fmt.Fprintf(os.Stderr, "wmp3gen: %v\n", err)
		os.Exit(1)
	}

	data := f.Serialize()
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "wmp3gen: writing %s: %v\n", *out, err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "wmp3gen: wrote %s — %d records, %d bytes\n", *out, len(f.Records), len(data))
	fmt.Fprintln(os.Stderr, "wmp3gen: copy it onto the card via the mount; do NOT let the device reindex over USB.")
}
