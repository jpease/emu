package clipin

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/tool"
)

// NPMRegistry is the registry every resolved URL of a lock emu builds from names: the one emu's registry proxy serves
// and `npm ci` in the image and the golden is pointed at through it.
const NPMRegistry = "https://registry.npmjs.org/"

// lockScript is the generator run in the build environment (lockgen.js).
//
//go:embed lockgen.js
var lockScript string

// Generator is a build environment that runs Node: a container of the image's pinned Node on a Linux host, the build
// VM on macOS (D-556). The host itself never runs npm.
type Generator interface {
	// Registry is the npm registry URL npm reaches there: NPMRegistry, or emu's registry proxy in front of it.
	Registry() string
	// Node runs `node -e script` there with stdin on its standard input and returns its standard output.
	Node(ctx context.Context, script string, stdin []byte) ([]byte, error)
}

// nodeImageArg is image/Dockerfile's pin of the Node image the image takes npm from.
var nodeImageArg = regexp.MustCompile(`(?m)^ARG NODE_IMAGE=(\S+@sha256:[0-9a-f]{64})\s*$`)

// NodeImage is the Node image image/Dockerfile in the image/ tree fsys pins by digest: the lock is generated with the
// npm the image installs the CLIs with.
func NodeImage(fsys fs.FS) (string, error) {
	df, err := fs.ReadFile(fsys, "Dockerfile")
	if err != nil {
		return "", err
	}
	m := nodeImageArg.FindSubmatch(df)
	if m == nil {
		return "", errors.New("image/Dockerfile pins no NODE_IMAGE by digest")
	}
	return string(m[1]), nil
}

// MatchError is why a match was refused: emu run says this and asks before running the version it would have run.
type MatchError struct{ Why string }

func (e MatchError) Error() string { return e.Why }

func refuse(format string, a ...any) error { return MatchError{Why: fmt.Sprintf(format, a...)} }

// genRequest and genResult are lockScript's input and output. Cutoff maps a package to the versions of it whose
// publish times --before must admit; Published is keyed "name@version".
type genRequest struct {
	Package  string              `json:"package"`
	Lock     string              `json:"lock"`
	Registry string              `json:"registry"`
	Cutoff   map[string][]string `json:"cutoff"`
}

type genResult struct {
	Lock      string            `json:"lock"`
	Published map[string]string `json:"published"`
	Missing   string            `json:"missing"`
	Error     string            `json:"error"`
}

// generate runs npm in gen on pkg, starting from lock, with --before at the latest publish time of cutoff's
// versions, and returns the lock it wrote with every resolved URL naming NPMRegistry.
func generate(ctx context.Context, gen Generator, pkg, lock []byte, cutoff map[string][]string) ([]byte, error) {
	in, err := json.Marshal(genRequest{Package: string(pkg), Lock: string(lock), Registry: gen.Registry(), Cutoff: cutoff})
	if err != nil {
		return nil, err
	}
	out, err := gen.Node(ctx, lockScript, in)
	if err != nil {
		return nil, refuse("generating the lock in the build environment failed: %v", err)
	}
	var r genResult
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, refuse("the build environment's lock generator answered %q, not its result", truncate(out))
	}
	switch {
	case r.Missing != "":
		return nil, refuse("npm has no %s", r.Missing)
	case r.Error != "":
		return nil, refuse("npm failed in the build environment: %s", strings.TrimSpace(r.Error))
	case r.Lock == "":
		return nil, refuse("the build environment's npm wrote no lock")
	}
	return rewriteRegistry([]byte(r.Lock), gen.Registry()), nil
}

func truncate(b []byte) string {
	if len(b) > 200 {
		return string(b[:200]) + "..."
	}
	return string(b)
}

// rewriteRegistry is lock with each resolved URL under registry (emu's registry proxy) put under NPMRegistry: npm
// records the URL it fetched from, and the proxy serves registry.npmjs.org's tarballs under the same paths. The
// integrity values, which npm ci checks, do not change.
func rewriteRegistry(lock []byte, registry string) []byte {
	if registry == NPMRegistry || registry == "" {
		return lock
	}
	if !strings.HasSuffix(registry, "/") {
		registry += "/"
	}
	return bytes.ReplaceAll(lock, []byte(`"resolved": "`+registry), []byte(`"resolved": "`+NPMRegistry))
}

