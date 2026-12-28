package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// agentCLIs are the agent CLIs a golden carries, at the pins image/clis locks (design 4.2;
// TestAgentCLIPinsMatchTheImage keeps them in step). They are npm packages, installed with the tool set's npm
// (goldenNode's, or a vm_tools Node's) from the lock itself in one step (agentCLIsInstall). Only claude-code's own
// install script runs, as in the image: it puts the native binary in place. omp is a Bun script; Bun is the lock's
// darwin-arm64 platform package, whose binary is linked by its path in the tree (it declares no bin).
var agentCLIs = []policy.VMTool{
	{Name: "@anthropic-ai/claude-code", Version: "2.1.334", Kind: policy.VMToolNPM, Bin: []string{"claude"}, Check: []string{"--version"}, Scripts: true},
	{Name: "@openai/codex", Version: "0.173.0", Kind: policy.VMToolNPM, Bin: []string{"codex"}, Check: []string{"--version"}},
	{Name: "@google/gemini-cli", Version: "0.72.0", Kind: policy.VMToolNPM, Bin: []string{"gemini"}, Check: []string{"--version"}},
	{Name: "@oven/bun-darwin-aarch64", Version: "1.4.5", Kind: policy.VMToolNPM, Bin: []string{"node_modules/@oven/bun-darwin-aarch64/bin/bun"}, Check: []string{"--version"}},
	{Name: "@oh-my-pi/pi-coding-agent", Version: "19.4.1", Kind: policy.VMToolNPM, Bin: []string{"omp"}, Check: []string{"--version"}},
}

// withCLIVersions is tools with each agent CLI (agentCLIs) at the version the image/clis package.json m pins: the
// embedded pins, or an agent CLI override's (D-556). The golden's digest, its manifest and agent.sh's check of each
// CLI's --version all follow it.
func withCLIVersions(tools []policy.VMTool, m clipin.Manifest) []policy.VMTool {
	out := slices.Clone(tools)
	for i, t := range out {
		if !isAgentCLI(t) {
			continue
		}
		if v, ok := m.Dependencies[t.Name]; ok {
			out[i].Version = v
		} else if v, ok := m.OptionalDependencies[t.Name]; ok {
			out[i].Version = v
		}
	}
	return out
}

// gitLFS is the git-lfs every golden carries unless vm_tools provides its own `git-lfs` (#20, DECISIONS D-185): the
// upstream darwin-arm64 release, pinned by the sha256 GitHub publishes for the asset, which the host checks and
// provision.sh tool-archive checks again in the guest. A session's clone reads the LFS objects the host copied in;
// nothing in the guest fetches them.
var gitLFS = policy.VMTool{Name: "git-lfs", Version: "3.8.1", Kind: policy.VMToolArchive,
	URL:    "https://github.com/git-lfs/git-lfs/releases/download/v3.8.1/git-lfs-darwin-arm64-v3.8.1.zip",
	SHA256: "0ba10e897e0496412cd86eacaed4ed554c97ddc29bc5c709d28faa5eaaa2222c",
	Bin:    []string{"git-lfs-3.8.1/git-lfs"}, Check: []string{"--version"}}

// nodeVersion is the Node in the image's pinned NODE_IMAGE (image/Dockerfile); `just pins` compares the two, and the
// digest below with nodejs.org's SHASUMS256.txt.
const (
	nodeVersion = "26.15.0"
	nodeDir     = "node-v" + nodeVersion + "-darwin-arm64"
	nodeSHA256  = "6de622de10ad1bd66a25d6d5d9cef09aafc9b9985a79e83dfa0d52f0c93be406"
)

// goldenNode is the Node every golden carries unless vm_tools provides its own (#463, DECISIONS D-690): the upstream
// darwin-arm64 release, checked as gitLFS is. The agent CLIs install with its npm.
var goldenNode = policy.VMTool{Name: "node", Version: nodeVersion, Kind: policy.VMToolArchive,
	URL:    "https://nodejs.org/dist/v" + nodeVersion + "/" + nodeDir + ".tar.gz",
	SHA256: nodeSHA256,
	Bin:    []string{nodeDir + "/bin/node", nodeDir + "/bin/npm", nodeDir + "/bin/npx"}, Check: []string{"--version"}}

