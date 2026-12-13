// Package testinstance runs a package's integration tests as an emu instance of their own (EMU_INSTANCE), so that on a
// machine where emu is installed and running they never touch its proxy, containers, networks, volumes, images or
// state, nor it theirs. Unit tests run as the default instance whatever the developer's shell exports (UseDefault).
package testinstance

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Name is the integration tests' instance.
const Name = "it"

// Settings are the instance's ports and network pools, clear of the default instance's as a named instance needs
// them (proxy.CheckInstance).
var Settings = map[string]string{
	"EMU_PORT_BASE":    "4128",
	"EMU_NET_POOL_LLM": "172.31.64.0/18",
	"EMU_NET_POOL_DEV": "172.31.128.0/18",
	"EMU_NET_POOL_MCP": "172.31.192.0/18",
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

// Image is the instance's own session image (config.EmuEnv's default for it), which BuildCommand builds. The tests
// never run the default instance's image: a session refuses an image built from other assets than its binary's.
const Image = "emu-" + Name + ".emu:latest"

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
