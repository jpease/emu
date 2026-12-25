package vm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/linuximage"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/sys"
)

// The Linux golden image (docs/design/vm-driver.md 10, DECISIONS D-390, D-391): emu's published Linux image, pulled
// by its pinned digest and verified (linuximage.Fetch), made into an emu-vm bundle by linux-create with a NoCloud seed
// emu writes, and booted once. On that boot cloud-init installs the seed's host key and the admin's and agent's keys,
// guest.sh seal disables cloud-init and empties the machine id, and the guest powers itself off, which is when emu-vm
// deletes the seed (D-384). The host key is made here, so it is pinned before the guest first runs. A second boot
// loads the session images into the guest's Docker (loadImages, D-410, D-510).
const (
	// buildImageTry, run in the emu checkout, makes the golden from a Linux image built there.
	buildImageTry     = "just linux-image out && emu vm golden linux --file out/disk.tar.xz"
	linuxGoldenPrefix = "linux-golden-"
	linuxDefaultDisk  = 32 // GB: the golden's disk, sparse; every clone has the same size
	linuxFirstBoot    = 10 * time.Minute
	linuxFirstCPUs    = 2
	linuxFirstMemGB   = 2
	linuxMaxRaw       = 64 << 30
	linuxSealedNote   = "the guest did not power itself off with its seed used"
	guestLinuxTool    = "/usr/local/libexec/emu-guest/guest.sh"
	// linuxVsockUnit is the image's unit that serves ssh over vsock; an image without it is from before D-565, which the
	// first boot says on its console with linuxNoVsockNote.
	linuxVsockUnit   = "/etc/systemd/system/emu-sshd-vsock.socket"
	linuxNoVsockNote = "emu-guest: error: this image has no ssh over vsock"
)

// GoldenLinuxCommand is `emu vm golden linux [--file ARCHIVE] [--disk-gb N]`.
type GoldenLinuxCommand struct {
	File   string // a disk archive built locally (just linux-image) instead of the pinned, published one
	DiskGB int    // 0: the current golden's, else linuxDefaultDisk (currentLinuxDisk)
}

func (o GoldenLinuxCommand) Exec(c *config.Config) error { return o.make(c, nil) }

// make is Exec with the session image built from clis (nil: the host's active image/clis): a match makes the Linux
// golden with its pending override before it writes it (D-556).
func (o GoldenLinuxCommand) make(c *config.Config, clis *clipin.Active) error {
	if err := hostSupport(true); err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	if problems := vmDirProblems(p.VMDir, statfsInfo); len(problems) > 0 {
		return sys.Errorf("%s", strings.Join(problems, "\n  "))
	}
	exe := filepath.Join(c.ExeDir, "emu-vm")
	if problems := emuVMProblems(ctx, exe); len(problems) > 0 {
		return sys.Errorf("%s", strings.Join(problems, "\n  "))
	}
	img := images{dir: p.VMDir}
	release, err := img.lockGolden("linux", "emu vm golden linux")
	if err != nil {
		return err
	}
	defer release()
	return o.makeIn(ctx, c, clis, img, exe)
}

// makeIn is make under vm_dir's lock: it makes the golden in img with the emu-vm at exe.
func (o GoldenLinuxCommand) makeIn(ctx context.Context, c *config.Config, clis *clipin.Active, img images, exe string) error {
	want, err := linuximage.Assets(shipped.Assets)
	if err != nil {
		return err
	}
	disk := o.DiskGB
	if disk == 0 {
		if disk, err = currentLinuxDisk(img); err != nil {
			return err
		}
	}
	st := imageStore(c)
	gi, err := sessionImages(ctx, c, st, clis)
	buildOnly := errors.Is(err, errNoBase)
	if err != nil && !buildOnly {
		return err
	}
	mem, err := NewLinux(c).memCap(vmSize{cpus: linuxFirstCPUs, memGB: linuxFirstMemGB}, false)
	if err != nil {
		return err
	}
	g := linuxGolden{img: img, keys: linuxKeys{dir: filepath.Join(c.ConfigDir, "vm", "linux")}, exe: exe,
		r: execRunner{}, fx: hostEffects(), c: c, mem: mem, assets: want, diskGB: disk, images: gi, store: st,
		buildOnly: buildOnly}
	if o.File != "" {
		err = g.fromFile(ctx, o.File)
	} else {
		err = g.fromLinuxPin(ctx, want)
	}
	if err == nil {
		pruneImageCache(c, st)
	}
	if err == nil && buildOnly {
		again := "emu vm golden linux"
		if o.File != "" {
			again += " --file " + o.File
		}
		if o.DiskGB != 0 {
			again += " --disk-gb " + strconv.Itoa(o.DiskGB)
		}
		return sys.Refuse("made the build bundle only: image.pin pins no session image for this emu's image sources (or an agent CLI override is active, which no published image carries), and emu build has built none from them; "+
			"build it in a build VM, then make the golden with it", "emu build base && "+again)
	}
	return err
}

