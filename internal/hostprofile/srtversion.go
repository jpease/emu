package hostprofile

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MinSRT is the oldest srt (@anthropic-ai/sandbox-runtime) emu supports: the profile's settings use the
// {"path": ..., "literal": true} entry form, which srt's settings schema first has in 0.0.79 (0.0.78's published
// package lacks it; 0.0.83 is the version emu's docs record testing). An older srt refuses the settings file.
const MinSRT = "0.0.79"

// srtVersionRE is x.y.z and an optional semver prerelease (-rc.1, -nightly.20261201).
var srtVersionRE = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?`)

// parseVersion reads the first x.y.z in out; a prerelease after it is not part of the result.
func parseVersion(out string) ([3]int, bool) {
	m := srtVersionRE.FindStringSubmatch(out)
	if m == nil {
		return [3]int{}, false
	}
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

// ParseVersion is the first version in out (the stdout of a tool's `--version`) as x.y.z with its prerelease, if any:
// "2.1.352 (Claude Code)" is 2.1.352, "codex-cli 0.179.0" 0.179.0, "omp/19.8.6" 19.8.6, "0.73.0-nightly.1" itself.
func ParseVersion(out string) (string, bool) {
	m := srtVersionRE.FindStringSubmatch(out)
	if m == nil {
		return "", false
	}
	return m[1] + "." + m[2] + "." + m[3] + m[4], true
}

// SRTUpdate is the command that SRTVersionProblem's sentence ends with, after SRTUpdateJoint.
const (
	SRTUpdate      = "npm install -g @anthropic-ai/sandbox-runtime@latest"
	SRTUpdateJoint = "; update it with: "
)

// SRTVersionProblem judges the output (and error) of `srt --version`: "" when it names a version of at least MinSRT,
// else a sentence saying what is wrong and how to fix it.
func SRTVersionProblem(out string, err error) string {
	fix := SRTUpdateJoint + SRTUpdate
	if err != nil {
		return fmt.Sprintf("`srt --version` failed (%v), so emu cannot tell whether it is at least %s%s", err, MinSRT, fix)
	}
	got, ok := parseVersion(out)
	if !ok {
		return fmt.Sprintf("`srt --version` printed %q, which names no version, so emu cannot tell whether it is at least %s%s", strings.TrimSpace(out), MinSRT, fix)
	}
	min, _ := parseVersion(MinSRT)
	for i := range got {
		if got[i] != min[i] {
			if got[i] > min[i] {
				return ""
			}
			return fmt.Sprintf("srt %d.%d.%d is older than the %s emu's settings need (an older srt refuses them)%s", got[0], got[1], got[2], MinSRT, fix)
		}
	}
	return ""
}

// CheckSRT runs `path --version` and returns SRTVersionProblem of it.
func CheckSRT(ctx context.Context, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	return SRTVersionProblem(string(out), err)
}
