package vm

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/sys"
)

// The session images a Linux golden holds (DECISIONS D-410, D-412, D-510, D-512). `emu vm golden linux` loads the
// session image (config.Config.Image: the published image image.pin pins, pulled by emu's registry client, or the one
// emu build made in the build VM when none is pinned for this binary's sources) and every image extension built on
// that base into the golden's Docker, in a second boot after the seed's, so a session starts its container without a
// registry pull. Every image comes from the host's image cache; the host has no Docker. <golden>.images records what
// it loaded; the session and emu vm doctor refuse a golden whose base image was built from other image sources than
// this emu's (image.pin's key for it), and a session refuses one whose copy of its extension is not the host's.

// goldenImage is one image in a Linux golden's Docker.
type goldenImage struct {
	Ref string `json:"ref"` // the image's tag, which the guest's copy carries
	// Host is the image's ID in the host's image cache: its config's digest (the ID Docker's own store gives it).
	Host   string `json:"host_id"`
	Pulled string `json:"pulled,omitempty"`    // the published image it was pulled from, by digest
	Local  string `json:"local,omitempty"`     // else the host cache's tag of the image emu build made
	Guest  string `json:"guest_id"`            // its ID in the guest's Docker: what a session runs
	Assets string `json:"assets,omitempty"`    // the base image's emu.assets: the image/ sources it was built from
	Ext    string `json:"extension,omitempty"` // an extension's name; "" for the base image
	Def    string `json:"def,omitempty"`       // an extension's emu.def: its definition when it was built
	BaseID string `json:"base_id,omitempty"`   // an extension's emu.base: the host base image's ID it was built on
}

// goldenImages is <golden>.images: the base image and the extensions.
type goldenImages struct {
	Base       goldenImage   `json:"base"`
	Extensions []goldenImage `json:"extensions,omitempty"`
}

// linuxGoldenImages is the file beside a Linux golden that records the session images it holds.
func linuxGoldenImages(golden string) string { return golden + ".images" }

// all is the base image, then the extensions, as pointers into gi.
func (gi *goldenImages) all() []*goldenImage {
	out := []*goldenImage{&gi.Base}
	for i := range gi.Extensions {
		out = append(out, &gi.Extensions[i])
	}
	return out
}

// key names the images a golden was made with, by the host's image IDs: part of the golden's name, so a changed image
// makes another golden.
func (gi goldenImages) key() string {
	var b strings.Builder
	for _, im := range gi.all() {
		b.WriteString(im.Ref + " " + im.Host + "\n")
	}
	return b.String()
}

// refs are the tags the loaded archive carries and the guest's docker load restores.
func (gi goldenImages) refs() []string {
	var out []string
	for _, im := range gi.all() {
		out = append(out, im.Ref)
	}
	return out
}

// readGoldenImages reads golden's record; a golden made before the record (#120) has none (fs.ErrNotExist).
func readGoldenImages(golden string) (goldenImages, error) {
	b, err := os.ReadFile(linuxGoldenImages(golden))
	if err != nil {
		return goldenImages{}, err
	}
	var gi goldenImages
	if err := json.Unmarshal(b, &gi); err != nil {
		return goldenImages{}, fmt.Errorf("%s: %w", linuxGoldenImages(golden), err)
	}
	for _, im := range gi.all() {
		if !imageIDShape.MatchString(im.Guest) || im.Ref == "" {
			return goldenImages{}, fmt.Errorf("%s: an image without a guest image ID or tag", linuxGoldenImages(golden))
		}
	}
	return gi, nil
}

// goldenImagesProblem is why golden cannot run a session's image, judged against want, this binary's asset digest of
// the session image's sources (image.pin's key for it): no record (a golden made before #120), or a base image built
// from other sources. "" when it can.
func goldenImagesProblem(golden, want string) string {
	gi, err := readGoldenImages(golden)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return filepath.Base(golden) + " holds no session image"
	case err != nil:
		return err.Error()
	case gi.Base.Assets != want:
		return fmt.Sprintf("%s holds an older session image, %s\n  assets: image %s, this emu %s (image.pin)",
			filepath.Base(golden), gi.Base.Ref, gi.Base.Assets, want)
	}
	return ""
}

