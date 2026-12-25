package driver

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
)

// The import pre-check (DECISIONS D-143) is cmd/emu-precheck, built by just build for each session platform
// beside emu as emu-precheck-<GOOS>-<GOARCH>. Each route delivers it read-only outside the workspace and HOME as
// PrecheckExe, with its policy beside it as PrecheckPolicyFile, and names it with EMU_PRECHECK.
const (
	PrecheckExe        = "emu-precheck"
	PrecheckPolicyFile = "policy.json"
)

// PrecheckEnv is the session variable naming the helper in the route's directory dir.
func PrecheckEnv(dir string) string { return "EMU_PRECHECK=" + dir + "/" + PrecheckExe }

// Precheck is a session's import pre-check: Helper, the host path of emu-precheck for the session's platform, and
// Policy, the importer.PrecheckPolicy it applies, as JSON.
type Precheck struct {
	Helper string
	Policy []byte
}

// PrecheckFor is the pre-check of a session on platform (GOOS-GOARCH) applying p, or nil when p is nil or the helper
// beside emu is missing or was built for another emu binary: the session then runs without it, with a note. A
// helper is this binary's when the SHA-256 of emu that just build passed it (-ldflags -X main.emu=...) is this
// binary's, read from its build information without running it, as a helper for another OS cannot run here.
func PrecheckFor(c *config.Config, p *importer.PrecheckPolicy, platform string) *Precheck {
	if p == nil {
		return nil
	}
	helper := filepath.Join(c.ExeDir, PrecheckExe+"-"+platform)
	if why := precheckProblem(helper); why != "" {
		sys.Note("this session has no import pre-check (emu-precheck): %s\n%s", why, sys.TryLine("just install"))
		return nil
	}
	policy, err := json.Marshal(p)
	if err != nil {
		sys.Note("this session has no import pre-check (emu-precheck): %v", err)
		return nil
	}
	return &Precheck{Helper: helper, Policy: policy}
}

// precheckProblem is why helper cannot serve this emu binary, or "".
func precheckProblem(helper string) string {
	bi, err := buildinfo.ReadFile(helper)
	if err != nil {
		return helper + " is missing or not a Go binary"
	}
	sum, err := selfSum()
	if err != nil {
		return "cannot read this emu binary: " + err.Error()
	}
	if !builtFor(bi, sum) {
		return helper + " was built for another emu binary"
	}
	return ""
}

// builtFor reports whether bi's -ldflags set main.emu to sum.
func builtFor(bi *debug.BuildInfo, sum string) bool {
	for _, s := range bi.Settings {
		if s.Key == "-ldflags" {
			return slices.Contains(strings.Fields(s.Value), "main.emu="+sum)
		}
	}
	return false
}

// selfSum is the SHA-256 of the running binary, as just build computes it of bin/emu.
func selfSum() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	f, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