// fromLinuxPin makes the golden from the Linux image linux-image.pin pins for the binary's asset digest want, refused
// when it pins none for them.
func (g linuxGolden) fromLinuxPin(ctx context.Context, want string) error {
	pin, ok, err := linuximage.Pinned(shipped.LinuxImagePin, want)
	if err != nil {
		return err
	}
	if !ok {
		return sys.Refuse(fmt.Sprintf("linux-image.pin names no published Linux image for this emu's image sources (asset digest %s)\n  in the emu checkout, build the image and make the golden from it:", want),
			buildImageTry)
	}
	return g.fromPin(ctx, pin, linuximage.Client{HTTP: &http.Client{Timeout: 30 * time.Minute}})
}

// linuxKeys is the host-side keys of the Linux goldens: the admin's and the agent's, under the config directory.
type linuxKeys struct{ dir string }

func (k linuxKeys) admin() string { return filepath.Join(k.dir, "admin_ed25519") }
func (k linuxKeys) agent() string { return filepath.Join(k.dir, "agent_ed25519") }

// linuxGolden makes one Linux golden in img's vm_dir.
type linuxGolden struct {
	img    images
	keys   linuxKeys
	exe    string
	r      runner
	fx     effects        // the load boot's (loadImages)
	c      *config.Config // whose host state the load boot takes a Linux slot in, and whose TmpDir its ssh socket
	mem    *memCap        // the Linux VMs' memory cap, for the load boot's 2 GB
	assets string         // the binary's asset digest for the image
	diskGB int
	images goldenImages   // the session images to load (sessionImages); the guest IDs come from the load
	store  registry.Store // the image cache they are in
	// buildOnly makes the build bundle alone (linuxBuildName), with no session image to load: emu build makes the
	// base in a build VM, which clones it, before a golden can hold it.
	buildOnly bool
}

// linuxKnownHosts is the known_hosts file beside a Linux golden that pins its host key (made at its creation).
func linuxKnownHosts(golden string) string { return golden + ".known_hosts" }

// linuxGoldenAssets is the file beside a Linux golden that records the asset digest of the image it was made from,
// for emu vm doctor to compare with the binary's.
func linuxGoldenAssets(golden string) string { return golden + ".assets" }

func (g linuxGolden) fromPin(ctx context.Context, p linuximage.Pin, c linuximage.Client) error {
	work, err := g.workDir()
	if err != nil {
		return err
	}
	defer removeWork(work)
	archive := filepath.Join(work, "disk.tar.xz")
	sys.Info("pulling %s (the Linux image for assets %s)", p.Ref(), g.assets)
	l, err := c.Fetch(ctx, p, g.assets, archive)
	if err != nil {
		return sys.Refuse(fmt.Sprintf("the Linux image %s: %v\n  in the emu checkout, build the image and make the golden from it:", p.Ref(), err), buildImageTry)
	}
	return g.create(ctx, work, archive, l.Digest, g.assets)
}

func (g linuxGolden) fromFile(ctx context.Context, file string) error {
	st, err := os.Stat(file)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return sys.Errorf("%s is not a file", file)
	}
	sum, err := fileDigest(file)
	if err != nil {
		return err
	}
	sys.Note("using %s (%s), built locally: no pin checks it", file, sum)
	work, err := g.workDir()
	if err != nil {
		return err
	}
	defer removeWork(work)
	return g.create(ctx, work, file, sum, archiveAssets(file))
}