// checkGoldenImages refuses a golden goldenImagesProblem finds fault with, judged against the session image a build on
// this host makes (EffectiveImageAssets: with an agent CLI override, its image), naming the command that remakes it.
func checkGoldenImages(c *config.Config, golden string) error {
	want, _, err := dockerdriver.EffectiveImageAssets(c.HostStateDir)
	if err != nil {
		return err
	}
	return checkGoldenImagesFor(golden, want)
}

// checkGoldenImagesFor is checkGoldenImages against the asset digest want.
func checkGoldenImagesFor(golden, want string) error {
	if why := goldenImagesProblem(golden, want); why != "" {
		return sys.Refuse(why, "emu build refresh && emu vm golden linux")
	}
	return nil
}

// sessionImage is the guest image ID a session of golden runs for the policy's image extension ext ("" for the base),
// after checkGoldenImages passed. An extension the golden lacks is refused; so is one whose copy is not the image the
// host holds now (hostID: the owner rebuilt it since the golden was made), one the host does not hold at all
// (hostID ""), whose copy nothing can check, and one built on a base of other image sources than the golden's
// (hostAssets, its emu.assets). note is the notice for an extension built from an earlier definition (defNow, "" when
// unknown).
func sessionImage(gi goldenImages, ext imageext.Name, hostID, hostAssets, defNow string) (id, note string, err error) {
	if ext == "" {
		return gi.Base.Guest, "", nil
	}
	for _, im := range gi.Extensions {
		if im.Ext != string(ext) {
			continue
		}
		switch {
		case hostID == "":
			return "", "", sys.Refuse(fmt.Sprintf("cannot check the golden's %s: it is not built on this host", ext.Tag()),
				"emu build "+string(ext)+" && emu vm golden linux")
		case hostID != im.Host:
			return "", "", sys.Refuse(fmt.Sprintf("the Linux golden's %s is older than this host's build", ext.Tag()),
				"emu vm golden linux")
		case hostAssets != gi.Base.Assets:
			return "", "", sys.Refuse(fmt.Sprintf("the Linux golden's copy of %s was built on an earlier base than the golden's own", ext.Tag()),
				"emu build refresh && emu vm golden linux")
		}
		if defNow != "" && im.Def != defNow {
			note = imageext.Edited.Warning(ext, "")
		}
		return im.Guest, note, nil
	}
	if ext.IsApt() { // whose build makes the golden too
		return "", "", sys.Refuse("the Linux golden has no image with the packages this repo's policy lists in apt", "emu build "+string(ext))
	}
	return "", "", sys.Refuse(fmt.Sprintf("the Linux golden has no image for extension %s (policy image = %q)", ext, string(ext)),
		"emu build refresh && emu build "+string(ext)+" && emu vm golden linux")
}

// resolveSessionImage is sessionImage for golden and ext with what the host says now: the ID and emu.assets of its
// emu-<ext>:latest in the host's image cache and the extension's definition.
func resolveSessionImage(c *config.Config, golden string, ext imageext.Name) (id, note string, err error) {
	gi, err := readGoldenImages(golden)
	if err != nil {
		return "", "", err
	}
	var hostID, hostAssets, def string
	if ext != "" {
		if im, err := imageStore(c).Local(ext.Tag()); err == nil {
			hostID, hostAssets = im.ID(), im.Labels[dockerdriver.LabelAssets]
		}
		def, _ = imageext.DefDigest(imageext.Dir(c.ConfigDir, ext))
	}
	return sessionImage(gi, ext, hostID, hostAssets, def)
}

// LinuxGoldenRuns reports whether the newest Linux golden can run the session image of extension ext. A host with no
// Linux golden, or whose policy cannot be read, reports true: the session's own checks name what is missing.
func LinuxGoldenRuns(c *config.Config, ext imageext.Name) bool {
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil {
		return true
	}
	m := images{dir: p.VMDir}
	g, err := newestLinuxGolden(m)
	if err != nil || g == "" {
		return true
	}
	_, _, err = resolveSessionImage(c, m.golden(g), ext)
	return err == nil
}

