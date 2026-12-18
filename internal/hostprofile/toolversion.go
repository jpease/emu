package hostprofile

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// TestedVersion is the newest version of a tool whose profile emu's docs record running end to end
// (docs/reference/host-agents.md). A tool not listed has no version check. A newer version can add a tool, a setting or
// a file the profile does not name (omp 19.8 added a daemon under ~/.omp/run, a keychain-encrypted login store and the
// report_issue tool), so a launch and `emu host check` say so; they never refuse for it.
var TestedVersion = map[Tool]string{OMP: "19.8.2"}

// ToolVersionOutput runs `path --version` for a tool that has a TestedVersion and returns what it printed, "" for any
// other tool or when the run fails.
func ToolVersionOutput(ctx context.Context, t Tool, path string) string {
	if _, ok := TestedVersion[t]; !ok || path == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err != nil {
		return ""
	}
	return string(out)
}

// ToolVersionWarning is a sentence when the version out (the output of `--version`) is newer than the tool's
// TestedVersion, "" when it is not newer, names no version or the tool has none.
func ToolVersionWarning(t Tool, out string) string {
	tested, ok := TestedVersion[t]
	if !ok {
		return ""
	}
	got, ok := parseVersion(out)
	if !ok {
		return ""
	}
	want, _ := parseVersion(tested)
	for i := range got {
		if got[i] == want[i] {
			continue
		}
		if got[i] < want[i] {
			return ""
		}
		return fmt.Sprintf("%s %d.%d.%d is newer than %s, the newest emu's docs record testing the profile with: a newer %s can add a tool, a setting or a file the profile does not cover, so run a short `emu lead %s` and check which tools it lists (docs/reference/host-agents.md)",
			t, got[0], got[1], got[2], tested, t, strings.ToLower(t.String()))
	}
	return ""
}
