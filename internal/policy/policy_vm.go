package policy

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// vmDoc is the global-only keys of the VM images (#98, #99) and the Linux VM route (D-400). They are host-owned and
// never read from a repo: a [repo] table that names one is refused as an unknown key.
type vmDoc struct {
	VMRuntimes []string    `toml:"vm_runtimes"`
	VMTools    []vmToolDoc `toml:"vm_tools"`
	LinuxRoute *string     `toml:"linux_route"`
	LinuxVMMem *string     `toml:"linux_vm_mem"`
}

// The linux_route values (D-400): where the Linux route runs a session.
const (
	LinuxRouteContainer = "container" // a container in Docker Desktop's VM, the default
	LinuxRouteVM        = "vm"        // a Linux VM of its own, cloned from emu's Linux golden
)

// parseLinuxVM checks the global linux_route and linux_vm_mem keys (D-400, D-402).
func (p *Policy) parseLinuxVM(name string, d vmDoc) []error {
	var errs []error
	if d.LinuxRoute != nil {
		switch *d.LinuxRoute {
		case LinuxRouteContainer:
		case LinuxRouteVM:
			p.LinuxVMRoute = true
		default:
			errs = append(errs, fmt.Errorf("%s: linux_route: must be %q or %q, got %q", name, LinuxRouteContainer, LinuxRouteVM, *d.LinuxRoute))
		}
	}
	if d.LinuxVMMem != nil {
		m, err := sys.ParseMem(*d.LinuxVMMem)
		if err != nil || m < sys.Mem(sys.GiB) {
			errs = append(errs, fmt.Errorf("%s: linux_vm_mem: must be a size of at least 1g, such as \"24g\", got %q", name, *d.LinuxVMMem))
		} else {
			p.LinuxVMMem = m
		}
	}
	return errs
}

// LinuxSettings are linux_route and linux_vm_mem as `emu policy show` prints them.
func (p *Policy) LinuxSettings() []Effective {
	route := Effective{"linux_route", LinuxRouteContainer, FromDefault}
	if p.LinuxVMRoute {
		route = Effective{"linux_route", LinuxRouteVM, FromGlobal}
	}
	mem := Effective{"linux_vm_mem", "(unset: half the host's memory)", FromDefault}
	if p.LinuxVMMem > 0 {
		mem = Effective{"linux_vm_mem", p.LinuxVMMem.String(), FromGlobal}
	}
	return []Effective{route, mem}
}

// vmToolDoc is one [[vm_tools]] table as written.
type vmToolDoc struct {
	Name    string    `toml:"name"`
	Version string    `toml:"version"`
	Kind    string    `toml:"kind"`
	URL     string    `toml:"url"`
	SHA256  string    `toml:"sha256"`
	Bin     []string  `toml:"bin"`
	Check   *[]string `toml:"check"`
	Scripts bool      `toml:"install_scripts"`
}

// VMToolKind is how a guest tool is fetched and installed.
type VMToolKind string

const (
	// VMToolArchive is a release file (a .zip, a tar, or a bare executable) the host downloads and checks against
	// its sha256 before it enters the guest.
	VMToolArchive VMToolKind = "archive"
	// VMToolNPM is an npm package at an exact version, installed in the guest with the tool set's npm.
	VMToolNPM VMToolKind = "npm"
	// VMToolPip is a PyPI package at an exact version, installed in its own venv of the guest's python3.
	VMToolPip VMToolKind = "pip"
)

// VMTool is one pinned entry of the golden's tool set, installed root-owned so the agent cannot replace it.
type VMTool struct {
	Name    string
	Version string
	Kind    VMToolKind
	URL     string   // archive only: an https URL
	SHA256  string   // archive only: the file's digest, lower-case hex
	Bin     []string // archive: paths inside the archive; npm, pip: command names. Each is linked into /usr/local/bin
	Check   []string // the version probe's arguments (default --version); its output must contain Version
	// Scripts (install_scripts, npm and pip only) lets the package's own install or build script run at
	// provisioning, as the unprivileged build account; its dependencies' scripts never run (#201).
	Scripts bool
}

// Spec is the entry as `emu policy show` and the golden's manifest print it.
func (t VMTool) Spec() string { return t.Name + "@" + t.Version }

