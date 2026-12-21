// Package clipin is the per-user override of the agent CLIs' pins (DECISIONS D-556, #240): when `emu run <tool>`
// finds the host's <tool> at another version than image/clis pins, the owner may match it. A match is an overlay of
// image/clis' package.json and package-lock.json, kept in the host's shared state (EMU_HOST_STATE) with the embedded
// files it was made from; the image, the Linux golden and the macOS golden are then built from the overlay instead of
// the embedded files. The embedded pins, image.pin and the published images never see it.
package clipin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/tool"
)

// packages are the npm packages of the four agent CLIs image/clis pins, by tool.
var packages = map[tool.Tool]string{
	tool.ToolClaude: "@anthropic-ai/claude-code",
	tool.ToolCodex:  "@openai/codex",
	tool.ToolGemini: "@google/gemini-cli",
	tool.ToolOmp:    "@oh-my-pi/pi-coding-agent",
}

// BunPackages are the Bun runtime's platform packages image/clis pins as optional dependencies, at one version: omp
// runs on Bun (the image's linux ones, the macOS golden's darwin one).
var BunPackages = []string{"@oven/bun-linux-aarch64", "@oven/bun-linux-x64", "@oven/bun-darwin-aarch64"}

// Tools are the tools whose CLI image/clis pins, in the order emu reports them.
func Tools() []tool.Tool {
	return slices.Sorted(maps.Keys(packages))
}

// Package is t's npm package; ok is false for a tool image/clis does not pin (shell).
func Package(t tool.Tool) (string, bool) {
	p, ok := packages[t]
	return p, ok
}

// ParseTool is the tool name s names, refused unless image/clis pins its CLI.
func ParseTool(s string) (tool.Tool, error) {
	t := tool.Tool(s)
	if _, ok := packages[t]; !ok {
		return "", fmt.Errorf("%q is not a tool whose CLI emu pins (%s)", s, strings.Join(toolNames(), ", "))
	}
	return t, nil
}

func toolNames() []string {
	var names []string
	for _, t := range Tools() {
		names = append(names, string(t))
	}
	return names
}

// ValidVersion reports whether v is an exact npm version (policy.IsNPMVersion): never a range, "*", a tag, a file:
// path or a git URL, any of which would resolve code nobody pinned.
func ValidVersion(v string) bool { return policy.IsNPMVersion(v) }

// Compare orders two valid versions by semver precedence: -1, 0 or 1. A prerelease is below its release; build
// metadata (+...) is ignored.
func Compare(a, b string) int {
	a, _, _ = strings.Cut(a, "+")
	b, _, _ = strings.Cut(b, "+")
	ac, apre, _ := strings.Cut(a, "-")
	bc, bpre, _ := strings.Cut(b, "-")
	as, bs := strings.Split(ac, "."), strings.Split(bc, ".")
	for i := range min(len(as), len(bs)) {
		if c := compareIdent(as[i], bs[i], true); c != 0 {
			return c
		}
	}
	switch {
	case apre == bpre:
		return 0
	case apre == "":
		return 1
	case bpre == "":
		return -1
	}
	ap, bp := strings.Split(apre, "."), strings.Split(bpre, ".")
	for i := range min(len(ap), len(bp)) {
		if c := compareIdent(ap[i], bp[i], false); c != 0 {
			return c
		}
	}
	return cmpInt(len(ap), len(bp))
}

// compareIdent orders two dot-separated identifiers: numerically when both are numbers (always for a release's),
// a number below a word, words by bytes.
func compareIdent(a, b string, numeric bool) int {
	an, aerr := strconv.ParseUint(a, 10, 64)
	bn, berr := strconv.ParseUint(b, 10, 64)
	switch {
	case aerr == nil && berr == nil:
		return cmpInt(an, bn)
	case numeric || aerr == nil:
		return -1
	case berr == nil:
		return 1
	}
	return strings.Compare(a, b)
}

func cmpInt[T int | uint64](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Files are image/clis' package.json and package-lock.json: the embedded ones, or an overlay's.
type Files struct {
	Package, Lock []byte
}

// Embedded is the binary's image/clis.
func Embedded() (Files, error) {
	var f Files
	var err error
	if f.Package, err = fs.ReadFile(shipped.Assets, "image/clis/package.json"); err != nil {
		return f, err
	}
	f.Lock, err = fs.ReadFile(shipped.Assets, "image/clis/package-lock.json")
	return f, err
}

// Digest identifies f: an overlay records the embedded files' digest it was made from, so an emu whose image/clis
// changed since sets it aside.
func (f Files) Digest() string {
	h := sha256.New()
	for _, b := range [][]byte{f.Package, f.Lock} {
		h.Write(strconv.AppendInt(nil, int64(len(b)), 10))
		h.Write([]byte{':'})
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Manifest is image/clis/package.json's pins, checked: the four CLIs' packages as dependencies and the Bun platform
// packages as optional dependencies, each at an exact version, and nothing else.
type Manifest struct {
	Dependencies         map[string]string `json:"dependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
}

// ParseManifest reads and checks package.json b.
func ParseManifest(b []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("package.json: %w", err)
	}
	if err := checkPins(m.Dependencies, slices.Collect(maps.Values(packages))); err != nil {
		return m, fmt.Errorf("package.json dependencies: %w", err)
	}
	if err := checkPins(m.OptionalDependencies, BunPackages); err != nil {
		return m, fmt.Errorf("package.json optionalDependencies: %w", err)
	}
	return m, nil
}

// checkPins refuses pins unless it names exactly names, each at a valid version.
func checkPins(pins map[string]string, names []string) error {
	if len(pins) != len(names) {
		return fmt.Errorf("names %d packages, not the %d emu pins", len(pins), len(names))
	}
	for _, n := range names {
		v, ok := pins[n]
		switch {
		case !ok:
			return fmt.Errorf("%s is missing", n)
		case !ValidVersion(v):
			return fmt.Errorf("%s is at %q, not an exact version", n, v)
		}
	}
	return nil
}

// Version is the version m pins t's CLI at, "" for a tool it does not pin.
func (m Manifest) Version(t tool.Tool) string { return m.Dependencies[packages[t]] }

// Bun is the version m pins the first Bun platform package at; a match keeps the three at one version.
func (m Manifest) Bun() string { return m.OptionalDependencies[BunPackages[0]] }

// SetVersion is package.json b with t's dependency at v, its other bytes kept: an overlay's package.json differs from
// the embedded one only in the versions a match changed.
func SetVersion(b []byte, pkg, v string) ([]byte, error) {
	m, err := ParseManifest(b)
	if err != nil {
		return nil, err
	}
	old, ok := m.Dependencies[pkg]
	if !ok {
		old, ok = m.OptionalDependencies[pkg]
	}
	if !ok {
		return nil, fmt.Errorf("package.json pins no %s", pkg)
	}
	if !ValidVersion(v) {
		return nil, fmt.Errorf("%s %q is not an exact version", pkg, v)
	}
	from, to := []byte(strconv.Quote(pkg)+": "+strconv.Quote(old)), []byte(strconv.Quote(pkg)+": "+strconv.Quote(v))
	if bytes.Count(b, from) != 1 {
		return nil, fmt.Errorf("package.json names %s at %s other than once as `%s`", pkg, old, from)
	}
	return bytes.Replace(b, from, to, 1), nil
}
