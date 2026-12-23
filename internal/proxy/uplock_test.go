package proxy

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
)

const (
	killedComposeEnv = "EMU_TEST_KILLED_COMPOSE" // the scratch directory; set only in the helper process
	killedOpEnv      = "EMU_TEST_KILLED_OP"
	killedBlockEnv   = "EMU_TEST_KILLED_BLOCK" // which compose run, from 1, the fake docker stays in
)

// fakeComposeDocker is a docker CLI with no containers. Its compose runs fail at once, except the one killedBlockEnv
// names: that one creates "started", waits for "go" (20 s at most), then creates "changed", as a compose run that
// replaces a container late does.
const fakeComposeDocker = `#!/bin/sh
[ "$1" = compose ] || exit 1
[ "$2" = version ] && exit 0
cd "$` + killedComposeEnv + `" || exit 1
echo "$*" >>calls
[ "$(wc -l <calls)" -eq "$` + killedBlockEnv + `" ] || exit 1
: >started
i=0
while [ ! -e go ] && [ "$i" -lt 1000 ]; do sleep 0.02; i=$((i + 1)); done
: >changed
`

// killedComposeConfig is the config the helper and the test share: the same lock files.
func killedComposeConfig(scratch string) *config.Config {
	return &config.Config{Root: scratch, TmpDir: filepath.Join(scratch, "tmp"), StateDir: filepath.Join(scratch, "state")}
}

// TestKilledComposeHelper is the emu that TestKilledEmuLeavesComposeTheProxyLock kills; on its own it does nothing.
func TestKilledComposeHelper(t *testing.T) {
	scratch := os.Getenv(killedComposeEnv)
	if scratch == "" {
		t.Skip("runs only as the killed process of TestKilledEmuLeavesComposeTheProxyLock")
	}
	c := killedComposeConfig(scratch)
	render := func() error { return nil }
	var err error
	switch op := os.Getenv(killedOpEnv); op {
	case "up":
		_, err = Up(context.Background(), c, render, func(context.Context) (int, error) { return 0, nil })
	case "recreate":
		err = Recreate(c, render)
	case "down":
		err = DockerCompose(c, "down")
	default:
		t.Fatalf("unknown operation %q", op)
	}
	t.Fatalf("the operation returned before the process was killed: %v", err)
}

// An emu killed during a compose run leaves the run going. The proxy lock stays held until that run ends, so no other
// emu starts its own beside it (#275).
func TestKilledEmuLeavesComposeTheProxyLock(t *testing.T) {
	for _, tc := range []struct {
		name, op string
		block    int
	}{
		{"up, the quick run", "up", 1},
		{"up, the run that waits for health", "up", 2},
		{"up, the run again with its output shown", "up", 3},
		{"reload", "recreate", 1},
		{"down", "down", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			scratch := t.TempDir()
			path := func(name string) string { return filepath.Join(scratch, name) }
			exists := func(name string) bool { _, err := os.Stat(path(name)); return err == nil }
			waitFor := func(name string) bool {
				for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
					if exists(name) {
						return true
					}
				}
				return false
			}
			if err := os.Mkdir(path("bin"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path("bin/docker"), []byte(fakeComposeDocker), 0o700); err != nil {
				t.Fatal(err)
			}
			log, err := os.Create(path("log")) // a file: Wait would wait for the compose run to close a pipe
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = log.Close() }()
			cmd := exec.Command(os.Args[0], "-test.run=^TestKilledComposeHelper$")
			cmd.Env = append(os.Environ(), killedComposeEnv+"="+scratch, killedOpEnv+"="+tc.op,
				killedBlockEnv+"="+strconv.Itoa(tc.block), GoProxyImageEnv+"=emu-goproxy:test", ProxyDigestEnv+"=",
				"PATH="+path("bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
			cmd.Stdout, cmd.Stderr = log, log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			started := waitFor("started")
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			if !started {
				out, _ := os.ReadFile(path("log"))
				t.Fatalf("compose run %d never started:\n%s", tc.block, out)
			}
			release := func() {
				if err := os.WriteFile(path("go"), nil, 0o600); err != nil {
					t.Error(err)
				}
			}

			c := killedComposeConfig(scratch)
			unlock, err := c.TryLockFile(upLock)
			if err == nil {
				unlock()
				release()
				waitFor("changed") // the run ends before its directory goes
				t.Fatal("the proxy lock is free while the killed emu's compose run can still change the containers")
			}
			release()
			if !errors.Is(err, config.ErrLockBusy) {
				waitFor("changed")
				t.Fatal(err)
			}
			unlock, err = c.LockFile(upLock)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			if !exists("changed") {
				t.Error("the proxy lock came free before the compose run ended")
			}
		})
	}
}