// Match is the image/clis a match of t at version v makes on top of cur (the active one): package.json with t at v,
// and a lock gen generates from cur's lock, checked (checkMatch). With omp, a Bun below the new omp's engines.bun
// floor moves to it, all three platform packages at once. diff is what the lock changes. Every refusal is a
// MatchError; nothing is written.
func Match(ctx context.Context, gen Generator, cur Active, t tool.Tool, v string) (a Active, diff LockDiff, err error) {
	pkgName, ok := packages[t]
	if !ok {
		return a, diff, refuse("%s is not a tool whose CLI emu pins", t)
	}
	if !ValidVersion(v) {
		return a, diff, refuse("%q is not an exact version", v)
	}
	pkg, err := SetVersion(cur.Package, pkgName, v)
	if err != nil {
		return a, diff, err
	}
	// The platform packages can be published after the package that lists them, and npm silently leaves out an
	// optional dependency newer than --before.
	cutoff := map[string][]string{pkgName: {v}}
	for _, p := range platformPins(t, v) {
		cutoff[p.name] = append(cutoff[p.name], p.version)
	}
	lock, err := generate(ctx, gen, pkg, cur.Lock, cutoff)
	if err != nil {
		return a, diff, err
	}
	if t == tool.ToolOmp {
		moved, err := bunFor(pkg, lock, pkgName)
		if err != nil {
			return a, diff, err
		}
		if moved != nil {
			pkg = moved
			// The cutoff also admits the Bun floor's platform packages: a floor released after this omp would
			// otherwise be outside --before.
			m, err := ParseManifest(pkg)
			if err != nil {
				return a, diff, err
			}
			for _, p := range BunPackages {
				cutoff[p] = []string{m.Bun()}
			}
			if lock, err = generate(ctx, gen, pkg, lock, cutoff); err != nil {
				return a, diff, err
			}
		}
	}
	f := Files{Package: pkg, Lock: lock}
	if err := checkMatch(f, t, v); err != nil {
		return a, diff, err
	}
	if a, err = Pending(cur.Embedded, cur.Files, f); err != nil {
		return a, diff, refuse("%v", err)
	}
	diff, err = Diff(cur.Lock, lock)
	return a, diff, err
}

// bunFor is package.json pkg with the three Bun platform packages moved to the floor of the engines.bun range that
// the new omp (ompName's entry in lock) declares, when the pinned Bun is below it; nil when it satisfies the range or
// omp declares none. A range emu cannot read, or one the pinned Bun is above, is a refusal.
func bunFor(pkg, lock []byte, ompName string) ([]byte, error) {
	l, err := parseLock(lock)
	if err != nil {
		return nil, refuse("%v", err)
	}
	rng := l.Packages["node_modules/"+ompName].Engines["bun"]
	if rng == "" {
		return nil, nil
	}
	m, err := ParseManifest(pkg)
	if err != nil {
		return nil, err
	}
	bun := m.Bun()
	ok, err := satisfies(bun, rng)
	if err != nil {
		return nil, refuse("the matched omp needs Bun %q, which emu cannot read: %v", rng, err)
	}
	if ok {
		return nil, nil
	}
	floor, found := rangeFloor(rng)
	if !found || Compare(floor, bun) <= 0 {
		return nil, refuse("the matched omp needs Bun %s, and emu pins Bun %s above what that allows", rng, bun)
	}
	for _, p := range BunPackages {
		if pkg, err = SetVersion(pkg, p, floor); err != nil {
			return nil, err
		}
	}
	return pkg, nil
}

// platforms are the platforms an artifact installs a CLI for: the image's two Linux ones and the macOS golden's.
var platforms = []string{"linux-arm64", "linux-x64", "darwin-arm64"}