// imageIDShape is an image ID as docker image inspect prints it.
var imageIDShape = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// errNoBase is sessionImages' error when image.pin pins no session image for this emu's sources and emu build has
// made none from them: a development checkout's, until `emu build base` has run.
var errNoBase = errors.New("no session image for this emu's image sources")

// sessionImages is what `emu vm golden linux` loads, all from the host's image cache st. The base, tagged c.Image: the
// published session image image.pin pins for this binary's image/ sources, pulled into st (D-510); when none is pinned
// for them, the one emu build made from them in the build VM, refused (errNoBase) when there is none. Then each image
// extension of this host (policy.DefinedExtensions) that the golden can take with it (sessionExtensions).
func sessionImages(ctx context.Context, c *config.Config, st registry.Store, clis *clipin.Active) (goldenImages, error) {
	names, err := policy.DefinedExtensions(c)
	if err != nil {
		return goldenImages{}, err
	}
	var gi goldenImages
	if gi.Base, err = sessionBase(ctx, c, st, clis); err != nil {
		return gi, err
	}
	gi.Extensions, err = sessionExtensions(ctx, c, st, names, gi.Base)
	return gi, err
}

// sessionExtensions is the extensions of names a golden with the base image base takes: those emu build made on the
// host's base (current or edited since) from the image sources base was built from. The others are named and left out.
// An extension carries its base's emu.assets, so a local build of the pinned image's sources matches, whatever its ID.
func sessionExtensions(ctx context.Context, c *config.Config, st registry.Store, names []string, base goldenImage) ([]goldenImage, error) {
	im := imageext.StoreImages(st)
	var out []goldenImage
	for _, s := range names {
		n, err := imageext.ParseName(s)
		if err != nil {
			sys.Warn("not loading %s into the Linux golden: %v", s, err)
			continue
		}
		if state := im.Check(ctx, c.ConfigDir, n, c.Image); state != imageext.Current && state != imageext.Edited {
			sys.Warn("not loading %s into the Linux golden: %s\n%s", n.Tag(), state.Reason(), sys.TryLine("emu build "+string(n)))
			continue
		}
		ext, err := st.Local(n.Tag())
		if err != nil {
			return nil, err
		}
		if ext.Labels[dockerdriver.LabelAssets] != base.Assets {
			sys.Warn("not loading %s into the Linux golden: built on an earlier base than the golden's\n%s\n%s", n.Tag(), sys.TryLine("emu build refresh"), sys.TryLine("emu vm golden linux"))
			continue
		}
		out = append(out, goldenImage{Ref: n.Tag(), Host: ext.ID(), Local: n.Tag(), Ext: string(n),
			Def: ext.Labels[imageext.LabelDef], BaseID: ext.Labels[imageext.LabelBase]})
	}
	return out, nil
}

// sessionBase is the base of sessionImages: pinned and pulled, or emu build's, built from this binary's image sources.
// With an agent CLI override (D-556) no published image carries it, so it is emu build's, built with the override.
// clis is the image/clis to judge it by: nil for the host's active one, a match's pending one before it is written.
func sessionBase(ctx context.Context, c *config.Config, st registry.Store, clis *clipin.Active) (goldenImage, error) {
	want, a, err := dockerdriver.EffectiveImageAssets(c.HostStateDir)
	if clis != nil {
		a = *clis
		want, err = dockerdriver.ActiveImageAssets(a)
	}
	if err != nil {
		return goldenImage{}, err
	}
	if !a.Overridden() {
		p, pinned, err := dockerdriver.PinnedSessionImage(os.Getenv(dockerdriver.RegistryEnv))
		if err != nil {
			return goldenImage{}, err
		}
		if pinned {
			im, err := pullPublished(ctx, st, p)
			if err != nil {
				return goldenImage{}, err
			}
			return goldenImage{Ref: c.Image, Host: im.ID(), Pulled: im.Ref.String(), Assets: im.Labels[dockerdriver.LabelAssets]}, nil
		}
	}
	im, err := st.Local(c.Image)
	if errors.Is(err, fs.ErrNotExist) || err == nil && im.Labels[dockerdriver.LabelAssets] != want {
		return goldenImage{}, errNoBase
	}
	if err != nil {
		return goldenImage{}, err
	}
	return goldenImage{Ref: c.Image, Host: im.ID(), Local: c.Image, Assets: want}, nil
}

