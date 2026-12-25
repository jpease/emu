package cli

import (
	"context"
	"fmt"
	"os/exec"
	"runtime/debug"
	"strconv"
	"strings"
)

// sourceCheckout is the source checkout `just build` built this binary in, set by -ldflags -X in the justfile's bins
// recipe (D-550). A binary built any other way (a release, `go install`, `go build`) leaves it empty.
var sourceCheckout string

// buildRevision is the VCS revision the Go toolchain stamped into the binary, "" when it stamped none.
func buildRevision(bi *debug.BuildInfo) string {
	for _, s := range bi.Settings {
		if s.Key == "vcs.revision" {
			return s.Value
		}
	}
	return ""
}

// sourceBehindCheck is the advice line that this binary was built from a checkout that has since gained commits (D-551).
// It reports nothing when the binary records no checkout or revision, or git cannot count: the checkout is gone, or
// no longer holds the revision. It is informational, so it is skipped rather than missing and never required.
func sourceBehindCheck(ctx context.Context, env doctorEnv) (doctorCheck, bool) {
	checkout, revision := env.Source()
	if checkout == "" || revision == "" {
		return doctorCheck{}, false
	}
	n, err := env.CommitsBehind(ctx, checkout, revision)
	if err != nil || n <= 0 {
		return doctorCheck{}, false
	}
	noun := "commits"
	if n == 1 {
		noun = "commit"
	}
	install := tryTail{joint: "; run ", command: "just install", after: " there"}
	return doctorCheck{Route: doctorReaper, Name: "source checkout", State: checkSkipped, try: install,
		Detail: fmt.Sprintf("emu is %d %s behind %s", n, noun, checkout) + install.joint + install.command + install.after}, true
}

// commitsBehind is how many commits the checkout's HEAD has that revision does not.
func commitsBehind(ctx context.Context, checkout, revision string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, hostProbeLimit)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", checkout, "rev-list", "--count", revision+"..HEAD").Output()
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}
