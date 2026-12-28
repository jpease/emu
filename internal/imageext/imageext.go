// Package imageext is the per-repo image extension (#75, #87, #95): a Dockerfile and a pins record the host owner
// keeps under the config directory, never in a repo, built on the base image as emu-<name>:latest by
// `emu build <name>` and run by the container sessions of every repo whose policy table says image = "<name>".
package imageext

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/sys"
)

// Name is an image extension's name: lowercase letters and digits in dash-separated words, so emu-<name> is a
// valid Docker repository name.
type Name string

const maxNameLen = 40

var nameShape = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// Targets of `emu build` besides an extension's name (DECISIONS D-120); no extension may take one.
const (
	TargetAll     = "all"     // the base image, then every defined extension
	TargetBase    = "base"    // the base image and emu's helper images
	TargetRefresh = "refresh" // whatever of those emu built before and is out of date
)

// IsTarget reports whether s names an emu build target rather than an extension.
func IsTarget(s string) bool { return s == TargetAll || s == TargetBase || s == TargetRefresh }

// reservedNames are extension names whose emu-<name> repository emu uses for its own images (the key forwarder, the
// MCP gateway and the Go module proxy, whose other tags emu build deletes).
var reservedNames = []string{"keyproxy", "mcpgw", "goproxy"}

// ParseName checks s as an extension name.
func ParseName(s string) (Name, error) {
	if IsTarget(s) {
		return "", fmt.Errorf("bad image name %q: emu build %s is a build target, not an extension", s, s)
	}
	if slices.Contains(reservedNames, s) {
		return "", fmt.Errorf("bad image name %q: emu-%s is an image emu builds for itself", s, s)
	}
	if len(s) > maxNameLen || !nameShape.MatchString(s) {
		return "", fmt.Errorf("bad image name %q: lowercase letters and digits in dash-separated words, at most %d characters", s, maxNameLen)
	}
	return Name(s), nil
}

// repoPrefix starts the local repository of every extension's image: emu- for the default instance, emu-NAME.emu- for
// a named one (instance.Image), which no default-instance extension's repository starts with.
func repoPrefix() string { return instance.Image("emu-") }

// StagingTag is where `emu build n` builds; the image becomes Tag only after the checks on it pass.
func (n Name) StagingTag() string { return repoPrefix() + string(n) + ":" + StagingTagName }

// StagingTagName is the tag part of every StagingTag.
const StagingTagName = "building"

// Tag is the image `emu build n` builds and the sessions of a repo using n run.
func (n Name) Tag() string { return repoPrefix() + string(n) + ":latest" }

// The extension's files and the labels emu build sets on its image.
const (
	DirName        = "images"      // <config dir>/images/<name>/ holds one extension each
	DockerfileName = "Dockerfile"  // starts with ARG BASE; its final stage is FROM ${BASE}
	PinsName       = "pins"        // NAME=VALUE lines: build arguments, also recorded as labels
	BuildHostsName = "build-hosts" // optional: hosts its build may reach on macOS, one per line; no session does
	BaseArg        = "BASE"        // the build argument naming the base image
	LabelImage     = "emu.image"   // the extension's name
	LabelBase      = "emu.base"    // the base image's ID when it was built
	LabelDef       = "emu.def"     // DefDigest of the extension's directory when it was built
	LabelPin       = "emu.pin."    // followed by the pin's NAME; its VALUE
)

// Dir is where the extension n is defined: <configDir>/images/<n>.
func Dir(configDir string, n Name) string { return filepath.Join(configDir, DirName, string(n)) }

