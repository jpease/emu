package vm

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/sys"
)

// emu build on macOS (D-512). Every image goes into the host's image cache, where the Linux goldens and the proxy VM
// load it from: a published image image.pin pins for this binary's sources is pulled by digest and tagged there; any
// other (--local, a development checkout's changed sources, an image extension) is built in one build VM for the
// whole run, then checked and tagged. The host runs no Docker.

// ImageBuild is what one emu build makes.
type ImageBuild struct {
	// Base makes the base and helper images: pulled when published for this binary's sources unless Local, else
	// built; with Refresh only a base not from these sources and a helper whose tag is missing.
	Base, Refresh, Local bool
	// Extensions picks the image extensions to build, given the cache's images and whether this run gives the base
	// tag another image (its extensions go stale then).
	Extensions func(im imageext.Images, baseChanges bool) ([]string, error)
	// Each builds each of names in turn with build, reporting a failure without stopping the others.
	Each func(names []string, build func(imageext.Name) error) error
	// WarnRestart warns the owner about the live VMs before a run that builds helper images (which restarts the
	// instance's proxy VM) starts its build VM, so the build VM is not among them.
	WarnRestart func()
}

// buildJob is one image the build VM builds, and what follows: check and tag it.
type buildJob struct {
	hosts []proxy.Host // an extension's build-only hosts
	spec  BuildSpec
	ext   *imageext.Extension  // an extension's job takes the base its labels and build arguments name in run
	froms []imageext.FromImage // the images its Dockerfile pulls, which run pulls on the host and loads
	done  func(registry.Image) error
}

// imageBuilder is a build VM as imageBuilds drives it.
type imageBuilder interface {
	Build(ctx context.Context, spec BuildSpec) (registry.Image, error)
	Run(ctx context.Context, spec RunSpec) error
	Online(ctx context.Context, hosts []proxy.Host) error
	Allow(ctx context.Context, hosts []proxy.Host) error
	Close()
}

// imageBuilds is one emu build's plan: the helper jobs, which need no network, then the base's and the extensions',
// which do.
type imageBuilds struct {
	c       *config.Config
	st      registry.Store
	offline []buildJob // the helper images
	jobs    []buildJob // the base image
	exts    map[imageext.Name]buildJob
	plans   map[imageext.Name]error // an extension's planning failure, reported as its build's
	vm      imageBuilder
	online  bool
	hosts   []proxy.Host // the online build VM's slot hosts
	// start boots a build VM with no network, pull pulls an image into st, stopProxy stops the instance's proxy VM
	// (reporting whether it ran); tests replace them.
	start     func(ctx context.Context) (imageBuilder, error)
	pull      func(ctx context.Context, ref registry.Ref) (registry.Image, error)
	stopProxy func() (bool, error)
	// golden makes the Linux golden with the session image built from clis (a match's, before it is written).
	golden func(ctx context.Context, clis *clipin.Active) error
}

func newImageBuilds(c *config.Config) *imageBuilds {
	ib := &imageBuilds{c: c, st: imageStore(c), exts: map[imageext.Name]buildJob{}, plans: map[imageext.Name]error{}}
	ib.start = func(ctx context.Context) (imageBuilder, error) { return NewLinux(c).StartBuildVM(ctx) }
	ib.pull = func(ctx context.Context, ref registry.Ref) (registry.Image, error) { return pullRef(ctx, ib.st, ref) }
	ib.stopProxy = func() (bool, error) { return StopProxyVM(c, false) }
	ib.golden = func(_ context.Context, clis *clipin.Active) error { return GoldenLinuxCommand{}.make(c, clis) }
	return ib
}

// BuildImages runs b on the macOS host.
func BuildImages(ctx context.Context, c *config.Config, b ImageBuild) error {
	return newImageBuilds(c).build(ctx, b)
}

// BuildApt builds the apt extension n on the macOS host as emu build n does, for a run that lacks it. When the base has
// to be made anew, the golden's other extensions are rebuilt with it (linuxExtensions).
func BuildApt(ctx context.Context, c *config.Config, n imageext.Name) error {
	return newImageBuilds(c).buildApt(ctx, n)
}