// platformPin is one platform package of a matched CLI: the lock entry parent lists dep with spec as an optional
// dependency, and the lock holds dep, which the registry publishes as name at version.
type platformPin struct{ parent, dep, spec, name, version string }

// platformPins are the platform packages t at v installs, one per platforms; none for a tool that has none.
// claude-code's are packages of their own at v (its install script, the one D-018 lets run, puts the native binary in
// place from them), codex's are versions v-PLATFORM of codex itself under an alias, and omp's are those of its
// pi-natives dependency at v.
func platformPins(t tool.Tool, v string) []platformPin {
	parent := packages[t]
	switch t {
	case tool.ToolClaude, tool.ToolCodex:
	case tool.ToolOmp:
		parent = "@oh-my-pi/pi-natives"
	default:
		return nil
	}
	pins := make([]platformPin, len(platforms))
	for i, p := range platforms {
		dep := parent + "-" + p
		pins[i] = platformPin{parent: parent, dep: dep, spec: v, name: dep, version: v}
		if t == tool.ToolCodex {
			pins[i].name, pins[i].version = parent, v+"-"+p
			pins[i].spec = "npm:" + parent + "@" + pins[i].version
		}
	}
	return pins
}

// checkMatch refuses a match's files unless: checkFiles passes (a lockfileVersion 3 lock pinning what package.json
// does); the lock installs t at v; every package but the root is a registry package (no link to a local path) with
// an integrity value, resolved under NPMRegistry; and each of platformPins is listed as an optional dependency and
// held by the lock at its version.
func checkMatch(f Files, t tool.Tool, v string) error {
	if _, err := checkFiles(f); err != nil {
		return refuse("%v", err)
	}
	l, err := parseLock(f.Lock)
	if err != nil {
		return refuse("%v", err)
	}
	name := packages[t]
	if got := l.Packages["node_modules/"+name].Version; got != v {
		return refuse("the generated lock installs %s %q, not %s", name, got, v)
	}
	for p, e := range l.Packages {
		if p == "" {
			continue
		}
		if e.Link {
			return refuse("the generated lock links %s to a local path", p)
		}
		if e.Integrity == "" {
			return refuse("the generated lock has no integrity value for %s", p)
		}
		if !strings.HasPrefix(e.Resolved, NPMRegistry) {
			return refuse("the generated lock resolves %s from %q, not %s", p, e.Resolved, NPMRegistry)
		}
	}
	for _, p := range platformPins(t, v) {
		parent := l.Packages["node_modules/"+p.parent]
		if parent.OptionalDependencies[p.dep] != p.spec {
			return refuse("%s %s does not list %s at %s", p.parent, v, p.dep, p.spec)
		}
		if got := l.Packages["node_modules/"+p.dep].Version; got != p.version {
			return refuse("the generated lock holds %s %q, not %s", p.dep, got, p.version)
		}
	}
	return nil
}

// LockDiff is a lock's change at package level, each list sorted: packages added and removed ("name version"),
// changed ("name old -> new"), and those added or changed that run an install script (npm ci runs none, and the
// image and the golden run only claude-code's, D-018; a new one is shown so the owner sees it).
type LockDiff struct {
	Added, Removed, Changed, Scripts []string
}

// Diff is the package-level change from lock old to lock new.
func Diff(old, new []byte) (LockDiff, error) {
	var d LockDiff
	ol, err := parseLock(old)
	if err != nil {
		return d, err
	}
	nl, err := parseLock(new)
	if err != nil {
		return d, err
	}
	for _, p := range slices.Sorted(maps.Keys(nl.Packages)) {
		if p == "" {
			continue
		}
		n := nl.Packages[p]
		name := strings.TrimPrefix(p, "node_modules/")
		o, had := ol.Packages[p]
		switch {
		case !had:
			d.Added = append(d.Added, name+" "+n.Version)
		case o.Version != n.Version || o.Integrity != n.Integrity:
			d.Changed = append(d.Changed, name+" "+o.Version+" -> "+n.Version)
		default:
			continue
		}
		if n.HasInstallScript && (!had || !o.HasInstallScript) {
			d.Scripts = append(d.Scripts, name+" "+n.Version)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ol.Packages)) {
		if _, ok := nl.Packages[p]; !ok && p != "" {
			d.Removed = append(d.Removed, strings.TrimPrefix(p, "node_modules/")+" "+ol.Packages[p].Version)
		}
	}
	return d, nil
}

