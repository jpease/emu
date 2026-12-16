package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/sys"
)

// The images the Linux VMs run come from their registries by the digests this binary pins, with no Docker on the host
// (D-510): the session image and the helper images from image.pin when it pins this binary's sources for them, and
// Squid from compose.yaml. emu's registry client pulls each into a cache of checked blobs shared by every instance,
// and the guest's `docker load` reads them from an archive streamed over the admin's ssh. An image image.pin does not
// pin for this binary (its sources changed since the release, or an image extension) is the one emu build made in
// the build VM, in the same cache under its tag (D-512).

// imageCacheAge is how long a cached blob no pinned or tagged image uses stays after it was last pulled or loaded: long
// enough for another emu binary on the host (an older install, a checkout) to keep its images between its runs.
const imageCacheAge = 7 * 24 * time.Hour

// imageStore is the host's image cache, under the host state directory every instance shares.
func imageStore(c *config.Config) registry.Store { return registry.HostStore(c.HostStateDir) }

// pullPublished pulls p, a published image image.pin pins, and refuses it unless its emu.assets label is the asset
// digest p was pinned for, the check `emu build` makes of a pulled image (D-163).
func pullPublished(ctx context.Context, st registry.Store, p dockerdriver.Published) (registry.Image, error) {
	ref, err := registry.ParseRef(p.Ref())
	if err != nil {
		return registry.Image{}, err
	}
	im, err := pullRef(ctx, st, ref)
	if err != nil {
		return im, err
	}
	if have := im.Labels[dockerdriver.LabelAssets]; have != p.Assets {
		return im, sys.Errorf("published image %s was built from other assets than this emu binary's (image %q, binary %q): refused", p.Ref(), have, p.Assets)
	}
	return im, nil
}

// pullRef pulls ref into st, saying so when the cache does not hold it yet.
func pullRef(ctx context.Context, st registry.Store, ref registry.Ref) (registry.Image, error) {
	if im, err := st.Cached(ref); err == nil {
		return im, nil
	}
	sys.Info("pulling %s for linux/arm64", ref)
	im, err := st.Pull(ctx, ref)
	if err != nil {
		return im, sys.Errorf("pulling %s: %v", ref, err)
	}
	return im, nil
}

// squidRef is Squid's image as compose.yaml pins it, by digest.
func squidRef(c *config.Config) (registry.Ref, error) {
	compose, err := os.ReadFile(proxy.ComposeFile(c))
	if err != nil {
		return registry.Ref{}, err
	}
	squid, err := proxy.SquidImage(string(compose))
	if err != nil {
		return registry.Ref{}, err
	}
	return registry.ParseRef(squid)
}

// pinnedRefs are the images this binary pins for the Linux VMs: the session image and the helper images image.pin
// pins for its sources, and Squid.
func pinnedRefs(c *config.Config) ([]registry.Ref, error) {
	reg := os.Getenv(dockerdriver.RegistryEnv)
	var pins []dockerdriver.Published
	if p, ok, err := dockerdriver.PinnedSessionImage(reg); err != nil {
		return nil, err
	} else if ok {
		pins = append(pins, p)
	}
	for _, h := range dockerdriver.HelperImages {
		if p, ok, err := h.Pinned(reg); err != nil {
			return nil, err
		} else if ok {
			pins = append(pins, p)
		}
	}
	var refs []registry.Ref
	for _, p := range pins {
		r, err := registry.ParseRef(p.Ref())
		if err != nil {
			return nil, err
		}
		refs = append(refs, r)
	}
	squid, err := squidRef(c)
	if err != nil {
		return nil, err
	}
	return append(refs, squid), nil
}

// pruneImageCache removes from the cache what none of this binary's pinned images uses, nor any image the cache tags
// (emu build's, every instance's), and nothing pulled or loaded for imageCacheAge. A failure is only noted: the cache
// stays as it was.
func pruneImageCache(c *config.Config, st registry.Store) {
	refs, err := pinnedRefs(c)
	if err != nil {
		sys.Info("image cache not pruned: %v", err)
		return
	}
	tags, err := st.LocalTags()
	if err != nil {
		sys.Info("image cache not pruned: %v", err)
		return
	}
	var keep []registry.Image
	for _, r := range refs {
		if im, err := st.Cached(r); err == nil {
			keep = append(keep, im)
		}
	}
	for _, t := range tags {
		if im, err := st.Local(t); err == nil {
			keep = append(keep, im)
		}
	}
	freed, err := st.Prune(keep, imageCacheAge)
	if err != nil {
		sys.Info("image cache pruned in part: %v", err)
	}
	if freed > 0 {
		sys.Info("freed %s of images no longer pinned from %s", sys.Size(freed), st.Dir)
	}
}

// streamArchive loads ims into the guest's Docker over l's login: the cache's archive of them (registry.WriteArchive)
// streamed into `docker load`, which tags each as its Tag names.
func streamArchive(ctx context.Context, gu guest, l login, st registry.Store, ims []registry.Tagged) error {
	pr, pw := io.Pipe()
	werr := make(chan error, 1)
	go func() {
		err := st.WriteArchive(pw, ims)
		_ = pw.CloseWithError(err)
		werr <- err
	}()
	lerr := gu.ssh(ctx, l, remoteCommand("/usr/bin/sudo", "-n", "/usr/bin/docker", "load", "-q"), cmdIO{stdin: pr, stdout: io.Discard})
	_ = pr.CloseWithError(errLoadEnded) // a write still going fails instead of blocking
	// The archive's own failure (a cached blob that changed) is why the load failed, so it is the one reported.
	if err := <-werr; err != nil && !errors.Is(err, errLoadEnded) {
		return fmt.Errorf("the image archive for the guest: %w", err)
	}
	if lerr != nil {
		return fmt.Errorf("docker load in the guest: %w", lerr)
	}
	return nil
}

// errLoadEnded is what the archive's writer sees when docker load ended before it read everything.
var errLoadEnded = errors.New("docker load ended")
