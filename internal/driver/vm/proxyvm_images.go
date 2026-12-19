package vm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/sys"
)

// The proxy VM's service images (D-461, D-510, D-512): Squid at compose.yaml's pinned digest, and the Go module proxy,
// the key forwarder and the MCP gateway for this binary's sources. Squid, and each helper image.pin pins for this
// binary's sources, is pulled by digest into the host's image cache; a helper it does not pin is the one emu build made
// in the build VM, in the same cache (its tag carries the digest of its sources). The supervisor streams each into the
// guest's Docker over the admin's ssh as the Linux golden's session images go (loadInto, D-410), and checks the copy: its
// layers (the uncompressed layer digests, which a save and a load keep and an image's config lists) must be the
// image's. <bundle>.json records what the bundle holds; a boot compares it with the images now and the newest golden
// and makes the bundle again when either changed, and checks the guest's image IDs against it before compose starts
// them.

// The service roles, in load order.
const (
	roleSquid    = "squid"
	roleGoProxy  = "goproxy"
	roleKeyProxy = "keyproxy"
	roleMCPGW    = "mcpgw"
)

// proxyImage is one service image of the proxy VM.
type proxyImage struct {
	Role   string `json:"role"`
	Ref    string `json:"ref"`                // the image cache's tag, or the pinned reference of a pulled image
	Host   string `json:"host_id"`            // the image's config digest
	Pulled string `json:"pulled,omitempty"`   // the image it was pulled from, by digest; "" for emu build's
	Layers string `json:"layers"`             // the digest of the image's layer list (layersDigest)
	Guest  string `json:"guest_id,omitempty"` // its ID in the guest's Docker, once loaded
}

// proxyImages are the service images in role order.
type proxyImages []proxyImage

// sameHost reports whether ims and o name the same roles with the same host images.
func (ims proxyImages) sameHost(o proxyImages) bool {
	return slices.EqualFunc(ims, o, func(a, b proxyImage) bool {
		return a.Role == b.Role && a.Host == b.Host && a.Pulled == b.Pulled && a.Ref == b.Ref && a.Layers == b.Layers
	})
}

// proxyGuestTag is the tag a service image has in the proxy VM's Docker, which compose and the sidecars run.
func proxyGuestTag(role string) string { return "emu-proxyvm/" + role + ":loaded" }

// proxyRecord is <bundle>.json: the golden the bundle was cloned from and the images loaded into it.
type proxyRecord struct {
	Golden string      `json:"golden"`
	Images proxyImages `json:"images"`
}

func proxyRecordPath(bundle string) string { return bundle + ".json" }

func readProxyRecord(bundle string) (proxyRecord, error) {
	var r proxyRecord
	b, err := os.ReadFile(proxyRecordPath(bundle))
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("%s: %w", proxyRecordPath(bundle), err)
	}
	return r, nil
}

func writeProxyRecord(bundle string, r proxyRecord) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteAtomic(proxyRecordPath(bundle), append(b, '\n'), 0o600)
}

// wantProxyImages are the service images now: Squid at compose.yaml's digest and each helper image.pin pins for this
// binary's sources, pulled into st (already there after the first boot, so no request), and each helper it does not
// pin from the host's Docker, built from this binary's sources when missing. Each must be arm64.
func wantProxyImages(ctx context.Context, c *config.Config, st registry.Store) (proxyImages, error) {
	squid, err := squidRef(c)
	if err != nil {
		return nil, err
	}
	sq, err := pullRef(ctx, st, squid)
	if err != nil {
		return nil, err
	}
	out := proxyImages{pulledProxyImage(roleSquid, sq)}
	reg := os.Getenv(dockerdriver.RegistryEnv)
	for _, h := range proxyHelpers {
		p, pinned, err := h.img.Pinned(reg)
		if err != nil {
			return nil, err
		}
		if pinned {
			im, err := pullPublished(ctx, st, p)
			if err != nil {
				return nil, err
			}
			out = append(out, pulledProxyImage(h.role, im))
			continue
		}
		ref, err := h.img.Ref(shipped.Assets)
		if err != nil {
			return nil, err
		}
		im, err := st.Local(ref)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, sys.Refuse(helperMissing(h.role, ref), "emu build base")
		}
		if err != nil {
			return nil, err
		}
		out = append(out, proxyImage{Role: h.role, Ref: ref, Host: im.ID(), Layers: layersOf(im.DiffIDs)})
	}
	return out, nil
}