func (ib *imageBuilds) buildApt(ctx context.Context, n imageext.Name) error {
	exts := []imageext.Name{n}
	return ib.build(ctx, ImageBuild{Base: true, Refresh: true,
		Extensions: func(_ imageext.Images, baseChanges bool) ([]string, error) {
			if baseChanges {
				var err error
				if exts, err = linuxExtensions(ib.c, n); err != nil {
					return nil, err
				}
			}
			return extensionNames(exts), nil
		},
		Each: func([]string, func(imageext.Name) error) error { return ib.rebuildExtensions(ctx, exts) }})
}

// extensionNames are exts as strings.
func extensionNames(exts []imageext.Name) []string {
	names := make([]string, len(exts))
	for i, n := range exts {
		names[i] = string(n)
	}
	return names
}

// build makes b's images (makeImages). When an apt extension is among them it makes the Linux golden with them too, so
// one command brings a repo's packages to its sessions (D-740); else it names the command that does.
func (ib *imageBuilds) build(ctx context.Context, b ImageBuild) error {
	names, changed, err := ib.makeImages(ctx, b)
	if err != nil || !slices.ContainsFunc(names, func(s string) bool { return imageext.Name(s).IsApt() }) {
		if changed {
			sys.Say(os.Stdout, sys.NoteLine, "the Linux golden holds the images it was made with until it is made again\n%s", sys.TryLine("emu vm golden linux"))
		}
		return err
	}
	if err := ib.golden(ctx, nil); err != nil {
		return err
	}
	return ib.pruneApt()
}

// pruneApt untags the images of apt lists no repo has any more.
func (ib *imageBuilds) pruneApt() error {
	tags, err := ib.st.LocalTags()
	if err != nil {
		return err
	}
	defined, err := policy.DefinedExtensions(ib.c)
	if err != nil {
		return err
	}
	for _, tag := range imageext.StaleApt(tags, defined) {
		if err := ib.st.Untag(tag); err != nil {
			return err
		}
	}
	return nil
}

// makeImages makes b's images (D-512), stops the build VM and returns the extensions b picked and whether the cache got
// a new image or may have. The helper images go first, in the build VM before it has any network: the proxy VM runs
// them, so a checkout whose helpers no pin names and emu build has not made yet has no proxy VM to build anything
// through. Their Dockerfiles take only the pinned Go image, which the host pulls into its cache itself, and the
// standard library. Once they are tagged, a proxy VM that runs is stopped, so it boots with them when the build VM
// goes online for the base and the extensions. A run that does not make the base (emu build NAME) still makes a
// helper whose tag the cache lacks, which its proxy VM needs.
func (ib *imageBuilds) makeImages(ctx context.Context, b ImageBuild) (names []string, changed bool, err error) {
	defer ib.close()
	names, baseChanges, err := ib.plan(ctx, b)
	if err != nil {
		return nil, false, err
	}
	if len(ib.offline) > 0 && b.WarnRestart != nil {
		b.WarnRestart()
	}
	if err := ib.runHelpers(ctx); err != nil {
		return nil, false, err
	}
	for _, j := range ib.jobs {
		if err := ib.run(ctx, j); err != nil {
			return nil, false, err
		}
	}
	err = b.Each(names, func(n imageext.Name) error {
		if err := ib.plans[n]; err != nil {
			return err
		}
		return ib.run(ctx, ib.exts[n])
	})
	return names, baseChanges || len(ib.offline)+len(ib.jobs) > 0 || len(names) > 0, err
}