// ompSettingsFile is omp's settings overlay, relative to the materialized assets; the image copies the same file.
const ompSettingsFile = "image/omp-settings.yml"

// cargoConfigFile is cargo's source replacement for container sessions, relative to the materialized assets (#243).
const cargoConfigFile = "image/cargo-config.toml"

// registryAttributesFile is a dev session's git attributes, relative to the materialized assets; the image copies the
// same file to the same path (driver.RegistryAttributes).
const registryAttributesFile = "image/registry.gitattributes"

// containerRegistry is the registry proxy's URL in cargoConfigFile, which the guest reaches at goproxyURL instead.
const containerRegistry = "http://emu-goproxy:3150/"

// guestCargoConfig is cargoConfigFile with the guest's proxy URL, which provision.sh cargo-config installs as
// /Users/.cargo/config.toml: cargo reads it in every directory below /Users, the agent's workspace among them.
func guestCargoConfig(root string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(root, cargoConfigFile))
	if err != nil {
		return nil, err
	}
	if !bytes.Contains(b, []byte(containerRegistry)) {
		return nil, fmt.Errorf("%s does not name %s", cargoConfigFile, containerRegistry)
	}
	return bytes.ReplaceAll(b, []byte(containerRegistry), []byte(goproxyURL+"/")), nil
}

// isAgentCLI reports whether t is one of agentCLIs; toolSet keeps vm_tools from naming one.
func isAgentCLI(t policy.VMTool) bool {
	return t.Kind == policy.VMToolNPM && slices.ContainsFunc(agentCLIs, func(a policy.VMTool) bool { return a.Name == t.Name })
}

// vmWant is what the host policy asks of a golden: the simulator runtimes ("27.2", "watchOS 27.2"; none: the newest
// iOS one) and the pinned tool set.
type vmWant struct {
	runtimes []string
	tools    []policy.VMTool
}

// selectRuntimes picks the host's ready runtimes the policy names, by platform (iOS first), oldest first: for each
// entry the newest build whose version is it or below it ("27.2" takes 27.2.1), the general runtime before a
// device-specific one. A bare version is iOS. An iOS runtime is always carried, the agent's iPhone being made on it:
// the newest one when the policy names none. A runtime the host lacks is an error naming what it has of the platform.
func selectRuntimes(have []runtimeImage, want []string) ([]runtimeImage, error) {
	byPlatform := func(platform string) []runtimeImage {
		return slices.DeleteFunc(slices.Clone(have), func(r runtimeImage) bool { return r.Platform != platform })
	}
	ios := byPlatform("iOS")
	if len(ios) == 0 {
		return nil, sys.Errorf("no ready iOS simulator runtime on the host (Xcode > Settings > Components)")
	}
	entries := slices.Clone(want)
	if !slices.ContainsFunc(entries, func(e string) bool { p, _ := policy.SplitVMRuntime(e); return p == "iOS" }) {
		entries = append(entries, "iOS "+ios[len(ios)-1].Version)
	}
	var out []runtimeImage
	for _, e := range entries {
		platform, v := policy.SplitVMRuntime(e)
		cands := byPlatform(platform)
		r, ok := newestMatching(cands, platform, v)
		if !ok {
			vs := make([]string, len(cands))
			for j, h := range cands {
				vs[j] = h.Version + " (" + h.Build + ")"
			}
			has := strings.Join(vs, ", ")
			if has == "" {
				has = "none" + installHint(platform)
			}
			return nil, sys.Errorf("vm_runtimes: the host has no ready %s simulator runtime %s; it has %s", platform, v, has)
		}
		if !slices.ContainsFunc(out, func(o runtimeImage) bool { return o.ID == r.ID }) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, compareRuntimes)
	return out, nil
}

