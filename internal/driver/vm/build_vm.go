package vm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// The build VM (D-512): on macOS, `emu build` runs Docker's builder in a throwaway clone of the build bundle, the Linux
// golden's disk before its session images were loaded (linux-build-<digest>.bundle, kept by emu vm golden linux). The
// clone boots as a session's does: a Linux slot under linux_vm_mem, ssh over vsock (D-565), its own host key. Every
// image a build's FROM or --from names is pulled on the host into its cache by emu's registry client and
// loaded in under a local tag (BuildKit's registry resolver in the guest's Docker does not take a proxy), so the guest
// never pulls. It boots with no network at all, as a session before its tunnel: an offline build (the helper images)
// runs then, with `--network none`. Online gives it its only network, the tunnel to the instance's proxy VM: the dev
// listener of its slot, whose rule adds the Debian archive, and the registry proxy; the self-check follows. The
// guest's root Docker builds each online image with the host's network namespace, so RUN steps reach that proxy.
// `docker save` brings each image into the host's image cache, where the goldens and the proxy VM load it from.

// buildVMPurpose names the build VM's scratch bundle and its slot's holder.
const buildVMPurpose = "linux-builder"

// buildVMLimit bounds a build VM's life: emu-vm's deadline, past every build of one emu build.
const buildVMLimit = 4 * time.Hour

// linuxBuildPrefix starts a build bundle's name; linuxBuildPattern matches one.
const linuxBuildPrefix = "linux-build-"

var linuxBuildPattern = regexp.MustCompile(`^` + linuxBuildPrefix + `[0-9a-f]{12}\.bundle$`)

// linuxBuildName names the build bundle of the Linux image whose disk archive has digest archiveDigest and whose disk
// is diskGB: of the digest alone for the default size, else of the digest and the size.
func linuxBuildName(archiveDigest string, diskGB int) string {
	id := strings.TrimPrefix(archiveDigest, "sha256:")
	if key := diskKey(diskGB); key != "" {
		sum := sha256.Sum256([]byte(archiveDigest + key))
		id = hex.EncodeToString(sum[:])
	}
	return linuxBuildPrefix + id[:12] + ".bundle"
}

// newestBuildBundle is the build bundle build VMs clone, "" when vm_dir has none: the newest by its host key pin, as
// the Linux goldens are found (linuxGoldens).
func newestBuildBundle(m images) (string, error) {
	names, err := m.bundles(linuxBuildPattern)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	newestAt, newestName := time.Time{}, ""
	for _, n := range names {
		fi, err := os.Stat(linuxKnownHosts(m.golden(n)))
		if err == nil && fi.ModTime().After(newestAt) {
			newestAt, newestName = fi.ModTime(), n
		}
	}
	if newestName == "" {
		return "", nil
	}
	return m.golden(newestName), nil
}

// BuildSpec is one image a build VM builds.
type BuildSpec struct {
	Tag        string                // the image's tag in the guest, as `docker build -t` takes it
	Dockerfile string                // the Dockerfile's path in the context
	Args       []string              // docker build's other arguments: --build-arg, --label, --target
	Context    func(io.Writer) error // writes the build context, a tar stream
	// Loads are the images of the host's cache the build takes by their tags (an image extension's FROM ${BASE}, every
	// image a FROM or --from pulls): loaded into the guest's Docker first, each once per build VM.
	Loads []registry.Tagged
	// Offline builds with no network (`--network none`, no proxy or registry arguments). Else the build VM must be
	// Online.
	Offline bool
}

// BuildVM is a running build VM.
type BuildVM struct {
	s      *session
	store  registry.Store
	loaded []string // the images its Docker holds under a tag (loadedKey): loaded, or built there
	online bool
}