// plan plans b's jobs: the helpers, the base, then the extensions b.Extensions picks, which it returns, with whether
// the run gives the base tag another image.
func (ib *imageBuilds) plan(ctx context.Context, b ImageBuild) ([]string, bool, error) {
	if err := ib.planHelpers(ctx, b.Refresh || !b.Base, b.Local); err != nil {
		return nil, false, err
	}
	baseChanges := false
	if b.Base {
		var err error
		if baseChanges, err = ib.planBase(ctx, b.Refresh, b.Local); err != nil {
			return nil, false, err
		}
	}
	names, err := b.Extensions(imageext.StoreImages(ib.st), baseChanges)
	if err != nil {
		return nil, false, err
	}
	for _, s := range names {
		if n, err := imageext.ParseName(s); err == nil {
			ib.planExtension(n)
		}
	}
	return names, baseChanges, nil
}

// runHelpers builds the helper jobs offline, then stops a running proxy VM so it boots with them.
func (ib *imageBuilds) runHelpers(ctx context.Context) error {
	for _, j := range ib.offline {
		if err := ib.run(ctx, j); err != nil {
			return err
		}
	}
	if len(ib.offline) == 0 {
		return nil
	}
	ran, err := ib.stopProxy()
	if ran {
		sys.Say(os.Stdout, sys.StepLine, "stopped the proxy VM: it boots with the new helper images")
	}
	return err
}

// planBase pulls the published base into the cache and tags it c.Image, or plans its build: with local, or when none
// is published for this binary's image/ sources. With refresh a base already from these sources stays. It reports
// whether c.Image gets another image.
func (ib *imageBuilds) planBase(ctx context.Context, refresh, local bool) (bool, error) {
	c := ib.c
	assets, a, err := dockerdriver.EffectiveImageAssets(c.HostStateDir)
	if err != nil {
		return false, err
	}
	if have, err := ib.st.Local(c.Image); refresh && err == nil && have.Labels[dockerdriver.LabelAssets] == assets {
		sys.Say(os.Stdout, sys.StepLine, "%s is up to date", c.Image)
		return false, nil
	}
	switch {
	case local:
	case a.Overridden():
		sys.Say(os.Stdout, sys.StepLine, "building %s in a build VM: no published image has your agent CLI override (%s)", c.Image, a.Summary())
	default:
		p, pinned, err := dockerdriver.PinnedSessionImage(os.Getenv(dockerdriver.RegistryEnv))
		if err != nil {
			return false, err
		}
		if pinned {
			sys.Say(os.Stdout, sys.StepLine, "pulling %s for %s", p.Ref(), c.Image)
			im, err := pullPublished(ctx, ib.st, p)
			if err != nil {
				return false, err
			}
			return true, ib.tag(c.Image, im)
		}
		sys.Say(os.Stdout, sys.StepLine, "building %s in a build VM: no published image for assets %s", c.Image, assets)
	}
	j, err := ib.baseJob(a, assets, func(im registry.Image) error { return ib.tag(c.Image, im) })
	if err != nil {
		return false, err
	}
	ib.jobs = append(ib.jobs, j)
	return true, nil
}

// baseJob is the build of the base c.Image from a's image/ tree, labelled with its asset digest assets: refused unless
// the built image carries that label, else handed to commit, which tags it.
func (ib *imageBuilds) baseJob(a clipin.Active, assets string, commit func(registry.Image) error) (buildJob, error) {
	c := ib.c
	src, err := a.ImageFS()
	if err != nil {
		return buildJob{}, err
	}
	df, err := fs.ReadFile(src, "Dockerfile")
	if err != nil {
		return buildJob{}, err
	}
	froms, err := imageext.FromImages(string(df), nil, "")
	if err != nil {
		return buildJob{}, fmt.Errorf("image/Dockerfile: %w", err)
	}
	args := slices.Concat([]string{"--label", "emu=1", "--label", dockerdriver.LabelAssets + "=" + assets}, instance.Labels())
	return buildJob{
		spec:  BuildSpec{Tag: c.Image, Args: args, Context: func(w io.Writer) error { return tarFS(w, src) }},
		froms: froms,
		done: func(im registry.Image) error {
			if have := im.Labels[dockerdriver.LabelAssets]; have != assets {
				return sys.Errorf("not tagged: the build VM's %s has emu.assets %q, emu has %q", c.Image, have, assets)
			}
			return commit(im)
		},
	}, nil
}