// archiveAssets is the asset digest just linux-image wrote beside its disk archive (OUT/assets), "" when there is none:
// the golden then records no image sources, and emu vm doctor says so.
func archiveAssets(archive string) string {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(archive), "assets"))
	if err != nil {
		sys.Note("no assets file beside %s: the golden will record no image sources", archive)
		return ""
	}
	return strings.TrimSpace(string(b))
}

// workDir is this run's directory in vm_dir, on the goldens' volume so linux-create clones the disk instead of copying
// it. Earlier runs' directories and scratch bundles whose process is gone are deleted first.
func (g linuxGolden) workDir() (string, error) {
	g.img.sweepScratch(pidAlive, lockHeld)
	ents, err := os.ReadDir(g.img.dir)
	if err != nil {
		return "", err
	}
	for _, e := range ents {
		m := linuxWorkPattern.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		pid, _ := strconv.Atoi(m[1])
		if up, err := pidAlive(pid); err == nil && !up {
			removeWork(filepath.Join(g.img.dir, e.Name()))
		}
	}
	dir := filepath.Join(g.img.dir, fmt.Sprintf("linux-%d.work", os.Getpid()))
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	return dir, os.Mkdir(dir, 0o700)
}

var linuxWorkPattern = regexp.MustCompile(`^linux-([1-9][0-9]{0,8})\.work$`)

func removeWork(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		sys.Warn("could not delete %s: %v", dir, err)
	}
}

// create makes the golden from the verified archive: a sealed scratch bundle (sealed), a clone of it kept as the build
// bundle (keepBuildBundle) unless that one is complete already, the session images loaded, then the scratch bundle
// renamed to the golden's name with its known_hosts beside it. A complete golden is kept (keepGolden), and with
// buildOnly it stops after the build bundle; it makes nothing when what it would make is complete.
func (g linuxGolden) create(ctx context.Context, work, archive, digest, assets string) error {
	name := linuxGoldenName(digest, g.images, g.diskGB)
	golden := g.img.golden(name)
	build := g.img.golden(linuxBuildName(digest, g.diskGB))
	haveBuild := g.complete(build)
	haveGolden := !g.buildOnly && g.complete(golden)
	switch {
	case haveBuild && g.buildOnly:
		sys.Info("%s already holds this image's disk", build)
		return nil
	case haveBuild && haveGolden:
		return g.keepGolden(golden)
	}
	old, err := linuxGoldens(g.img)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	partial := g.img.scratch("linux")
	defer func() { _ = os.RemoveAll(partial) }()
	known, err := g.sealed(ctx, work, archive, partial, strings.TrimSuffix(name, ".bundle"))
	if err != nil {
		return err
	}
	if haveBuild {
		sys.Info("kept the build bundle %s: it holds this image's disk", build)
	} else if err := g.keepBuildBundle(ctx, partial, build, known); err != nil {
		return err
	}
	switch {
	case g.buildOnly:
		return nil
	case haveGolden:
		return g.keepGolden(golden)
	}
	return g.publish(ctx, work, partial, golden, known, assets, old)
}

// sealed makes the scratch bundle partial of the archive for the golden named instance: disk.raw extracted sparsely
// into work, the keys and the seed, linux-create, then the first boot. It returns the known_hosts line pinning the
// bundle's host key.
func (g linuxGolden) sealed(ctx context.Context, work, archive, partial, instance string) (known string, err error) {
	raw := filepath.Join(work, "disk.raw")
	if err := extractRaw(ctx, archive, raw); err != nil {
		return "", err
	}
	hostKey := filepath.Join(work, "host_ed25519")
	seed, known, err := g.seed(ctx, work, hostKey, instance)
	if err != nil {
		return "", err
	}
	if err := os.RemoveAll(partial); err != nil {
		return "", err
	}
	if err := g.r.run(ctx, g.exe, []string{"linux-create", partial, raw, "--disk-gb", strconv.Itoa(g.diskGB),
		"--seed", seed}, cmdIO{}); err != nil {
		return "", fmt.Errorf("emu-vm linux-create: %w", err)
	}
	// The seed's private host key is in the bundle's copy now, and the bundle's own disk after the first boot.
	for _, f := range []string{seed, hostKey, raw} {
		_ = os.Remove(f)
	}
	if err := g.firstBoot(ctx, partial, filepath.Join(work, "console.log")); err != nil {
		return "", err
	}
	return known, markSSHOverVsock(partial)
}