// diffShown is how many names of each list String prints before it counts the rest.
const diffShown = 15

// String is d for the terminal: the counts, then each list, the long ones cut.
func (d LockDiff) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "lock: %d added, %d removed, %d changed", len(d.Added), len(d.Removed), len(d.Changed))
	for _, l := range []struct {
		what  string
		names []string
	}{{"changed", d.Changed}, {"added", d.Added}, {"removed", d.Removed}} {
		for i, n := range l.names {
			if i == diffShown {
				fmt.Fprintf(&b, "\n  ... and %d more %s", len(l.names)-diffShown, l.what)
				break
			}
			fmt.Fprintf(&b, "\n  %s %s", l.what, n)
		}
	}
	for _, n := range d.Scripts {
		fmt.Fprintf(&b, "\n  new install script (not run: --ignore-scripts): %s", n)
	}
	return b.String()
}

// comparator is one term of a semver range: op and a full version.
var comparator = regexp.MustCompile(`^(>=|<=|>|<|=|\^|~)?v?([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?)$`)

// satisfies reports whether v is in the range rng: alternatives joined by "||", each a space-separated set of
// comparators (>=, >, <=, <, =, ^, ~ or a bare version, each with a full x.y.z). Any other form is an error.
func satisfies(v, rng string) (bool, error) {
	for _, alt := range strings.Split(rng, "||") {
		fields := strings.Fields(alt)
		if len(fields) == 0 {
			return false, errors.New("an empty alternative")
		}
		all := true
		for _, f := range fields {
			ok, err := meets(v, f)
			if err != nil {
				return false, err
			}
			all = all && ok
		}
		if all {
			return true, nil
		}
	}
	return false, nil
}

// meets reports whether v meets the one comparator f.
func meets(v, f string) (bool, error) {
	m := comparator.FindStringSubmatch(f)
	if m == nil {
		return false, fmt.Errorf("%q is not a comparator emu reads", f)
	}
	c := Compare(v, m[2])
	switch m[1] {
	case ">=":
		return c >= 0, nil
	case ">":
		return c > 0, nil
	case "<=":
		return c <= 0, nil
	case "<":
		return c < 0, nil
	case "^", "~":
		return c >= 0 && Compare(v, upper(m[1], m[2])) < 0, nil
	}
	return c == 0, nil
}

// upper is the exclusive upper bound of ^base or ~base.
func upper(op, base string) string {
	core, _, _ := strings.Cut(base, "-")
	p := strings.Split(core, ".")
	var n [3]int
	for i := range n {
		n[i], _ = strconv.Atoi(p[i]) // comparator's pattern admits only digits here
	}
	switch {
	case op == "~":
		return fmt.Sprintf("%d.%d.0", n[0], n[1]+1)
	case n[0] > 0:
		return fmt.Sprintf("%d.0.0", n[0]+1)
	case n[1] > 0:
		return fmt.Sprintf("0.%d.0", n[1]+1)
	}
	return fmt.Sprintf("0.0.%d", n[2]+1)
}

// rangeFloor is the lowest version of the first alternative of rng that has an inclusive lower bound (>=, =, ^, ~ or
// a bare version) and admits it.
func rangeFloor(rng string) (string, bool) {
	for _, alt := range strings.Split(rng, "||") {
		floor := ""
		for _, f := range strings.Fields(alt) {
			m := comparator.FindStringSubmatch(f)
			if m == nil || m[1] == ">" || m[1] == "<" || m[1] == "<=" {
				continue
			}
			if floor == "" || Compare(m[2], floor) > 0 {
				floor = m[2]
			}
		}
		if ok, err := satisfies(floor, alt); floor != "" && err == nil && ok {
			return floor, true
		}
	}
	return "", false
}
