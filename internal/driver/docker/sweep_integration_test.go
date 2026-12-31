//go:build integration

package docker

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/testinstance"
)

// sweepDeadRuns removes what killed test runs left of the tests' instance: a test binary that is killed (Ctrl-C,
// -timeout) runs no cleanup, and no emu reap ever looks at its networks, since each run's state directory is a new
// temp directory and so is the emu.instance label. It sweeps as emu reap does (abandoned and orphaned networks only, so
// a run going on beside this one keeps its own), for every state directory that labelled a network of this instance.
func sweepDeadRuns(ctx context.Context) error {
	out, err := exec.CommandContext(ctx, "docker", "network", "ls", "--filter", "label=emu.instance.name="+testinstance.Name,
		"--format", `{{.Label "`+instanceLabel+`"}}`).Output()
	if err != nil {
		return err
	}
	owners := strings.Fields(string(out))
	slices.Sort(owners)
	for _, owner := range slices.Compact(owners) {
		if _, err := sweepSessionNetworks(ctx, owner, time.Now()); err != nil {
			return err
		}
	}
	return nil
}

// A network a killed run left under another state directory is removed.
func TestSweepDeadRunsRemovesAnotherRunsNetwork(t *testing.T) {
	needDocker(t)
	ctx := context.Background()
	pools, err := proxy.PoolsFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	// Its session network never existed, which makes it orphaned at once.
	name := SessionID{s: "emu-shell-emutest-dead00-1"}.MCPNetwork()
	t.Run("killed run", func(t *testing.T) {
		t.Setenv("EMU_STATE", t.TempDir())
		if _, err := allocNet(ctx, name, pools.MCP, "the test", proxy.PoolMCPEnv, repo.SlugFor(t.TempDir()), Deadline{Unix: time.Now().Add(time.Hour).Unix()}, 0); err != nil {
			t.Fatal(err)
		}
	})
	t.Cleanup(func() { _ = exec.Command("docker", "network", "rm", name).Run() })
	if err := sweepDeadRuns(ctx); err != nil {
		t.Fatal(err)
	}
	if exec.Command("docker", "network", "inspect", name).Run() == nil {
		t.Errorf("%s of a dead run is still there", name)
	}
}
