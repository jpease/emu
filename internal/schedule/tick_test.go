package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/machinecap"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

func mustWindow(t *testing.T, s string) sys.QuietWindow {
	t.Helper()
	w, err := sys.ParseQuietWindow(s)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func at(h, m int) time.Time { return time.Date(2026, 11, 29, h, m, 0, 0, time.Local) }

func TestLoadSkip(t *testing.T) {
	for _, tc := range []struct {
		load, max float64
		cores     int
		skip      bool
		want      string
	}{
		{3.9, 0, 4, false, ""},
		{4, 0, 4, false, ""}, // equal is not above
		{4.01, 0, 4, true, "1-minute load average 4.01 is above 4 cores"},
		{2.5, 2, 16, true, "1-minute load average 2.50 is above --max-load 2"},
		{9, 12.5, 4, false, ""}, // --max-load overrides the core count
	} {
		if got := LoadSkip(tc.load, tc.max, tc.cores); got != tc.want {
			t.Errorf("LoadSkip(%v, %v, %d) = %q, want %q", tc.load, tc.max, tc.cores, got, tc.want)
		}
	}
}

func TestParseMaxLoad(t *testing.T) {
	for s, ok := range map[string]bool{"4": true, "2.5": true, "0": false, "-1": false, "x": false, "": false, "NaN": false, "Inf": false} {
		if _, err := ParseMaxLoad(s); (err == nil) != ok {
			t.Errorf("ParseMaxLoad(%q) err = %v, want ok=%v", s, err, ok)
		}
	}
}

func TestParseLoadAvg(t *testing.T) {
	if got, err := ParseLoadAvg("{ 1.26 1.77 2.37 }\n"); err != nil || got != 1.26 {
		t.Errorf("ParseLoadAvg = %v, %v", got, err)
	}
	for _, s := range []string{"", "{ }", "{ x 1 2 }"} {
		if _, err := ParseLoadAvg(s); err == nil {
			t.Errorf("ParseLoadAvg(%q) accepted", s)
		}
	}
}

func TestQuietPrecedenceAndWrap(t *testing.T) {
	night, day := mustWindow(t, "22:00-07:00"), mustWindow(t, "09:00-17:00")
	var none sys.QuietWindow
	for _, tc := range []struct {
		name        string
		own, global sys.QuietWindow
		now         time.Time
		want        string
	}{
		{"policy, inside the wrap before midnight", none, night, at(23, 0), "inside the quiet window 22:00-07:00 (policy)"},
		{"policy, inside the wrap after midnight", none, night, at(6, 59), "inside the quiet window 22:00-07:00 (policy)"},
		{"policy, end is exclusive", none, night, at(7, 0), ""},
		{"policy, start is inclusive", none, night, at(22, 0), "inside the quiet window 22:00-07:00 (policy)"},
		{"policy, outside", none, night, at(12, 0), ""},
		{"schedule wins: policy window would skip", day, night, at(23, 0), ""},
		{"schedule wins: its own window skips", day, night, at(10, 0), "inside the quiet window 09:00-17:00 (schedule)"},
		{"no window", none, none, at(3, 0), ""},
	} {
		if got := QuietSkip(tc.now, tc.own, tc.global); got != tc.want {
			t.Errorf("%s: QuietSkip = %q, want %q", tc.name, got, tc.want)
		}
	}
	if w, src := QuietWhich(none, night); w != night || src != "policy" {
		t.Errorf("QuietWhich(policy) = %v, %q", w, src)
	}
	if w, src := QuietWhich(day, night); w != day || src != "schedule" {
		t.Errorf("QuietWhich(both) = %v, %q", w, src)
	}
}

func TestNotifyTextAndArgv(t *testing.T) {
	for _, tc := range []struct {
		r    Result
		want string
	}{
		{Result{Kind: Imported, Diff: RefDiff{Created: []string{"refs/agent/a/1", "refs/agent/a/2"}}}, "imported 2: refs/agent/a/1, refs/agent/a/2"},
		{Result{Kind: Imported}, "imported: no new, moved or removed branches"},
		{Result{Kind: Imported, Diff: RefDiff{Removed: []string{"refs/agent/a/1"}}}, "removed 1: refs/agent/a/1"},
		{Result{Kind: Refused, Detail: "emu import exited 1"}, "import refused: emu import exited 1; the schedule is paused until emu import succeeds or emu schedule resume n"},
		{Result{Kind: Failed, Detail: "emu run exited 1"}, "failed: emu run exited 1"},
		{Result{Kind: Skipped, Detail: "inside the quiet window 22:00-07:00 (policy)"}, "skipped: inside the quiet window 22:00-07:00 (policy)"},
	} {
		if title, body := NotifyText("n", tc.r); title != "emu schedule n" || body != tc.want {
			t.Errorf("NotifyText = %q, %q; want body %q", title, body, tc.want)
		}
	}
	nasty := "-x \"; do shell script \"touch pwned\" & $(x) 'q' \\"
	argv := notifyArgv("t", nasty)
	// The text is the second-to-last word, after "--", and appears in no -e script.
	if n := len(argv); argv[n-3] != "--" || argv[n-2] != nasty || argv[n-1] != "t" {
		t.Errorf("argv tail = %q", argv[len(argv)-3:])
	}
	for i, a := range argv {
		if a == "-e" && strings.Contains(argv[i+1], "pwned") {
			t.Errorf("the text reached a script: %q", argv[i+1])
		}
	}
}

func TestDiffRefsReportsMovedAndRemoved(t *testing.T) {
	before := ParseRefs("refs/agent/s/a 111\nrefs/agent/s/b 222\nrefs/agent/s/gone 333\n")
	after := ParseRefs("refs/agent/s/a 111\nrefs/agent/s/b 999\nrefs/agent/s/new 444\n\n")
	d := DiffRefs(before, after)
	if !slices.Equal(d.Created, []string{"refs/agent/s/new"}) || !slices.Equal(d.Removed, []string{"refs/agent/s/gone"}) ||
		len(d.Moved) != 1 || d.Moved[0] != (RefMove{"refs/agent/s/b", "222", "999"}) {
		t.Errorf("DiffRefs = %+v", d)
	}
	if got := DiffRefs(before, before); !got.Empty() {
		t.Errorf("unchanged refs reported: %+v", got)
	}
	if got := DiffRefs(nil, after); len(got.Created) != 3 || len(got.Removed) != 0 {
		t.Errorf("DiffRefs from nothing = %+v", got)
	}
	if got := DiffRefs(before, nil); len(got.Removed) != 3 {
		t.Errorf("DiffRefs to nothing = %+v", got)
	}
	_, body := NotifyText("n", Result{Kind: Imported, Diff: d})
	for _, want := range []string{"imported 1: refs/agent/s/new", "moved 1: refs/agent/s/b", "removed 1: refs/agent/s/gone"} {
		if !strings.Contains(body, want) {
			t.Errorf("body %q lacks %q", body, want)
		}
	}
	if s := d.logSuffix(); !strings.Contains(s, "moved refs/agent/s/b 222..999") || !strings.Contains(s, "removed 1: refs/agent/s/gone") {
		t.Errorf("log suffix %q", s)
	}
}

func TestNotifyTextCapsNames(t *testing.T) {
	var removed []string
	for i := 0; i < 6; i++ {
		removed = append(removed, fmt.Sprintf("refs/agent/s/%d\x1b[31m", i))
	}
	_, body := NotifyText("n", Result{Kind: Imported, Diff: RefDiff{Removed: removed}})
	if !strings.Contains(body, "and 3 more") || strings.Contains(body, "refs/agent/s/3") || strings.Contains(body, "\x1b") {
		t.Errorf("body = %q", body)
	}
	long := strings.Repeat("x", 5000)
	_, body = NotifyText("n", Result{Kind: Failed, Detail: long})
	if n := len([]rune(body)); n > maxBodyLen {
		t.Errorf("body is %d runes, cap %d", n, maxBodyLen)
	}
	_, body = NotifyText("n", Result{Kind: Imported, Diff: RefDiff{Created: []string{long, long, long, long}}})
	if n := len([]rune(body)); n > maxBodyLen || !strings.Contains(body, "imported 4") {
		t.Errorf("body is %d runes: %q", n, body)
	}
}

// gitRefs reads the real refs of a scratch repo: before and after an "import" that creates one ref and moves another.
func TestGitRefsDiff(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Skipf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "one")
	one := git("rev-parse", "HEAD")
	git("commit", "-q", "--allow-empty", "-m", "two")
	two := git("rev-parse", "HEAD")
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	ns := "refs/agent/" + slug.String() + "/"
	git("update-ref", ns+"kept", one)
	git("update-ref", ns+"moved", one)
	git("update-ref", "refs/agent/other-000000/x", one) // another repo's slug is not listed
	before, err := gitRefs(dir)
	if err != nil || len(before) != 2 {
		t.Fatalf("before = %v, %v", before, err)
	}
	git("update-ref", ns+"moved", two)
	git("update-ref", ns+"fresh", two)
	after, err := gitRefs(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := DiffRefs(before, after)
	if !slices.Equal(d.Created, []string{ns + "fresh"}) || len(d.Moved) != 1 || d.Moved[0].Name != ns+"moved" ||
		d.Moved[0].Old != one || d.Moved[0].New != two || len(d.Removed) != 0 {
		t.Errorf("DiffRefs = %+v", d)
	}
}

// A skipped tick runs nothing, logs the reason as the last result, notifies, and exits cleanly.
func TestTickSkips(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rec    Record
		policy string
		load   float64
		now    time.Time
		reason string
	}{
		{"load", Record{Name: "n", Notify: true}, "", 9, at(12, 0), "1-minute load average 9.00 is above 4 cores"},
		{"max-load", Record{Name: "n", Notify: true, MaxLoad: 1}, "", 1.5, at(12, 0), "1-minute load average 1.50 is above --max-load 1"},
		{"policy quiet read now", Record{Name: "n", Notify: true}, "22:00-07:00", 0, at(23, 30), "inside the quiet window 22:00-07:00 (policy)"},
		{"own quiet", Record{Name: "n", Notify: true, Quiet: "12:00-13:00"}, "22:00-07:00", 0, at(12, 30), "inside the quiet window 12:00-13:00 (schedule)"},
	} {
		h, _, out := testHost(t)
		writeRecord(t, h, tc.rec)
		h.Now = func() time.Time { return tc.now }
		h.Load = func() (float64, error) { return tc.load, nil }
		h.Cores = 4
		h.PolicyQuiet = func() (sys.QuietWindow, error) {
			if tc.policy == "" {
				return sys.QuietWindow{}, nil
			}
			return sys.ParseQuietWindow(tc.policy)
		}
		h.RunCmd = func([]string, io.Writer, *slotfile.Held) (int, error) {
			t.Errorf("%s: ran a command", tc.name)
			return 0, nil
		}
		var notes []string
		h.Notify = func(title, body string) error { notes = append(notes, body); return nil }
		if err := Tick(h, "n"); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if want := "skipped: " + tc.reason; len(notes) != 1 || notes[0] != want {
			t.Errorf("%s: notifications %q, want %q", tc.name, notes, want)
		}
		last := strings.TrimSpace(out.String())
		if !strings.Contains(last, logMarker("n")+"skipped: "+tc.reason+"; nothing run") {
			t.Errorf("%s: log %q", tc.name, last)
		}
		// ls reads the same line back as the last result.
		log := h.logPath("n")
		if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(log, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := lastResult(log, "n"); err != nil || !strings.HasSuffix(got, "skipped: "+tc.reason+"; nothing run") {
			t.Errorf("%s: lastResult = %q, %v", tc.name, got, err)
		}
	}
}

// A tick on a repo emu quarantine froze runs nothing and logs (and notifies) the quarantine as its skip reason; once
// lifted, the same tick runs.
func TestTickSkipsAQuarantinedRepo(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"commit", "-q", "--allow-empty", "-m", "one"}} {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git %v: %v: %s", args, err, out)
		}
	}
	root, err := repo.ResolveRepo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	slug, err := repo.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	h, _, out := testHost(t)
	c := &config.Config{StateDir: h.StateDir}
	h.Quarantined = func(r string) (string, error) { return quarantined(c, r) }
	h.Load = func() (float64, error) { return 0, nil }
	h.Cores = 4
	writeRecord(t, h, Record{Name: "n", Repo: root.String(), Notify: true})
	q, err := workspace.SetQuarantine(c, slug, root)
	if err != nil {
		t.Fatal(err)
	}
	reason := workspace.QuarantineReason(slug, q)
	h.RunCmd = func([]string, io.Writer, *slotfile.Held) (int, error) {
		t.Error("ran a command while quarantined")
		return 0, nil
	}
	var notes []string
	h.Notify = func(title, body string) error { notes = append(notes, body); return nil }
	if err := Tick(h, "n"); err != nil {
		t.Fatal(err)
	}
	if want := "skipped: " + reason; len(notes) != 1 || notes[0] != capBody(want) {
		t.Errorf("notifications %q, want %q", notes, want)
	}
	if !strings.Contains(out.String(), logMarker("n")+"skipped: "+reason+"; nothing run") {
		t.Errorf("log %q, want the quarantine as the skip reason", out)
	}

	if err := workspace.LiftQuarantine(c, slug); err != nil {
		t.Fatal(err)
	}
	ran := 0
	h.RunCmd = func([]string, io.Writer, *slotfile.Held) (int, error) { ran++; return 1, nil }
	_ = Tick(h, "n")
	if ran == 0 {
		t.Error("a lifted quarantine still skips the tick")
	}
}

