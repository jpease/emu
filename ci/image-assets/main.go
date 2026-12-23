// Command image-assets prints the asset digest of one image the release workflows publish, for this source tree: the
// digest of the image/ files the base Dockerfile reads for the session image (emu, the default), the digest of a
// helper image's build inputs (emu-keyproxy, emu-mcpgw, emu-goproxy), or the digest of vm/host/guest/linux for the
// Linux guest image (emu-linux). It is the emu.assets label a container image needs and the first field of its
// image.pin line (DECISIONS D-162, D-163), or the Linux image's assets annotation and linux-image.pin field (D-390).
//
// With -check-pins it prints nothing and exits 1, naming each image, when image.pin or linux-image.pin pins no
// published image for this tree's sources: a binary built from the tree would build that image itself, or, for the
// Linux guest image, refuse to make a golden. The release workflow runs it on the tag before building (D-528).
//
// With -build it builds the session image in the host's Docker, as emu build --local does on a Linux host: with this
// host's agent CLI override, if one is active, and labelled to match. On macOS, where emu build keeps images out of
// Docker, just integration-images runs it for the tests' image.
package main

import (
	"fmt"
	"os"
	"strings"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/linuximage"
)

func main() {
	name := dockerdriver.SessionImageName
	if len(os.Args) > 2 {
		fmt.Fprintln(os.Stderr, "usage: image-assets [IMAGE | -check-pins | -build]")
		os.Exit(2)
	}
	if len(os.Args) == 2 {
		name = os.Args[1]
	}
	if name == "-check-pins" {
		checkPins()
		return
	}
	if name == "-build" {
		if err := build(); err != nil {
			fail(err)
		}
		return
	}
	var sum string
	var err error
	if name == linuximage.Name {
		sum, err = linuximage.Assets(shipped.Assets)
	} else {
		sum, err = dockerdriver.PublishedAssets(name)
	}
	if err != nil {
		fail(err)
	}
	fmt.Println(sum)
}

// build builds the session image of this instance (EMU_INSTANCE, EMU_IMAGE) in the host's Docker from the image/ tree
// and under the asset digest its sessions require (EffectiveImageAssets).
func build() error {
	c, err := config.LoadConfig()
	if err != nil {
		return err
	}
	assets, a, err := dockerdriver.EffectiveImageAssets(c.HostStateDir)
	if err != nil {
		return err
	}
	return dockerdriver.BuildBase(c, c.Image, a, assets)
}

// checkPins exits 1 naming the images the pin files do not pin for this tree's sources (unpinned).
func checkPins() {
	missing, err := unpinned()
	if err != nil {
		fail(err)
	}
	if len(missing) > 0 {
		fmt.Fprintf(os.Stderr, "error: no published image is pinned for this tree's sources of %s. Publish them "+
			"(Actions: release-image and release-linux-image, Run workflow on main), commit the printed lines to "+
			"image.pin and linux-image.pin, and tag that commit\n", strings.Join(missing, ", "))
		os.Exit(1)
	}
}

// unpinned names each image the embedded image.pin and linux-image.pin pin no published image for at this tree's
// sources, by the same lookups emu build and emu vm golden linux make.
func unpinned() ([]string, error) {
	var out []string
	if _, ok, err := dockerdriver.PinnedSessionImage(""); err != nil {
		return nil, err
	} else if !ok {
		out = append(out, dockerdriver.SessionImageName)
	}
	for _, h := range dockerdriver.HelperImages {
		if _, ok, err := h.Pinned(""); err != nil {
			return nil, err
		} else if !ok {
			out = append(out, h.Repo())
		}
	}
	want, err := linuximage.Assets(shipped.Assets)
	if err != nil {
		return nil, err
	}
	if _, ok, err := linuximage.Pinned(shipped.LinuxImagePin, want); err != nil {
		return nil, err
	} else if !ok {
		out = append(out, linuximage.Name)
	}
	return out, nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
