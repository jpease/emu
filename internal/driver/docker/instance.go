package docker

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/instance"
)

// instanceLabel names the emu instance that created a container or network: a short hash of its resolved EMU_STATE
// directory. `emu reap` acts only on objects that carry its own instance, or none (made by an emu older than the
// label), so a second instance on the same Docker daemon (another EMU_STATE, the integration tests) is left alone.
const instanceLabel = "emu.instance"

// instanceOf is the instance of the emu whose state directory is stateDir.
func instanceOf(stateDir string) string {
	if abs, err := filepath.Abs(stateDir); err == nil {
		stateDir = abs
	}
	if real, err := filepath.EvalSymlinks(stateDir); err == nil {
		stateDir = real
	}
	sum := sha256.Sum256([]byte(filepath.Clean(stateDir)))
	return hex.EncodeToString(sum[:6])
}

// currentStateDir is the state directory of this process: the one emu resolves from the environment, the same one
// LoadConfig uses.
func currentStateDir() string {
	home, _ := os.UserHomeDir()
	return config.EmuEnv(home, os.Getenv)["EMU_STATE"]
}

// currentInstance is the instance of this process.
func currentInstance() string { return instanceOf(currentStateDir()) }

// instanceLabelArgs are the `--label` arguments that mark an object as this instance's: its state directory's, and
// a named instance's name (instance.NameLabel, by which its listings filter).
func instanceLabelArgs() []string {
	return append([]string{"--label", instanceLabel + "=" + currentInstance()}, instance.Labels()...)
}

// listArgs is the docker listing cmd (a `ps`, `volume ls` or `network ls` with its own filters) narrowed to this
// instance's objects (instance.List), printing format for each; an object of another named instance prints an empty
// line in the default instance.
func listArgs(format string, cmd ...string) []string {
	return append(slices.Clone(cmd), instance.List(format)...)
}

// ownedBy reports whether reap of instance own may act on an object labelled have: its own, or one with no instance
// label. Callers list only objects that carry emu's own labels first, so an unlabelled object here is emu's, never a
// foreign one.
func ownedBy(own, have string) bool { return have == "" || have == own }

// keepOwned keeps the elements of xs that ownedBy(own, label(x)) accepts.
func keepOwned[T any](xs []T, own string, label func(T) string) []T {
	return slices.DeleteFunc(slices.Clone(xs), func(x T) bool { return !ownedBy(own, label(x)) })
}
