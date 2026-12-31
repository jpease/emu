package vm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/clipin/clipintest"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/sys"
)

// The Debian archive (D-512), GitHub's hosts (D-713) and Hex's (D-714) are a build VM's alone: every build slot has them, and no
// shipped list a session's slot or listener takes names them.
func TestBuildHostsAreBuildOnly(t *testing.T) {
	got, err := buildHosts(nil)
	if err != nil {
		t.Fatal(err)
	}
	only := slices.Concat(debianArchive, gitHubDownloads, hexDownloads)
	for _, h := range only {
		if !slices.Contains(got, proxy.Host(h)) {
			t.Errorf("a build slot lacks %s: %v", h, got)
		}
	}
	lists, err := fs.Glob(shipped.Assets, "proxy/allow-*.txt")
	if err != nil || len(lists) == 0 {
		t.Fatalf("no shipped allowlists: %v", err)
	}
	for _, l := range lists {
		b, err := fs.ReadFile(shipped.Assets, l)
		if err != nil {
			t.Fatal(err)
		}
		hosts, err := proxy.ParseHosts(l, string(b))
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range only {
			if slices.Contains(hosts, proxy.Host(h)) {
				t.Errorf("%s gives sessions %s", l, h)
			}
		}
	}
	o := driver.RunOptions{Net: proxy.NetDev}
	if hosts := o.RepoHosts(); slices.ContainsFunc(hosts, func(h proxy.Host) bool { return slices.Contains(only, string(h)) }) {
		t.Errorf("a session's own slot hosts include a build VM's: %v", hosts)
	}
}

// Two emu builds of one extension never race to tag it: while one holds its build lock, the other's build refuses
// before it starts a build VM.
func TestExtensionBuildTakesItsLock(t *testing.T) {
	c := &config.Config{TmpDir: t.TempDir(), HostStateDir: t.TempDir(), Image: "emu:latest"}
	release, err := imageext.LockBuild(imageext.LockDir(c.TmpDir), "web")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ib := &imageBuilds{c: c, st: imageStore(c)}
	err = ib.run(context.Background(), buildJob{ext: &imageext.Extension{Name: "web"}})
	if err == nil || !strings.Contains(err.Error(), "another emu build web is running") || ib.vm != nil {
		t.Errorf("a second build of web: %v (build VM %v)", err, ib.vm)
	}
}

// A checkout whose session image is not published and not built yet has no base for the golden: errNoBase, which
// makes emu vm golden linux make the build bundle only.
func TestSessionBaseUnbuilt(t *testing.T) {
	if _, pinned, err := dockerdriver.PinnedSessionImage(""); err != nil || pinned {
		t.Skipf("image.pin pins this binary's session image (%v): the base is pulled", err)
	}
	c := &config.Config{HostStateDir: t.TempDir(), Image: "emu:latest"}
	if _, err := sessionBase(context.Background(), c, imageStore(c), nil); !errors.Is(err, errNoBase) {
		t.Errorf("no cached base: %v", err)
	}
}

// fakeBuilder records what imageBuilds asks of a build VM, in order.
type fakeBuilder struct {
	events  *[]string
	assets  string // the emu.assets a built base carries
	t       *testing.T
	printed string // what a CLI's --version prints
}

func (f fakeBuilder) Build(_ context.Context, spec BuildSpec) (registry.Image, error) {
	*f.events = append(*f.events, fmt.Sprintf("build %s offline=%v", spec.Tag, spec.Offline))
	sum := sha256.Sum256([]byte(spec.Tag))
	assets := f.assets
	for _, a := range spec.Args {
		if v, ok := strings.CutPrefix(a, dockerdriver.LabelAssets+"="); ok && assets == "" {
			assets = v
		}
	}
	labels := map[string]string{dockerdriver.LabelAssets: assets, "emu": "1"}
	if n := instance.Name(); n != "" {
		labels[instance.NameLabel] = n
	}
	return registry.Image{Ref: registry.Ref{Digest: "sha256:" + hex.EncodeToString(sum[:])},
		Entrypoint: []string{"/" + spec.Tag}, Labels: labels}, nil
}

