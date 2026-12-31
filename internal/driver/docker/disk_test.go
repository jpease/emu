package docker

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

func TestParseDfAvail(t *testing.T) {
	ok := "Filesystem     1024-blocks     Used Available Capacity Mounted on\n" +
		"/dev/vda1        106753720 80033196  21251596      80% /var/log/squid\n"
	if got, err := parseDfAvail(ok); err != nil || got != 21251596*1024 {
		t.Errorf("parseDfAvail = %d, %v; want %d", got, err, 21251596*1024)
	}
	for _, bad := range []string{
		"",
		"Filesystem     1024-blocks     Used Available Capacity Mounted on\n",
		"Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/a 10 5 x 50% /\n",
		"Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/a 10 5 5 50% /a\n/dev/b 10 5 5 50% /b\n",
		"Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/a 10 5 99999999999999999999 50% /\n",
	} {
		if got, err := parseDfAvail(bad); err == nil {
			t.Errorf("parseDfAvail(%q) = %d, want an error", bad, got)
		}
	}
}

const dfOut = "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 100 50 21 50%% /x\n"

// The helper answers when the proxy exec fails, or prints nothing usable; when both fail the error names both.
func TestProbeWithFallback(t *testing.T) {
	bad := func() (string, error) { return "", errors.New("proxy restarting") }
	good := func() (string, error) { return dfOut, nil }
	never := func() (string, error) { t.Error("fallback used"); return "", nil }
	if n, err := probeWithFallback(good, never); err != nil || n != 21*1024 {
		t.Errorf("primary: %d, %v", n, err)
	}
	if n, err := probeWithFallback(bad, good); err != nil || n != 21*1024 {
		t.Errorf("fallback after error: %d, %v", n, err)
	}
	garbage := func() (string, error) { return "x", nil }
	if n, err := probeWithFallback(garbage, good); err != nil || n != 21*1024 {
		t.Errorf("fallback after garbage: %d, %v", n, err)
	}
	if _, err := probeWithFallback(bad, bad); err == nil || !strings.Contains(err.Error(), "proxy restarting") {
		t.Errorf("both fail: %v", err)
	}
}

// A container session starts only with room on Docker's disk for itself and each live session beside the floor. A
// session's own sidecar network does not count as another session.
func TestStartRoomReservesForLiveSessions(t *testing.T) {
	dir, child := inFakeDocker(t, `case "$1 $2" in
"network ls") printf 'emu-a-net\nemu-a-keysnet\nemu-b-net\n' ;;
"network inspect") printf 'emu-a-net\t99999999999\t\t\t\t\nemu-a-keysnet\t99999999999\t\t\t\t\nemu-b-net\t99999999999\t\t\t\t\n' ;;
exec*) printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/a 1 1 %s 1%% /x\n' "$(cat "$dir/free")" ;;
*) exit 1 ;;
esac
`)
	if !child {
		return
	}
	free := func(z sys.Size) {
		if err := os.WriteFile(filepath.Join(dir, "free"), []byte(strconv.FormatInt(int64(z/1024), 10)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	free(21 * sys.GiB)
	err := startRoom(context.Background(), "image", 10*sys.GiB)
	if err == nil || !strings.Contains(err.Error(), "Docker's disk has 21g free") || !strings.Contains(err.Error(), "--min-free 10g") || !strings.Contains(err.Error(), "2 live sessions") {
		t.Errorf("21g free with two live sessions: %v; want a refusal naming free space, floor and sessions", err)
	}
	free(22 * sys.GiB)
	if err := startRoom(context.Background(), "image", 10*sys.GiB); err != nil {
		t.Errorf("22g free with two live sessions: %v; want room", err)
	}
}

// A breach must be recorded and the kill retried until it lands: a `docker kill` that fails while the VM flushes a
// big write is not abandoned.
func TestEnforceFloorRetriesKill(t *testing.T) {
	disk := sys.DiskProbe{Where: "Docker's disk", Free: func() (sys.Size, error) { return sys.GiB, nil }}
	calls := 0
	kill := func() error {
		calls++
		if calls < 3 {
			return errors.New("daemon busy")
		}
		return nil
	}
	g := newFloorGuard(disk, 2*sys.GiB, "c", kill)
	enforceFloor(g, time.Millisecond, make(chan struct{}))
	if !g.breached || calls != 3 {
		t.Errorf("breached = %v, kill calls = %d; want true, 3", g.breached, calls)
	}
}

func TestEnforceFloorAboveFloorDoesNothing(t *testing.T) {
	disk := sys.DiskProbe{Where: "Docker's disk", Free: func() (sys.Size, error) { return 3 * sys.GiB, nil }}
	stop := make(chan struct{})
	go func() { time.Sleep(20 * time.Millisecond); close(stop) }()
	g := newFloorGuard(disk, 2*sys.GiB, "c", func() error { t.Error("kill called above the floor"); return nil })
	enforceFloor(g, time.Millisecond, stop)
	if g.breached {
		t.Error("breach recorded above the floor")
	}
}

// Failed readings past the bound breach the floor and kill the session, on the guard's own clock.
func TestFloorGuardKillsWhenUnmeasured(t *testing.T) {
	now := time.Unix(0, 0)
	disk := sys.DiskProbe{Where: "Docker's disk", Free: func() (sys.Size, error) { return 0, errors.New("down") }}
	killed := false
	g := newFloorGuard(disk, 2*sys.GiB, "c", func() error { killed = true; return nil })
	g.watch.Now = func() time.Time { return now }
	g.tick()
	if killed {
		t.Fatal("killed on the first failure")
	}
	now = now.Add(sys.UnmeasuredBound)
	g.tick()
	if !killed || !g.breached {
		t.Errorf("killed = %v, breached = %v; want both after the bound", killed, g.breached)
	}
}

// Without a floor the guard measures nothing.
func TestFloorGuardWithoutFloor(t *testing.T) {
	disk := sys.DiskProbe{Where: "Docker's disk", Free: func() (sys.Size, error) { t.Error("measured without a floor"); return 0, nil }}
	g := newFloorGuard(disk, 0, "c", func() error { t.Error("kill called without a floor"); return nil })
	g.tick()
	if !g.done() || g.breached {
		t.Errorf("done = %v, breached = %v; want true, false", g.done(), g.breached)
	}
}

// A session that breached the floor never exits 0, even when it finished before the kill landed.
func TestFloorStatus(t *testing.T) {
	for _, c := range []struct {
		rc       int
		breached bool
		want     int
		said     bool
	}{
		{0, false, 0, false},
		{3, false, 3, false},
		{0, true, exitDiskFloor, true},
		{137, true, 137, false},
		{1, true, 1, false},
	} {
		var w bytes.Buffer
		if got := floorStatus(c.rc, c.breached, &w); got != c.want || (w.Len() > 0) != c.said {
			t.Errorf("floorStatus(%d, %v) = %d, output %q; want %d, said %v", c.rc, c.breached, got, w.String(), c.want, c.said)
		}
	}
}
