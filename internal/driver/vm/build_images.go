package vm

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/instance"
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
}

// buildJob is one image the build VM builds, and what follows: check and tag it.
type buildJob struct {
	spec       BuildSpec
	ext        *imageext.Extension // an extension's job takes the base its labels and build arguments name in run
	registries []string
	done       func(registry.Image) error
}

// imageBuilder is a build VM as imageBuilds drives it.
type imageBuilder interface {
	Build(ctx context.Context, spec BuildSpec) (registry.Image, error)
	Online(ctx context.Context, hosts []proxy.Host) error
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
	// start boots a build VM with no network, pull pulls an image into st, stopProxy stops the instance's proxy VM
	// (reporting whether it ran); tests replace them.
	start     func(ctx context.Context) (imageBuilder, error)
	pull      func(ctx context.Context, ref registry.Ref) (registry.Image, error)
	stopProxy func() (bool, error)
}

func newImageBuilds(c *config.Config) *imageBuilds {
	ib := &imageBuilds{c: c, st: imageStore(c), exts: map[imageext.Name]buildJob{}, plans: map[imageext.Name]error{}}
	ib.start = func(ctx context.Context) (imageBuilder, error) { return NewLinux(c).StartBuildVM(ctx) }
	ib.pull = func(ctx context.Context, ref registry.Ref) (registry.Image, error) { return pullRef(ctx, ib.st, ref) }
	ib.stopProxy = func() (bool, error) { return StopProxyVM(c, false) }
	return ib
}

// BuildImages runs b on the macOS host.
func BuildImages(ctx context.Context, c *config.Config, b ImageBuild) error {
	return newImageBuilds(c).build(ctx, b)
}

// build runs b (D-512). The helper images go first, in the build VM before it has any network: the proxy VM runs
// them, so a checkout whose helpers no pin names and emu build has not made yet has no proxy VM to build anything
// through. Their Dockerfiles take only the pinned Go image, which the host pulls into its cache itself, and the
// standard library. Once they are tagged, a proxy VM that runs is stopped, so it boots with them when the build VM
// goes online for the base and the extensions. A run that does not make the base (emu build NAME) still makes a
// helper whose tag the cache lacks, which its proxy VM needs.
func (ib *imageBuilds) build(ctx context.Context, b ImageBuild) error {
	defer ib.close()
	names, baseChanges, err := ib.plan(ctx, b)
	if err != nil {
		return err
	}
	if err := ib.runHelpers(ctx); err != nil {
		return err
	}
	for _, j := range ib.jobs {
		if err := ib.run(ctx, j); err != nil {
			return err
		}
	}
	err = b.Each(names, func(n imageext.Name) error {
		if err := ib.plans[n]; err != nil {
			return err
		}
		return ib.run(ctx, ib.exts[n])
	})
	if baseChanges || len(ib.offline)+len(ib.jobs) > 0 || len(names) > 0 {
		fmt.Println("the Linux golden holds the images it was made with until: emu vm golden linux")
	}
	return err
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
		fmt.Println("stopped the proxy VM: it boots with the new helper images")
	}
	return err
}