// publish loads the session images into the sealed scratch bundle partial, renames it golden and deletes the older
// goldens old.
func (g linuxGolden) publish(ctx context.Context, work, partial, golden, known, assets string, old []string) error {
	sealed, _ := bundleBytes(partial)
	start := time.Now()
	gi := g.images
	if err := g.loadImages(ctx, work, partial, known, &gi); err != nil {
		return err
	}
	loaded, _ := bundleBytes(partial)
	sys.Info("loaded the session images in %s; the golden's disk takes %s, %s of it theirs", time.Since(start).Round(time.Second), loaded, loaded-sealed)
	if err := publishLinuxGolden(partial, golden, known, assets, gi); err != nil {
		return err
	}
	sys.Info("Linux golden ready: %s (host key pinned in %s)", golden, linuxKnownHosts(golden))
	for _, o := range old {
		if g.img.golden(o) != golden {
			g.img.removeBundle(o, "deleted the older Linux golden")
		}
	}
	return nil
}

// complete reports whether bundle, a golden or a build bundle, is made for this run: its directory, its host key pin
// and a disk of the size asked for.
func (g linuxGolden) complete(bundle string) bool {
	return exists(bundle) && exists(linuxKnownHosts(bundle)) && bundleDiskGB(bundle) == g.diskGB
}

// bundleDiskGB is the size of bundle's disk in GB, the length emu-vm linux-create gave its sparse Disk.img; 0 when the
// file is missing or not a whole number of GB.
func bundleDiskGB(bundle string) int {
	st, err := os.Stat(filepath.Join(bundle, "Disk.img"))
	if err != nil || st.Size()%(1<<30) != 0 {
		return 0
	}
	return int(st.Size() >> 30)
}

// currentLinuxDisk is the disk size a run that names none makes: the newest Linux golden's, else the newest build
// bundle's, else linuxDefaultDisk. So the rebuilds emu starts, and the command its refusals name, keep a chosen size.
func currentLinuxDisk(m images) (int, error) {
	golden, err := newestLinuxGolden(m)
	if err != nil {
		return 0, err
	}
	if golden != "" {
		if gb := bundleDiskGB(m.golden(golden)); gb != 0 {
			return gb, nil
		}
	}
	build, err := newestBuildBundle(m)
	if err != nil {
		return 0, err
	}
	if build != "" {
		if gb := bundleDiskGB(build); gb != 0 {
			return gb, nil
		}
	}
	return linuxDefaultDisk, nil
}

// keepGolden says that golden holds what was asked for and makes it the newest, which is the one sessions clone: the
// pin's time orders the goldens (linuxGoldens).
func (g linuxGolden) keepGolden(golden string) error {
	sys.Info("%s already holds this image and these session images", golden)
	newest, err := newestLinuxGolden(g.img)
	if err != nil || newest == filepath.Base(golden) {
		return err
	}
	now := time.Now()
	return os.Chtimes(linuxKnownHosts(golden), now, now)
}

