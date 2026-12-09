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

var srtVersionRE = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// parseVersion reads the first x.y.z in out.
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

// SRTVersionProblem judges the output (and error) of `srt --version`: "" when it names a version of at least MinSRT,
// else a sentence saying what is wrong and how to fix it.
func SRTVersionProblem(out string, err error) string {
	fix := "update it with: npm install -g @anthropic-ai/sandbox-runtime@latest"
	if err != nil {
		return fmt.Sprintf("`srt --version` failed (%v), so emu cannot tell whether it is at least %s; %s", err, MinSRT, fix)
	}
	got, ok := parseVersion(out)
	if !ok {
		return fmt.Sprintf("`srt --version` printed %q, which names no version, so emu cannot tell whether it is at least %s; %s", strings.TrimSpace(out), MinSRT, fix)
	}
	min, _ := parseVersion(MinSRT)
	for i := range got {
		if got[i] != min[i] {
			if got[i] > min[i] {
				return ""
			}
			return fmt.Sprintf("srt %d.%d.%d is older than the %s emu's settings need (an older srt refuses them); %s", got[0], got[1], got[2], MinSRT, fix)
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
