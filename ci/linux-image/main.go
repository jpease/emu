// Command linux-image checks a published Linux guest image the way `emu vm golden linux` does, and prints its
// linux-image.pin line (DECISIONS D-390):
//
//	linux-image verify REPOSITORY@sha256:DIGEST ASSETS
//
// It pulls the artifact by digest into a temporary directory and refuses it unless its manifest has that digest, its
// assets annotation is ASSETS and its one layer matches the manifest. REGISTRY_USER and REGISTRY_TOKEN, when set, are
// the credentials for the registry's token service (a package not yet public); emu itself pulls anonymously.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/linuximage"
)

func main() {
	if len(os.Args) != 4 || os.Args[1] != "verify" {
		fmt.Fprintln(os.Stderr, "usage: linux-image verify REPOSITORY@sha256:DIGEST ASSETS")
		os.Exit(2)
	}
	line := os.Args[3] + " " + os.Args[2]
	p, ok, err := linuximage.ParsePin(line)
	if err != nil || !ok {
		fmt.Fprintln(os.Stderr, "error: not a reference by digest and an asset digest:", strings.TrimSpace(line))
		os.Exit(2)
	}
	if err := verify(p); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Println(line)
}

func verify(p linuximage.Pin) error {
	dir, err := os.MkdirTemp("", "linux-image-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	c := linuximage.Client{Username: os.Getenv("REGISTRY_USER"), Password: os.Getenv("REGISTRY_TOKEN")}
	l, err := c.Fetch(context.Background(), p, p.Assets, filepath.Join(dir, "disk.tar.xz"))
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "verified %s: layer %s, %d bytes\n", p.Ref(), l.Digest, l.Size)
	return nil
}
