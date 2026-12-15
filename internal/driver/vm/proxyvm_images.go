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
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// The proxy VM's service images (D-461): Squid at compose.yaml's pinned digest, and the Go module proxy, the key
// forwarder and the MCP gateway built from this binary's sources (their tags carry the digest of those sources). The
// supervisor takes each from the host's Docker by its image ID, streams it into the guest's Docker over the admin's ssh
// as the Linux golden's session images go (loadInto, D-410), and checks the copy: its layers (the uncompressed layer
// digests, which a save and a load keep) must be the host image's. <bundle>.json records what the bundle holds; a
// boot compares it with the host's images and the newest golden and makes the bundle again when either changed, and
// checks the guest's image IDs against it before compose starts them.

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
	Ref    string `json:"ref"`                // the host's reference
	Host   string `json:"host_id"`            // the host image's ID
	Layers string `json:"layers"`             // the digest of the image's layer list on the host (layersDigest)
	Guest  string `json:"guest_id,omitempty"` // its ID in the guest's Docker, once loaded
}

// proxyImages are the service images in role order.
type proxyImages []proxyImage

// of is the image of role.
func (ims proxyImages) of(role string) proxyImage {
	for _, im := range ims {
		if im.Role == role {
			return im
		}
	}
	return proxyImage{}
}

// sameHost reports whether ims and o name the same roles with the same host images.
func (ims proxyImages) sameHost(o proxyImages) bool {
	return slices.EqualFunc(ims, o, func(a, b proxyImage) bool { return a.Role == b.Role && a.Host == b.Host && a.Layers == b.Layers })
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

// wantProxyImages are the host's service images now: Squid at compose.yaml's digest (pulled when the host lacks it,
// as compose would), and the helper images built from this binary's sources (built when missing). Each must be arm64.
func wantProxyImages(ctx context.Context, c *config.Config) (proxyImages, error) {
	if err := dockercli.NeedDocker(ctx); err != nil {
		return nil, err
	}
	compose, err := os.ReadFile(proxy.ComposeFile(c))
	if err != nil {
		return nil, err
	}
	squid, err := proxy.SquidImage(string(compose))
	if err != nil {
		return nil, err
	}
	if dockercli.DockerQuiet(ctx, "image", "inspect", squid) != nil {
		if err := dockercli.DockerQuiet(ctx, "pull", "--platform", "linux/arm64", squid); err != nil {
			return nil, sys.Errorf("pulling the proxy's image %s: %v", squid, err)
		}
	}
	refs := []struct{ role, ref string }{{roleSquid, squid}}
	for _, h := range []struct {
		role string
		img  *dockerdriver.HelperImage
	}{{roleGoProxy, dockerdriver.GoProxyImage}, {roleKeyProxy, dockerdriver.KeyForwarderImage}, {roleMCPGW, dockerdriver.GatewayImage}} {
		ref, err := h.img.Ensure(ctx)
		if err != nil {
			return nil, err
		}
		refs = append(refs, struct{ role, ref string }{h.role, ref})
	}
	var out proxyImages
	for _, r := range refs {
		info, err := armImage(ctx, r.ref)
		if err != nil {
			return nil, err
		}
		layers, err := hostLayers(ctx, info.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, proxyImage{Role: r.role, Ref: r.ref, Host: info.ID, Layers: layers})
	}
	return out, nil
}

// hostLayers is layersDigest of the host image id.
func hostLayers(ctx context.Context, id string) (string, error) {
	out, err := sys.OutputCmd(ctx, dockercli.Docker("image", "inspect", "--format", "{{json .RootFS.Layers}}", id))
	if err != nil {
		return "", sys.Errorf("the layers of image %s: %v", id, err)
	}
	return layersDigest(strings.TrimSpace(string(out)))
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
	sum := sha256.Sum256([]byte(strings.Join(layers, "\n")))
	return "sha256:" + hex.EncodeToString(sum[:]), nil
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
		ims[i] = &goldenImage{Ref: proxyGuestTag(im.Role), Host: im.Host}
	}
	sys.Info("loading the proxy VM's service images (%d)", len(want))
	if err := loadInto(ctx, b.g, b.admin, ims); err != nil {
		return err
	}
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