// installHint is what to run on the host to get a platform's simulator runtime, when it has none.
func installHint(platform string) string {
	if platform == "iOS" {
		return ""
	}
	return " (install one: xcodebuild -downloadPlatform " + platform + ")"
}

// generalRuntime matches the identifier of a version's general runtime of platform (SimRuntime.iOS-27-2). A
// device-specific one (SimRuntime.iOS-27-2-iPhone19-4, build 24B91016s next to 27.2's 24B8117) creates only its own
// device types, so it must not stand in for the general runtime of its version just because its build sorts later.
func generalRuntime(platform string) *regexp.Regexp {
	return regexp.MustCompile(`^com\.apple\.CoreSimulator\.SimRuntime\.` + regexp.QuoteMeta(platform) + `(-[0-9]+)+$`)
}

// newestMatching is the newest of have (one platform, oldest first) whose version is v, numerically ("27.2.0" is
// 27.2), or below it ("27.2" takes 27.2.1): the newest general runtime, else the newest device-specific one.
func newestMatching(have []runtimeImage, platform, v string) (runtimeImage, bool) {
	general := generalRuntime(platform)
	found := -1
	for i := len(have) - 1; i >= 0; i-- {
		r := have[i]
		if compareVersions(r.Version, v) != 0 && !strings.HasPrefix(r.Version, v+".") {
			continue
		}
		if general.MatchString(r.ID) {
			return r, true
		}
		if found < 0 {
			found = i
		}
	}
	if found < 0 {
		return runtimeImage{}, false
	}
	return have[found], true
}

// toolSet is the order provisioning installs the tools in: the built-in tools (builtinTools), the vm_tools archives
// (Go and Python among them), then the npm, pip and go packages, then the agent CLIs. A go package without go, a Node
// in vm_tools without npm, or a tool claiming an agent CLI's command, is refused.
func toolSet(tools []policy.VMTool) ([]policy.VMTool, error) {
	var archives, packages []policy.VMTool
	for _, t := range tools {
		for _, b := range t.Bin {
			c := path.Base(b)
			if slices.ContainsFunc(agentCLIs, func(a policy.VMTool) bool {
				return slices.ContainsFunc(a.Bin, func(ab string) bool { return path.Base(ab) == c })
			}) {
				return nil, sys.Errorf("vm_tools: %s claims %s, an agent CLI emu installs at its own pin", t.Name, c)
			}
		}
		if isAgentCLI(t) {
			return nil, sys.Errorf("vm_tools: %s is an agent CLI emu installs from image/clis' lockfile", t.Name)
		}
		if t.Kind == policy.VMToolArchive {
			archives = append(archives, t)
			continue
		}
		packages = append(packages, t)
	}
	out := append(append(builtinTools(tools), archives...), packages...)
	if err := checkInstallers(out); err != nil {
		return nil, err
	}
	return append(out, agentCLIs...), nil
}

// hasInstaller reports whether an archive of tools provides the command cmd.
func hasInstaller(tools []policy.VMTool, cmd string) bool {
	return slices.ContainsFunc(tools, func(t policy.VMTool) bool {
		return t.Kind == policy.VMToolArchive && slices.ContainsFunc(t.Bin, func(b string) bool { return path.Base(b) == cmd })
	})
}

// checkInstallers refuses a set whose archives provide no npm, which the agent CLIs and npm packages install with, or
// a go package without go.
func checkInstallers(tools []policy.VMTool) error {
	if !hasInstaller(tools, "npm") {
		return sys.Errorf("vm_tools: the Node entry has no npm, which installs the agent CLIs\n" +
			"  add npm to its bin, or remove the entry to use emu's Node")
	}
	if !hasInstaller(tools, "go") && slices.ContainsFunc(tools, func(t policy.VMTool) bool { return t.Kind == policy.VMToolGo }) {
		return sys.Errorf("vm_tools: go packages need an archive entry whose bin includes go")
	}
	return nil
}