// Run records the container and answers it: the lock generator as npm would (clipintest.Answer), a CLI's --version
// with f.printed.
func (f fakeBuilder) Run(_ context.Context, spec RunSpec) error {
	*f.events = append(*f.events, fmt.Sprintf("run %s %s online=%v", spec.Image.Tag, spec.Command[0], spec.Online))
	if spec.Command[0] == "node" {
		req, err := io.ReadAll(spec.Stdin)
		if err != nil {
			return err
		}
		_, err = spec.Stdout.Write(clipintest.Answer(f.t, req))
		return err
	}
	_, err := io.WriteString(spec.Stdout, f.printed)
	return err
}

func (f fakeBuilder) Online(_ context.Context, hosts []proxy.Host) error {
	*f.events = append(*f.events, fmt.Sprintf("online %v", hosts))
	return nil
}

func (f fakeBuilder) Allow(_ context.Context, hosts []proxy.Host) error {
	*f.events = append(*f.events, fmt.Sprintf("allow %v", hosts))
	return nil
}

func (f fakeBuilder) Close() { *f.events = append(*f.events, "close") }

// emu build base in a checkout whose helpers are neither pinned nor built (D-512): the Go image comes into the host's
// cache first, the helpers build in the build VM with no network, the proxy VM is stopped so it boots with them, and
// only then does the build VM go online, through it, for the base. Every image a Dockerfile pulls is pulled on the
// host, never in the guest.
func TestBuildImagesBuildsHelpersOfflineFirst(t *testing.T) {
	assets, err := dockerdriver.ImageAssets()
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	c := &config.Config{TmpDir: t.TempDir(), HostStateDir: t.TempDir(), Image: "emu:latest"}
	ib := newImageBuilds(c)
	ib.start = func(context.Context) (imageBuilder, error) {
		events = append(events, "start")
		return fakeBuilder{events: &events, assets: assets}, nil
	}
	ib.pull = func(_ context.Context, ref registry.Ref) (registry.Image, error) {
		events = append(events, "pull "+ref.Host+"/"+ref.Name)
		return registry.Image{Ref: ref}, nil
	}
	ib.stopProxy = func() (bool, error) { events = append(events, "stop proxy"); return true, nil }
	err = ib.build(context.Background(), ImageBuild{Base: true, Local: true,
		Extensions: func(imageext.Images, bool) ([]string, error) { return nil, nil },
		Each:       func([]string, func(imageext.Name) error) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	var helpers []string
	for _, h := range dockerdriver.HelperImages {
		ref, err := h.Ref(shipped.Assets)
		if err != nil {
			t.Fatal(err)
		}
		helpers = append(helpers, "build "+ref+" offline=true")
	}
	want := slices.Concat([]string{"start"}, helpers, []string{"stop proxy", "online [" + strings.Join(slices.Concat(debianArchive, gitHubDownloads, hexDownloads), " ") + "]", "build emu:latest offline=false", "close"})
	var pulls, rest []string
	for _, e := range events {
		if p, ok := strings.CutPrefix(e, "pull "); ok {
			pulls = append(pulls, p)
		} else {
			rest = append(rest, e)
		}
	}
	if !slices.Equal(rest, want) || !strings.HasPrefix(events[0], "pull docker.io/library/golang") {
		t.Errorf("events:\n%s\nwant, around the pulls:\n%s", strings.Join(events, "\n"), strings.Join(want, "\n"))
	}
	for _, img := range []string{"docker.io/library/golang", "docker.io/library/elixir", "docker.io/library/node",
		"docker.io/library/rust", "ghcr.io/astral-sh/uv"} {
		if !slices.Contains(pulls, img) {
			t.Errorf("%s was not pulled on the host: %v", img, pulls)
		}
	}
	if tags, err := ib.st.LocalTags(); err != nil || len(tags) != len(helpers)+1 {
		t.Errorf("tagged %q (%v); want the base and %d helpers", tags, err, len(helpers))
	}
}

// A build whose Dockerfile pulls an image by tag alone is refused before anything is pulled: emu takes every image by
// digest. A pinned one is pulled on the host and taken by a local tag, through its ARG or a named build context.
func TestTakeFroms(t *testing.T) {
	c := &config.Config{HostStateDir: t.TempDir()}
	ib := newImageBuilds(c)
	var pulled []string
	ib.pull = func(_ context.Context, ref registry.Ref) (registry.Image, error) {
		pulled = append(pulled, ref.String())
		return registry.Image{Ref: ref}, nil
	}
	spec := BuildSpec{Tag: "emu-x:latest"}
	err := ib.takeFroms(context.Background(), &spec, []imageext.FromImage{{Ref: "debian:trixie"}})
	if err == nil || !strings.Contains(err.Error(), "image debian:trixie is not pinned by digest") || len(pulled) > 0 {
		t.Errorf("unpinned FROM: %v (pulled %v)", err, pulled)
	}
	d := "sha256:" + strings.Repeat("ab", 32)
	spec = BuildSpec{Tag: "emu-x:latest"}
	err = ib.takeFroms(context.Background(), &spec, []imageext.FromImage{{Ref: "golang:1@" + d, Arg: "GO_IMAGE"},
		{Ref: "quay.io/org/tool@" + d}})
	tag := "emu-build/from:" + strings.Repeat("ab", 10)
	want := []string{"--build-arg", "GO_IMAGE=" + tag, "--build-context", "quay.io/org/tool@" + d + "=docker-image://" + tag}
	if err != nil || !slices.Equal(spec.Args, want) || len(spec.Loads) != 2 || len(pulled) != 2 {
		t.Errorf("pinned FROMs: %v; args %q, %d loads, pulled %v", err, spec.Args, len(spec.Loads), pulled)
	}
}

// A helper image the build VM made is tagged only with its entrypoint and the labels emu=1 and the instance's name.
func TestCheckHelper(t *testing.T) {
	good := registry.Image{Entrypoint: []string{"/emu-keyproxy"}, Labels: map[string]string{"emu": "1"}}
	if n := instance.Name(); n != "" {
		good.Labels[instance.NameLabel] = n
	}
	if err := checkHelper("emu-keyproxy:x", good); err != nil {
		t.Errorf("a helper as built: %v", err)
	}
	noEntry := good
	noEntry.Entrypoint = nil
	unlabelled := good
	unlabelled.Labels = map[string]string{}
	other := good
	other.Labels = map[string]string{"emu": "1", instance.NameLabel: "elsewhere"}
	for name, im := range map[string]registry.Image{"ENTRYPOINT": noEntry, "emu=1": unlabelled, "elsewhere": other} {
		if err := checkHelper("emu-keyproxy:x", im); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// An offline build has no network and none of the proxy or registry arguments.
func TestOfflineBuildCommand(t *testing.T) {
	cmd := buildCommand(BuildSpec{Tag: "emu-goproxy:x", Offline: true})
	if !strings.Contains(cmd, "--network none") || strings.Contains(cmd, "PROXY") || strings.Contains(cmd, "registry") {
		t.Errorf("offline build: %s", cmd)
	}
}

// A checkout's first emu build base runs with a build bundle and no Linux golden (CONTRIBUTING's flow, D-512): the
// build VM's plan takes the build bundle, checking emu-vm rather than a golden, and the proxy VM it goes online through
// clones the build bundle. A golden, once there, is the proxy VM's base again, but one from before ssh over vsock is
// passed over for the build bundle (D-565); with nothing the proxy VM can clone, it refuses naming emu vm golden linux,
// and so does a build VM's plan.
func TestBuildWithOnlyABuildBundle(t *testing.T) {
	r := newRig(t)
	d := *r.d
	d.plat = &linux
	if err := os.RemoveAll(filepath.Join(r.vmDir, testLinuxGolden)); err != nil {
		t.Fatal(err)
	}
	build := filepath.Join(r.vmDir, linuxBuildName("sha256:0123456789abcdef", 32))
	writeFile(t, goldenKnownHosts(build), "PIN")
	writeFile(t, filepath.Join(build, vsockFile), "")
	p, err := d.buildPlan(context.Background())
	if err != nil || p.golden != build || p.net != proxy.NetDev || len(p.hosts) != 0 {
		t.Fatalf("buildPlan: %+v, %v; want the build bundle, dev, no hosts before Online", p, err)
	}
	pv := d.proxyVM()
	if err := d.proxyVMSetUp(context.Background(), r.vmDir); err != nil {
		t.Errorf("the proxy VM refuses with a build bundle: %v", err)
	}
	if b, err := pv.base(r.vmDir); err != nil || b != build {
		t.Errorf("proxy VM base %q, %v; want the build bundle", b, err)
	}
	golden := filepath.Join(r.vmDir, testLinuxGolden)
	writeFile(t, goldenKnownHosts(golden), "PIN")
	if err := os.MkdirAll(golden, 0o700); err != nil {
		t.Fatal(err)
	}
	if b, err := pv.base(r.vmDir); err != nil || b != build {
		t.Errorf("proxy VM base %q, %v; want the build bundle beside a golden without ssh over vsock", b, err)
	}
	if err := markSSHOverVsock(golden); err != nil {
		t.Fatal(err)
	}
	if b, err := pv.base(r.vmDir); err != nil || b != golden {
		t.Errorf("proxy VM base %q, %v; want the golden once there is one", b, err)
	}
	for _, b := range []string{golden, build} {
		if err := errors.Join(os.Remove(goldenKnownHosts(b)), os.RemoveAll(b)); err != nil {
			t.Fatal(err)
		}
	}
	var ref sys.Refusal
	if err := pv.noGolden(r.vmDir); !errors.As(err, &ref) || ref.Try != "emu vm golden linux" {
		t.Errorf("neither a golden nor a build bundle: %v", err)
	}
	for _, b := range []string{golden, build} { // both from before ssh over vsock
		writeFile(t, goldenKnownHosts(b), "PIN")
		if err := os.MkdirAll(b, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := pv.noGolden(r.vmDir); !errors.As(err, &ref) || ref.Try != "emu vm golden linux" || !strings.Contains(ref.What, testLinuxGolden+" was made from a Linux image") {
		t.Errorf("a golden and a build bundle without ssh over vsock: %v", err)
	}
	if _, err := d.buildPlan(context.Background()); !errors.As(err, &ref) || ref.Try != "emu vm golden linux" {
		t.Errorf("a build VM of a build bundle without ssh over vsock: %v", err)
	}
	if _, err := d.sessionGolden(r.vmDir, ""); !errors.As(err, &ref) || ref.Try != "emu vm golden linux" || !strings.Contains(ref.What, "too old for this emu") {
		t.Errorf("a session of a golden without ssh over vsock: %v", err)
	}
}

// The default size keeps the build bundle's name of the archive digest alone; another size has a name of its own.
func TestLinuxBuildName(t *testing.T) {
	digest := "sha256:0123456789abcdef"
	if got := linuxBuildName(digest, 32); got != "linux-build-0123456789ab.bundle" {
		t.Errorf("32 GB: %q", got)
	}
	if got := linuxBuildName(digest, 64); got == linuxBuildName(digest, 32) || !linuxBuildPattern.MatchString(got) {
		t.Errorf("64 GB: %q", got)
	}
}

// A build VM clones the build bundle whose host key pin is newest; one without its pin is not a build bundle yet.
func TestNewestBuildBundle(t *testing.T) {
	m := images{dir: t.TempDir()}
	if got, err := newestBuildBundle(m); got != "" || err != nil {
		t.Fatalf("empty vm_dir: %q %v", got, err)
	}
	now := time.Now()
	for i, n := range []string{linuxBuildName("sha256:aaaaaaaaaaaa1", 32), linuxBuildName("sha256:bbbbbbbbbbbb2", 32), linuxBuildName("sha256:cccccccccccc3", 32)} {
		b := m.golden(n)
		if err := os.MkdirAll(b, 0o700); err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			continue // no pin
		}
		if err := os.WriteFile(goldenKnownHosts(b), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		at := now.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(goldenKnownHosts(b), at, at); err != nil {
			t.Fatal(err)
		}
	}
	got, err := newestBuildBundle(m)
	if err != nil || filepath.Base(got) != "linux-build-bbbbbbbbbbbb.bundle" {
		t.Errorf("got %q %v", got, err)
	}
}

// Every build reaches the tunnel's proxy from RUN steps (the host's network namespace and the proxy arguments) and
// gets a dev session's registry settings; the context comes on stdin.
func TestBuildCommand(t *testing.T) {
	cmd := buildCommand(BuildSpec{Tag: "emu-x:latest", Dockerfile: "image/x/Dockerfile", Args: []string{"--label", "emu=1"}})
	for _, want := range []string{"docker build -t emu-x:latest -f image/x/Dockerfile --network host",
		"--build-arg HTTPS_PROXY=http://" + guestPort, "--build-arg npm_config_registry=" + goproxyURL + "/npm/",
		"--label emu=1 -"} {
		if !strings.Contains(strings.ReplaceAll(cmd, "'", ""), want) {
			t.Errorf("%s lacks %q", cmd, want)
		}
	}
}

// An extension's build-hosts file is what its build may reach besides the dev lists: a registry host there is refused,
// as in a repo table (a build script could publish to it).
func TestExtensionBuildHosts(t *testing.T) {
	c := &config.Config{ConfigDir: t.TempDir(), HostStateDir: t.TempDir(), TmpDir: t.TempDir(), Image: "emu:latest"}
	define := func(name, hosts string) {
		t.Helper()
		dir := imageext.Dir(c.ConfigDir, imageext.Name(name))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for file, text := range map[string]string{"Dockerfile": "ARG BASE\nFROM ${BASE}\n", "pins": "", "build-hosts": hosts} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	define("web", "# apt\nwww.postgresql.org\n")
	define("npm", "registry.npmjs.org\n")
	ib := newImageBuilds(c)
	ib.planExtension("web")
	ib.planExtension("npm")
	if got := ib.exts["web"].hosts; !slices.Equal(got, []proxy.Host{"www.postgresql.org"}) {
		t.Errorf("web's build hosts = %v (%v)", got, ib.plans["web"])
	}
	if err := ib.plans["npm"]; err == nil || !strings.Contains(err.Error(), "registry.npmjs.org") {
		t.Errorf("a registry host in build-hosts: %v", err)
	}
}

// Each build reaches its own hosts and no earlier extension's: the slot's list is replaced when it changes.
func TestBuildHostsDoNotOutliveTheirBuild(t *testing.T) {
	var events []string
	ib := &imageBuilds{}
	ib.start = func(context.Context) (imageBuilder, error) { return fakeBuilder{events: &events}, nil }
	for _, extra := range [][]proxy.Host{nil, {"www.postgresql.org"}, {"www.postgresql.org"}, nil} {
		if err := ib.ready(context.Background(), true, extra); err != nil {
			t.Fatal(err)
		}
	}
	base := strings.Join(slices.Concat(debianArchive, gitHubDownloads, hexDownloads), " ")
	want := []string{"online [" + base + "]", "allow [" + base + " www.postgresql.org]", "allow [" + base + "]"}
	if !slices.Equal(events, want) {
		t.Errorf("events %q; want %q", events, want)
	}
}