// proxyHelpers are the proxy VM's helper images by role, in load order after Squid.
var proxyHelpers = []struct {
	role string
	img  *dockerdriver.HelperImage
}{{roleGoProxy, dockerdriver.GoProxyImage}, {roleKeyProxy, dockerdriver.KeyForwarderImage}, {roleMCPGW, dockerdriver.GatewayImage}}

// helperMissing says why the proxy VM cannot load the helper image of role: image.pin pins none for this emu's sources
// and the host's image cache holds no ref, its local build.
func helperMissing(role, ref string) string {
	return fmt.Sprintf("image.pin pins no %s image for this emu's sources, and emu build has made none from them (%s)", role, ref)
}

// missingProxyHelpers makes wantProxyImages' choice for each helper without pulling or loading anything: a helper is
// missing when pinned reports image.pin pins it for no published image of this binary's sources and local finds no
// image tagged with its local build's ref (fs.ErrNotExist). A pinned helper is no problem: the boot pulls it. Each
// missing helper is one helperMissing line.
func missingProxyHelpers(pinned func(*dockerdriver.HelperImage) (bool, error), local func(ref string) error) ([]string, error) {
	var missing []string
	for _, h := range proxyHelpers {
		ok, err := pinned(h.img)
		if err != nil {
			return nil, err
		}
		if ok {
			continue
		}
		ref, err := h.img.Ref(shipped.Assets)
		if err != nil {
			return nil, err
		}
		if err := local(ref); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, helperMissing(h.role, ref))
		} else if err != nil {
			return nil, err
		}
	}
	return missing, nil
}

// ProxyHelperProblems is emu doctor's part for the proxy VM's helper images (missingProxyHelpers on this host's
// image.pin and image cache): each that stops the proxy VM's boot, and with it every session of a macOS host (D-511,
// D-512).
func ProxyHelperProblems(c *config.Config) []string {
	reg, st := os.Getenv(dockerdriver.RegistryEnv), imageStore(c)
	missing, err := missingProxyHelpers(
		func(h *dockerdriver.HelperImage) (bool, error) { _, ok, err := h.Pinned(reg); return ok, err },
		func(ref string) error { _, err := st.Local(ref); return err })
	if err != nil {
		return []string{err.Error()}
	}
	return missing
}

// CheckProxyHelpers refuses, before anything starts, a session the proxy VM could not boot for: a helper image that
// is neither pinned nor built (ProxyHelperProblems), with emu build base as the fix. nil on a host other than macOS,
// whose sessions run in containers with no proxy VM (D-512). emu task start, emu task send and emu lead call it, so a
// lead's task_start is refused at once rather than its task ending when its session cannot start (#212).
func CheckProxyHelpers(c *config.Config) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	if p := ProxyHelperProblems(c); len(p) > 0 {
		return sys.Refuse("the proxy VM cannot start: "+strings.Join(p, "; "), "emu build base")
	}
	return nil
}

// pulledProxyImage is the record of im, pulled for role.
func pulledProxyImage(role string, im registry.Image) proxyImage {
	ref := im.Ref.String()
	return proxyImage{Role: role, Ref: ref, Host: im.ID(), Pulled: ref, Layers: layersOf(im.DiffIDs)}
}

// layersDigest is the sha256 of an image's layer list as `docker image inspect` prints .RootFS.Layers in JSON: the
// digests of its uncompressed layers, in order, which docker save and docker load keep whatever manifest they write.
func layersDigest(js string) (string, error) {
	var layers []string
	if err := json.Unmarshal([]byte(js), &layers); err != nil || len(layers) == 0 {
		return "", fmt.Errorf("not a layer list: %.80q", js)
	}
	for _, l := range layers {
		if !imageIDShape.MatchString(l) {
			return "", fmt.Errorf("not a layer digest: %.80q", l)
		}
	}
	return layersOf(layers), nil
}

