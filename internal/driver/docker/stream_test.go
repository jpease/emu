package docker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// releaseOn makes the file at path on the first write, so the fake docker run ends only once its output was read.
type releaseOn struct{ path string }

func (r releaseOn) Write(p []byte) (int, error) { return len(p), os.WriteFile(r.path, p, 0o600) }

// A task's runner reads what the tool prints while the container still runs (emu task status's activity): a docker run
// that prints an event and waits until it was read ends 0, and 9 when it never is.
func TestContainerOutputReachesTheCallerWhileItRuns(t *testing.T) {
	dir, child := inFakeDocker(t, "[ \"$1\" = run ] || exit 0\necho event\ni=0\nwhile [ ! -e \"$dir/read\" ]; do\n"+
		"  i=$((i+1)); [ $i -gt 100 ] && exit 9; sleep 0.1\ndone\n")
	if !child {
		return
	}
	o := &driver.RunOptions{Tool: tool.ToolClaude, Timeout: sys.Timeout(time.Minute), Stdout: releaseOn{filepath.Join(dir, "read")}}
	p := containerPlan{id: newSessionID(o.Tool, repo.SlugFor("/r/s"), 7), args: []string{"run"}, deadline: deadlineAfter(time.Now(), o.Timeout)}
	rc, gone := superviseContainer(context.Background(), p, nil, sys.DiskProbe{}, o, &driver.SessionNotes{})
	if rc != 0 || !gone {
		t.Errorf("docker run ended %d, gone %v; want 0, its output read while it ran, and the container gone", rc, gone)
	}
}