// planBase pulls the published base into the cache and tags it c.Image, or plans its build: with local, or when none
// is published for this binary's image/ sources. With refresh a base already from these sources stays. It reports
// whether c.Image gets another image.
func (ib *imageBuilds) planBase(ctx context.Context, refresh, local bool) (bool, error) {
	c := ib.c
	assets, err := dockerdriver.ImageAssets()
	if err != nil {
		return false, err
	}
	if have, err := ib.st.Local(c.Image); refresh && err == nil && have.Labels[dockerdriver.LabelAssets] == assets {
		fmt.Printf("%s is up to date\n", c.Image)
		return false, nil
	}
	if !local {
		p, pinned, err := dockerdriver.PinnedSessionImage(os.Getenv(dockerdriver.RegistryEnv))
		if err != nil {
			return false, err
		}
		if pinned {
			fmt.Printf("pulling %s for %s\n", p.Ref(), c.Image)
			im, err := pullPublished(ctx, ib.st, p)
			if err != nil {
				return false, err
			}
			return true, ib.tag(c.Image, im)
		}
		fmt.Printf("no published image for this binary's image/ assets (%s); building %s in a build VM\n", assets, c.Image)
	}
	src, err := fs.Sub(shipped.Assets, "image")
	if err != nil {
		return false, err
	}
	df, err := fs.ReadFile(src, "Dockerfile")
	if err != nil {
		return false, err
	}
	regs, err := imageext.FromRegistries(string(df), nil, "")
	if err != nil {
		return false, fmt.Errorf("image/Dockerfile: %w", err)
	}
	args := slices.Concat([]string{"--label", "emu=1", "--label", dockerdriver.LabelAssets + "=" + assets}, instance.Labels())
	ib.jobs = append(ib.jobs, buildJob{
		spec:       BuildSpec{Tag: c.Image, Args: args, Context: func(w io.Writer) error { return tarFS(w, src) }},
		registries: regs,
		done: func(im registry.Image) error {
			if have := im.Labels[dockerdriver.LabelAssets]; have != assets {
				return sys.Errorf("the build VM's %s carries emu.assets %q, not this binary's %q: not tagged", c.Image, have, assets)
			}
			return ib.tag(c.Image, im)
		},
	})
	return true, nil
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
			fmt.Printf("removed stale %s image %s\n", h.What(), old)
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
			fmt.Printf("pulling %s for %s\n", p.Ref(), ref)
			im, err := pullPublished(ctx, ib.st, p)
			if err != nil {
				return err
			}
			return ib.tag(ref, im)
		}
		fmt.Printf("no published %s image for this binary's sources; building %s in a build VM\n", h.What(), ref)
	}
	dockerfile, src, err := h.Source(shipped.Assets)
	if err != nil {
		return err
	}
	goImage, err := ib.goImage(ctx, dockerfile)
	if err != nil {
		return err
	}
	args := slices.Concat([]string{"--label", "emu=1"}, instance.Labels(), []string{"--build-arg", helperGoArg + "=" + goImage.Tag})
	ib.offline = append(ib.offline, buildJob{
		spec: BuildSpec{Tag: ref, Dockerfile: dockerfile, Args: args, Base: &goImage, Offline: true,
			Context: func(w io.Writer) error { _, err := w.Write(src.Bytes()); return err }},
		done: func(im registry.Image) error { return ib.tag(ref, im) },
	})
	return nil
}

// helperGoArg is the helper Dockerfiles' ARG naming the Go image they build with.
const helperGoArg = "GO_IMAGE"

// goImage pulls the Go image the helper Dockerfile at dockerfile pins (its helperGoArg default, by digest) into the
// cache, and returns it under the local tag an offline build takes it by.
func (ib *imageBuilds) goImage(ctx context.Context, dockerfile string) (registry.Tagged, error) {
	df, err := fs.ReadFile(shipped.Assets, dockerfile)
	if err != nil {
		return registry.Tagged{}, err
	}
	args, err := imageext.PreambleArgs(string(df))
	if err != nil {
		return registry.Tagged{}, fmt.Errorf("%s: %w", dockerfile, err)
	}
	ref, err := registry.ParseRef(args[helperGoArg])
	if err != nil {
		return registry.Tagged{}, fmt.Errorf("%s: %s: %w", dockerfile, helperGoArg, err)
	}
	im, err := ib.pull(ctx, ref)
	if err != nil {
		return registry.Tagged{}, sys.Refuse(fmt.Sprintf("the helper images build from %s, which could not be pulled (check the network): %v", ref, err),
			"emu build base")
	}
	return registry.Tagged{Image: im, Tag: "emu-build/go:" + strings.TrimPrefix(ref.Digest, "sha256:")[:12]}, nil
}

