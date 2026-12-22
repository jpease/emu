package docker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

const streamChild = "EMU_TEST_STREAM_DIR"

// releaseOn makes the file at path on the first write, so the fake docker run ends only once its output was read.
type releaseOn struct{ path string }

func (r releaseOn) Write(p []byte) (int, error) { return len(p), os.WriteFile(r.path, p, 0o600) }

// A task's runner reads what the tool prints while the container still runs (emu task status's activity): a docker run
// that prints an event and waits until it was read ends 0, and 9 when it never is. The package resolves the docker CLI
// once per process, so the session runs in a child of its own.
func TestContainerOutputReachesTheCallerWhileItRuns(t *testing.T) {
	dir := os.Getenv(streamChild)
	if dir == "" {
		dir = t.TempDir()
		script := "#!/bin/sh\n[ \"$1\" = run ] || exit 0\necho event\ni=0\nwhile [ ! -e " + filepath.Join(dir, "read") + " ]; do\n" +
			"  i=$((i+1)); [ $i -gt 100 ] && exit 9; sleep 0.1\ndone\n"
		if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), streamChild+"="+dir, "PATH="+dir+":/usr/bin:/bin")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	o := &driver.RunOptions{Tool: tool.ToolClaude, Timeout: sys.Timeout(time.Minute), Stdout: releaseOn{filepath.Join(dir, "read")}}
	p := containerPlan{id: newSessionID(o.Tool, repo.SlugFor("/r/s"), 7), args: []string{"run"}}
	if rc := superviseContainer(context.Background(), p, nil, sys.DiskProbe{}, o, &driver.SessionNotes{}); rc != 0 {
		t.Errorf("docker run ended %d; want 0, its output read while it ran", rc)
	}
}