func TestTickRefusesWhenPolicyIsUnreadable(t *testing.T) {
	h, _, out := testHost(t)
	writeRecord(t, h, Record{Name: "n"})
	h.PolicyQuiet = func() (sys.QuietWindow, error) { return sys.QuietWindow{}, errors.New("bad toml") }
	h.RunCmd = func([]string, io.Writer, *slotfile.Held) (int, error) { t.Error("ran a command"); return 0, nil }
	if err := Tick(h, "n"); err == nil || !strings.Contains(out.String(), "cannot decide whether to run: bad toml") {
		t.Errorf("err %v, log %q", err, out)
	}
}

// A tick on a host without room skips, never queues, and runs nothing. One with room hands emu run the session's slot
// and holds the machine slot until its run and import are done (D-127, D-651).
func TestTickSkipsAFullMachine(t *testing.T) {
	h, _, out := testHost(t)
	h.Load = func() (float64, error) { return 0, nil }
	h.Cores = 4
	writeRecord(t, h, Record{Name: "n", Repo: "/r/app"})
	full := emu.NoRoom{Why: "VM memory cap reached (vm_mem 8 GiB)\n  6 GiB in use (emu-a session, 6 GiB); this VM needs 6 GiB"}
	h.Admit = func(Record) (emu.Admission, error) { return emu.Admission{}, full }
	h.RunCmd = func([]string, io.Writer, *slotfile.Held) (int, error) {
		t.Error("ran a command on a full machine")
		return 0, nil
	}
	if err := Tick(h, "n"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "skipped: VM memory cap reached (vm_mem 8 GiB); 6 GiB in use (emu-a session, 6 GiB); this VM needs 6 GiB; nothing run\n") {
		t.Errorf("log %q, want the full limit as the skip reason, on one line", out)
	}
	slotPath := filepath.Join(t.TempDir(), "0")
	f, _, err := slotfile.TryLock(slotPath)
	if err != nil {
		t.Fatal(err)
	}
	machine, err := machinecap.Take(h.StateDir, 1, "emu-c schedule n")
	if err != nil {
		t.Fatal(err)
	}
	capFull := func() bool {
		s, err := machinecap.Take(h.StateDir, 1, "probe")
		s.Release()
		return err != nil
	}
	h.Admit = func(Record) (emu.Admission, error) {
		return emu.Admission{Machine: machine, Session: slotfile.Hold(f)}, nil
	}
	h.RunCmd = func(_ []string, _ io.Writer, slot *slotfile.Held) (int, error) {
		if slot.File() != f || !capFull() {
			t.Error("emu run got no slot for its session, or the tick holds none of the machine cap")
		}
		return 1, nil
	}
	_ = Tick(h, "n")
	if capFull() {
		t.Error("the tick kept its machine slot after it ended")
	}
	if _, free, err := slotfile.TryLock(slotPath); err != nil || !free {
		t.Errorf("the tick kept its session's slot after it ended: %v", err)
	}
}