// Defined lists the directory names under <configDir>/images/, in lexical order: the extensions the owner has defined,
// which `emu build all` rebuilds. Names are not checked here (ParseName); files beside the directories are not
// extensions. No images directory means none.
func Defined(configDir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(configDir, DirName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries { // ReadDir sorts by name
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// TemplatesDir is where the shipped extension templates are written with the binary's other assets (root is
// config.Config.Root).
func TemplatesDir(root string) string { return filepath.Join(root, "image", "extensions") }

// Pin is one line of the pins record: a build argument the Dockerfile declares.
type Pin struct{ Name, Value string }

// Extension is a checked extension definition.
type Extension struct {
	Name       Name
	Dir        string // the build context; "" for an apt extension, which has none
	Dockerfile string // the Dockerfile's text
	Pins       []Pin
	Def        string // DefDigest of Dir, or an apt extension's digest of Dockerfile
}

// Load reads and checks the extension n under configDir. templates is TemplatesDir, named in the error when n is not
// defined.
func Load(configDir string, n Name, templates string) (Extension, error) {
	dir := Dir(configDir, n)
	dfPath, pinsPath := filepath.Join(dir, DockerfileName), filepath.Join(dir, PinsName)
	df, err := os.ReadFile(dfPath)
	if errors.Is(err, fs.ErrNotExist) {
		return Extension{}, sys.Errorf("no image extension %s: %s not found; %s", n, dfPath, templateHint(templates, dir))
	}
	if err != nil {
		return Extension{}, err
	}
	text, err := os.ReadFile(pinsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return Extension{}, sys.Errorf("%s not found; with no pins, give it comment lines only", pinsPath)
	}
	if err != nil {
		return Extension{}, err
	}
	pins, err := ParsePins(pinsPath, string(text))
	if err != nil {
		return Extension{}, err
	}
	if err := CheckDockerfile(dfPath, string(df), pins); err != nil {
		return Extension{}, err
	}
	def, err := DefDigest(dir)
	if err != nil {
		return Extension{}, err
	}
	return Extension{Name: n, Dir: dir, Dockerfile: string(df), Pins: pins, Def: def}, nil
}

// DefDigest names an extension's definition by content: every file under dir (the Dockerfile, the pins and the rest of
// the build context) by path and bytes, in lexical order; a symbolic link by its target. An edit to any of them
// changes it.
func DefDigest(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		var content []byte
		kind := byte('f')
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			content, kind = []byte(target), 'l'
		} else if content, err = os.ReadFile(p); err != nil {
			return err
		}
		h.Write([]byte(filepath.ToSlash(rel)))
		h.Write([]byte{0, kind})
		h.Write(content)
		h.Write([]byte{0})
		return nil
	})
	if err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// templateHint names the shipped templates and how to start from one.
func templateHint(templates, dir string) string {
	entries, err := os.ReadDir(templates)
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	if err != nil || len(names) == 0 {
		return "write a Dockerfile starting with ARG BASE and FROM ${BASE}, and a pins file, there"
	}
	src := names[0]
	if slices.Contains(names, filepath.Base(dir)) {
		src = filepath.Base(dir) // the requested name is a template: copy that one
	}
	return fmt.Sprintf("templates (%s): mkdir -p %s && cp -R %s %s", strings.Join(names, ", "),
		sys.ShellQuote(filepath.Dir(dir)), sys.ShellQuote(filepath.Join(templates, src)), sys.ShellQuote(dir))
}

// BuildArgs is the `docker build` argument list for e on the base image base, whose image ID is baseID. Labels: emu=1
// (kept by `docker image prune --filter label!=emu=1`), emu.image, emu.base, emu.def and one emu.pin.NAME per pin; the pins
// are also passed as the build arguments the Dockerfile declares. The build context is the extension's directory; without
// one Docker reads the Dockerfile from stdin.
func (e Extension) BuildArgs(base, baseID string) []string {
	a := append([]string{"build"}, e.LabelArgs(base, baseID)...)
	a = append(a, docker.BuildLoadArgs()...)
	return append(a, "-t", e.Name.StagingTag(), cmp.Or(e.Dir, "-"))
}

// LabelArgs are BuildArgs' labels and build arguments, which a build VM's build takes too (D-512).
func (e Extension) LabelArgs(base, baseID string) []string {
	a := []string{"--label", "emu=1", "--label", LabelImage + "=" + string(e.Name), "--label", LabelBase + "=" + baseID, "--label", LabelDef + "=" + e.Def}
	a = append(a, instance.Labels()...)
	for _, p := range e.Pins {
		a = append(a, "--label", LabelPin+p.Name+"="+p.Value)
	}
	a = append(a, "--build-arg", BaseArg+"="+base)
	for _, p := range e.Pins {
		a = append(a, "--build-arg", p.Name+"="+p.Value)
	}
	return a
}