// planExtension plans n's build on the cache's base image, c.Image, or records why it cannot be built.
func (ib *imageBuilds) planExtension(n imageext.Name) {
	c := ib.c
	e, err := imageext.Load(c.ConfigDir, n, imageext.TemplatesDir(c.Root))
	if err != nil {
		ib.plans[n] = err
		return
	}
	df, err := os.ReadFile(filepath.Join(e.Dir, imageext.DockerfileName))
	if err != nil {
		ib.plans[n] = err
		return
	}
	args := map[string]string{imageext.BaseArg: c.Image}
	for _, p := range e.Pins {
		args[p.Name] = p.Value
	}
	regs, err := imageext.FromRegistries(string(df), args, c.Image)
	if err != nil {
		ib.plans[n] = fmt.Errorf("%s: %w", imageext.DockerfileName, err)
		return
	}
	ib.exts[n] = buildJob{
		spec:       BuildSpec{Tag: n.Tag(), Context: func(w io.Writer) error { return tarFS(w, os.DirFS(e.Dir)) }},
		ext:        &e,
		registries: regs,
		done: func(im registry.Image) error {
			if err := imageext.StoreImages(ib.st).CheckBuilt(context.Background(), e, c.Image, im); err != nil {
				return err
			}
			if err := ib.tag(n.Tag(), im); err != nil {
				return err
			}
			fmt.Printf("built %s on %s (%d pins)\n", n.Tag(), c.Image, len(e.Pins))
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
		j.spec.Base = &registry.Tagged{Image: base, Tag: ib.c.Image}
	}
	if ib.vm == nil {
		vm, err := ib.start(ctx)
		if err != nil {
			return err
		}
		ib.vm = vm
	}
	if !j.spec.Offline && !ib.online {
		hosts, err := ib.slotHosts()
		if err != nil {
			return err
		}
		if err := ib.vm.Online(ctx, hosts); err != nil {
			return err
		}
		ib.online = true
	}
	im, err := ib.vm.Build(ctx, j.spec)
	if err != nil {
		return err
	}
	return j.done(im)
}

// slotHosts are the hosts of every registry the run's builds pull from, for the build VM's slot.
func (ib *imageBuilds) slotHosts() ([]proxy.Host, error) {
	var regs []string
	for _, j := range slices.Concat(ib.jobs, slices.Collect(maps.Values(ib.exts))) {
		regs = append(regs, j.registries...)
	}
	return buildHosts(regs)
}

// debianArchive are the Debian archive's hosts, which every build VM gets for apt-get (D-512) and no session does.
var debianArchive = []string{"deb.debian.org", "security.debian.org"}

// buildHosts are a build VM's slot hosts: the Debian archive's, then those a pull from each of regs reaches: Docker
// Hub's API, token service and blob CDN, GitHub's registry and its blob host, and any other registry's own host only
// (a blob host it redirects to goes in allow_dev).
func buildHosts(regs []string) ([]proxy.Host, error) {
	names := slices.Clone(debianArchive)
	for _, r := range regs {
		switch r {
		case "docker.io":
			names = append(names, "registry-1.docker.io", "auth.docker.io", "production.cloudflare.docker.com")
		case "ghcr.io":
			names = append(names, "ghcr.io", "pkg-containers.githubusercontent.com")
		default:
			host, _, _ := strings.Cut(r, ":")
			names = append(names, host)
		}
	}
	slices.Sort(names)
	var hosts []proxy.Host
	for _, n := range slices.Compact(names) {
		h, err := proxy.ParseHost(n)
		if err != nil {
			return nil, fmt.Errorf("registry %s: %w", n, err)
		}
		hosts = append(hosts, h)
	}
	return hosts, nil
}

// tag tags im ref in the cache.
func (ib *imageBuilds) tag(ref string, im registry.Image) error { return ib.st.Tag(ref, im) }

func (ib *imageBuilds) close() {
	if ib.vm != nil {
		ib.vm.Close()
	}
}

// tarFS writes fsys's regular files and directories as a tar stream: a build context.
func tarFS(w io.Writer, fsys fs.FS) error {
	tw := tar.NewWriter(w)
	if err := tw.AddFS(fsys); err != nil {
		return err
	}
	return tw.Close()
}