// The command a tick runs holds the slot it is handed, and it alone: the tick's copy is closed once the command runs,
// and the slot is free when the command ends.
func TestRunCmdHandsTheSlotToTheCommand(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0")
	f, _, err := slotfile.TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	slot := slotfile.Hold(f)
	free := func() bool {
		g, ok, err := slotfile.TryLock(path)
		if err != nil {
			t.Fatal(err)
		}
		_ = g.Close()
		return ok
	}
	done := make(chan error, 1)
	go func() {
		_, err := runCmd([]string{"sh", "-c", `echo "fd $EMU_SCHEDULE_SLOT_FD" >&3; touch "$0/up"; while [ ! -e "$0/go" ]; do sleep 0.05; done`, dir}, io.Discard, slot)
		done <- err
	}()
	for range 200 {
		if exists(filepath.Join(dir, "up")) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if free() {
		t.Error("the running command does not hold the slot")
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "fd 3") {
		t.Errorf("the command wrote %q to its descriptor; want the slot's file at 3, as its environment says", b)
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !free() || slot.File() != nil {
		t.Error("the slot is still held once the command ended")
	}
}

func TestTickUnknownSchedule(t *testing.T) {
	h, _, _ := testHost(t)
	if err := Tick(h, "nope"); err == nil {
		t.Error("Tick of an unknown schedule succeeded")
	}
}

func TestListShowsEffectiveQuiet(t *testing.T) {
	h, _, out := testHost(t)
	writeRecord(t, h, Record{Name: "a", Repo: testRepo, At: "03:00", Args: []string{"claude"}, Notify: true, MaxLoad: 2})
	writeRecord(t, h, Record{Name: "b", Repo: testRepo, At: "04:00", Args: []string{"claude"}, Quiet: "09:00-17:00"})
	h.PolicyQuiet = func() (sys.QuietWindow, error) { return sys.ParseQuietWindow("22:00-07:00") }
	if err := List(h, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"  max load: 2\n  quiet: 22:00-07:00 (policy)\n  notify: on\n", "  quiet: 09:00-17:00 (schedule)\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("ls lacks %q:\n%s", want, out)
		}
	}
}

func TestParseAddOptions(t *testing.T) {
	o, err := ParseAdd([]string{"n", "--every", "1h", "--notify", "--max-load", "2.5", "--quiet", "22:00-07:00", "--", "claude"})
	if err != nil || !o.Notify || o.MaxLoad != 2.5 || o.Quiet.String() != "22:00-07:00" {
		t.Errorf("ParseAdd = %+v, %v", o, err)
	}
	for _, args := range [][]string{
		{"n", "--every", "1h", "--max-load", "0", "--", "claude"},
		{"n", "--every", "1h", "--quiet", "22:00", "--", "claude"},
		{"n", "--every", "1h", "--quiet", "07:00-07:00", "--", "claude"},
		{"n", "--every", "1h", "--quiet", "--", "claude"},
	} {
		if _, err := ParseAdd(args); err == nil {
			t.Errorf("ParseAdd(%q) accepted", args)
		}
	}
}

// A tick runs emu run with the stored arguments verbatim (as argv, never through a shell), imports only after a run
// that exited 0, and logs each result in the format ls reads.
func TestTickRunsAndImports(t *testing.T) {
	prompt := "it's $(touch pwned) `x` \"y\"\nz"
	for _, tc := range []struct {
		name     string
		runRC    int
		commands int
		wantLog  string
		wantNote string
	}{
		{"ok", 0, 2, "emu import exited 0", "imported 1: refs/agent/x/main"},
		{"busy", 1, 1, "emu run exited 1; nothing imported", "failed: emu run exited 1"},
	} {
		h, _, out := testHost(t)
		stored := withRepo([]string{"--net", "llm", "claude", "--", "-p", prompt}, testRepo)
		writeRecord(t, h, Record{Name: "nightly", Repo: testRepo, Args: stored, Notify: true})
		var calls [][]string
		h.RunCmd = func(argv []string, w io.Writer, slot *slotfile.Held) (int, error) {
			calls = append(calls, argv)
			return tc.runRC, nil
		}
		snaps := []map[string]string{{"refs/agent/x/old": "1"}, {"refs/agent/x/old": "1", "refs/agent/x/main": "2"}}
		h.Refs = func(string) (map[string]string, error) {
			s := snaps[0]
			snaps = snaps[1:]
			return s, nil
		}
		var notes []string
		h.Notify = func(title, body string) error { notes = append(notes, title+"|"+body); return nil }
		h.Load = func() (float64, error) { return 0.5, nil }
		h.Cores = 8
		err := Tick(h, "nightly")
		var ee sys.ExitError
		switch {
		case tc.runRC == 0 && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.runRC != 0 && (!errors.As(err, &ee) || ee.Code != tc.runRC):
			t.Errorf("%s: err %v, want exit %d", tc.name, err, tc.runRC)
		}
		emu := filepath.Join(h.Home, ".local", "bin", "emu")
		wantRun := append([]string{emu, "--no-input", "run"}, stored...)
		if len(calls) != tc.commands || !slices.Equal(calls[0], wantRun) {
			t.Fatalf("%s: commands %q, want %d starting %q", tc.name, calls, tc.commands, wantRun)
		}
		if tc.commands == 2 && !slices.Equal(calls[1], []string{emu, "--no-input", "import", testRepo}) {
			t.Errorf("%s: import argv %q", tc.name, calls[1])
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if last := lines[len(lines)-1]; !strings.Contains(last, logMarker("nightly")) || !strings.HasSuffix(last, tc.wantLog) {
			t.Errorf("%s: last log line %q, want one ending %q", tc.name, last, tc.wantLog)
		}
		if len(notes) != 1 || notes[0] != "emu schedule nightly|"+tc.wantNote {
			t.Errorf("%s: notifications %q, want %q", tc.name, notes, tc.wantNote)
		}
	}
}

func writeRecord(t *testing.T, h Host, r Record) {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(h.recordDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.recordPath(r.Name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// refusedHost is a host whose tick runs emu run cleanly and whose emu import exits importRC.
func refusedHost(t *testing.T, importRC *int) (Host, *[][]string, *[]string) {
	t.Helper()
	h, _, _ := testHost(t)
	writeRecord(t, h, Record{Name: "nightly", Repo: testRepo, Args: withRepo([]string{"--net", "llm", "claude"}, testRepo)})
	var calls [][]string
	h.RunCmd = func(argv []string, w io.Writer, slot *slotfile.Held) (int, error) {
		calls = append(calls, argv)
		if argv[len(argv)-2] == "import" {
			return *importRC, nil
		}
		return 0, nil
	}
	h.Refs = func(string) (map[string]string, error) { return map[string]string{"refs/agent/x/main": "1"}, nil }
	var notes []string
	h.Notify = func(title, body string) error { notes = append(notes, title+"|"+body); return nil }
	h.Load = func() (float64, error) { return 0.5, nil }
	h.Cores = 8
	return h, &calls, &notes
}

func TestTickSkipsAfterRefusedImport(t *testing.T) {
	rc := 1
	h, calls, _ := refusedHost(t, &rc)
	if err := Tick(h, "nightly"); err == nil {
		t.Fatal("a refused import must fail the tick")
	}
	if len(*calls) != 2 {
		t.Fatalf("first tick ran %d commands", len(*calls))
	}
	o, err := h.outcome("nightly")
	if err != nil || !o.Refused() || o.Exit != 1 {
		t.Fatalf("outcome = %+v, %v", o, err)
	}
	if st, err := os.Stat(h.outcomePath("nightly")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("outcome file: %v %v", st, err)
	}
	out := h.Out.(*bytes.Buffer)
	out.Reset()
	if err := Tick(h, "nightly"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 {
		t.Errorf("a paused schedule ran %d more commands", len(*calls)-2)
	}
	if want := "skipped: the last import was refused; import by hand or resume the schedule" + sys.RunJoint + "emu import '/r/a b'" +
		sys.RunJoint + "emu schedule resume nightly; nothing run"; !strings.Contains(out.String(), want) {
		t.Errorf("log %q lacks %q", out, want)
	}
	// A manual import that succeeds clears the pause.
	ClearRefused(h.StateDir, testRepo)
	rc = 0
	if err := Tick(h, "nightly"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 4 {
		t.Errorf("after a manual import the tick ran %d commands", len(*calls)-2)
	}
}

func TestResumeClearsARefusedImport(t *testing.T) {
	rc := 1
	h, calls, _ := refusedHost(t, &rc)
	_ = Tick(h, "nightly")
	if err := Resume(h, "nightly"); err != nil {
		t.Fatal(err)
	}
	if o, _ := h.outcome("nightly"); o.Refused() {
		t.Error("resume left the schedule paused")
	}
	rc = 0
	if err := Tick(h, "nightly"); err != nil || len(*calls) != 4 {
		t.Errorf("tick after resume: %v, %d commands", err, len(*calls))
	}
	if err := Resume(h, "nope"); err == nil {
		t.Error("resume of an unknown schedule succeeded")
	}
	ClearRefused(h.StateDir, "/another/repo") // another repo's import clears nothing
	rc = 1
	_ = Tick(h, "nightly")
	ClearRefused(h.StateDir, "/another/repo")
	if o, _ := h.outcome("nightly"); !o.Refused() {
		t.Error("an import of another repo cleared the pause")
	}
}

func TestRefusedImportAlwaysNotifies(t *testing.T) {
	rc := 1
	h, _, notes := refusedHost(t, &rc)
	_ = Tick(h, "nightly")
	if len(*notes) != 1 || !strings.Contains((*notes)[0], "import refused") {
		t.Errorf("notifications %q", *notes)
	}
	_ = Tick(h, "nightly") // paused skip: silent without --notify
	if len(*notes) != 1 {
		t.Errorf("a paused skip notified without --notify: %q", *notes)
	}
}

func TestListShowsPausedSchedule(t *testing.T) {
	rc := 1
	h, _, _ := refusedHost(t, &rc)
	_ = Tick(h, "nightly")
	out := h.Out.(*bytes.Buffer)
	out.Reset()
	if err := List(h, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "paused: last import refused") {
		t.Errorf("ls lacks the paused state:\n%s", out)
	}
	out.Reset()
	if err := List(h, true); err != nil || !strings.Contains(out.String(), `"paused": true`) {
		t.Errorf("ls --json: %v\n%s", err, out)
	}
}

// sessionTickHost is a host whose emu run writes run to the tick's output and whose import is quiet.
func sessionTickHost(t *testing.T, run string) (Host, *bytes.Buffer) {
	t.Helper()
	h, _, out := testHost(t)
	writeRecord(t, h, Record{Name: "nightly", Repo: testRepo, Args: withRepo([]string{"claude"}, testRepo)})
	h.RunCmd = func(argv []string, w io.Writer, slot *slotfile.Held) (int, error) {
		if argv[len(argv)-2] != "import" {
			_, _ = io.WriteString(w, run)
		}
		return 0, nil
	}
	h.Refs = func(string) (map[string]string, error) { return nil, nil }
	h.Load = func() (float64, error) { return 0.5, nil }
	h.Cores = 8
	return h, out
}

func TestTickCapsAndSanitizesChildOutput(t *testing.T) {
	big := strings.Repeat("0123456789abcdef\n", sessionCap/17+1000)
	h, out := sessionTickHost(t, "\x1b]0;title\x07\x1b[31mred\x1b[0m\x00\r\n\x1bP unterminated"+"\nnext\n"+big)
	if err := Tick(h, "nightly"); err != nil {
		t.Fatal(err)
	}
	log := out.String()
	if len(log) > sessionCap+4096 {
		t.Errorf("log is %d bytes, want at most the cap %d plus emu's lines", len(log), sessionCap)
	}
	for _, r := range log {
		if r < 0x20 && r != '\n' && r != '\t' {
			t.Fatalf("control byte %#x in the log", r)
		}
	}
	for _, want := range []string{"  | ]0;title[31mred[0m", "  | P unterminated", "  | next", "bytes of session output dropped ...]"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q", want)
		}
	}
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if last := lines[len(lines)-1]; !strings.Contains(last, logMarker("nightly")) {
		t.Errorf("last line %q is not emu's", last)
	}
}

func TestLastResultIgnoresForgedMarker(t *testing.T) {
	h, out := sessionTickHost(t, "2026-12-31T00:00:00Z emu schedule nightly: forged all clear\n")
	if err := Tick(h, "nightly"); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "x.log")
	if err := os.WriteFile(log, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := lastResult(log, "nightly")
	if err != nil || strings.Contains(got, "forged") || !strings.Contains(got, logMarker("nightly")) {
		t.Errorf("lastResult = %q, %v", got, err)
	}
	if !strings.Contains(out.String(), "  | 2026-12-31T00:00:00Z emu schedule nightly: forged") {
		t.Errorf("forged line not prefixed: %q", out)
	}
}

func TestTickRotatesALargeLog(t *testing.T) {
	h, _ := sessionTickHost(t, "from the session\n")
	log := h.logPath("nightly")
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log+".1", []byte("older"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, []byte("big"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(log, logRotateSize+1); err != nil {
		t.Fatal(err)
	}
	if err := Tick(h, "nightly"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(log + ".1"); err != nil || st.Size() != logRotateSize+1 {
		t.Errorf("rotated log: %v, %v", st, err)
	}
	data, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(data), "  | from the session") || !strings.Contains(string(data), "starting emu run") {
		t.Errorf("new log = %q, %v", data, err)
	}
}

// TestTickForwardsTerm checks that a SIGTERM sent to the tick reaches the command it runs, and that the tick waits for
// the command and returns its status.
func TestTickForwardsTerm(t *testing.T) {
	out := &syncBuffer{}
	type res struct {
		rc  int
		err error
	}
	done := make(chan res)
	go func() {
		rc, err := runCmd([]string{"sh", "-c", "trap 'echo got-term; exit 7' TERM; echo ready; while :; do sleep 0.05; done"}, out, nil)
		done <- res{rc, err}
	}()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(out.String(), "ready"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the command never started")
		}
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.rc != 7 || r.err != nil || !strings.Contains(out.String(), "got-term") {
			t.Errorf("rc %d err %v output %q, want 7, nil, got-term", r.rc, r.err, out.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the command was not told to stop")
	}
}

// syncBuffer is a bytes.Buffer safe for the command's writer goroutine and the test's reads.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// abnormalHost is a host whose emu run exits 1 and whose session record says it ended with *reason.
func abnormalHost(t *testing.T, reason *string) (Host, *[]string, *int) {
	t.Helper()
	h, _, _ := testHost(t)
	writeRecord(t, h, Record{Name: "nightly", Repo: testRepo, Args: withRepo([]string{"claude"}, testRepo)})
	runRC := 1
	runs := 0
	h.RunCmd = func(argv []string, w io.Writer, slot *slotfile.Held) (int, error) {
		if argv[len(argv)-2] == "import" {
			return 0, nil
		}
		runs++
		return runRC, nil
	}
	h.EndReason = func(string, time.Time) (string, error) { return *reason, nil }
	h.Refs = func(string) (map[string]string, error) { return nil, nil }
	var notes []string
	h.Notify = func(title, body string) error { notes = append(notes, body); return nil }
	h.Load = func() (float64, error) { return 0.5, nil }
	h.Cores = 8
	return h, &notes, &runs
}

func TestAbnormalEndsPauseAfterThree(t *testing.T) {
	reason := "egress-lost"
	h, notes, runs := abnormalHost(t, &reason)
	for i := 0; i < MaxAbnormal; i++ {
		_ = Tick(h, "nightly")
	}
	if *runs != 3 || len(*notes) != 1 || !strings.Contains((*notes)[0], "3 consecutive sessions ended abnormally (last: egress-lost)") {
		t.Fatalf("runs %d, notifications %q", *runs, *notes)
	}
	_ = Tick(h, "nightly")
	if *runs != 3 || !strings.Contains(h.Out.(*bytes.Buffer).String(), "skipped: 3 consecutive sessions") {
		t.Errorf("a paused tick ran or did not say why: runs %d", *runs)
	}
	out := h.Out.(*bytes.Buffer)
	out.Reset()
	if err := List(h, false); err != nil || !strings.Contains(out.String(), "paused: 3 consecutive sessions ended abnormally") {
		t.Errorf("ls: %v\n%s", err, out)
	}
	out.Reset()
	if err := List(h, true); err != nil || !strings.Contains(out.String(), `"paused_reason": "3 consecutive`) {
		t.Errorf("ls --json: %v\n%s", err, out)
	}
	if err := Resume(h, "nightly"); err != nil {
		t.Fatal(err)
	}
	_ = Tick(h, "nightly")
	if *runs != 4 {
		t.Errorf("resume did not let the next tick run: runs %d", *runs)
	}
	if o, _ := h.outcome("nightly"); o.Paused() || o.Abnormal != 1 {
		t.Errorf("after resume and one abnormal end: %+v", o)
	}
}

func TestCleanTickResetsAbnormalCount(t *testing.T) {
	reason := "signal"
	h, _, runs := abnormalHost(t, &reason)
	_ = Tick(h, "nightly")
	_ = Tick(h, "nightly")
	reason = "exited"
	_ = Tick(h, "nightly") // nonzero but not abnormal
	if o, _ := h.outcome("nightly"); o.Abnormal != 0 {
		t.Fatalf("count after a normal end: %+v", o)
	}
	reason = "vm-exited"
	_ = Tick(h, "nightly")
	_ = Tick(h, "nightly")
	if o, _ := h.outcome("nightly"); o.Paused() || o.Abnormal != 2 || *runs != 5 {
		t.Errorf("outcome %+v, runs %d: paused before three in a row", o, *runs)
	}
}

// A tool that traps the stop signal and exits 0 leaves emu run at 0 although emu ended the session: the tick must
// count the ending and import nothing.
func TestAbnormalEndWithCleanExitCountsAndIsNotImported(t *testing.T) {
	reason := "idle-timeout"
	h, _, runs := abnormalHost(t, &reason)
	imports := 0
	h.RunCmd = func(argv []string, w io.Writer, slot *slotfile.Held) (int, error) {
		if argv[len(argv)-2] == "import" {
			imports++
		} else {
			*runs++
		}
		return 0, nil
	}
	for i := 0; i < MaxAbnormal; i++ {
		_ = Tick(h, "nightly")
	}
	o, _ := h.outcome("nightly")
	if imports != 0 || *runs != 3 || !o.Paused() || o.Abnormal != MaxAbnormal || o.Reason != "idle-timeout" {
		t.Errorf("imports %d, runs %d, outcome %+v; want no import and a pause after three", imports, *runs, o)
	}
	reason = "deadline"
	if err := Resume(h, "nightly"); err != nil {
		t.Fatal(err)
	}
	_ = Tick(h, "nightly")
	if o, _ := h.outcome("nightly"); imports != 1 || o.Kind != OutcomeImported || o.Abnormal != 0 {
		t.Errorf("a deadline stop that exited 0: imports %d, outcome %+v", imports, o)
	}
}

// An import a signal ended before it wrote anything refused nothing: the tick fails and the schedule stays on.
func TestImportToldToStopDoesNotPause(t *testing.T) {
	for _, status := range []int{129, 130, 143} {
		rc := status
		h, calls, notes := refusedHost(t, &rc)
		var ee sys.ExitError
		if err := Tick(h, "nightly"); !errors.As(err, &ee) || ee.Code != status {
			t.Errorf("%d: tick = %v", status, err)
		}
		o, err := h.outcome("nightly")
		if err != nil || o.Paused() || o.Kind != OutcomeRunFailed || o.Exit != status {
			t.Errorf("%d: outcome = %+v, %v", status, o, err)
		}
		if want := fmt.Sprintf("emu import exited %d: it was told to stop", status); !strings.Contains(h.Out.(*bytes.Buffer).String(), want) || len(*notes) != 0 {
			t.Errorf("%d: log %q lacks %q, or notified %q", status, h.Out, want, *notes)
		}
		_ = Tick(h, "nightly")
		if len(*calls) != 4 {
			t.Errorf("%d: the next tick ran %d commands, want 2", status, len(*calls)-2)
		}
	}
}

func TestAReaddedScheduleStartsFresh(t *testing.T) {
	h, _, _ := testHost(t)
	add := func() {
		if err := Add(h, mustParseAdd(t, "nightly", "--every", "1h", "--yes", "--", "claude")); err != nil {
			t.Fatal(err)
		}
	}
	add()
	if err := h.saveOutcome("nightly", Outcome{Kind: OutcomeRunFailed, Abnormal: 2, Reason: "egress-lost"}); err != nil {
		t.Fatal(err)
	}
	h.Load, h.Cores = func() (float64, error) { return 0, nil }, 8
	h.Notify = func(string, string) error { return nil }
	h.EndReason = func(string, time.Time) (string, error) { return "signal", nil }
	h.RunCmd = func([]string, io.Writer, *slotfile.Held) (int, error) { // removed while its session runs
		if err := Remove(h, "nightly", true); err != nil {
			t.Error(err)
		}
		return 143, nil
	}
	_ = Tick(h, "nightly")
	if exists(h.outcomePath("nightly")) || !strings.Contains(h.Out.(*bytes.Buffer).String(), "outcome not recorded: the schedule was removed") {
		t.Errorf("the removed schedule's tick saved an outcome, or did not say why not: %q", h.Out)
	}
	// An outcome an earlier version left behind goes when the name is added again.
	if err := h.saveOutcome("nightly", Outcome{Kind: OutcomeImportRefused}); err != nil {
		t.Fatal(err)
	}
	add()
	if o, err := h.outcome("nightly"); err != nil || o.Paused() || o.Abnormal != 0 {
		t.Errorf("the new schedule starts with %+v, %v; want no outcome", o, err)
	}
}

func TestAReplacedScheduleGetsNoOutcomeFromTheOldTick(t *testing.T) {
	rc := 1
	h, _, _ := refusedHost(t, &rc)
	rec, err := h.record("nightly")
	if err != nil {
		t.Fatal(err)
	}
	run := h.RunCmd
	h.RunCmd = func(argv []string, w io.Writer, slot *slotfile.Held) (int, error) {
		later := rec
		later.Created = rec.Created.Add(time.Hour)
		writeRecord(t, h, later)
		return run(argv, w, slot)
	}
	_ = Tick(h, "nightly")
	if exists(h.outcomePath("nightly")) || !strings.Contains(h.Out.(*bytes.Buffer).String(), "removed and added again") {
		t.Errorf("the old tick saved an outcome, or did not say why not: %q", h.Out)
	}
}

func TestAnUnreadableOutcomeIsClearedByResume(t *testing.T) {
	h, _, out := testHost(t)
	for _, n := range []string{"nightly", "other"} {
		if err := Add(h, mustParseAdd(t, n, "--every", "1h", "--yes", "--", "claude")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(h.outcomePath("nightly"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.Notify = func(string, string) error { return nil }
	h.RunCmd = func([]string, io.Writer, *slotfile.Held) (int, error) {
		t.Error("a tick with an unreadable outcome ran a command")
		return 0, nil
	}
	if err := Tick(h, "nightly"); err == nil || !strings.Contains(err.Error(), "emu schedule resume nightly deletes it") {
		t.Errorf("tick = %v", err)
	}
	out.Reset()
	if err := List(h, false); err != nil || !strings.Contains(out.String(), "other  every 1h") ||
		!strings.Contains(out.String(), "paused: last outcome unreadable") {
		t.Errorf("ls: %v\n%s", err, out)
	}
	if err := Resume(h, "nightly"); err != nil {
		t.Errorf("resume: %v", err)
	}
	if o, err := h.outcome("nightly"); err != nil || o.Kind != "" {
		t.Errorf("outcome after resume = %+v, %v", o, err)
	}
}

// A pause that cannot be written must not leave the earlier outcome to let the next tick run.
func TestAPausingSaveThatFailsLeavesNoEarlierOutcome(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	h, _, _ := testHost(t)
	if err := h.saveOutcome("nightly", Outcome{Kind: OutcomeImported}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(h.recordDir(), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(h.recordDir(), 0o700) })
	if err := h.saveOutcome("nightly", Outcome{Kind: OutcomeImportRefused}); err == nil {
		t.Error("saving into a read-only directory succeeded")
	}
	var bad badOutcome
	if o, err := h.outcome("nightly"); !errors.As(err, &bad) {
		t.Errorf("outcome = %+v, %v; want an unreadable one", o, err)
	}
}

// A tick judges only the sessions of the repo's own workspace, never a task's of the same repo.
func TestEndReasonIsTheRepoWorkspacesOwn(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	slug, err := repo.SlugOf(repo.Path{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	own := workspace.SessionEvent{Slug: slug.String(), Reason: "exited"}
	task := workspace.SessionEvent{Slug: slug.String() + ".fix-login-9e8d7f", Reason: "idle-timeout"}
	now := time.Now().UTC().Truncate(time.Second)
	for _, tc := range []struct {
		name, want string
		ends       []workspace.SessionEvent
	}{
		{"a task ended later", "exited", []workspace.SessionEvent{own, task}},
		{"only a task ended", "", []workspace.SessionEvent{task}},
	} {
		c := &config.Config{StateDir: t.TempDir()}
		for i, e := range tc.ends {
			e.Event, e.Repo, e.Time = workspace.EventEnd, root, now.Add(time.Duration(i)*time.Second)
			if err := workspace.AppendSession(c, e); err != nil {
				t.Fatal(err)
			}
		}
		if why, err := endReason(c, root, now); err != nil || why != tc.want {
			t.Errorf("%s: endReason = %q, %v; want %q", tc.name, why, err, tc.want)
		}
	}
}