// builtinTools are the tools a golden carries ahead of vm_tools: emu's GNU bash, git-lfs and Node, each left out when
// a vm_tools entry provides its command (for Node, an archive providing node, npm or npx).
func builtinTools(tools []policy.VMTool) []policy.VMTool {
	ownBash, ownLFS, ownNode := "", false, false
	for _, t := range tools {
		for _, b := range t.Bin {
			switch path.Base(b) {
			case "bash":
				ownBash = t.Spec()
			case gitLFS.Name:
				ownLFS = true
			case "node", "npm", "npx":
				ownNode = ownNode || t.Kind == policy.VMToolArchive
			}
		}
	}
	var out []policy.VMTool
	if ownBash == "" {
		out = append(out, bashTool())
	} else {
		sys.Note("using bash from vm_tools %s; GNU bash %s is not built", ownBash, bashTool().Version)
	}
	if !ownLFS {
		out = append(out, gitLFS)
	}
	if !ownNode {
		out = append(out, goldenNode)
	}
	return out
}

// provisionForwards are the provisioning tunnel's -R forwards: the guest's proxy port (guestPort) and its registry
// proxy port (guestGoProxy), each to a socket of the proxy VM's relay. The zero value is no tunnel.
type provisionForwards struct{ proxy, registry string }

// packageForwards are the provisioning tunnel's forwards from VM slot slot, which the caller holds, with the instance's
// proxy VM ready (D-511). Through them the package installs, the agent CLIs' among them, reach npm, PyPI and the Go
// module proxy only via emu's registry proxy, as a dev session does (D-117): the guest has no DNS. One goes to the
// relay's socket for the slot's dev profile VM listener for a tool-less (shell) session, which reaches the dev hosts
// and no registry or vendor host, for anything else an install fetches (an allowed install script's download). The
// other goes to the registry proxy's port without GitHub (goproxy.PortFor), so an install that needs GitHub fails. A repo's hosts that a killed
// session left on the slot's listeners are dropped first (D-188).
func (e *env) packageForwards(ctx context.Context, slot int) (provisionForwards, error) {
	d := New(e.c)
	d.fx, d.pfHelper = e.fx, e.pfHelper
	if err := d.proxyVMSetUp(ctx, e.img.dir); err != nil {
		return provisionForwards{}, err
	}
	pv := d.proxyVM()
	if _, err := pv.ensureCurrent(ctx); err != nil {
		return provisionForwards{}, err
	}
	if err := proxy.EndSlotHosts(ctx, e.c, slot, pv.reconfigure); err != nil {
		return provisionForwards{}, err
	}
	return pv.provisionForwards(slot), nil
}

// provisionForwards are packageForwards' forwards to p's relay from VM slot slot.
func (p proxyVM) provisionForwards(slot int) provisionForwards {
	web := proxy.VMListener(slot, proxy.NetDev, proxy.ClassOf(tool.ToolShell, false)).Port
	return provisionForwards{proxy: guestPort + ":" + p.sock(web), registry: guestGoProxy + ":" + p.sock(goproxy.PortFor(false))}
}

// provisionRegistry is the registry settings provisioning's npm and pip installs run with, as NAME=VALUE:
// driver.PackageEnv, pointing at the guest's end of the tunnel's forward to the registry proxy, so they
// never name the host's port. provision.sh takes them as --env words into _emu-build's environment only: none is
// written into the golden.
func provisionRegistry() []string {
	return driver.PackageEnv(goproxyURL)
}

// envArgs are provision.sh's --env NAME=VALUE words for settings.
func envArgs(settings []string) []string {
	args := make([]string, 0, 2*len(settings))
	for _, s := range settings {
		args = append(args, "--env", s)
	}
	return args
}

// archiveFormat is provision.sh tool-archive's FORMAT for t.
func archiveFormat(t policy.VMTool) string {
	if f := policy.ArchiveFormat(t.URL); f != "" {
		return f
	}
	return "file"
}