// linuxLoadBoot bounds the boot that loads the session images: the copy of several GB over ssh and the guest's docker
// load on the golden's 2 vCPUs.
const linuxLoadBoot = 45 * time.Minute

// loadImages is the golden's second boot (D-410): in a Linux slot of its own (under the memory cap), it waits for the
// guest's filter and the admin's ssh with the scratch golden's host key pinned (known), starts the guest's Docker,
// streams gi's images from the host's image cache into `docker load` over that login (loadInto), records the guest's
// image IDs into gi after checking each loaded image's labels against gi (recordGuestIDs), trims the file system, stops
// Docker and shuts the guest down cleanly.
func (g linuxGolden) loadImages(ctx context.Context, work, bundle, known string, gi *goldenImages) (err error) {
	sl, err := linuxSlots.sessionSlot(ctx, g.fx.clk, g.c.HostStateDir, "golden linux", false, "", g.mem, g.fx.admit)
	if err != nil {
		return err
	}
	defer sl.release()
	noteSlot(g.c, sl, "golden linux")
	sock, err := newSSHSocket(g.c)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(filepath.Dir(sock)) }()
	pin := filepath.Join(work, "known_hosts")
	if err := os.WriteFile(pin, []byte(known), 0o600); err != nil {
		return err
	}
	deadline := g.fx.clk.now().Add(linuxLoadBoot)
	vm, err := startVM(ctx, g.fx, g.exe, bundle, vmSize{cpus: linuxFirstCPUs, memGB: linuxFirstMemGB}, sl,
		slices.Concat(floorArgs(), sshSocketArgs(sock), []string{"--deadline", strconv.FormatInt(deadline.Unix(), 10),
			"--console", filepath.Join(work, "console-load.log")})...)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil && !vm.exited() {
			vm.forceStop()
		}
	}()
	if err := vm.waitStarted(ctx); err != nil {
		return err
	}
	admin := login{user: linuxAdmin, key: g.keys.admin()}
	gu, err := waitBooted(ctx, g.fx, vm, &linuxLayout, linuxEndpoint(g.exe, sock, bundle), pin, admin, true)
	if err != nil {
		return err
	}
	if err := gu.ssh(ctx, admin, dockerStartCommand(), cmdIO{}); err != nil {
		return fmt.Errorf("start Docker in the golden: %w", err)
	}
	sys.Info("loading %s into the Linux golden's Docker", strings.Join(gi.refs(), ", "))
	if err := loadInto(ctx, gu, admin, gi.all(), g.store); err != nil {
		return err
	}
	if err := recordGuestIDs(ctx, gu, admin, gi); err != nil {
		return err
	}
	for _, c := range []string{dockerStopCommand, fstrimCommand} {
		if err := gu.ssh(ctx, admin, c, cmdIO{stdout: io.Discard}); err != nil {
			return fmt.Errorf("the golden's %s: %w", c, err)
		}
	}
	return shutdown(ctx, gu, admin, vm)
}

// The admin's root commands of the load boot: Docker stopped again (it is off at boot, D-394) and the file system's
// free blocks trimmed, so what docker load wrote and deleted is not kept in the golden's sparse disk.
var (
	dockerStopCommand = remoteCommand("/usr/bin/sudo", "-n", "/usr/bin/systemctl", "stop", "docker.service", "docker.socket", "containerd.service")
	fstrimCommand     = remoteCommand("/usr/bin/sudo", "-n", "/usr/sbin/fstrim", "/")
)

// dockerStartCommand starts the guest's Docker over the admin's login: off at boot (D-394), started by the session
// that runs its container (D-411).
func dockerStartCommand() string {
	return remoteCommand("/usr/bin/sudo", "-n", "/usr/bin/systemctl", "start", "docker.service")
}

