package hostprofile

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// TestedVersion is the newest version of a tool whose profile emu's docs record running end to end
// (docs/reference/host-agents.md). A tool not listed has no version check. A newer version can add a tool, a setting or
// a file the profile does not name (omp 19.8 added a daemon under ~/.omp/run, a keychain-encrypted login store and the
// report_issue tool), so a launch and `emu host check` say so; they never refuse for it.
var TestedVersion = map[Tool]string{OMP: "19.8.9"}

// ToolVersionOutput runs `path --version` for a tool that has a TestedVersion (VersionOutput) and returns what it
// printed, "" for any other tool or when the run fails.
func ToolVersionOutput(ctx context.Context, t Tool, path string) string {
	if _, ok := TestedVersion[t]; !ok || path == "" {
		return ""
	}
	return VersionOutput(ctx, path)
}

// maxVersionOutput caps what VersionOutput keeps of a `--version` run's stdout.
const maxVersionOutput = 4 << 10

// VersionOutput runs `path --version` the way emu runs a host binary it only asks something of (as emu lead's omp
// native-cache probe does): in a fresh temp directory that is also its HOME and TMPDIR, with only PATH and those in
// its environment, stdin from /dev/null and a 20 s deadline. It returns the first 4 KiB of stdout, "" when the run
// fails: stderr is never read, since a runtime's warning there can name a version of its own (Node's).
func VersionOutput(ctx context.Context, path string) string {
	home, err := os.MkdirTemp("", "emu-version-")
	if err != nil {
		return ""
	}
	defer func() { _ = os.RemoveAll(home) }()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "TMPDIR=" + home, "PATH=" + os.Getenv("PATH")}
	var out capped
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return ""
	}
	return out.String()
}

// capped keeps the first maxVersionOutput bytes written to it and drops the rest.
type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxVersionOutput - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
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
		return fmt.Sprintf("%s %d.%d.%d is newer than %s, the newest emu's docs record testing the profile with: a newer %s can add a tool, a setting or a file the profile does not cover, so run a short session and check which tools it lists (docs/reference/host-agents.md)\n%s",
			t, got[0], got[1], got[2], tested, t, sys.TryLine("emu lead "+strings.ToLower(t.String())))
	}
	return ""
}