// toolInstall is the provision.sh verb that installs t; an archive's file, or a source build's files as a tar, comes
// on stdin. An npm or pip package's verb gets registry, the settings its package manager runs with
// (provisionRegistry), and --scripts when its policy entry allows its install script.
func toolInstall(t policy.VMTool, registry []string) string {
	switch t.Kind {
	case kindSource:
		args := []string{t.Version}
		for _, p := range sourcePins(t) {
			args = append(args, p.sha256)
		}
		return asRoot("tool-bash", args...)
	case policy.VMToolArchive:
		bins := t.Bin
		if archiveFormat(t) == "file" {
			bins = []string{path.Base(t.Bin[0])}
		}
		return asRoot("tool-archive", append([]string{t.Name, t.Version, t.SHA256, archiveFormat(t)}, bins...)...)
	}
	args := append(envArgs(registry), t.Name, t.Version)
	if t.Scripts {
		args = append(args, "--scripts")
	}
	return asRoot("tool-"+string(t.Kind), append(args, t.Bin...)...)
}

// agentCLIsInstall is the provision.sh verb that installs agentCLIs from image/clis' lock, which comes on stdin, with
// registry, the settings npm runs with (provisionRegistry).
func agentCLIsInstall(registry []string) string {
	args := envArgs(registry)
	var bins []string
	for _, c := range agentCLIs {
		if c.Scripts {
			args = append(args, "--scripts", c.Name)
		}
		bins = append(bins, c.Bin...)
	}
	return asRoot("agent-clis", append(args, bins...)...)
}

// tool installs one entry of the tool set, root-owned, with its commands linked into /usr/local/bin. An npm or pip
// package's resolved tree, which provision.sh prints, goes into p.trees.
func (p provisioner) tool(t policy.VMTool) func(context.Context) error {
	return func(ctx context.Context) error {
		switch t.Kind {
		case kindSource:
			return p.g.streamFrom(ctx, p.admin, toolInstall(t, nil), "/usr/bin/tar", sourceStream(p.in.files[t.Name]))
		case policy.VMToolArchive:
			f, err := os.Open(p.in.files[t.Name][0])
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			return p.g.ssh(ctx, p.admin, toolInstall(t, nil), cmdIO{stdin: f})
		}
		var tree strings.Builder
		if err := p.g.ssh(ctx, p.admin, toolInstall(t, p.registry), cmdIO{stdout: &tree}); err != nil {
			return err
		}
		p.trees[t.Name] = tree.String()
		return nil
	}
}