// planHelpers does planBase's work for each helper image, tagged by the digest of its sources (with refresh, one
// whose tag the cache holds stays), and untags the helper images of other sources.
func (ib *imageBuilds) planHelpers(ctx context.Context, refresh, local bool) error {
	tags, err := ib.st.LocalTags()
	if err != nil {
		return err
	}
	for _, h := range dockerdriver.HelperImages {
		ref, err := h.Ref(shipped.Assets)
		if err != nil {
			return err
		}
		for _, old := range h.Stale(tags, ref) {
			if err := ib.st.Untag(old); err != nil {
				return err
			}
			sys.Say(os.Stdout, sys.StepLine, "removed stale %s image %s", h.What(), old)
		}
		if _, err := ib.st.Local(ref); refresh && err == nil {
			continue
		}
		if err := ib.planHelper(ctx, h, ref, local); err != nil {
			return err
		}
	}
	return nil
}

// planHelper pulls h's published image into the cache and tags it ref, or plans its build.
func (ib *imageBuilds) planHelper(ctx context.Context, h *dockerdriver.HelperImage, ref string, local bool) error {
	if !local {
		p, pinned, err := h.Pinned(os.Getenv(dockerdriver.RegistryEnv))
		if err != nil {
			return err
		}
		if pinned {
			sys.Say(os.Stdout, sys.StepLine, "pulling %s for %s", p.Ref(), ref)
			im, err := pullPublished(ctx, ib.st, p)
			if err != nil {
				return err
			}
			return ib.tag(ref, im)
		}
		sys.Say(os.Stdout, sys.StepLine, "building %[2]s in a build VM: no published %[1]s image", h.What(), ref)
	}
	dockerfile, src, err := h.Source(shipped.Assets)
	if err != nil {
		return err
	}
	df, err := fs.ReadFile(shipped.Assets, dockerfile)
	if err != nil {
		return err
	}
	froms, err := imageext.FromImages(string(df), nil, "")
	if err != nil {
		return fmt.Errorf("%s: %w", dockerfile, err)
	}
	ib.offline = append(ib.offline, buildJob{
		spec: BuildSpec{Tag: ref, Dockerfile: dockerfile, Args: slices.Concat([]string{"--label", "emu=1"}, instance.Labels()),
			Offline: true, Context: func(w io.Writer) error { _, err := w.Write(src.Bytes()); return err }},
		froms: froms,
		done: func(im registry.Image) error {
			if err := checkHelper(ref, im); err != nil {
				return err
			}
			return ib.tag(ref, im)
		},
	})
	return nil
}

// checkHelper refuses a helper image the build VM made unless it is what its build asked for: an entrypoint (the
// helper's binary) and the labels emu=1 and this instance's name, which emu's prunes and the reaper go by.
func checkHelper(ref string, im registry.Image) error {
	switch {
	case len(im.Entrypoint) == 0:
		return sys.Errorf("the build VM's %s has no ENTRYPOINT; not tagged", ref)
	case im.Labels["emu"] != "1":
		return sys.Errorf("the build VM's %s is not labelled emu=1; not tagged", ref)
	case im.Labels[instance.NameLabel] != instance.Name():
		return sys.Errorf("the build VM's %s is labelled %s=%q, not this instance's %q; not tagged", ref, instance.NameLabel,
			im.Labels[instance.NameLabel], instance.Name())
	}
	return nil
}