// StartBuildVM boots a build VM with no network; d is the Linux VM driver. It refuses, as a session does, when the
// host is not set up or no Linux slot is free within the memory cap. Close ends it.
func (d *Driver) StartBuildVM(ctx context.Context) (*BuildVM, error) {
	if !d.plat.linux {
		return nil, errors.New("a build VM is a Linux VM")
	}
	p, err := d.buildPlan(ctx)
	if err != nil {
		return nil, err
	}
	s := d.newSession(ctx, p)
	s.clone = images{dir: p.vmDir}.scratchOf(buildVMPurpose, d.pid)
	b := &BuildVM{s: s, store: imageStore(d.c)}
	if err := b.start(ctx); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

// buildPlan is the build VM's boot: the newest build bundle, the instance's Linux VM size, the dev profile and shell
// class (no provider key, no LLM vendor), the admin's login and emu-vm's deadline. Online sets its slot's hosts.
func (d *Driver) buildPlan(ctx context.Context) (sessionPlan, error) {
	vmDir, err := d.vmDir()
	if err != nil {
		return sessionPlan{}, err
	}
	bundle, err := newestBuildBundle(images{dir: vmDir})
	if err != nil {
		return sessionPlan{}, err
	}
	if bundle == "" {
		return sessionPlan{}, sys.Refuse("vm_dir holds no build bundle, the Linux golden's disk build VMs clone", "emu vm golden linux")
	}
	if err := checkVsock(bundle); err != nil {
		return sessionPlan{}, err
	}
	if problems := d.vmTool(ctx, d.exe()); len(problems) > 0 {
		return sessionPlan{}, sys.Errorf("%s", strings.Join(problems, "\n  "))
	}
	p := sessionPlan{slug: repo.Slug{S: "emu-build"}, vmDir: vmDir, golden: bundle, vmName: d.plat.name,
		net: proxy.NetDev, class: proxy.ClassOf(tool.ToolShell, false), floor: sys.DefaultMinFree}
	if p.size, err = d.sizeFor(driver.RunOptions{}, ""); err != nil {
		return sessionPlan{}, err
	}
	if err := d.checkFree(vmDir, sys.DefaultMinFree); err != nil {
		return sessionPlan{}, err
	}
	if p.admin, err = d.admin(); err != nil {
		return sessionPlan{}, err
	}
	p.deadline = d.fx.clk.now().Add(buildVMLimit)
	return p, nil
}

// start boots the clone, with no tunnel and so no network, and starts the guest's Docker.
func (b *BuildVM) start(ctx context.Context) error {
	s := b.s
	if err := s.boot(ctx, "", buildVMPurpose, false); err != nil {
		return err
	}
	if err := s.g.ssh(ctx, s.p.admin, dockerStartCommand(), cmdIO{}); err != nil {
		return fmt.Errorf("start Docker in the build VM: %w", err)
	}
	return nil
}

// Online gives the build VM its network: the instance's proxy VM (started when it is not running), its slot's rule
// adding hosts to the dev profile's lists, the tunnel, the confinement watch and a dev session's self-check.
func (b *BuildVM) Online(ctx context.Context, hosts []proxy.Host) error {
	s := b.s
	if err := s.d.ensureProxy(ctx, s.d.c); err != nil {
		return err
	}
	if err := b.Allow(ctx, hosts); err != nil {
		return err
	}
	if err := s.openTunnel(ctx); err != nil {
		return err
	}
	s.watchEgress()
	if err := sys.InSpan(ctx, "self-check", s.selfCheck, sys.WaitsOn(s.tunnelUp.ID())); err != nil {
		return err
	}
	b.online = true
	return nil
}

// Allow replaces the hosts the build VM's slot reaches besides the dev profile's lists.
func (b *BuildVM) Allow(ctx context.Context, hosts []proxy.Host) error {
	b.s.p.hosts = hosts
	if err := sys.InSpan(ctx, "proxy.slot-hosts", b.s.slotHosts); err != nil {
		return sys.Errorf("the proxy VM did not take the build's hosts: %v", err)
	}
	return nil
}

// buildArgs are the arguments every build gets: the host's network namespace, so RUN steps reach the tunnel's proxy on
// the guest's loopback, that proxy as the predefined proxy arguments (never kept in the image), and a dev session's
// registry settings for emu's registry proxy, which a Dockerfile takes by declaring them as ARG.
func buildArgs() []string {
	args := []string{"--network", "host"}
	for _, kv := range append(proxyBuildArgs(), driver.RegistryEnv(&driver.RunOptions{Net: proxy.NetDev}, goproxyURL)...) {
		args = append(args, "--build-arg", kv)
	}
	return args
}

// proxyBuildArgs are Docker's predefined proxy build arguments, pointing at the tunnel.
func proxyBuildArgs() []string {
	proxyURL := "http://" + guestPort
	return []string{"HTTP_PROXY=" + proxyURL, "HTTPS_PROXY=" + proxyURL, "http_proxy=" + proxyURL, "https_proxy=" + proxyURL,
		"NO_PROXY=" + guestNoProxy, "no_proxy=" + guestNoProxy}
}

// buildCommand is the admin's command that builds spec from the context on its stdin: offline with no network and
// none of buildArgs.
func buildCommand(spec BuildSpec) string {
	argv := []string{"/usr/bin/sudo", "-n", "/usr/bin/docker", "build", "-t", spec.Tag}
	if spec.Dockerfile != "" {
		argv = append(argv, "-f", spec.Dockerfile)
	}
	net := buildArgs()
	if spec.Offline {
		net = []string{"--network", "none"}
	}
	argv = slices.Concat(argv, net, spec.Args, []string{"-"})
	return remoteCommand(argv...)
}

// Build builds spec in the guest's Docker, its output on the owner's terminal, saves the image into the host's
// image cache and returns it, untagged there: the caller checks it, then tags it.
func (b *BuildVM) Build(ctx context.Context, spec BuildSpec) (registry.Image, error) {
	s := b.s
	if !spec.Offline && !b.online {
		return registry.Image{}, fmt.Errorf("building %s needs the build VM's network, which it does not have", spec.Tag)
	}
	if err := b.load(ctx, spec.Loads); err != nil {
		return registry.Image{}, err
	}
	pr, pw := io.Pipe()
	go func() { _ = pw.CloseWithError(spec.Context(pw)) }()
	err := s.g.ssh(ctx, s.p.admin, buildCommand(spec), cmdIO{stdin: pr})
	_ = pr.Close()
	if err != nil {
		return registry.Image{}, b.lost(fmt.Errorf("building %s in the build VM: %w", spec.Tag, err))
	}
	im, err := b.save(ctx, spec.Tag)
	if err == nil {
		b.loaded = append(b.loaded, loadedKey(im.ID(), spec.Tag)) // an extension's base built here needs no load
	}
	return im, err
}

// load loads into the guest's Docker each of loads it does not hold under that tag yet.
func (b *BuildVM) load(ctx context.Context, loads []registry.Tagged) error {
	var load []registry.Tagged
	for _, t := range loads {
		if k := loadedKey(t.Image.ID(), t.Tag); !slices.Contains(b.loaded, k) {
			sys.Info("loading %s into the build VM's Docker", t.Tag)
			load = append(load, t)
			b.loaded = append(b.loaded, k)
		}
	}
	if len(load) == 0 {
		return nil
	}
	if err := streamArchive(ctx, b.s.g, b.s.p.admin, b.store, load); err != nil {
		b.loaded = slices.DeleteFunc(b.loaded, func(k string) bool {
			return slices.ContainsFunc(load, func(t registry.Tagged) bool { return k == loadedKey(t.Image.ID(), t.Tag) })
		})
		return err
	}
	return nil
}

// RunSpec is a throwaway container a build VM runs: Image, loaded from the host's cache under its tag unless the
// guest holds it there (built there, or loaded before), with its entrypoint cleared, hardened as a session is (D-411),
// running Command with HOME=/tmp. Online runs it on the guest's network with a build's proxy and registry settings
// (buildArgs' values); else with none.
type RunSpec struct {
	Image   registry.Tagged
	Command []string
	Online  bool
	Stdin   io.Reader
	Stdout  io.Writer
}

// runCommand is the admin's `docker run` of spec.
func runCommand(spec RunSpec) string {
	argv := []string{"/usr/bin/sudo", "-n", "/usr/bin/docker", "run", "--rm", "-i", "--entrypoint", ""}
	argv = append(argv, dockerdriver.HardenArgs()...)
	if spec.Online {
		argv = append(argv, "--network", "host")
		for _, kv := range append(proxyBuildArgs(), driver.RegistryEnv(&driver.RunOptions{Net: proxy.NetDev}, goproxyURL)...) {
			argv = append(argv, "-e", kv)
		}
	} else {
		argv = append(argv, "--network", "none")
	}
	argv = append(append(argv, "-e", "HOME=/tmp", spec.Image.Tag), spec.Command...)
	return remoteCommand(argv...)
}

// Run runs spec in the guest's Docker, its stderr on the owner's terminal.
func (b *BuildVM) Run(ctx context.Context, spec RunSpec) error {
	if spec.Online && !b.online {
		return fmt.Errorf("running %s needs the build VM's network, which it does not have", spec.Image.Tag)
	}
	if err := b.load(ctx, []registry.Tagged{spec.Image}); err != nil {
		return err
	}
	if err := b.s.g.ssh(ctx, b.s.p.admin, runCommand(spec), cmdIO{stdin: spec.Stdin, stdout: spec.Stdout}); err != nil {
		return b.lost(fmt.Errorf("running %s in the build VM: %w", spec.Image.Tag, err))
	}
	return nil
}

// loadedKey names an image the build VM's Docker holds under a tag: a build takes an image by its tag, so one loaded
// under another tag is not there for it.
func loadedKey(id, tag string) string { return id + " " + tag }

// save streams `docker save` of tag from the guest into the host's image cache.
func (b *BuildVM) save(ctx context.Context, tag string) (registry.Image, error) {
	pr, pw := io.Pipe()
	type imported struct {
		ims []registry.Image
		err error
	}
	done := make(chan imported, 1)
	go func() {
		ims, err := b.store.Import(pr)
		_ = pr.CloseWithError(err)
		done <- imported{ims, err}
	}()
	serr := b.s.g.ssh(ctx, b.s.p.admin, remoteCommand("/usr/bin/sudo", "-n", "/usr/bin/docker", "save", tag), cmdIO{stdout: pw})
	_ = pw.CloseWithError(serr)
	r := <-done
	switch {
	case serr != nil:
		return registry.Image{}, b.lost(fmt.Errorf("docker save of %s in the build VM: %w", tag, serr))
	case r.err != nil:
		return registry.Image{}, fmt.Errorf("the image %s from the build VM: %w", tag, r.err)
	case len(r.ims) != 1:
		return registry.Image{}, fmt.Errorf("docker save of %s wrote %d images", tag, len(r.ims))
	}
	return r.ims[0], nil
}

// lost is err, or why the build VM stopped under it when emu stopped it: its floor, its egress confinement.
func (b *BuildVM) lost(err error) error {
	switch {
	case b.s.egressLost.Load():
		return sys.Errorf("the build VM lost its egress confinement (see above), so emu stopped it")
	case b.s.breached.Load():
		return sys.Errorf("vm_dir's volume went below its free-space floor during the build, so emu stopped the build VM")
	}
	return err
}

// Close stops and deletes the build VM, its slot and its hosts released.
func (b *BuildVM) Close() {
	b.s.teardown(context.WithoutCancel(b.s.ctx), false)
	b.s.close()
}
