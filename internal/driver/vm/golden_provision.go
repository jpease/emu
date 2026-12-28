package vm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

// The guest scripts, relative to the materialized assets (config.Config.Root).
const (
	guestDir        = shippedDir + "/guest"
	provisionScript = "provision.sh"
	agentScript     = "agent.sh"
	adminSetup      = "admin-setup.sh"
)

// guestProvision is where provisioning installs provision.sh in the guest, root-owned.
const guestProvision = "/usr/local/libexec/emu-guest/provision.sh"

// runtimeImage is one simulator runtime disk image, as `xcrun simctl runtime list -j` lists it. Platform is the
// vm_runtimes platform name ("iOS", "watchOS"...), set from Kind by parseRuntimes.
type runtimeImage struct {
	ID       string `json:"runtimeIdentifier"`
	Build    string `json:"build"`
	Version  string `json:"version"`
	Path     string `json:"path"`
	State    string `json:"state"`
	Kind     string `json:"platformIdentifier"`
	Platform string `json:"-"`
}

// simulatorPlatforms maps simctl's platformIdentifier to the platform names of vm_runtimes, in the order the golden
// carries them: iOS first, because the agent's own device is an iPhone.
var simulatorPlatforms = []struct{ kind, name string }{
	{"com.apple.platform.iphonesimulator", "iOS"},
	{"com.apple.platform.watchsimulator", "watchOS"},
	{"com.apple.platform.appletvsimulator", "tvOS"},
	{"com.apple.platform.xrsimulator", "visionOS"},
}

// parseRuntimes returns the ready simulator runtime images (iOS, watchOS, tvOS, visionOS) of a `simctl runtime list
// -j` listing, by platform, then oldest first.
func parseRuntimes(js string) ([]runtimeImage, error) {
	var all map[string]runtimeImage
	if err := json.Unmarshal([]byte(js), &all); err != nil {
		return nil, fmt.Errorf("simctl runtime list: %w", err)
	}
	var out []runtimeImage
	for _, r := range all {
		i := slices.IndexFunc(simulatorPlatforms, func(p struct{ kind, name string }) bool { return p.kind == r.Kind })
		if i >= 0 && r.State == "Ready" && r.ID != "" && r.Build != "" {
			r.Platform = simulatorPlatforms[i].name
			out = append(out, r)
		}
	}
	slices.SortFunc(out, compareRuntimes)
	return out, nil
}

// platformRank is a platform's place in simulatorPlatforms.
func platformRank(name string) int {
	return slices.IndexFunc(simulatorPlatforms, func(p struct{ kind, name string }) bool { return p.name == name })
}

// compareRuntimes orders runtimes by platform, then version, then build, so two builds of one version sort the same
// every time.
func compareRuntimes(a, b runtimeImage) int {
	if c := platformRank(a.Platform) - platformRank(b.Platform); c != 0 {
		return c
	}
	if c := compareVersions(a.Version, b.Version); c != 0 {
		return c
	}
	return strings.Compare(a.Build, b.Build)
}

// compareVersions orders dotted version numbers numerically ("27.0" after "26.4").
func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return x - y
		}
	}
	return 0
}

// inputs is everything provisioning puts into a golden. Its digest names the golden, so a change to any of them
// (the scripts, the agent key, the pinned host key, the guest's macOS, the host's Xcode, the simulator runtimes or the
// tool set and its pins) calls for a new one.
type inputs struct {
	admin      string // the guest admin's short name
	agentPub   string // the agent's public key line
	xcode      string // the host's Xcode.app, copied into the guest
	xcodeBuild string
	hostKey    string  // the pinned host key line of known_hosts: it names the base the golden is made from
	macOS      guestOS // the base's macOS, recorded by `golden create`; unknown until provisioning asks the guest
	// uiAutomation is whether the base allows UI automation, asked of its booted clone. It is not digested: a base never
	// changes it, and hostKey names the base.
	uiAutomation bool
	runtimes     []runtimeImage      // the host's simulator runtimes vm_runtimes selects, by platform (iOS first), oldest first
	tools        []policy.VMTool     // GNU bash, vm_tools and the agent CLIs, in install order (toolSet)
	files        map[string][]string // each archive's or source build's verified downloads, by tool name; not digested
	provision    []byte
	agent        []byte
	// clisPackage and clisLock are image/clis' package.json and package-lock.json, which the agent CLIs are
	// installed from.
	clisPackage []byte
	clisLock    []byte
	ompSettings []byte // image/omp-settings.yml, omp's settings overlay at /etc/emu-omp-settings.yml
	cargoConfig []byte // image/cargo-config.toml with the guest's proxy URL: cargo's source replacement (#243)
	// registryAttributes is image/registry.gitattributes, git's attributes in a dev session (driver.RegistryAttributes)
	registryAttributes []byte
}

