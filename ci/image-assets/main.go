// Command image-assets prints the asset digest of one image the release workflows publish, for this source tree: the
// digest of the image/ files the base Dockerfile reads for the session image (emu, the default), the digest of a
// helper image's build inputs (emu-keyproxy, emu-mcpgw, emu-goproxy), or the digest of vm/host/guest/linux for the
// Linux guest image (emu-linux). It is the emu.assets label a container image needs and the first field of its
// image.pin line (DECISIONS D-162, D-163), or the Linux image's assets annotation and linux-image.pin field (D-390).
package main

import (
	"fmt"
	"os"

	shipped "github.com/jpease/emu"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/linuximage"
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
	var sum string
	var err error
	if name == linuximage.Name {
		sum, err = linuximage.Assets(shipped.Assets)
	} else {
		sum, err = dockerdriver.PublishedAssets(name)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Println(sum)
}
