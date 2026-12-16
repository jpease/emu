package vm

import (
	"bytes"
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

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/sys"
)

// The session images a Linux golden holds (DECISIONS D-410, D-412, D-510). `emu vm golden linux` loads the session
// image (config.Config.Image: the published image image.pin pins, pulled by emu's registry client, or the host's local
// build when none is pinned for this binary's sources) and every image extension built on the host's base into the
// golden's Docker, in a second boot after the seed's, so a session starts its container without a registry pull.
// <golden>.images records what it loaded; the session and emu vm doctor refuse a golden whose base image was built
// from other image sources than this emu's (image.pin's key for it), and a session refuses one whose copy of its
// extension is not the host's.

// goldenImage is one image in a Linux golden's Docker.
type goldenImage struct {
	Ref string `json:"ref"` // the image's tag, which the guest's copy carries
	// Host is the host image's ID it was saved from, or for a pulled image its config's digest (the ID Docker's own
	// store gives it).
	Host   string `json:"host_id"`
	Pulled string `json:"pulled,omitempty"`    // the published image it was pulled from, by digest; "" for the host's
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

// refs are the tags docker save writes and the guest's docker load restores.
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
		return filepath.Base(golden) + " holds no session image (made before emu loaded one into the Linux golden)"
	case err != nil:
		return err.Error()
	case gi.Base.Assets != want:
		return fmt.Sprintf("%s holds the session image %s built from image sources %s, this emu's are %s (image.pin)",
			filepath.Base(golden), gi.Base.Ref, gi.Base.Assets, want)
	}
	return ""
}

// checkGoldenImages refuses a golden goldenImagesProblem finds fault with, naming the command that remakes it.
func checkGoldenImages(golden string) error {
	want, err := dockerdriver.ImageAssets()
	if err != nil {
		return err
	}
	if why := goldenImagesProblem(golden, want); why != "" {
		return sys.Refuse(why, "emu vm golden linux (after emu build refresh when the host's image is out of date too)")
	}
	return nil
}

// sessionImage is the guest image ID a session of golden runs for the policy's image extension ext ("" for the base),
// after checkGoldenImages passed. An extension the golden lacks is refused; so is one whose copy is not the image the
// host holds now (hostID: the owner rebuilt it since the golden was made), and one the host cannot report at all
// (hostID "": not built here, or Docker does not answer), whose copy nothing can check. note is the container route's
// notice for an extension built from an earlier definition (defNow, "" when unknown).
func sessionImage(gi goldenImages, ext imageext.Name, hostID, defNow string) (id, note string, err error) {
	if ext == "" {
		return gi.Base.Guest, "", nil
	}
	for _, im := range gi.Extensions {
		if im.Ext != string(ext) {
			continue
		}
		switch {
		case hostID == "":
			return "", "", sys.Refuse(fmt.Sprintf("this host's Docker does not report %s (not built here, or Docker is not running), so the Linux golden's copy of it cannot be checked", ext.Tag()),
				"emu build "+string(ext)+", then emu vm golden linux")
		case hostID != im.Host:
			return "", "", sys.Refuse(fmt.Sprintf("the Linux golden's copy of %s is not the image this host holds now (rebuilt since the golden was made)", ext.Tag()),
				"emu vm golden linux")
		}
		if defNow != "" && im.Def != defNow {
			note = imageext.Edited.Warning(ext, "")
		}
		return im.Guest, note, nil
	}
	return "", "", sys.Refuse(fmt.Sprintf("the Linux golden holds no image for the extension %s that this repo's policy names (image = %q)", ext, string(ext)),
		"emu build "+string(ext)+", then emu vm golden linux")
}

// resolveSessionImage is sessionImage for golden and ext with what the host says now: the ID of its emu-<ext>:latest
// and the extension's definition.
func resolveSessionImage(ctx context.Context, configDir, golden string, ext imageext.Name) (id, note string, err error) {
	gi, err := readGoldenImages(golden)
	if err != nil {
		return "", "", err
	}
	var hostID, def string
	if ext != "" {
		hostID, _ = imageext.ImageID(ctx, ext.Tag())
		def, _ = imageext.DefDigest(imageext.Dir(configDir, ext))
	}
	return sessionImage(gi, ext, hostID, def)
}