// newest is the newest of the golden's runtimes of platform.
func (in inputs) newest(platform string) (runtimeImage, bool) {
	for i := len(in.runtimes) - 1; i >= 0; i-- {
		if in.runtimes[i].Platform == platform {
			return in.runtimes[i], true
		}
	}
	return runtimeImage{}, false
}

// agentRuntime is the runtime the agent's own iPhone device is made on: the newest iOS one of the golden's.
func (in inputs) agentRuntime() runtimeImage {
	r, _ := in.newest("iOS")
	return r
}

func (in inputs) digest() string {
	parts := [][]byte{in.provision, in.agent, []byte(in.agentPub), []byte(in.hostKey), []byte(in.macOS.version),
		[]byte(in.macOS.build), []byte(in.xcodeBuild), in.clisPackage, in.clisLock, in.ompSettings, in.cargoConfig,
		in.registryAttributes}
	for _, r := range in.runtimes {
		parts = append(parts, []byte(r.ID), []byte(r.Build))
	}
	for _, t := range in.tools {
		parts = append(parts, []byte(strings.Join([]string{string(t.Kind), t.Name, t.Version, t.URL, t.SHA256,
			strings.Join(t.Bin, "\x00"), strings.Join(t.Check, "\x00"), strconv.FormatBool(t.Scripts)}, "\x01")))
		for _, p := range sourcePins(t) {
			parts = append(parts, []byte(p.url), []byte(p.sha256))
		}
	}
	h := sha256.New()
	for _, part := range parts {
		h.Write(strconv.AppendInt(nil, int64(len(part)), 10)) // length-prefixed, so no two input lists hash alike
		h.Write([]byte{':'})
		h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// hostInputs reads the inputs from the host: the shipped guest scripts under root, the agent CLIs' image/clis (clis:
// the embedded files, or an agent CLI override's), the agent key, the selected Xcode, the ready simulator runtimes
// want names (the newest iOS one when it names no iOS one) and the tool set, its agent CLIs at clis' versions.
func hostInputs(ctx context.Context, r runner, root string, clis clipin.Files, k keys, admin string, want vmWant) (inputs, error) {
	in := inputs{admin: admin}
	var err error
	if in.tools, err = toolSet(want.tools); err != nil {
		return in, err
	}
	m, err := clipin.ParseManifest(clis.Package)
	if err != nil {
		return in, err
	}
	in.tools = withCLIVersions(in.tools, m)
	if err = readAssets(root, clis, &in); err != nil {
		return in, err
	}
	pub, err := os.ReadFile(k.agent() + ".pub")
	if err != nil {
		return in, err
	}
	in.agentPub = strings.TrimSpace(string(pub))
	known, err := os.ReadFile(k.known())
	if err != nil {
		return in, err
	}
	in.hostKey = strings.TrimSpace(string(known))
	in.macOS = k.readGuestOS()
	dev, err := hostOutput(ctx, r, "/usr/bin/xcode-select", "-p")
	if err != nil {
		return in, err
	}
	in.xcode = filepath.Dir(filepath.Dir(dev)) // .../Xcode.app/Contents/Developer
	if in.xcodeBuild, err = hostOutput(ctx, r, "/usr/bin/plutil", "-extract", "ProductBuildVersion", "raw", "-o", "-",
		filepath.Join(in.xcode, "Contents", "version.plist")); err != nil {
		return in, err
	}
	js, err := hostOutput(ctx, r, "/usr/bin/xcrun", "simctl", "runtime", "list", "-j")
	if err != nil {
		return in, err
	}
	rts, err := parseRuntimes(js)
	if err != nil {
		return in, err
	}
	in.runtimes, err = selectRuntimes(rts, want.runtimes)
	return in, err
}

// readAssets reads the inputs that are emu's own files under root: the guest scripts, omp's settings, cargo's source
// replacement and the session's git attributes; and the agent CLIs' package files from clis, the image/clis a build on
// this host uses (clipin.Active), not root's embedded copy.
func readAssets(root string, clis clipin.Files, in *inputs) error {
	in.clisPackage, in.clisLock = clis.Package, clis.Lock
	for _, f := range []struct {
		dst  *[]byte
		path string
	}{
		{&in.provision, filepath.Join(guestDir, provisionScript)},
		{&in.agent, filepath.Join(guestDir, agentScript)},
		{&in.ompSettings, ompSettingsFile},
		{&in.registryAttributes, registryAttributesFile},
	} {
		b, err := os.ReadFile(filepath.Join(root, f.path))
		if err != nil {
			return err
		}
		*f.dst = b
	}
	var err error
	in.cargoConfig, err = guestCargoConfig(root)
	return err
}

func hostOutput(ctx context.Context, r runner, name string, args ...string) (string, error) {
	var b strings.Builder
	if err := r.run(ctx, name, args, cmdIO{stdout: &b}); err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(b.String()), nil
}

// provisioner runs the guest steps in a booted clone of the base image.
type provisioner struct {
	g     guest
	admin login
	agent login
	in    inputs
	trees map[string]string // the resolved tree of each vm_tools npm and pip package, by name, as installed
	log   *provisionLog     // where the steps' child output goes; nil prints it on emu's stderr
	out   io.Writer         // where a failed step's output tail goes; nil is emu's stderr above the status line
	// tunnel opens the tunnel the npm and pip installs go out through, to the proxy and the registry proxy; nil without
	// one. It is a step of its own, after the guest's pf filter is loaded: the filter passes inbound packets only on a
	// connection whose opening it saw, so it drops a tunnel opened before it and the guest's end stops listening.
	tunnel func(context.Context) error
	// registry is the settings the npm and pip installs run with (provisionRegistry), given with tunnel.
	registry []string
}

// asRoot is provision.sh VERB ARGS under sudo, as the admin.
func asRoot(verb string, args ...string) string {
	return remoteCommand(append([]string{"sudo", "-n", "/bin/bash", guestProvision, verb}, args...)...)
}

// asAdmin is provision.sh VERB without sudo, for the steps that must not run as root.
func asAdmin(verb string) string { return remoteCommand("/bin/bash", guestProvision, verb) }

// agentVerb is agent.sh, streamed on stdin, running VERB ARGS as the agent.
func agentVerb(verb string, args ...string) string {
	return remoteCommand(append([]string{"/bin/bash", "-s", "--", verb}, args...)...)
}

// installProvision writes provision.sh root-owned into the guest, through a temporary renamed into place.
var installProvision = remoteCommand("sudo", "-n", "/bin/sh", "-c", "umask 022 && /bin/mkdir -p "+filepath.Dir(guestProvision)+
	" && /bin/cat >"+guestProvision+".new && /usr/sbin/chown root:wheel "+guestProvision+".new && /bin/chmod 0755 "+
	guestProvision+".new && /bin/mv -f "+guestProvision+".new "+guestProvision)

// step is one provisioning step, named in its progress line and in its error.
type step struct {
	what string
	do   func(context.Context) error
}

// systemSteps are the steps before any install: the guest's settings, accounts and pf filter.
func (p provisioner) systemSteps() []step {
	steps := []step{
		{"install provision.sh", p.root(installProvision, p.in.provision)},
		{"chmod 700 the admin's home", p.root(asRoot("admin-home", p.in.admin), nil)},
		{"search domain, DNS servers and web proxies", p.root(asRoot("network"), nil)},
		{"ad-hoc signing xcconfig", p.root(asRoot("signing"), nil)},
		{"/etc/zshenv proxy and xcconfig variables", p.root(asRoot("zshenv"), nil)},
		{"gemini-cli held-key settings", p.root(asRoot("gemini-settings"), nil)},
		{"omp settings overlay", p.root(asRoot("omp-settings"), p.in.ompSettings)},
		{"cargo source replacement", p.root(asRoot("cargo-config"), p.in.cargoConfig)},
		{"uv.lock's git clean filter attributes", p.root(asRoot("registry-attributes"), p.in.registryAttributes)},
		{"user agent and its ssh key", p.root(asRoot("agent-user", p.in.admin, p.in.agentPub), nil)},
		{"sshd: public keys only, root-owned key files", p.root(asRoot("sshd-config", p.in.admin), nil)},
		{"the agent's desktop login at boot (testmanagerd)", p.root(asRoot("agent-login"), nil)},
		{"the agent's Xcode and SwiftPM caches outside ~/Library", p.root(asRoot("agent-caches"), nil)},
		{"the guest's pf filter: inbound only from the host (guest-to-guest)", p.root(asRoot("guest-pf"), nil)},
	}
	if p.in.uiAutomation {
		steps = append(steps, step{"the display kept awake for UI tests", p.root(asRoot("display-awake"), nil)})
	}
	return steps
}

// run is the provisioning sequence. Each step is idempotent, so a failed run can be repeated on a new clone.
func (p provisioner) run(ctx context.Context) error {
	if p.log != nil {
		p.g.r = logRunner{r: p.g.r, w: p.log}
	}
	steps := p.systemSteps()
	if p.tunnel != nil {
		steps = append(steps, step{"the tunnel to the proxy and the registry proxy for the package installs", p.tunnel})
	}
	steps = append(steps,
		step{"Xcode " + p.in.xcodeBuild, p.xcode},
		step{"Xcode license and first launch", p.root(asRoot("xcode-setup"), nil)})
	for _, r := range p.in.runtimes {
		steps = append(steps, step{r.Platform + " simulator runtime " + r.Version + " (" + r.Build + ")", p.runtime(r)})
	}
	steps = append(steps, step{"the agent's simulator device", p.simulator})
	if _, ok := p.in.newest("watchOS"); ok {
		steps = append(steps, step{"the agent's watch simulator device", p.watch})
	}
	clis := false
	for _, t := range p.in.tools {
		if isAgentCLI(t) {
			clis = true
			continue
		}
		steps = append(steps, step{"tool " + string(t.Kind) + " " + t.Spec(), p.tool(t)})
	}
	if clis {
		steps = append(steps, step{"agent CLIs from image/clis/package-lock.json", p.clis})
	}
	steps = append(steps,
		step{"the golden's manifest", p.root(asRoot("record-manifest"), []byte(p.in.manifest()))},
		step{"the admin's password replaced by one nobody keeps", p.root(asRoot("admin-lock", p.in.admin), nil)},
		step{"golden checks as agent", p.check})
	for i, s := range steps {
		sys.Status("provision [%d/%d]: %s", i+1, len(steps), s.what)
		from := int64(0)
		if p.log != nil {
			from = p.log.begin(s.what)
		}
		if err := sys.InSpan(ctx, "golden.step", s.do); err != nil {
			p.showFailure(from)
			return fmt.Errorf("provision: %s: %w", s.what, err)
		}
	}
	return nil
}

// showFailure prints the last lines a failed step wrote to the log, from offset from, and the log's path.
func (p provisioner) showFailure(from int64) {
	if p.log == nil {
		return
	}
	w := p.out
	if w == nil {
		w = sys.Stderr()
	}
	for _, l := range p.log.tail(from, provisionTailLines) {
		_, _ = fmt.Fprintln(w, l)
	}
	sys.Say(w, sys.NoteLine, "the full output of the provisioning run is in %s", p.log.path)
}

// root runs remote as the admin with script (or nothing) on stdin.
func (p provisioner) root(remote string, stdin []byte) func(context.Context) error {
	return func(ctx context.Context) error {
		c := cmdIO{}
		if stdin != nil {
			c.stdin = strings.NewReader(string(stdin))
		}
		return p.g.ssh(ctx, p.admin, remote, c)
	}
}

// xcode copies the host's Xcode.app into the guest as a tar stream, unless the guest already has the same build.
func (p provisioner) xcode(ctx context.Context) error {
	have, err := p.g.output(ctx, p.admin, asAdmin("xcode-build"))
	if err != nil {
		return err
	}
	if strings.TrimSpace(have) == p.in.xcodeBuild {
		return nil
	}
	sys.Info("provision: copying %s into the guest (about 10 GB)", p.in.xcode)
	return p.g.streamFrom(ctx, p.admin, asRoot("xcode-install"), "/usr/bin/tar", []string{"-C", p.in.xcode, "-cf", "-", "."})
}

// runtime adds one of the host's simulator runtime images to the guest, unless the guest already has that build.
func (p provisioner) runtime(rt runtimeImage) func(context.Context) error {
	return func(ctx context.Context) error {
		js, err := p.g.output(ctx, p.admin, remoteCommand("/usr/bin/xcrun", "simctl", "runtime", "list", "-j"))
		if err != nil {
			return err
		}
		have, err := parseRuntimes(js)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(have, func(r runtimeImage) bool { return r.Build == rt.Build && r.ID == rt.ID }) {
			return nil
		}
		img, err := runtimeDiskImage(rt.Path)
		if err != nil {
			return err
		}
		f, err := os.Open(img)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		sys.Info("provision: copying %s into the guest", img)
		return p.g.ssh(ctx, p.admin, asAdmin("runtime-add"), cmdIO{stdin: f})
	}
}

// runtimeDiskImage is the disk image simctl lists at path: the file itself, or for a runtime the system mounted from a
// MobileAsset, where simctl lists the asset's AssetData directory, the one .dmg directly under its Restore/.
func runtimeDiskImage(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if st.Mode().IsRegular() {
		return path, nil
	}
	dmgs, err := filepath.Glob(filepath.Join(path, "Restore", "*.dmg"))
	if err != nil {
		return "", err
	}
	dmgs = slices.DeleteFunc(dmgs, func(p string) bool {
		st, err := os.Stat(p)
		return err != nil || !st.Mode().IsRegular()
	})
	if len(dmgs) != 1 {
		return "", sys.Errorf("%s: want one disk image in Restore/, found %d", path, len(dmgs))
	}
	return dmgs[0], nil
}

var udidPattern = regexp.MustCompile(`^[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}$`)

// simulator has the agent create its own device, then records its UDID root-owned.
func (p provisioner) simulator(ctx context.Context) error {
	out, err := p.g.capture(ctx, p.agent, agentVerb("simulator", p.in.agentRuntime().ID), strings.NewReader(string(p.in.agent)), guestOutputLimit)
	if err != nil {
		return err
	}
	lines := strings.Fields(out)
	if len(lines) == 0 || !udidPattern.MatchString(lines[len(lines)-1]) {
		return fmt.Errorf("agent.sh simulator printed no UDID: %q", out)
	}
	return p.g.ssh(ctx, p.admin, asRoot("record-simulator", lines[len(lines)-1]), cmdIO{})
}

// watch has the agent create its watch device on the newest watchOS runtime, paired with its iPhone. Like the
// iPhone's UDID, the device's own is only checked for shape: agent.sh finds it again by name.
func (p provisioner) watch(ctx context.Context) error {
	rt, _ := p.in.newest("watchOS")
	out, err := p.g.capture(ctx, p.agent, agentVerb("watch", rt.ID), strings.NewReader(string(p.in.agent)), guestOutputLimit)
	if err != nil {
		return err
	}
	lines := strings.Fields(out)
	if len(lines) == 0 || !udidPattern.MatchString(lines[len(lines)-1]) {
		return fmt.Errorf("agent.sh watch printed no UDID: %q", out)
	}
	return nil
}

func (p provisioner) check(ctx context.Context) error {
	return agentCheck(ctx, p.g, p.agent, p.in.agent, p.in.admin)
}

// agentCheck runs agent.sh check as the agent: the golden checks of design 6, step 5. Its ok:/FAIL: lines go to
// stderr.
func agentCheck(ctx context.Context, g guest, agent login, script []byte, admin string) error {
	return g.ssh(ctx, agent, agentVerb("check", "/Users/"+admin), cmdIO{stdin: strings.NewReader(string(script))})
}

// desktopWait is how many seconds `emu vm doctor` gives the agent's desktop session, which loginwindow starts a few
// seconds into the boot, to come up once the agent's ssh login works.
const desktopWait = 60

// desktopCheck runs agent.sh desktop as the agent: testmanagerd in the desktop session the golden logs the agent in to
// at boot. Only a boot of a provisioned golden has that session, so doctor runs it and provisioning does not. Its
// ok:/FAIL: line goes to stderr.
func desktopCheck(ctx context.Context, g guest, agent login, script []byte) error {
	return g.ssh(ctx, agent, agentVerb("desktop", strconv.Itoa(desktopWait)), cmdIO{stdin: strings.NewReader(string(script))})
}
