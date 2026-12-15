// Package testinstance runs a package's integration tests as an emu instance of their own (EMU_INSTANCE), so that on a
// machine where emu is installed and running they never touch its proxy, containers, networks, volumes, images or
// state, nor it theirs. Unit tests run as the default instance whatever the developer's shell exports (UseDefault).
package testinstance

import (
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// OverrideEnv names another instance for the integration tests than "it": with it set, Name is its value and
// Settings are EMU_PORT_BASE and the three EMU_NET_POOL_* variables of the environment, each of which must be set
// then (clear of every other instance's, as proxy.CheckInstance requires). Two people or agents testing on one host
// each use an instance of their own this way. It is read once, when the test binary starts.
const OverrideEnv = "EMU_IT_INSTANCE"

// itSettings are the instance "it"'s ports and network pools, clear of the default instance's as a named instance needs
// them (proxy.CheckInstance).
var itSettings = map[string]string{
	"EMU_PORT_BASE":    "4128",
	"EMU_NET_POOL_LLM": "172.31.64.0/18",
	"EMU_NET_POOL_DEV": "172.31.128.0/18",
	"EMU_NET_POOL_MCP": "172.31.192.0/18",
}

// Name is the integration tests' instance, and Settings its ports and network pools: "it" and itSettings, unless
// OverrideEnv names another.
var Name, Settings = instance(os.Getenv)

// instance is the tests' instance and its settings as getenv gives them (OverrideEnv). It panics when OverrideEnv is
// set without every setting: a missing one would fall back to "it"'s and share its ports or pools.
func instance(getenv func(string) string) (string, map[string]string) {
	name := getenv(OverrideEnv)
	if name == "" {
		return "it", itSettings
	}
	s := make(map[string]string, len(itSettings))
	for k := range itSettings {
		v := getenv(k)
		if v == "" {
			panic(OverrideEnv + "=" + name + " needs " + k + " set too: the instance's own ports and pools")
		}
		s[k] = v
	}
	return name, s
}

// instanceEnv are the settings that make a process another instance than the default, or change the names and build
// arguments emu derives: what a developer who builds or runs the tests' instance by hand may have exported.
var instanceEnv = []string{"EMU_INSTANCE", "EMU_IMAGE", "EMU_PORT_BASE", "EMU_NET_POOL_LLM", "EMU_NET_POOL_DEV",
	"EMU_NET_POOL_MCP", "BUILDX_BUILDER"}

// UseDefault unsets instanceEnv, so a package's unit tests see the default instance's names, labels, image, ports,
// pools and build arguments. A unit-test TestMain calls it before running the tests.
func UseDefault() {
	for _, k := range instanceEnv {
		_ = os.Unsetenv(k)
	}
}

// OnlyIntegrationTests limits an integration build's run (-tags integration) to the tests declared in dir's files
// that carry the integration build constraint, unless -run already names tests. Enter makes the whole test binary the
// instance, and the package's unit tests expect the default instance's names, labels and images: `go test ./...` runs
// them, as the default instance. An integration TestMain calls it before m.Run, with its own source directory.
// filtered reports whether -run was given: the run is then the caller's subset, not the whole integration suite.
func OnlyIntegrationTests(dir string) (filtered bool, err error) {
	if !flag.Parsed() {
		flag.Parse()
	}
	f := flag.Lookup("test.run")
	if f == nil || f.Value.String() != "" {
		return f != nil, nil
	}
	names, err := integrationTests(dir)
	if err != nil {
		return false, err
	}
	for i, n := range names {
		names[i] = regexp.QuoteMeta(n)
	}
	return false, flag.Set("test.run", "^("+strings.Join(names, "|")+")$")
}

// integrationTests are the Test functions declared in dir's Go test files built only with the integration tag.
func integrationTests(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		return nil, err
	}
	var names []string
	fset := token.NewFileSet()
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if !hasIntegrationConstraint(f) {
			continue
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") && fn.Name.Name != "TestMain" {
				names = append(names, fn.Name.Name)
			}
		}
	}
	return names, nil
}

func hasIntegrationConstraint(f *ast.File) bool {
	for _, g := range f.Comments {
		if g.Pos() >= f.Package {
			break
		}
		for _, c := range g.List {
			if c.Text == "//go:build integration" {
				return true
			}
		}
	}
	return false
}

// Image is the instance's own session image (config.EmuEnv's default for it), which BuildCommand builds. The tests
// never run the default instance's image: a session refuses an image built from other assets than its binary's.
var Image = "emu-" + Name + ".emu:latest"

// BuildCommand builds the instance's images with the branch's binary, run from the checkout's root. The tests build
// nothing themselves.
func BuildCommand() string {
	words := []string{"EMU_INSTANCE=" + Name}
	keys := make([]string, 0, len(Settings))
	for k := range Settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		words = append(words, k+"="+Settings[k])
	}
	return strings.Join(append(words, "bin/emu", "build", "all"), " ")
}

// Enter makes this process, and every emu it starts, the instance: EMU_INSTANCE, Settings and EMU_IMAGE (Image)
// whatever the environment says, and EMU_STATE and EMU_TMP in a new directory under the system temp directory. The
// returned cleanup removes that directory. The names are short: the state directory holds a socket path, which macOS
// caps at 103 bytes.
func Enter() (cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "emu-it-")
	if err != nil {
		return nil, err
	}
	env := map[string]string{"EMU_INSTANCE": Name, "EMU_IMAGE": Image, "EMU_STATE": filepath.Join(dir, "s"), "EMU_TMP": filepath.Join(dir, "t")}
	for k, v := range Settings {
		env[k] = v
	}
	for k, v := range env {
		if err := os.Setenv(k, v); err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}
	return func() { _ = os.RemoveAll(dir) }, nil
}