// layersOf is the digest of the uncompressed layer digests layers (an image config's rootfs.diff_ids), in order.
func layersOf(layers []string) string {
	sum := sha256.Sum256([]byte(strings.Join(layers, "\n")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// proxyBundle is the proxy VM's bundle for golden and the host's images want: the existing one when its record names
// both, else a fresh clone of golden (fresh), whose record the image load writes. A bundle another process runs is
// refused.
func (p proxyVM) proxyBundle(ctx context.Context, golden, bundle string, want proxyImages) (proxyRecord, bool, error) {
	rec, err := readProxyRecord(bundle)
	if err == nil && exists(bundle) && rec.Golden == filepath.Base(golden) && rec.Images.sameHost(want) {
		return rec, false, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		sys.Info("%v; making the proxy VM again", err)
	}
	if held, err := lockHeld(bundle); err != nil || held {
		if err == nil {
			err = sys.Errorf("%s runs in another process", bundle)
		}
		return rec, false, err
	}
	if exists(bundle) {
		sys.Info("making the proxy VM again from %s: its golden or a service image changed", filepath.Base(golden))
	}
	if err := errors.Join(p.d.fx.removeAll(bundle), os.RemoveAll(proxyRecordPath(bundle))); err != nil {
		return rec, false, err
	}
	if err := os.MkdirAll(filepath.Dir(bundle), 0o700); err != nil {
		return rec, false, err
	}
	if err := restrictBundle(golden); err != nil {
		return rec, false, err
	}
	if err := runClone(ctx, p.d.fx.r, p.d.exe(), []string{"clone", golden, bundle, "--mac", proxySlots.mac(0)}); err != nil {
		return rec, false, fmt.Errorf("emu-vm clone: %w", err)
	}
	return proxyRecord{Golden: filepath.Base(golden)}, true, restrictBundle(bundle)
}

// loadServices makes the guest's Docker hold the service images: when the bundle is fresh or its copies are not the
// record's (guestIDs), each of want is loaded (loadInto) under its guest tag and checked by its layers, and the record
// is written. The guest's Docker is started either way; the setup that follows needs it.
func (p proxyVM) loadServices(ctx context.Context, b *proxyBoot, rec proxyRecord, fresh bool, want proxyImages) error {
	if err := b.g.ssh(ctx, b.admin, dockerStartCommand(), cmdIO{}); err != nil {
		return fmt.Errorf("start Docker in the proxy VM: %w", err)
	}
	if !fresh {
		ids, _, err := guestImages(ctx, b.g, b.admin, want)
		if err == nil && slices.EqualFunc(ids, rec.Images, func(id string, im proxyImage) bool { return id == im.Guest }) {
			return nil
		}
		sys.Info("the proxy VM's service images are not the ones it recorded; loading them again")
	}
	ims := make([]*goldenImage, len(want))
	for i, im := range want {
		ims[i] = &goldenImage{Ref: proxyGuestTag(im.Role), Host: im.Host, Pulled: im.Pulled, Local: im.Ref}
	}
	sys.Info("loading the proxy VM's service images (%d)", len(want))
	st := imageStore(p.d.c)
	if err := loadInto(ctx, b.g, b.admin, ims, st); err != nil {
		return err
	}
	pruneImageCache(p.d.c, st)
	ids, layers, err := guestImages(ctx, b.g, b.admin, want)
	if err != nil {
		return err
	}
	loaded := slices.Clone(want)
	for i := range loaded {
		if layers[i] != want[i].Layers {
			return sys.Errorf("the proxy VM's copy of %s has other layers (%s) than the host's image %s (%s); nothing was started",
				want[i].Ref, layers[i], want[i].Host, want[i].Layers)
		}
		loaded[i].Guest = ids[i]
	}
	return writeProxyRecord(b.bundle, proxyRecord{Golden: rec.Golden, Images: loaded})
}

// guestImages reads the guest's image ID and layers digest of each of want's guest tags.
func guestImages(ctx context.Context, g guest, admin login, want proxyImages) (ids, layers []string, err error) {
	args := []string{"/usr/bin/sudo", "-n", "/usr/bin/docker", "image", "inspect", "--format", "{{.Id}} {{json .RootFS.Layers}}"}
	for _, im := range want {
		args = append(args, proxyGuestTag(im.Role))
	}
	out, err := g.capture(ctx, admin, remoteCommand(args...), nil, guestOutputLimit)
	if err != nil {
		return nil, nil, fmt.Errorf("inspect the proxy VM's service images: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != len(want) {
		return nil, nil, fmt.Errorf("the proxy VM's Docker reports %d images for %d", len(lines), len(want))
	}
	for i, l := range lines {
		id, rest, _ := strings.Cut(l, " ")
		if !imageIDShape.MatchString(id) {
			return nil, nil, fmt.Errorf("the proxy VM's Docker reports image ID %.80q for %s", id, want[i].Ref)
		}
		d, err := layersDigest(rest)
		if err != nil {
			return nil, nil, fmt.Errorf("%s in the proxy VM: %w", want[i].Ref, err)
		}
		ids, layers = append(ids, id), append(layers, d)
	}
	return ids, layers, nil
}