// keepBuildBundle clones the sealed scratch bundle partial, its first boot done and no session image loaded, to build,
// the build bundle build VMs clone (D-512), with partial's host key pin beside it, and deletes older build bundles. An
// APFS clone shares the disk's blocks with partial.
func (g linuxGolden) keepBuildBundle(ctx context.Context, partial, build, known string) error {
	old, err := g.img.bundles(linuxBuildPattern)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp := g.img.scratch(buildVMPurpose)
	if err := errors.Join(os.RemoveAll(tmp), os.RemoveAll(build), os.Remove(linuxKnownHosts(build))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := runClone(ctx, g.r, g.exe, []string{"clone", partial, tmp}); err != nil {
		return fmt.Errorf("emu-vm clone of the build bundle: %w", err)
	}
	if err := restrictBundle(tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.Rename(tmp, build); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := config.WriteAtomic(linuxKnownHosts(build), []byte(known), 0o600); err != nil {
		return err
	}
	for _, o := range old {
		if g.img.golden(o) != build {
			g.img.removeBundle(o, "deleted the older build bundle")
		}
	}
	sys.Info("build bundle ready: %s", build)
	return nil
}

// seed makes the admin's and agent's keys unless they exist, a fresh host key pair at hostKey, and the seed ISO in
// work for the golden named instance. It returns the ISO and the known_hosts line pinning the host key.
func (g linuxGolden) seed(ctx context.Context, work, hostKey, instance string) (iso, known string, err error) {
	if err := os.MkdirAll(g.keys.dir, 0o700); err != nil {
		return "", "", err
	}
	for _, k := range []struct{ path, comment string }{{g.keys.admin(), "emu-linux-admin"}, {g.keys.agent(), "emu-linux-agent"}} {
		if err := ensureKeyWith(ctx, g.r, k.path, k.comment); err != nil {
			return "", "", err
		}
	}
	if err := g.r.run(ctx, "/usr/bin/ssh-keygen", []string{"-q", "-t", "ed25519", "-N", "", "-C", "emu-linux-golden", "-f", hostKey}, cmdIO{}); err != nil {
		return "", "", err
	}
	s, err := readSeedKeys(hostKey, g.keys)
	if err != nil {
		return "", "", err
	}
	s.instance = instance
	if known, err = hostKeyLine(s.hostPub); err != nil {
		return "", "", err
	}
	iso, err = g.writeSeed(ctx, work, s)
	return iso, known, err
}

// publishLinuxGolden gives the booted scratch bundle partial the golden's name, with the known_hosts line known, the
// image's asset digest (when known) and the session images it holds beside it. They go down before the bundle takes
// its name, the pin last (linuxGoldens finds a golden by its pin): a golden is never found without its pin or images.
// What stands under that name already is removed first, the pin before the rest.
func publishLinuxGolden(partial, golden, known, assets string, gi goldenImages) error {
	if err := restrictBundle(partial); err != nil {
		return err
	}
	for _, p := range []string{linuxKnownHosts(golden), linuxGoldenAssets(golden), linuxGoldenImages(golden), golden} {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	if assets != "" {
		if err := config.WriteAtomic(linuxGoldenAssets(golden), []byte(assets+"\n"), 0o600); err != nil {
			return err
		}
	}
	if err := writeGoldenImages(golden, gi); err != nil {
		return err
	}
	if err := config.WriteAtomic(linuxKnownHosts(golden), []byte(known), 0o600); err != nil {
		return err
	}
	if err := os.Rename(partial, golden); err != nil {
		_ = os.Remove(linuxKnownHosts(golden))
		_ = os.Remove(linuxGoldenAssets(golden))
		_ = os.Remove(linuxGoldenImages(golden))
		return err
	}
	return nil
}

// firstBoot boots bundle once with its seed and waits for the guest to power itself off, which proves cloud-init ran
// the seed to its end (guest.sh seal): emu-vm then exits 0 and has deleted the seed. The guest needs no network. An
// image without ssh over vsock powers itself off unsealed and is refused (userData). A stop for any other reason fails,
// with the end of the console.
func (g linuxGolden) firstBoot(ctx context.Context, bundle, console string) error {
	sys.Info("first boot of the Linux golden (cloud-init installs the keys, then the guest powers off; up to %s)", linuxFirstBoot)
	deadline := time.Now().Add(linuxFirstBoot)
	cmd := exec.CommandContext(ctx, g.exe, "run", bundle, "--cpus", strconv.Itoa(linuxFirstCPUs), "--mem-gb", strconv.Itoa(linuxFirstMemGB),
		"--deadline", strconv.FormatInt(deadline.Unix(), 10), "--grace", "30", "--console", console)
	cmd.Stdout = io.Discard // the start line
	cmd.Stderr = os.Stderr
	// ^C asks the guest to shut down, as a second ^C to emu-vm would not: the seed stays, and the run can be repeated.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = time.Minute
	err := cmd.Run()
	if err == nil && !exists(filepath.Join(bundle, "Seed.iso")) {
		b, err := os.ReadFile(console)
		if err == nil && bytes.Contains(b, []byte(linuxNoVsockNote)) {
			return sys.Refuse("this Linux image answers ssh only over a network device, which emu's Linux VMs no longer have: it was built from older image sources than this emu's\n  in the emu checkout, build the image and make the golden from it:",
				buildImageTry)
		}
		return err
	}
	tail := consoleTail(console, 40)
	if err == nil {
		err = errors.New(linuxSealedNote)
	}
	return sys.Errorf("the Linux golden's first boot failed (%v); the end of its console:\n%s", err, tail)
}

// consoleTail is the last n lines of the console file, or why there are none.
func consoleTail(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "(" + err.Error() + ")"
	}
	lines := strings.Split(strings.TrimRight(sys.Sanitize(string(b)), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// extractRaw writes the archive's disk.raw to dst, skipping runs of zeros so dst stays sparse: /usr/bin/tar (bsdtar)
// decompresses it but writes a sparse member's holes as zeros.
func extractRaw(ctx context.Context, archive, dst string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/tar", "-xOf", archive, "disk.raw")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	n, werr := writeSparse(out, dst, linuxMaxRaw)
	if werr != nil {
		_ = cmd.Process.Kill()
	}
	if err := cmd.Wait(); werr == nil && err != nil {
		werr = fmt.Errorf("tar -xOf %s disk.raw: %v: %s", archive, err, strings.TrimSpace(stderr.String()))
	}
	if werr == nil && (n == 0 || n%512 != 0) {
		werr = fmt.Errorf("%s holds no disk.raw of whole sectors (%d bytes)", archive, n)
	}
	return werr
}

// writeSparse copies r to a new file dst, seeking over every 64 KiB block of zeros and punching those runs out once
// the file is written (punchHole), and returns the length written. More than limit bytes is an error.
func writeSparse(r io.Reader, dst string, limit int64) (int64, error) {
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := copySparse(f, r, limit)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return n, err
}

func copySparse(f *os.File, r io.Reader, limit int64) (int64, error) {
	const block = 64 << 10
	buf := make([]byte, block)
	zero := make([]byte, block)
	var n int64
	var holes [][2]int64 // [start, end) of each run of zero blocks
	for {
		m, rerr := io.ReadFull(r, buf)
		if m > 0 {
			if n+int64(m) > limit {
				return n + int64(m), fmt.Errorf("the disk is over %d bytes", limit)
			}
			var err error
			if bytes.Equal(buf[:m], zero[:m]) {
				if k := len(holes) - 1; k >= 0 && holes[k][1] == n {
					holes[k][1] += int64(m)
				} else {
					holes = append(holes, [2]int64{n, n + int64(m)})
				}
				_, err = f.Seek(int64(m), io.SeekCurrent)
			} else {
				_, err = f.Write(buf[:m])
			}
			if err != nil {
				return n, err
			}
			n += int64(m)
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			return n, rerr
		}
	}
	if err := f.Truncate(n); err != nil {
		return n, err
	}
	for _, h := range holes {
		// Runs start on a block; only the file's last run can end off a 4 KiB boundary, which punching refuses.
		if end := h[1] &^ 4095; end > h[0] {
			if err := punchHole(f, h[0], end-h[0]); err != nil {
				return n, err
			}
		}
	}
	return n, f.Sync()
}

// fileDigest is the sha256 of a file, as "sha256:<hex>".
func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// ensureKeyWith makes an ed25519 key pair at path unless one exists, and refuses a private key others can read.
func ensureKeyWith(ctx context.Context, r runner, path, comment string) error {
	st, err := os.Stat(path)
	if err == nil {
		_, err = config.ParseOwnerOnly(path, st.Mode().Perm())
		return err
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return r.run(ctx, "/usr/bin/ssh-keygen", []string{"-q", "-t", "ed25519", "-N", "", "-C", comment, "-f", path}, cmdIO{})
}

// seedKeys is what the golden's seed carries: the host key pair and the accounts' public keys.
type seedKeys struct {
	instance           string
	hostPriv, hostPub  string
	adminPub, agentPub string
}

// readSeedKeys reads the host key pair at hostKey and the accounts' public keys, each refused unless it is one
// ed25519 key.
func readSeedKeys(hostKey string, k linuxKeys) (seedKeys, error) {
	var s seedKeys
	for _, f := range []struct {
		dst  *string
		path string
	}{{&s.hostPub, hostKey + ".pub"}, {&s.adminPub, k.admin() + ".pub"}, {&s.agentPub, k.agent() + ".pub"}} {
		b, err := os.ReadFile(f.path)
		if err != nil {
			return seedKeys{}, err
		}
		pub := strings.TrimSpace(string(b))
		if _, err := hostKeyLine(pub); err != nil || strings.ContainsAny(pub, "\n'") {
			return seedKeys{}, fmt.Errorf("%s: not one ed25519 public key", f.path)
		}
		*f.dst = pub
	}
	b, err := os.ReadFile(hostKey)
	if err != nil {
		return seedKeys{}, err
	}
	s.hostPriv = strings.TrimSpace(string(b))
	if !strings.HasPrefix(s.hostPriv, "-----BEGIN OPENSSH PRIVATE KEY-----") || !strings.HasSuffix(s.hostPriv, "-----END OPENSSH PRIVATE KEY-----") {
		return seedKeys{}, fmt.Errorf("%s: not an OpenSSH private key", hostKey)
	}
	return s, nil
}

// userData is the seed's cloud-config: the host key (no other is generated: the image's cloud-init settings say so),
// the accounts' keys into the root-owned files sshd reads, then guest.sh seal and a power-off once seal has disabled
// cloud-init (a failed seal leaves the guest running, and the first boot fails at its deadline with the seed kept). An
// image without ssh over vsock says so on the console and powers off unsealed.
func userData(s seedKeys) string {
	var b strings.Builder
	b.WriteString("#cloud-config\n")
	b.WriteString("ssh_keys:\n  ed25519_private: |\n")
	for _, l := range strings.Split(s.hostPriv, "\n") {
		b.WriteString("    " + l + "\n")
	}
	b.WriteString("  ed25519_public: '" + s.hostPub + "'\n")
	b.WriteString("write_files:\n")
	for _, k := range []struct{ user, pub string }{{"admin", s.adminPub}, {agentUser, s.agentPub}} {
		b.WriteString("  - path: /etc/ssh/emu-keys/" + k.user + "\n    owner: 'root:root'\n    permissions: '0644'\n")
		b.WriteString("    content: |\n      " + k.pub + "\n")
	}
	b.WriteString("runcmd:\n  - |\n    if [ -e " + linuxVsockUnit + " ]; then " + guestLinuxTool + " seal\n" +
		"    else echo '" + linuxNoVsockNote + "' >/dev/hvc0; systemctl poweroff --no-block; fi\n")
	b.WriteString("power_state:\n  mode: poweroff\n  message: emu golden sealed\n  timeout: 60\n")
	b.WriteString("  condition: [test, -e, /etc/cloud/cloud-init.disabled]\n")
	return b.String()
}

// metaData is the seed's meta-data: the instance (the golden's name) and the guest's host name.
func metaData(s seedKeys) string {
	return "instance-id: " + s.instance + "\nlocal-hostname: emu\n"
}

// writeSeed writes user-data and meta-data into work and makes the NoCloud seed ISO of them, volume cidata. The seed
// has no network-config: the VM has no network device.
func (g linuxGolden) writeSeed(ctx context.Context, work string, s seedKeys) (string, error) {
	dir := filepath.Join(work, "seed")
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	for name, body := range map[string]string{"user-data": userData(s), "meta-data": metaData(s)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			return "", err
		}
	}
	iso := filepath.Join(work, "seed.iso")
	if err := g.r.run(ctx, "/usr/bin/hdiutil", []string{"makehybrid", "-quiet", "-iso", "-joliet", "-default-volume-name", "cidata", "-o", iso, dir}, cmdIO{}); err != nil {
		return "", fmt.Errorf("hdiutil makehybrid: %w", err)
	}
	return iso, os.RemoveAll(dir)
}