// imageIDShape is an image ID as docker image inspect prints it.
var imageIDShape = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// sessionImages is what `emu vm golden linux` loads. The base, tagged c.Image: the published session image image.pin
// pins for this binary's image/ sources, pulled into st (D-510); when none is pinned for them, the host's c.Image,
// refused unless it was built from them (the container route's own check, which names emu build refresh). Then each
// image extension defined under the config directory whose host image is on the host's base (current or edited
// since); the others are named and left out, and all of them when the host's Docker does not answer. Every image
// must be arm64, the guest's architecture.
func sessionImages(ctx context.Context, c *config.Config, st registry.Store) (goldenImages, error) {
	names, err := imageext.Defined(c.ConfigDir)
	if err != nil {
		return goldenImages{}, err
	}
	p, pinned, err := dockerdriver.PinnedSessionImage(os.Getenv(dockerdriver.RegistryEnv))
	if err != nil {
		return goldenImages{}, err
	}
	var gi goldenImages
	if pinned {
		im, err := pullPublished(ctx, st, p)
		if err != nil {
			return gi, err
		}
		gi.Base = goldenImage{Ref: c.Image, Host: im.ID(), Pulled: im.Ref.String(), Assets: im.Labels[dockerdriver.LabelAssets]}
	} else {
		if err := dockercli.NeedDocker(ctx); err != nil {
			return gi, sys.Errorf("image.pin pins no session image for this emu's image sources, so the host's Docker must hold one built from them: %v", err)
		}
		if err := dockerdriver.CheckImage(ctx, c); err != nil {
			return gi, err
		}
		base, err := armImage(ctx, c.Image)
		if err != nil {
			return gi, err
		}
		gi.Base = goldenImage{Ref: c.Image, Host: base.ID, Assets: base.Labels[dockerdriver.LabelAssets]}
	}
	if len(names) > 0 && dockercli.NeedDocker(ctx) != nil {
		sys.Info("not loading the image extensions (%s) into the Linux golden: they are built in the host's Docker, which does not answer", strings.Join(names, ", "))
		return gi, nil
	}
	for _, s := range names {
		n, err := imageext.ParseName(s)
		if err != nil {
			sys.Info("not loading %s into the Linux golden: %v", s, err)
			continue
		}
		if st := imageext.Check(ctx, c.ConfigDir, n, c.Image); st != imageext.Current && st != imageext.Edited {
			sys.Info("not loading %s into the Linux golden: %s", n.Tag(), st.Short(n))
			continue
		}
		info, err := armImage(ctx, n.Tag())
		if err != nil {
			return goldenImages{}, err
		}
		gi.Extensions = append(gi.Extensions, goldenImage{Ref: n.Tag(), Host: info.ID, Ext: string(n),
			Def: info.Labels[imageext.LabelDef], BaseID: info.Labels[imageext.LabelBase]})
	}
	return gi, nil
}

// armImage inspects ref in the host's store and refuses an image for another architecture than the guest's.
func armImage(ctx context.Context, ref string) (dockercli.ImageInfo, error) {
	info, err := dockercli.InspectImage(ctx, ref)
	if err != nil {
		return info, sys.Errorf("image %s: %v", ref, err)
	}
	if info.OS != "linux" || info.Architecture != "arm64" {
		return info, sys.Errorf("image %s is for %s/%s; the Linux guest runs linux/arm64", ref, info.OS, info.Architecture)
	}
	return info, nil
}

// linuxLoadBoot bounds the boot that loads the session images: the save, the copy over ssh and the guest's docker
// load of several GB on the golden's 2 vCPUs.
const linuxLoadBoot = 45 * time.Minute