// takeFroms pulls each of froms into the cache on the host and has spec load it and take it by a local tag: a build
// argument for a reference that is one ARG, else a named build context for the reference as written. It fails when
// one is not pinned by digest or cannot be pulled.
func (ib *imageBuilds) takeFroms(ctx context.Context, spec *BuildSpec, froms []imageext.FromImage) error {
	for _, f := range froms {
		ref, err := registry.ParseRef(f.Ref)
		if err != nil {
			return sys.Errorf("cannot build %s: image %s is not pinned by digest\n"+
				"  write IMAGE@sha256:<digest> in FROM, --from, an ARG default or a pin", spec.Tag, f.Ref)
		}
		im, err := ib.pull(ctx, ref)
		if err != nil {
			return fmt.Errorf("%s pulls %s, which could not be pulled (check the network): %w", spec.Tag, f.Ref, err)
		}
		tag := "emu-build/from:" + strings.TrimPrefix(ref.Digest, "sha256:")[:20]
		spec.Loads = append(spec.Loads, registry.Tagged{Image: im, Tag: tag})
		if f.Arg != "" {
			spec.Args = append(spec.Args, "--build-arg", f.Arg+"="+tag)
		} else {
			spec.Args = append(spec.Args, "--build-context", f.Ref+"=docker-image://"+tag)
		}
	}
	return nil
}

// planExtension plans n's build on the cache's base image, c.Image, or records why it cannot be built.
func (ib *imageBuilds) planExtension(n imageext.Name) {
	c := ib.c
	e, err := policy.LoadExtension(c, n)
	if err != nil {
		ib.plans[n] = err
		return
	}
	args := map[string]string{imageext.BaseArg: c.Image}
	for _, p := range e.Pins {
		args[p.Name] = p.Value
	}
	froms, err := imageext.FromImages(e.Dockerfile, args, c.Image)
	if err != nil {
		ib.plans[n] = fmt.Errorf("%s: %w", imageext.DockerfileName, err)
		return
	}
	files := func(w io.Writer) error { return tarFS(w, os.DirFS(e.Dir)) }
	var hosts []proxy.Host
	if e.Dir == "" {
		files = func(w io.Writer) error { return tarDockerfile(w, e.Dockerfile) }
	} else if hosts, err = extensionHosts(e.Dir); err != nil {
		ib.plans[n] = err
		return
	}
	ib.exts[n] = buildJob{
		hosts: hosts,
		spec:  BuildSpec{Tag: n.Tag(), Context: files},
		ext:   &e,
		froms: froms,
		done: func(im registry.Image) error {
			if err := imageext.StoreImages(ib.st).CheckBuilt(context.Background(), e, c.Image, im); err != nil {
				return err
			}
			if err := ib.tag(n.Tag(), im); err != nil {
				return err
			}
			sys.Say(os.Stdout, sys.StepLine, "built %s on %s (%d pins)", n.Tag(), c.Image, len(e.Pins))
			return nil
		},
	}
}

// run builds j in the build VM, starting it for the run's first build, and checks and tags the image. An extension's
// job holds the extension's build lock throughout, so two emu builds of it never race to tag it, and takes the
// cache's base image: its ID in the labels, the image loaded into the build VM's Docker first.
func (ib *imageBuilds) run(ctx context.Context, j buildJob) error {
	if e := j.ext; e != nil {
		release, err := imageext.LockBuild(imageext.LockDir(ib.c.TmpDir), e.Name)
		if err != nil {
			return err
		}
		defer release()
		base, err := ib.st.Local(ib.c.Image)
		if errors.Is(err, fs.ErrNotExist) {
			return sys.Refuse(fmt.Sprintf("base image %s not found", ib.c.Image), "emu build base")
		}
		if err != nil {
			return err
		}
		j.spec.Args = e.LabelArgs(ib.c.Image, base.ID())
		j.spec.Loads = []registry.Tagged{{Image: base, Tag: ib.c.Image}}
		if len(j.hosts) > 0 {
			sys.Say(os.Stdout, sys.StepLine, "the build of %s may also reach: %s", e.Name, joinHosts(j.hosts))
		}
	}
	if err := ib.takeFroms(ctx, &j.spec, j.froms); err != nil {
		return err
	}
	if err := ib.ready(ctx, !j.spec.Offline, j.hosts); err != nil {
		return err
	}
	im, err := ib.vm.Build(ctx, j.spec)
	if err != nil {
		return err
	}
	return j.done(im)
}

