package docker

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
)

func TestPlanWatchSpawn(t *testing.T) {
	p := containerPlan{id: SessionID{s: "emu-shell-r-42"}, deadline: Deadline{Unix: 1700000000}}
	o := &driver.RunOptions{MinFree: 5}
	f, err := os.Create(filepath.Join(t.TempDir(), "0"))
	if err != nil {
		t.Fatal(err)
	}
	s := planWatchSpawn("/bin/emu", "/h", 42, 99, p, o, slotfile.Hold(f))
	if !slices.Equal(s.Extra, []*os.File{f}) {
		t.Errorf("the watcher inherits %v; want the slot of the session's memory", s.Extra)
	}
	want := watchArgs(WatchOptions{PID: 42, PIDStart: 99, Session: p.id, Deadline: Deadline{Unix: 1700000000}, MinFree: 5})
	if s.Exe != "/bin/emu" || !slices.Equal(s.Args, want) {
		t.Fatalf("got %q %q, want %q", s.Exe, s.Args, want)
	}
	if s.Log != filepath.Join(sys.LogDir("/h"), "emu-watch.log") || s.LogStdout {
		t.Errorf("log = %q, stdout logged = %v", s.Log, s.LogStdout)
	}
	got, err := ParseWatch(s.Args[1:])
	if err != nil || got.PID != 42 || got.PIDStart != sys.ProcStart(99) || got.Session != p.id {
		t.Errorf("args do not parse back: %+v %v", got, err)
	}
}

func TestRunWatchSpawnFailure(t *testing.T) {
	s := sys.Detached{Exe: "/nonexistent/emu", Args: []string{"watch"}, Log: filepath.Join(t.TempDir(), "L", "w.log")}
	_, err := s.Start()
	if err == nil {
		t.Fatal("want an error for a missing binary")
	}
	var b bytes.Buffer
	sys.Say(&b, sys.WarnLine, "%s", watchWarning(err))
	if strings.Count(b.String(), "\n") != 1 || !strings.HasPrefix(b.String(), "warning: ") {
		t.Errorf("warning = %q", b.String())
	}
}

func TestShouldEndWatcher(t *testing.T) {
	w := watcherProc{pid: 7, start: 100}
	for _, c := range []struct {
		name  string
		now   sys.ProcStart
		alive bool
		want  bool
	}{
		{"same process", 100, true, true},
		{"pid reused", 101, true, false},
		{"gone", 0, false, false},
	} {
		if got := shouldEndWatcher(w, c.now, c.alive); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestEndWatcher(t *testing.T) {
	var sent []int
	kill := func(pid int, sig syscall.Signal) error {
		if sig != syscall.SIGTERM {
			t.Errorf("signal = %v, want SIGTERM", sig)
		}
		sent = append(sent, pid)
		return nil
	}
	endWatcher(watcherProc{pid: 7, start: 100}, func(int) (sys.ProcStart, bool, error) { return 100, true, nil }, kill)
	endWatcher(watcherProc{pid: 8, start: 100}, func(int) (sys.ProcStart, bool, error) { return 5, true, nil }, kill)
	endWatcher(watcherProc{}, func(int) (sys.ProcStart, bool, error) { return 0, true, nil }, kill)
	if !slices.Equal(sent, []int{7}) {
		t.Errorf("signalled %v, want [7]", sent)
	}
}