// loadInto loads the images ims into the guest's Docker over l's login, each tagged its Ref there, from the host's
// image cache st: a pulled one by its published reference (pulled again if the cache lost it since), one emu build
// made by its tag there, refused unless the tag still names the image ims records.
func loadInto(ctx context.Context, gu guest, l login, ims []*goldenImage, st registry.Store) error {
	tagged := make([]registry.Tagged, 0, len(ims))
	for _, im := range ims {
		var got registry.Image
		switch {
		case im.Pulled != "":
			ref, err := registry.ParseRef(im.Pulled)
			if err != nil {
				return err
			}
			if got, err = pullRef(ctx, st, ref); err != nil {
				return err
			}
		default:
			var err error
			if got, err = st.Local(im.Local); err != nil {
				return fmt.Errorf("the image cache holds no %s any more: %w\n"+sys.TryLine("emu build")+"\n"+sys.TryLine("emu vm golden linux"), im.Local, err)
			}
		}
		if got.ID() != im.Host {
			return sys.Errorf("%s was rebuilt during the load (now %s, was %s); run it again",
				cmp.Or(im.Local, im.Pulled), got.ID(), im.Host)
		}
		tagged = append(tagged, registry.Tagged{Image: got, Tag: im.Ref})
	}
	return streamArchive(ctx, gu, l, st, tagged)
}

// recordGuestIDs reads the ID of each of gi's images in the guest's Docker into gi, after checking that the image
// loaded under its tag carries the labels gi records for it (matches).
func recordGuestIDs(ctx context.Context, gu guest, l login, gi *goldenImages) error {
	all := gi.all()
	out, err := gu.output(ctx, l, remoteCommand(append([]string{"/usr/bin/sudo", "-n", "/usr/bin/docker", "image", "inspect",
		"--format", "{{.Id}} {{json .Config.Labels}}"}, gi.refs()...)...))
	if err != nil {
		return fmt.Errorf("inspect the loaded images in the golden: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != len(all) {
		return fmt.Errorf("the golden's Docker reports %d images for %d", len(lines), len(all))
	}
	for i, im := range all {
		id, rest, _ := strings.Cut(lines[i], " ")
		if !imageIDShape.MatchString(id) {
			return fmt.Errorf("the golden's Docker reports image ID %.80q for %s", id, im.Ref)
		}
		var labels map[string]string
		if err := json.Unmarshal([]byte(rest), &labels); err != nil {
			return fmt.Errorf("the labels of %s in the golden: %w", im.Ref, err)
		}
		if err := im.matches(labels); err != nil {
			return err
		}
		im.Guest = id
	}
	return nil
}

// matches fails unless labels, those of the image loaded into the guest for im, are the ones im records: the base's
// emu.assets, an extension's emu.image, emu.def and emu.base. Anything else means the golden would hold another
// image than its record and its name say.
func (im *goldenImage) matches(labels map[string]string) error {
	want := map[string]string{dockerdriver.LabelAssets: im.Assets}
	if im.Ext != "" {
		want = map[string]string{imageext.LabelImage: im.Ext, imageext.LabelDef: im.Def, imageext.LabelBase: im.BaseID}
	}
	for _, k := range slices.Sorted(maps.Keys(want)) {
		if labels[k] != want[k] {
			return sys.Errorf("nothing was published: the golden's %s has %s=%q, want %q\n"+sys.TryLine("emu vm golden linux"),
				im.Ref, k, labels[k], want[k])
		}
	}
	return nil
}

// writeGoldenImages writes gi beside golden, owner-only.
func writeGoldenImages(golden string, gi goldenImages) error {
	b, err := json.MarshalIndent(gi, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteAtomic(linuxGoldenImages(golden), append(b, '\n'), 0o600)
}

// diskKey is what a disk of diskGB adds to a bundle's name: nothing for the default size, whose names stay as they were
// before the size counted.
func diskKey(diskGB int) string {
	if diskGB == linuxDefaultDisk {
		return ""
	}
	return fmt.Sprintf("\ndisk-gb %d\n", diskGB)
}

// linuxGoldenName names a golden by the digest of its disk archive, the session images loaded into it and its disk's
// size.
func linuxGoldenName(archiveDigest string, gi goldenImages, diskGB int) string {
	sum := sha256.Sum256([]byte(archiveDigest + "\n" + gi.key() + diskKey(diskGB)))
	return linuxGoldenPrefix + hex.EncodeToString(sum[:])[:12] + ".bundle"
}
