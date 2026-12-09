// Command image-assets prints the asset digest of one image the release workflow publishes, for this source tree: the
// digest of the image/ files the base Dockerfile reads for the session image (emu, the default), or the digest of a
// helper image's build inputs (emu-keyproxy, emu-mcpgw, emu-goproxy). It is the emu.assets label the image needs, and
// the first field of its image.pin line (DECISIONS D-162, D-163).
package main

import (
	"fmt"
	"os"

	dockerdriver "github.com/jpease/emu/internal/driver/docker"
)

func main() {
	name := dockerdriver.SessionImageName
	if len(os.Args) > 2 {
		fmt.Fprintln(os.Stderr, "usage: image-assets [IMAGE]")
		os.Exit(2)
	}
	if len(os.Args) == 2 {
		name = os.Args[1]
	}
	sum, err := dockerdriver.PublishedAssets(name)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Println(sum)
}