// ready starts the build VM unless it runs, and when online gives it its network with buildHosts' hosts, extra among them,
// the hosts of the build about to run: an earlier build's are dropped.
func (ib *imageBuilds) ready(ctx context.Context, online bool, extra []proxy.Host) error {
	if ib.vm == nil {
		vm, err := ib.start(ctx)
		if err != nil {
			return err
		}
		ib.vm = vm
	}
	if !online {
		return nil
	}
	hosts, err := buildHosts(extra)
	if err != nil {
		return err
	}
	switch {
	case !ib.online:
		err = ib.vm.Online(ctx, hosts)
	case !slices.Equal(hosts, ib.hosts):
		err = ib.vm.Allow(ctx, hosts)
	}
	if err != nil {
		return err
	}
	ib.online, ib.hosts = true, hosts
	return nil
}

// extensionHosts reads the build-only hosts of the extension defined in dir (imageext.BuildHostsName), none when it
// has no such file. A registry host is refused: emu's registry proxy serves it read-only (D-117).
func extensionHosts(dir string) ([]proxy.Host, error) {
	path := filepath.Join(dir, imageext.BuildHostsName)
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hosts, err := proxy.ParseHosts(path, string(text))
	if err != nil {
		return nil, err
	}
	for _, h := range hosts {
		if proxy.RegistryHost(h) {
			return nil, fmt.Errorf("%s: %w", path, proxy.RegistryHostError(h))
		}
	}
	return hosts, nil
}

// joinHosts is hosts as one comma-separated list.
func joinHosts(hosts []proxy.Host) string {
	names := make([]string, len(hosts))
	for i, h := range hosts {
		names[i] = string(h)
	}
	return strings.Join(names, ", ")
}

// debianArchive are the Debian archive's hosts, which every build VM gets for apt-get (D-512) and no session does.
var debianArchive = []string{"deb.debian.org", "security.debian.org"}

// gitHubDownloads are the hosts a Dockerfile's release downloads and clones come from. The build VM gets them (D-713):
// a Dockerfile names github.com itself, and the VM runs the owner's Dockerfiles with no credential and no agent. No
// session gets them.
var gitHubDownloads = []string{goproxy.GitHubHost, goproxy.GitHubArchiveHost, goproxy.GitHubRawHost, goproxy.GitHubObjectsHost,
	goproxy.GitHubReleaseAssetsHost}

// hexDownloads are the hosts mix installs Hex, rebar3 and packages from in a Dockerfile that does not take HEX_MIRROR, as
// image/Dockerfile does not (D-714). Neither takes uploads.
var hexDownloads = []string{goproxy.HexBuildsHost, goproxy.HexHost}

// buildHosts are a build VM's slot hosts, added to the dev profile's lists: the Debian archive's, GitHub's and Hex's
// downloads and extra, the running build's own. A build pulls no image in the guest (takeFroms), so it needs no
// registry's.
func buildHosts(extra []proxy.Host) ([]proxy.Host, error) {
	var hosts []proxy.Host
	for _, n := range slices.Concat(debianArchive, gitHubDownloads, hexDownloads) {
		h, err := proxy.ParseHost(n)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, h)
	}
	return append(hosts, extra...), nil
}

// tag tags im ref in the cache.
func (ib *imageBuilds) tag(ref string, im registry.Image) error { return ib.st.Tag(ref, im) }

func (ib *imageBuilds) close() {
	if ib.vm != nil {
		ib.vm.Close()
	}
}

// tarDockerfile writes a build context that holds text as its Dockerfile alone.
func tarDockerfile(w io.Writer, text string) error {
	tw := tar.NewWriter(w)
	if err := tw.WriteHeader(&tar.Header{Name: imageext.DockerfileName, Mode: 0o644, Size: int64(len(text))}); err != nil {
		return err
	}
	if _, err := io.WriteString(tw, text); err != nil {
		return err
	}
	return tw.Close()
}

// tarFS writes fsys's regular files and directories as a tar stream: a build context.
func tarFS(w io.Writer, fsys fs.FS) error {
	tw := tar.NewWriter(w)
	if err := tw.AddFS(fsys); err != nil {
		return err
	}
	return tw.Close()
}