// loadImages is the golden's second boot (D-410): in a Linux slot of its own (its MAC for the boot, under the memory
// cap), it waits for the guest's filter and the admin's ssh with the scratch golden's host key pinned (known), starts
// the guest's Docker, streams gi's images into `docker load` over that login (loadInto: the pulled ones from the
// image cache, the others by `docker save` of the host image IDs gi records), records the guest's image IDs into gi
// after checking each loaded image's labels against gi (recordGuestIDs), trims the file system, stops Docker and shuts
// the guest down cleanly. The bundle gets the golden's MAC back. No vm-pf rules and no neighbour check: the guest
// reaches nothing (its own filter drops everything but the host's ssh), and the host key, made for this golden, is no
// other VM's until it is published.
func (g linuxGolden) loadImages(ctx context.Context, work, bundle, known string, gi *goldenImages) (err error) {
	sl, err := linuxSlots.sessionSlot(ctx, g.fx.clk, g.hostState, "golden linux", false, g.mem)
	if err != nil {
		return err
	}
	defer sl.release()
	mac := sl.pool.mac(sl.n)
	if err := setBundleMAC(bundle, mac); err != nil {
		return err
	}
	defer func() {
		if merr := setBundleMAC(bundle, linuxGoldenMAC); err == nil {
			err = merr
		}
	}()
	pin := filepath.Join(work, "known_hosts")
	if err := os.WriteFile(pin, []byte(known), 0o600); err != nil {
		return err
	}
	deadline := g.fx.clk.now().Add(linuxLoadBoot)
	vm, err := startVM(ctx, g.fx, g.exe, bundle, vmSize{cpus: linuxFirstCPUs, memGB: linuxFirstMemGB}, sl,
		append(floorArgs(), "--deadline", strconv.FormatInt(deadline.Unix(), 10), "--console", filepath.Join(work, "console-load.log"))...)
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
	fx := g.fx
	fx.neighbour = func(context.Context, string) (string, error) { return normMAC(mac), nil }
	admin := login{user: linuxAdmin, key: g.keys.admin()}
	gu, err := waitBooted(ctx, fx, vm, &linuxLayout, mac, pin, admin, true)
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

// loadTag is the host's temporary tag of the image at index i of a load by this process: made from the image ID gi
// records, so the save writes that image whatever its own tag names by then (an emu build during the load moves the
// tag, never this one), and the guest renames it to the image's tag.
func loadTag(i int) string {
	return instance.Image("emu-golden-load") + ":" + strconv.Itoa(os.Getpid()) + "-" + strconv.Itoa(i)
}

// loadInto loads the images ims into the guest's Docker over l's login, each tagged its Ref there. A pulled one goes
// from st's cache (streamArchive; pulled again if the cache lost it since); the others by `docker save` of the host
// image IDs they record, from the host's Docker, then tagged in the guest. The host's temporary tags (loadTag) are
// removed again however the load ends.
func loadInto(ctx context.Context, gu guest, l login, ims []*goldenImage, st registry.Store) error {
	var pulled []registry.Tagged
	var host []*goldenImage
	for _, im := range ims {
		if im.Pulled == "" {
			host = append(host, im)
			continue
		}
		ref, err := registry.ParseRef(im.Pulled)
		if err != nil {
			return err
		}
		pi, err := pullRef(ctx, st, ref)
		if err != nil {
			return err
		}
		pulled = append(pulled, registry.Tagged{Image: pi, Tag: im.Ref})
	}
	if len(pulled) > 0 {
		if err := streamArchive(ctx, gu, l, st, pulled); err != nil {
			return err
		}
	}
	if len(host) == 0 {
		return nil
	}
	var tags, pairs []string
	defer func() {
		if len(tags) > 0 {
			_ = dockercli.DockerQuiet(context.WithoutCancel(ctx), append([]string{"image", "rm"}, tags...)...)
		}
	}()
	for i, im := range host {
		t := loadTag(i)
		if err := dockercli.DockerQuiet(ctx, "tag", im.Host, t); err != nil {
			return fmt.Errorf("the host holds no image %s for %s any more (run emu vm golden linux again): %w", im.Host, im.Ref, err)
		}
		tags, pairs = append(tags, t), append(pairs, t, im.Ref)
	}
	if err := streamSave(ctx, gu, l, tags); err != nil {
		return err
	}
	retag := remoteCommand(append([]string{"/usr/bin/sudo", "-n", "/bin/bash", "-c",
		`set -e; while [ $# -gt 1 ]; do /usr/bin/docker tag "$1" "$2"; /usr/bin/docker image rm "$1" >/dev/null; shift 2; done`, "emu"}, pairs...)...)
	if err := gu.ssh(ctx, l, retag, cmdIO{}); err != nil {
		return fmt.Errorf("tag the loaded images in the golden: %w", err)
	}
	return nil
}

// streamSave streams `docker save` of refs from the host's Docker into the guest's `docker load` over l's login.
func streamSave(ctx context.Context, gu guest, l login, refs []string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	save := dockercli.DockerContext(ctx, append([]string{"save", "--platform", "linux/arm64"}, refs...)...)
	var stderr bytes.Buffer
	save.Stderr = &stderr
	out, err := save.StdoutPipe()
	if err != nil {
		return err
	}
	if err := save.Start(); err != nil {
		return err
	}
	lerr := gu.ssh(ctx, l, remoteCommand("/usr/bin/sudo", "-n", "/usr/bin/docker", "load", "-q"), cmdIO{stdin: out, stdout: io.Discard})
	if lerr != nil {
		cancel() // the save would block on a pipe nobody reads
	}
	if serr := save.Wait(); serr != nil && lerr == nil {
		return fmt.Errorf("docker save: %v: %s", serr, strings.TrimSpace(stderr.String()))
	}
	if lerr != nil {
		return fmt.Errorf("docker load in the golden: %w", lerr)
	}
	return nil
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
			return sys.Errorf("the golden's Docker holds %s with %s=%q, not the %q its record names; nothing was published (run emu vm golden linux again)",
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

// linuxGoldenName names a golden by the digest of its disk archive and the session images loaded into it.
func linuxGoldenName(archiveDigest string, gi goldenImages) string {
	sum := sha256.Sum256([]byte(archiveDigest + "\n" + gi.key()))
	return linuxGoldenPrefix + hex.EncodeToString(sum[:])[:12] + ".bundle"
}