// clis installs the agent CLIs from image/clis' lock in one step, a tar of its package.json and package-lock.json
// on stdin. Their tree is the lock's, so it is not compared.
func (p provisioner) clis(ctx context.Context) error {
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, f := range []struct {
		name string
		body []byte
	}{{"package.json", p.in.clisPackage}, {"package-lock.json", p.in.clisLock}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		if _, err := tw.Write(f.body); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return p.g.ssh(ctx, p.admin, agentCLIsInstall(p.registry), cmdIO{stdin: &b, stdout: io.Discard})
}

// manifest is /etc/emu/manifest: what provisioning put into the golden, one tab-separated line each, "-" for an
// empty field. agent.sh check reads the ui-automation, runtime and tool lines; the first is there only when the base
// allows UI automation.
//
//	macos    VERSION  BUILD
//	xcode    BUILD
//	ui-automation  on
//	runtime  PLATFORM  VERSION  BUILD  IDENTIFIER
//	tool     KIND  NAME  VERSION  COMMANDS  CHECK-ARGS  SHA256
func (in inputs) manifest() string {
	dash := func(s []string) string {
		if len(s) == 0 {
			return "-"
		}
		return strings.Join(s, " ")
	}
	var b strings.Builder
	ver, build := in.macOS.version, in.macOS.build
	if !in.macOS.known() {
		ver, build = "-", "-"
	}
	fmt.Fprintf(&b, "macos\t%s\t%s\n", ver, build)
	fmt.Fprintf(&b, "xcode\t%s\n", in.xcodeBuild)
	if in.uiAutomation {
		b.WriteString("ui-automation\ton\n")
	}
	for _, r := range in.runtimes {
		fmt.Fprintf(&b, "runtime\t%s\t%s\t%s\t%s\n", r.Platform, r.Version, r.Build, r.ID)
	}
	for _, t := range in.tools {
		cmds := make([]string, len(t.Bin))
		for i, c := range t.Bin {
			cmds[i] = path.Base(c)
		}
		sum := t.SHA256
		if sum == "" {
			sum = "-"
		}
		fmt.Fprintf(&b, "tool\t%s\t%s\t%s\t%s\t%s\t%s\n", t.Kind, t.Name, t.Version, dash(cmds), dash(t.Check), sum)
	}
	return b.String()
}

// toolsDir is where `golden provision` keeps the release files it downloaded, by digest, so a new golden does not
// fetch them again.
func (m images) toolsDir() string { return filepath.Join(m.dir, "tools") }

// fetchTools downloads the file of each archive and the files of each source build into vm_dir/tools unless a file
// of the same digest is there, checks its sha256 on the host, and returns the files by tool name. A file whose
// digest does not match is deleted.
func (e *env) fetchTools(ctx context.Context, tools []policy.VMTool) (map[string][]string, error) {
	files := map[string][]string{}
	for _, t := range tools {
		var pins []pin
		what := "vm_tools " + t.Spec()
		switch t.Kind {
		case policy.VMToolArchive:
			pins = []pin{{t.URL, t.SHA256}}
		case kindSource:
			pins, what = sourcePins(t), t.Spec()
		default:
			continue
		}
		for _, p := range pins {
			f, err := fetchFile(ctx, e.fx.r, e.img.toolsDir(), what, p)
			if err != nil {
				return nil, err
			}
			files[t.Name] = append(files[t.Name], f)
		}
	}
	return files, nil
}

// fetchFile downloads p for what (named in messages) into dir as its sha256, unless it is there. Each download has a
// temporary file of its own, as two provisions share dir.
func fetchFile(ctx context.Context, r runner, dir, what string, p pin) (string, error) {
	file := filepath.Join(dir, p.sha256)
	if err := checkDigest(file, p.sha256); err == nil {
		return file, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		sys.Info("re-downloading %s: %v", what, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	part, err := os.CreateTemp(dir, p.sha256+".*.part")
	if err != nil {
		return "", err
	}
	tmp := part.Name()
	defer func() { _ = os.Remove(tmp) }() // gone already once renamed
	if err := part.Close(); err != nil {
		return "", err
	}
	sys.Info("provision: downloading %s from %s", what, p.url)
	if err := r.run(ctx, "/usr/bin/curl", []string{"-q", "-fsSL", "--proto", "=https", "--proto-redir", "=https",
		"--retry", "3", "-o", tmp, "--", p.url}, cmdIO{}); err != nil {
		return "", fmt.Errorf("download %s: %w", what, err)
	}
	if err := checkDigest(tmp, p.sha256); err != nil {
		return "", sys.Errorf("%s: %v\n  the pin is wrong or the release changed", what, err)
	}
	return file, os.Rename(tmp, file)
}

// checkDigest is nil when file's sha256 is want.
func checkDigest(file, want string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("%s has sha256 %s, not %s", filepath.Base(file), got, want)
	}
	return nil
}

// tunnelProbeTries and tunnelProbeEvery bound how long provisionTunnel waits for the two forwards to come up.
const (
	tunnelProbeTries = 10
	tunnelProbeEvery = time.Second
)

// tunnelProbeScript exits 1, naming each port given that accepts no connection on the guest's loopback.
const tunnelProbeScript = `# tunnel-check
bad=0
for p in "$@"; do
  if ! (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null; then echo "the guest's 127.0.0.1:$p accepts no connection" >&2; bad=1; fi
done
exit "$bad"`

// provisionTunnel forwards, for the package installs, the guest's proxy port to the dev profile's listener and its
// registry proxy port to the registry proxy (fw), as a dev session's tunnel does, and returns once both guest ports
// accept a connection over the admin's login (retried while ssh sets the forwards up). It fails, with the tunnel
// ended, when the tunnel's ssh exits first or a port never listens. stop closes the tunnel.
func provisionTunnel(ctx context.Context, fx effects, g guest, l login, fw provisionForwards) (stop func(), err error) {
	m := sshMode{forward: fw.proxy, goproxy: fw.registry}
	t, err := fx.start.start(procSpec{ctx: ctx, name: sshPath, args: g.args(l, m, ""), io: cmdIO{stdout: io.Discard}})
	if err != nil {
		return nil, fmt.Errorf("ssh tunnel: %w", err)
	}
	stop = func() { stopTunnel(fx.clk, t) }
	probe := bashScript(nil, tunnelProbeScript, strconv.Itoa(guestProxyPort), strconv.Itoa(guestGoProxyPort))
	var last string
	for i := 0; i < tunnelProbeTries; i++ {
		if exited(t) {
			return nil, fmt.Errorf("ssh tunnel: ssh exited (status %d) before its forwards came up", t.status())
		}
		stderr := &sys.CapBuffer{Left: sshProbeStderrLimit}
		if err := g.ssh(ctx, l, probe, cmdIO{stdout: io.Discard, stderr: stderr}); err == nil {
			return stop, nil
		}
		last = strings.TrimSpace(string(stderr.Bytes()))
		select {
		case <-ctx.Done():
			stop()
			return nil, ctx.Err()
		case <-fx.clk.after(tunnelProbeEvery):
		}
	}
	stop()
	if last == "" {
		last = "the probe failed"
	}
	return nil, fmt.Errorf("ssh tunnel: its forwards did not come up in %d tries: %s", tunnelProbeTries, sys.Sanitize(last))
}

// stopTunnel ends a tunnel's ssh: SIGTERM, then SIGKILL after 5 s.
func stopTunnel(clk clock, t proc) {
	_ = t.signal(syscall.SIGTERM)
	select {
	case <-t.done():
	case <-clk.after(5 * time.Second):
		if !exited(t) {
			_ = t.signal(syscall.SIGKILL)
			<-t.done()
		}
	}
}

// simRuntime is one runtime of `xcrun simctl list runtimes -j`, with the device types it can create.
type simRuntime struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Build       string `json:"buildversion"`
	Platform    string `json:"platform"`
	Available   bool   `json:"isAvailable"`
	DeviceTypes []struct {
		Name string `json:"name"`
	} `json:"supportedDeviceTypes"`
}

// runtimeReport is what `emu vm doctor` prints of the golden's simulator runtimes, as the agent sees them: each iOS,
// watchOS, tvOS and visionOS runtime and the device types it supports, so a missing destination shows before a long run.
func runtimeReport(js string) (string, error) {
	var l struct {
		Runtimes []simRuntime `json:"runtimes"`
	}
	if err := json.Unmarshal([]byte(js), &l); err != nil {
		return "", fmt.Errorf("simctl list runtimes: %w", err)
	}
	var b strings.Builder
	ios := false
	for _, r := range l.Runtimes {
		if platformRank(r.Platform) < 0 {
			continue
		}
		ios = ios || r.Platform == "iOS"
		names := make([]string, len(r.DeviceTypes))
		for i, d := range r.DeviceTypes {
			names[i] = d.Name
		}
		state := ""
		if !r.Available {
			state = " (unavailable)"
		}
		fmt.Fprintf(&b, "simulator runtime %s %s %s%s: %s\n", r.Platform, r.Version, r.Build, state, strings.Join(names, ", "))
	}
	if !ios {
		return "", sys.Errorf("the golden has no iOS simulator runtime")
	}
	return b.String(), nil
}
