package clipin

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/hostprofile"
	"github.com/jpease/emu/internal/tool"
)

// Prober reads the version of a tool's CLI on the host's PATH. Running a host binary is emu executing code it did not
// ship, so it runs only a binary outside Skip (the repo the session is of: a direnv PATH_add or node_modules/.bin
// can put the repo's own files first on PATH, and a session's work can land there), sandboxed as
// hostprofile.VersionOutput does. It caches each command's answer until the binary's path, size or modification
// time changes.
type Prober struct {
	HostState string
	Skip      []string
	lookPath  func(string) (string, error)
	run       func(context.Context, string) string
}

// NewProber probes with the host's PATH, caching under hostState.
func NewProber(hostState string, skip ...string) Prober {
	return Prober{HostState: hostState, Skip: skip, lookPath: exec.LookPath, run: hostprofile.VersionOutput}
}

// probeCache is the remembered answers, by the path used to invoke each command.
type probeCache map[string]probeEntry

type probeEntry struct {
	Resolved string `json:"resolved"`
	Size     int64  `json:"size"`
	ModTime  int64  `json:"mtime_ns"`
	Version  string `json:"version"`
}

func (p Prober) cachePath() string { return filepath.Join(p.HostState, "clipin", "probe.json") }

// HostVersion is the version of t's command on PATH and the binary's path; version is "" when the host has no such
// command, the binary is under one of Skip, or its --version output names no version.
func (p Prober) HostVersion(ctx context.Context, t tool.Tool) (version, bin string) {
	if _, ok := packages[t]; !ok {
		return "", ""
	}
	bin, err := p.lookPath(string(t))
	if err != nil {
		return "", ""
	}
	if abs, err := filepath.Abs(bin); err == nil {
		bin = abs
	}
	real, err := filepath.EvalSymlinks(bin)
	if err != nil {
		return "", bin
	}
	if p.skipped(bin) || p.skipped(real) {
		return "", bin
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", bin
	}
	cache := p.readCache()
	if e, ok := cache[bin]; ok && e.Resolved == real && e.Size == fi.Size() && e.ModTime == fi.ModTime().UnixNano() {
		return e.Version, bin
	}
	// A shim such as mise chooses the tool by the name it was called by.
	version, _ = hostprofile.ParseVersion(p.run(ctx, bin))
	if !ValidVersion(version) {
		version = ""
	}
	if version != "" {
		cache[bin] = probeEntry{Resolved: real, Size: fi.Size(), ModTime: fi.ModTime().UnixNano(), Version: version}
		p.writeCache(cache)
	}
	return version, bin
}

// skipped reports whether path is inside one of p.Skip.
func (p Prober) skipped(path string) bool {
	for _, dir := range p.Skip {
		for _, d := range []string{dir, resolved(dir)} {
			if rel, err := filepath.Rel(d, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

func resolved(dir string) string {
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		return r
	}
	return dir
}

// readCache is the remembered answers; an unreadable cache is an empty one.
func (p Prober) readCache() probeCache {
	c := probeCache{}
	if b, err := os.ReadFile(p.cachePath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	for k, e := range c {
		if !ValidVersion(e.Version) {
			delete(c, k)
		}
	}
	return c
}

// writeCache writes c; a failure only costs the next run a probe.
func (p Prober) writeCache(c probeCache) {
	if err := os.MkdirAll(filepath.Dir(p.cachePath()), 0o700); err != nil {
		return
	}
	if b, err := json.Marshal(c); err == nil {
		_ = config.WriteAtomic(p.cachePath(), b, 0o600)
	}
}