// specWithScripts is Spec, marked when the package's install script runs.
func (t VMTool) specWithScripts() string {
	if t.Scripts {
		return t.Spec() + "(install_scripts)"
	}
	return t.Spec()
}

var (
	vmRuntimePattern = regexp.MustCompile(`^((iOS|watchOS|tvOS|visionOS) )?[0-9]+\.[0-9]+(\.[0-9]+)?$`)
	vmToolName       = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	npmName          = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]{0,127}$`)
	vmToolVersion    = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*([-+][0-9A-Za-z.-]+)?$`)
	npmVersion       = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$`)
	sha256Hex        = regexp.MustCompile(`^[0-9a-f]{64}$`)
	commandName      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
	checkArg         = regexp.MustCompile(`^-{0,2}[A-Za-z0-9][A-Za-z0-9._=-]*$`)
)

// parseVM checks the VM keys into p.
func (p *Policy) parseVM(name string, d vmDoc) []error {
	var errs []error
	if d.VMRuntimes != nil {
		rts, err := parseVMRuntimes(d.VMRuntimes)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: vm_runtimes: %w", name, err))
		}
		p.VMRuntimes = rts
	}
	bins := map[string]string{}
	for i, t := range d.VMTools {
		tool, err := parseVMTool(t)
		if err == nil && slices.ContainsFunc(p.VMTools, func(o VMTool) bool { return o.Name == tool.Name }) {
			err = fmt.Errorf("%s is listed twice", tool.Name)
		}
		if err == nil {
			err = claimBins(bins, tool)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: vm_tools[%d]: %w", name, i, err))
			continue
		}
		p.VMTools = append(p.VMTools, tool)
	}
	return append(errs, p.parseLinuxVM(name, d)...)
}

// parseVMRuntimes checks the simulator runtime entries: "[PLATFORM ]MAJOR.MINOR[.PATCH]" with PLATFORM iOS, watchOS,
// tvOS or visionOS (a bare version is iOS), each runtime once.
func parseVMRuntimes(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("empty; leave it unset for the host's newest ready iOS runtime")
	}
	var seen []string
	for _, v := range in {
		if !vmRuntimePattern.MatchString(v) {
			return nil, fmt.Errorf("%q is not a runtime such as \"27.2\" or \"watchOS 27.2\" (platforms iOS, watchOS, tvOS, visionOS)", v)
		}
		platform, version := SplitVMRuntime(v)
		key := platform + " " + version
		if slices.Contains(seen, key) {
			return nil, fmt.Errorf("%q is listed twice", v)
		}
		seen = append(seen, key)
	}
	return slices.Clone(in), nil
}

// SplitVMRuntime splits a vm_runtimes entry into its platform and version; a bare version is iOS.
func SplitVMRuntime(entry string) (platform, version string) {
	if p, v, ok := strings.Cut(entry, " "); ok {
		return p, v
	}
	return "iOS", entry
}

// parseVMTool checks one entry: an exact version, and for an archive an https URL with its sha256. An unpinned entry
// (no version, a range, "latest", no digest) is refused.
func parseVMTool(d vmToolDoc) (VMTool, error) {
	t := VMTool{Name: d.Name, Version: d.Version, Kind: VMToolKind(d.Kind), URL: d.URL, SHA256: d.SHA256,
		Bin: d.Bin, Check: []string{"--version"}, Scripts: d.Scripts}
	if t.Kind == "" {
		t.Kind = VMToolArchive
	}
	if d.Check != nil {
		t.Check = *d.Check
	}
	for _, a := range t.Check {
		if !checkArg.MatchString(a) {
			return t, fmt.Errorf("%s: check argument %q: letters, digits and . _ = - only", t.Name, a)
		}
	}
	if len(t.Bin) == 0 {
		return t, fmt.Errorf("%s: bin is empty: name the commands the tool puts on the agent's PATH", t.Name)
	}
	switch t.Kind {
	case VMToolArchive:
		return t, checkArchive(t)
	case VMToolNPM, VMToolPip:
		return t, checkPackage(t)
	}
	return t, fmt.Errorf("%s: kind %q: want archive, npm or pip", t.Name, d.Kind)
}

func checkArchive(t VMTool) error {
	if !vmToolName.MatchString(t.Name) {
		return fmt.Errorf("name %q: lower-case letters, digits and . _ - only", t.Name)
	}
	if !vmToolVersion.MatchString(t.Version) {
		return fmt.Errorf("%s: version %q is not an exact version", t.Name, t.Version)
	}
	if !httpsURL(t.URL) {
		return fmt.Errorf("%s: url %q is not an https URL", t.Name, t.URL)
	}
	if t.Scripts {
		return fmt.Errorf("%s: install_scripts is for npm and pip packages; an archive runs no install script", t.Name)
	}
	if !sha256Hex.MatchString(t.SHA256) {
		return fmt.Errorf("%s: sha256 %q is not 64 lower-case hex digits: an archive is pinned by its digest", t.Name, t.SHA256)
	}
	for _, b := range t.Bin {
		if !inArchive(b) {
			return fmt.Errorf("%s: bin %q is not a relative path inside the archive", t.Name, b)
		}
	}
	if ArchiveFormat(t.URL) == "" && len(t.Bin) != 1 {
		return fmt.Errorf("%s: a URL that is not a .zip or tar is one executable: bin names exactly its command", t.Name)
	}
	return nil
}

func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && !strings.ContainsAny(s, " \t\n'\"\\")
}

// inArchive reports whether b is a clean relative path that stays inside the archive and ends in a command name.
func inArchive(b string) bool {
	return !path.IsAbs(b) && path.Clean(b) == b && b != ".." && !strings.HasPrefix(b, "../") && commandName.MatchString(path.Base(b))
}

func checkPackage(t VMTool) error {
	name, version := vmToolName, vmToolVersion
	if t.Kind == VMToolNPM {
		name, version = npmName, npmVersion
	}
	if !name.MatchString(t.Name) {
		return fmt.Errorf("name %q is not a %s package name", t.Name, t.Kind)
	}
	if !version.MatchString(t.Version) {
		return fmt.Errorf("%s: version %q is not an exact version", t.Name, t.Version)
	}
	if t.URL != "" || t.SHA256 != "" {
		return fmt.Errorf("%s: url and sha256 are for archives; a %s package is pinned by its exact version", t.Name, t.Kind)
	}
	for _, b := range t.Bin {
		if !commandName.MatchString(b) {
			return fmt.Errorf("%s: bin %q is not a command name", t.Name, b)
		}
	}
	return nil
}

// claimBins refuses a command two entries would both link into /usr/local/bin.
func claimBins(seen map[string]string, t VMTool) error {
	for _, b := range t.Bin {
		c := path.Base(b)
		if other, ok := seen[c]; ok {
			return fmt.Errorf("%s: command %s is also %s's", t.Name, c, other)
		}
		seen[c] = t.Name
	}
	return nil
}

// ArchiveFormat is how provisioning unpacks a release file, from its URL's name: "zip", "tar", or "" for a bare
// executable.
func ArchiveFormat(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	n := strings.ToLower(path.Base(u.Path))
	switch {
	case strings.HasSuffix(n, ".zip"):
		return "zip"
	case strings.HasSuffix(n, ".tar"), strings.HasSuffix(n, ".tar.gz"), strings.HasSuffix(n, ".tgz"),
		strings.HasSuffix(n, ".tar.xz"), strings.HasSuffix(n, ".txz"), strings.HasSuffix(n, ".tar.bz2"):
		return "tar"
	}
	return ""
}

// VMSettings are the global VM keys as `emu policy show` prints them.
func (p *Policy) VMSettings() []Effective {
	out := []Effective{p.VMDirSetting()}
	if len(p.VMRuntimes) == 0 {
		out = append(out, Effective{"vm_runtimes", "(unset: the host's newest ready iOS runtime)", FromDefault})
	} else {
		out = append(out, Effective{"vm_runtimes", strings.Join(p.VMRuntimes, " "), FromGlobal})
	}
	if len(p.VMTools) == 0 {
		return append(out, Effective{"vm_tools", "(none)", FromDefault})
	}
	specs := make([]string, len(p.VMTools))
	for i, t := range p.VMTools {
		specs[i] = string(t.Kind) + ":" + t.specWithScripts()
	}
	return append(out, Effective{"vm_tools", strings.Join(specs, " "), FromGlobal})
}
