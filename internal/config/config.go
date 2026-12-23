// Package config holds the locations every command shares: the state, config and temp directories and the
// embedded assets written to disk.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/sys"
)

// Config holds locations shared by every command. Fields can be overridden with the environment variables EMU_IMAGE,
// EMU_CONFIG, EMU_TMP, EMU_STATE and EMU_HOST_STATE; EMU_INSTANCE moves the defaults of all but EMU_HOST_STATE (EmuEnv).
type Config struct {
	// Root holds the binary's embedded compose.yaml, proxy/, image/, vm/host/, cmd/emu-keyproxy/ and
	// internal/keyproxy/, written under StateDir/assets. LoadLocations leaves it empty.
	Root      string
	ExeDir    string // directory of the running binary, symlinks resolved
	Image     string
	ConfigDir string // optional provider credentials: <ConfigDir>/env
	TmpDir    string // under $HOME so Docker Desktop can bind-mount it
	StateDir  string // what the host remembers about each workspace (workspaces/<slug>.json)
	// HostStateDir holds what every emu instance on the host shares, because what it guards is the host's (D-189):
	// vm/ has the two macOS VM slots, the vm-pf lock and the marker that its rules may be loaded; machine/slots/ has
	// the machine cap's slots. Created when first used.
	HostStateDir string
	// PolicyRepo is the one repo whose policy an unattended schedule tick loads (policy.Load); "" for every table.
	PolicyRepo string
}

func EnvOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// EmuEnv is the value of each EMU_* setting (EMU_IMAGE, EMU_CONFIG, EMU_TMP, EMU_STATE) that emu resolves for a home
// directory and an environment lookup: the variable when set and non-empty, else its default. LoadConfig uses it, and
// so does the check for a stale schedule plist, so both agree on what emu uses. A named instance (EMU_INSTANCE=NAME)
// defaults to directories of its own beside the default instance's, emu-NAME, and to its own image (instance.ImageOf).
// EMU_HOST_STATE defaults to emu-host-shared for every instance: an instance name has no hyphen, so no instance's
// directory is that one.
func EmuEnv(home string, getenv func(string) string) map[string]string {
	or := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}
	name := getenv(instance.Env)
	dir := "emu"
	if name != "" {
		dir += "-" + name
	}
	return map[string]string{
		"EMU_IMAGE":      or("EMU_IMAGE", instance.ImageOf(name, "emu")+":latest"),
		"EMU_CONFIG":     or("EMU_CONFIG", filepath.Join(home, ".config", dir)),
		"EMU_TMP":        or("EMU_TMP", filepath.Join(home, ".cache", dir)),
		"EMU_STATE":      or("EMU_STATE", filepath.Join(home, ".local", "state", dir)),
		"EMU_HOST_STATE": or("EMU_HOST_STATE", filepath.Join(home, ".local", "state", "emu-host-shared")),
	}
}

// LoadConfig writes the binary's embedded assets to disk (see materializeAssets), so emu runs from any location.
func LoadConfig() (*Config, error) { return load(true) }

// LoadLocations resolves the locations LoadConfig does and writes no assets: Root is empty. For a command that reads
// none of them, so the whole embedded tree is not hashed and compared for nothing; `emu reap` runs every 10 s.
func LoadLocations() (*Config, error) { return load(false) }

func load(assets bool) (*Config, error) {
	if err := instance.Check(instance.Name()); err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return nil, err
	}
	env := EmuEnv(home, os.Getenv)
	state := env["EMU_STATE"]
	if err := os.MkdirAll(state, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(state, 0o700); err != nil {
		return nil, err
	}
	root := ""
	if assets {
		if root, err = materializeAssets(shipped.Assets, filepath.Join(state, "assets")); err != nil {
			return nil, fmt.Errorf("writing emu's assets: %w", err)
		}
	}
	return &Config{
		Root:         root,
		ExeDir:       filepath.Dir(exe),
		Image:        env["EMU_IMAGE"],
		ConfigDir:    env["EMU_CONFIG"],
		TmpDir:       env["EMU_TMP"],
		StateDir:     state,
		HostStateDir: env["EMU_HOST_STATE"],
	}, nil
}

// ensureTmp creates the private temp area and returns a fresh world-traversable subdirectory in it
// (the container user needs to read bind-mounted inputs).
func (c *Config) MkTemp(kind TempKind, mode os.FileMode) (string, error) {
	if err := os.MkdirAll(c.TmpDir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(c.TmpDir, 0o700); err != nil {
		return "", err
	}
	d, err := os.MkdirTemp(c.TmpDir, tempPrefix(kind, os.Getpid()))
	if err != nil {
		return "", err
	}
	return d, os.Chmod(d, mode)
}

// ownerOnlyFile is a path whose mode grants no group or other access and that the owner can read. It is
// only constructed by parseOwnerOnly, so holding one means the mode was checked.
type ownerOnlyFile string

// ParseOwnerOnly accepts modes 0400 and 0600 (and any mode with no group or other bits and owner read).
func ParseOwnerOnly(path string, perm fs.FileMode) (ownerOnlyFile, error) {
	if perm&0o077 != 0 || perm&0o400 == 0 {
		return "", sys.Errorf("%s must be readable only by its owner (mode 600 or 400)", path)
	}
	return ownerOnlyFile(path), nil
}

// ErrLockBusy is TryTakeLock's and TryLockFile's answer when another holder has the lock.
var ErrLockBusy = errors.New("lock is held")

// Lock is a held lock on a file in TmpDir/locks.
type Lock struct{ f *os.File }

// File is the lock's open file: a child given it (exec.Cmd.ExtraFiles) holds the lock too, until it exits.
func (l Lock) File() *os.File { return l.f }

// Release gives this process's hold on the lock up; a child that inherited it still holds it.
func (l Lock) Release() { _ = l.f.Close() }

// TakeLock takes an exclusive flock on TmpDir/locks/name, waiting for it.
func (c *Config) TakeLock(name string) (Lock, error) {
	return c.takeLock(name, syscall.LOCK_EX)
}

// TryTakeLock is TakeLock that does not wait: it returns ErrLockBusy when the lock is held.
func (c *Config) TryTakeLock(name string) (Lock, error) {
	return c.takeLock(name, syscall.LOCK_EX|syscall.LOCK_NB)
}

// LockFile is TakeLock for a holder that hands the lock to no child: it returns the lock's release.
func (c *Config) LockFile(name string) (func(), error) {
	return releaseOf(c.TakeLock(name))
}

// TryLockFile is LockFile that does not wait: it returns ErrLockBusy when the lock is held.
func (c *Config) TryLockFile(name string) (func(), error) {
	return releaseOf(c.TryTakeLock(name))
}

func releaseOf(l Lock, err error) (func(), error) {
	if err != nil {
		return nil, err
	}
	return l.Release, nil
}

func (c *Config) takeLock(name string, how int) (Lock, error) {
	dir := filepath.Join(c.TmpDir, "locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Lock{}, err
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return Lock{}, err
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return Lock{}, ErrLockBusy
		}
		return Lock{}, fmt.Errorf("lock %s: %w", name, err)
	}
	return Lock{f: f}, nil
}
