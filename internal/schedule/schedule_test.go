package schedule

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

// fakeLaunchctl records every launchctl call; fail makes the calls whose first argument it names fail.
type fakeLaunchctl struct {
	calls [][]string
	fail  map[string]bool
}

func (f *fakeLaunchctl) Run(args ...string) error {
	f.calls = append(f.calls, args)
	if f.fail[args[0]] {
		return errors.New("launchctl " + args[0] + " failed")
	}
	return nil
}

const testRepo = "/r/a b"

// testHost is a macOS host in a temporary home with emu installed, a fake launchctl and no terminal.
func testHost(t *testing.T) (Host, *fakeLaunchctl, *bytes.Buffer) {
	t.Helper()
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "emu"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	fl := &fakeLaunchctl{}
	out := &bytes.Buffer{}
	return Host{
		Home: home, StateDir: filepath.Join(home, "state"), Path: "/usr/bin:/bin",
		Agents: launchdAgents{home: home, uid: 501, launchctl: fl.Run}, Console: sys.Console{In: strings.NewReader(""), Out: out}, Out: out,
		Now:  func() time.Time { return time.Date(2026, 11, 28, 3, 0, 0, 0, time.UTC) },
		Repo: func(string) (string, error) { return testRepo, nil },
	}, fl, out
}

func mustParseAdd(t *testing.T, args ...string) AddOptions {
	t.Helper()
	o, err := ParseAdd(args)
	if err != nil {
		t.Fatalf("ParseAdd(%q): %v", args, err)
	}
	return o
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func TestParseName(t *testing.T) {
	for _, ok := range []string{"a", "nightly-deps", "9", strings.Repeat("a", 32)} {
		if _, err := ParseName(ok); err != nil {
			t.Errorf("ParseName(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"", "-a", "Nightly", "a_b", "a.b", "a/b", "../a", "a b", strings.Repeat("a", 33)} {
		if _, err := ParseName(bad); err == nil {
			t.Errorf("ParseName(%q) accepted", bad)
		}
	}
}

func TestParseTimers(t *testing.T) {
	for _, ok := range []string{"15m", "900", "6h"} {
		if w, err := ParseEvery(ok); err != nil || w.Every.Duration() < MinEvery {
			t.Errorf("ParseEvery(%q) = %v, %v", ok, w, err)
		}
	}
	for _, bad := range []string{"14m", "899s", "1s", "0", "soon"} {
		if _, err := ParseEvery(bad); err == nil {
			t.Errorf("ParseEvery(%q) accepted", bad)
		}
	}
	for _, ok := range []string{"00:00", "03:30", "23:59"} {
		if _, err := ParseAt(ok); err != nil {
			t.Errorf("ParseAt(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"24:00", "3:30", "12:60", "12:5", "noon"} {
		if _, err := ParseAt(bad); err == nil {
			t.Errorf("ParseAt(%q) accepted", bad)
		}
	}
	if h, m := (When{At: "07:05"}).clock(); h != 7 || m != 5 {
		t.Errorf("clock = %d, %d", h, m)
	}
}

func TestParseAdd(t *testing.T) {
	o := mustParseAdd(t, "nightly", "--every", "6h", "--repo", "/r", "--yes", "--", "--yolo", "claude", "--", "-p", "bump deps")
	want := AddOptions{Name: "nightly", When: When{Every: sys.Timeout(6 * time.Hour)}, RepoArg: "/r",
		RunArgs: []string{"--net", "llm", "--yolo", "claude", "--", "-p", "bump deps"}, Yolo: true, Yes: true}
	if !equalAdd(o, want) {
		t.Errorf("ParseAdd = %#v, want %#v", o, want)
	}
	// A profile the schedule names is kept; the repo defaults to the current one.
	o = mustParseAdd(t, "--at", "03:30", "audit", "--", "--net", "dev", "codex")
	if o.RepoArg != "." || o.When.At != "03:30" || o.Yolo || !slices.Equal(o.RunArgs, []string{"--net", "dev", "codex"}) {
		t.Errorf("ParseAdd = %#v", o)
	}
}

func equalAdd(a, b AddOptions) bool {
	return a.Name == b.Name && a.When == b.When && a.RepoArg == b.RepoArg && slices.Equal(a.RunArgs, b.RunArgs) &&
		a.Yolo == b.Yolo && a.Yes == b.Yes
}

func TestParseAddRefuses(t *testing.T) {
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{[]string{"n", "--every", "1h"}, "follow --"},
		{[]string{"n", "--", "claude"}, "exactly one of"},
		{[]string{"n", "--every", "1h", "--at", "03:00", "--", "claude"}, "exactly one of"},
		{[]string{"n", "--every", "5m", "--", "claude"}, "under the 15m minimum"},
		{[]string{"--every", "1h", "--", "claude"}, "missing the schedule name"},
		{[]string{"n", "m", "--every", "1h", "--", "claude"}, "unexpected argument: m"},
		{[]string{"Bad", "--every", "1h", "--", "claude"}, "bad schedule name"},
		{[]string{"n", "--every", "1h", "--bogus", "--", "claude"}, "unknown option: --bogus"},
		{[]string{"n", "--every"}, "--every needs a value"},
		{[]string{"n", "--every", "1h", "--", "claude", "/some/repo"}, "name the repo with --repo"},
		{[]string{"n", "--every", "1h", "--", "/some/repo"}, "name the repo with --repo"},
		{[]string{"n", "--every", "1h", "--", "--fresh", "--force", "claude"}, "--fresh is refused"},
		{[]string{"n", "--every", "1h", "--", "--workspace", "two", "claude"}, "--workspace is refused"},
		{[]string{"n", "--every", "1h", "--", "--accept-risky", "claude"}, "unknown option: --accept-risky"},
		{[]string{"n", "--every", "1h", "--", "--no-input", "claude"}, "unknown option: --no-input"},
		{[]string{"n", "--every", "1h", "--", "claude", "a", "b"}, "emu run takes a tool and a repo"},
		{[]string{"n", "--every", "1h", "--", "--help"}, "emu run --help"},
		{[]string{"n", "--every", "1h", "--", "claude", "--", "-p", "a\x00b"}, "cannot carry"},
	} {
		_, err := ParseAdd(tc.args)
		var ue sys.UsageError
		if !errors.As(err, &ue) || ue.Help || !strings.Contains(ue.Msg, tc.msg) {
			t.Errorf("ParseAdd(%q) = %v; want a usage error containing %q", tc.args, err, tc.msg)
		}
	}
	if _, err := ParseAdd([]string{"-h"}); !errors.Is(err, sys.UsageError{Help: true}) {
		t.Errorf("ParseAdd(-h) = %#v; want help", err)
	}
}

func TestWithRepo(t *testing.T) {
	for _, tc := range []struct{ in, want []string }{
		{[]string{"--net", "llm", "claude"}, []string{"--net", "llm", "claude", "/r"}},
		{[]string{"claude", "--", "-p", "x"}, []string{"claude", "/r", "--", "-p", "x"}},
		{nil, []string{"/r"}},
	} {
		if got := withRepo(tc.in, "/r"); !slices.Equal(got, tc.want) {
			t.Errorf("withRepo(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

const goldenPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>com.emu.schedule.nightly</string>
	<key>ProgramArguments</key>
	<array>
		<string>/bin/sh</string>
		<string>-c</string>
		<string>echo &lt;&amp;&gt;</string>
		<string>a&#34;b&#xA;c</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>/usr/bin:/bin</string>
	</dict>
	<key>StartInterval</key>
	<integer>3600</integer>
	<key>RunAtLoad</key>
	<false/>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>/h/Library/Logs/emu-schedule-nightly.log</string>
	<key>StandardErrorPath</key>
	<string>/h/Library/Logs/emu-schedule-nightly.log</string>
</dict>
</plist>
`

func TestPlistGolden(t *testing.T) {
	j := Job{Label: Label("nightly"), Argv: []string{"/bin/sh", "-c", "echo <&>", "a\"b\nc"},
		When: When{Every: sys.Timeout(time.Hour)}, Path: "/usr/bin:/bin", Log: "/h/Library/Logs/emu-schedule-nightly.log"}
	if got := j.plist(); got != goldenPlist {
		t.Errorf("plist:\n%s\nwant:\n%s", got, goldenPlist)
	}
	j.When = When{At: "03:05"}
	cal := "\t<key>StartCalendarInterval</key>\n\t<dict>\n\t\t<key>Hour</key>\n\t\t<integer>3</integer>\n" +
		"\t\t<key>Minute</key>\n\t\t<integer>5</integer>\n\t</dict>\n"
	if got := j.plist(); !strings.Contains(got, cal) || strings.Contains(got, "StartInterval<") {
		t.Errorf("daily plist:\n%s", got)
	}
}

// programStrings is every <string> of a plist's ProgramArguments array, as an XML parser reads it back.
func programStrings(t *testing.T, plist string) []string {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(plist))
	var out []string
	inArray := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("plist is not well-formed XML: %v", err)
		}
		switch e := tok.(type) {
		case xml.StartElement:
			if e.Name.Local == "array" {
				inArray = true
			}
			if inArray && e.Name.Local == "string" {
				var s string
				if err := dec.DecodeElement(&s, &e); err != nil {
					t.Fatal(err)
				}
				out = append(out, s)
			}
		case xml.EndElement:
			if e.Name.Local == "array" {
				inArray = false
			}
		}
	}
}

// The tick command line survives the plist byte for byte, whatever characters the emu path holds.
func TestPlistRoundTripsArguments(t *testing.T) {
	argv := programArguments("n", "/h/it's $(x) <z> & \\ ünï/emu")
	j := Job{Label: Label("n"), Argv: argv, When: When{At: "01:00"}, Path: "/bin", Log: "/l"}
	if got := programStrings(t, j.plist()); !slices.Equal(got, argv) {
		t.Errorf("round trip:\n%q\nwant\n%q", got, argv)
	}
}

func TestXMLSafe(t *testing.T) {
	for _, s := range []string{"plain", "tab\tnl\ncr\r", "ünï", "😀"} {
		if !xmlSafe(s) {
			t.Errorf("xmlSafe(%q) = false", s)
		}
	}
	for _, s := range []string{"nul\x00", "bell\x07", "\xff", "\uFFFE"} {
		if xmlSafe(s) {
			t.Errorf("xmlSafe(%q) = true", s)
		}
	}
}

func TestAdd(t *testing.T) {
	h, fl, out := testHost(t)
	o := mustParseAdd(t, "nightly", "--every", "6h", "--yes", "--", "--yolo", "claude", "--", "-p", "bump deps")
	if err := Add(h, o); err != nil {
		t.Fatal(err)
	}
	emuBin := filepath.Join(h.Home, ".local", "bin", "emu")
	plist := filepath.Join(h.Home, "Library", "LaunchAgents", "com.emu.schedule.nightly.plist")
	if want := [][]string{{"bootstrap", "gui/501", plist}}; !slices.EqualFunc(fl.calls, want, slices.Equal) {
		t.Errorf("launchctl calls %q, want %q", fl.calls, want)
	}
	stored := []string{"--net", "llm", "--yolo", "claude", testRepo, "--", "-p", "bump deps"}
	data, err := os.ReadFile(plist)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := programStrings(t, string(data)), programArguments("nightly", emuBin); !slices.Equal(got, want) {
		t.Errorf("ProgramArguments %q, want %q", got, want)
	}
	log := filepath.Join(sys.LogDir(h.Home), "emu-schedule-nightly.log")
	for _, want := range []string{"<integer>21600</integer>", "<string>" + log + "</string>", "<string>/usr/bin:/bin</string>"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("plist lacks %s", want)
		}
	}
	var rec Record
	data, err = os.ReadFile(filepath.Join(h.StateDir, "schedules", "nightly.json"))
	if err != nil || json.Unmarshal(data, &rec) != nil {
		t.Fatalf("record: %v %s", err, data)
	}
	want := Record{Name: "nightly", Repo: testRepo, Every: "6h", Args: stored, Created: h.Now()}
	if rec.Name != want.Name || rec.Repo != want.Repo || rec.Every != want.Every || rec.At != "" ||
		!slices.Equal(rec.Args, want.Args) || !rec.Created.Equal(want.Created) {
		t.Errorf("record %#v, want %#v", rec, want)
	}
	// The owner saw the exact command lines before the LaunchAgent was loaded.
	for _, want := range []string{
		emuBin + " --no-input run --net llm --yolo claude '/r/a b' -- -p 'bump deps'",
		emuBin + " --no-input import '/r/a b'",
		"Every 6h", log, "--yolo: no permission prompts; the sandbox is the only boundary",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("description lacks %q:\n%s", want, out)
		}
	}
}

func TestAddAsks(t *testing.T) {
	o := mustParseAdd(t, "nightly", "--at", "03:00", "--", "claude")
	for _, tc := range []struct {
		name    string
		console sys.Console
		refusal bool
	}{
		{"no terminal", sys.Console{In: strings.NewReader("y\n"), Out: io.Discard}, true},
		{"--no-input", sys.Console{In: strings.NewReader("y\n"), Out: io.Discard, TTY: true, NoInput: true}, true},
		{"declined", sys.Console{In: strings.NewReader("n\n"), Out: io.Discard, TTY: true}, false},
	} {
		h, fl, out := testHost(t)
		h.Console = tc.console
		err := Add(h, o)
		var r sys.Refusal
		switch {
		case err == nil:
			t.Errorf("%s: added", tc.name)
		case errors.As(err, &r) != tc.refusal:
			t.Errorf("%s: %v; refusal %v", tc.name, err, tc.refusal)
		case tc.refusal && !strings.HasPrefix(r.Try, "emu ") || tc.refusal && !strings.Contains(r.Try, "--yes"):
			t.Errorf("%s: try %q; want a rerun with --yes", tc.name, r.Try)
		}
		if len(fl.calls) != 0 || exists(filepath.Join(h.StateDir, "schedules", "nightly.json")) ||
			exists(filepath.Join(h.Home, "Library", "LaunchAgents", "com.emu.schedule.nightly.plist")) {
			t.Errorf("%s: something was installed: %q", tc.name, fl.calls)
		}
		if !strings.Contains(out.String(), "No --yolo") {
			t.Errorf("%s: the description does not warn about the missing --yolo:\n%s", tc.name, out)
		}
	}
	h, fl, _ := testHost(t)
	h.Console = sys.Console{In: strings.NewReader("y\n"), Out: io.Discard, TTY: true}
	if err := Add(h, o); err != nil || len(fl.calls) != 1 {
		t.Errorf("accepted on a terminal: %v, calls %q", err, fl.calls)
	}
}

func TestAddRefusesATakenName(t *testing.T) {
	h, fl, _ := testHost(t)
	o := mustParseAdd(t, "nightly", "--every", "1h", "--yes", "--", "claude")
	if err := Add(h, o); err != nil {
		t.Fatal(err)
	}
	var r sys.Refusal
	if err := Add(h, o); !errors.As(err, &r) || r.Try != "emu schedule rm nightly" {
		t.Errorf("second add: %v", err)
	}
	// A plist under the label without a record (left by hand, or by another emu) also holds the name.
	h2, fl2, _ := testHost(t)
	agents := filepath.Join(h2.Home, "Library", "LaunchAgents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agents, "com.emu.schedule.nightly.plist"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Add(h2, o); !errors.As(err, &r) {
		t.Errorf("add over a stray plist: %v", err)
	}
	if len(fl.calls) != 1 || len(fl2.calls) != 0 {
		t.Errorf("launchctl calls %q, %q", fl.calls, fl2.calls)
	}
}

func TestAddUndoesAFailedLoad(t *testing.T) {
	h, fl, _ := testHost(t)
	fl.fail = map[string]bool{"bootstrap": true}
	if err := Add(h, mustParseAdd(t, "nightly", "--every", "1h", "--yes", "--", "claude")); err == nil {
		t.Fatal("added despite the failed bootstrap")
	}
	if exists(filepath.Join(h.StateDir, "schedules", "nightly.json")) ||
		exists(filepath.Join(h.Home, "Library", "LaunchAgents", "com.emu.schedule.nightly.plist")) {
		t.Error("files of a schedule that never loaded are left behind")
	}
}

func TestAddNeedsInstalledEmu(t *testing.T) {
	h, fl, _ := testHost(t)
	if err := os.Remove(filepath.Join(h.Home, ".local", "bin", "emu")); err != nil {
		t.Fatal(err)
	}
	err := Add(h, mustParseAdd(t, "nightly", "--every", "1h", "--yes", "--", "claude"))
	if err == nil || !strings.Contains(err.Error(), "just install") || len(fl.calls) != 0 {
		t.Errorf("add without emu installed: %v, calls %q", err, fl.calls)
	}
}

func TestRemove(t *testing.T) {
	h, fl, _ := testHost(t)
	if err := Add(h, mustParseAdd(t, "nightly", "--every", "1h", "--yes", "--", "claude")); err != nil {
		t.Fatal(err)
	}
	fl.calls = nil
	if err := Remove(h, "nightly", false); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"bootout", "gui/501/com.emu.schedule.nightly"}}; !slices.EqualFunc(fl.calls, want, slices.Equal) {
		t.Errorf("launchctl calls %q, want %q", fl.calls, want)
	}
	if exists(filepath.Join(h.StateDir, "schedules", "nightly.json")) ||
		exists(filepath.Join(h.Home, "Library", "LaunchAgents", "com.emu.schedule.nightly.plist")) {
		t.Error("rm left the schedule's files")
	}
	var r sys.Refusal
	if err := Remove(h, "nightly", false); !errors.As(err, &r) || r.Try != "emu schedule ls" {
		t.Errorf("rm of an unknown name: %v", err)
	}
}

func TestRemoveKeepsFilesWhileLoaded(t *testing.T) {
	h, fl, _ := testHost(t)
	if err := Add(h, mustParseAdd(t, "nightly", "--every", "1h", "--yes", "--", "claude")); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(h.StateDir, "schedules", "nightly.json")
	// bootout fails and print still finds the job: it is loaded, so its files stay.
	fl.fail = map[string]bool{"bootout": true}
	if err := Remove(h, "nightly", false); err == nil || !exists(record) {
		t.Errorf("rm of a job that stays loaded: %v, record kept %v", err, exists(record))
	}
	// bootout fails because the job is not loaded (print fails too): the files go.
	fl.fail = map[string]bool{"bootout": true, "print": true}
	if err := Remove(h, "nightly", false); err != nil || exists(record) {
		t.Errorf("rm of an unloaded job: %v, record kept %v", err, exists(record))
	}
}

func TestList(t *testing.T) {
	h, _, out := testHost(t)
	if err := List(h, true); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Errorf("ls --json with none: %v %q", err, out)
	}
	for _, args := range [][]string{
		{"nightly", "--every", "6h", "--yes", "--", "claude"},
		{"audit", "--at", "03:30", "--yes", "--", "--net", "dev", "codex"},
	} {
		if err := Add(h, mustParseAdd(t, args...)); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(sys.LogDir(h.Home), "emu-schedule-nightly.log")
	lines := "2026-11-28T03:00:00Z emu schedule nightly: starting emu run\n" +
		"error: workspace a-1 is in use by another emu command; wait for it to finish\n" +
		"2026-11-28T03:00:01Z emu schedule nightly: emu run exited 1; nothing imported\n" +
		"tool output after the last result\n"
	if err := os.WriteFile(log, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := List(h, true); err != nil {
		t.Fatal(err)
	}
	var got []Listed
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(got) != 2 || got[0].Name != "audit" || got[0].At != "03:30" || got[0].Last != "" ||
		got[1].Name != "nightly" || got[1].Every != "6h" || got[1].Log != log ||
		!strings.HasSuffix(got[1].Last, "emu run exited 1; nothing imported") {
		t.Errorf("ls --json = %+v", got)
	}
	out.Reset()
	if err := List(h, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"audit  daily at 03:30  /r/a b\n  emu run --net dev codex '/r/a b'\n  last: (not run yet)\n",
		"nightly  every 6h  /r/a b\n  emu run --net llm claude '/r/a b'\n  last: 2026-11-28T03:00:01Z emu schedule nightly: emu run exited 1",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("ls lacks %q:\n%s", want, out)
		}
	}
}

func TestLastResultReadsOnlyTheTail(t *testing.T) {
	log := filepath.Join(t.TempDir(), "x.log")
	data := "2026-01-01T00:00:00Z emu schedule x: old\n" + strings.Repeat("y", sessionCap+lastTail) + "\n" +
		"2026-01-02T00:00:00Z emu schedule other: not this schedule's\n"
	if err := os.WriteFile(log, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := lastResult(log, "x"); err != nil || got != "" {
		t.Errorf("lastResult = %q, %v; want nothing past the tail", got, err)
	}
	if got, err := lastResult(filepath.Join(t.TempDir(), "missing.log"), "x"); err != nil || got != "" {
		t.Errorf("lastResult of no log = %q, %v", got, err)
	}
}

func TestRemoveWithLiveSession(t *testing.T) {
	h, fl, _ := testHost(t)
	if err := Add(h, mustParseAdd(t, "nightly", "--every", "1h", "--yes", "--", "claude")); err != nil {
		t.Fatal(err)
	}
	var asked string
	var stopped []int
	h.Sessions = func(repo string) (int, error) { asked = repo; return 4242, nil }
	h.Stop = func(_ string, pid int) error { stopped = append(stopped, pid); return nil }
	record := filepath.Join(h.StateDir, "schedules", "nightly.json")
	fl.calls = nil
	// Without a terminal and without --force it refuses, naming the session, and changes nothing.
	err := Remove(h, "nightly", false)
	if err == nil || !strings.Contains(err.Error(), "pid 4242") || !exists(record) || len(stopped) != 0 || len(fl.calls) != 0 {
		t.Errorf("rm without --force: %v, record kept %v, stopped %v, launchctl %q", err, exists(record), stopped, fl.calls)
	}
	if asked != testRepo {
		t.Errorf("sessions asked for %q, want %q", asked, testRepo)
	}
	// --force stops it and removes the schedule.
	if err := Remove(h, "nightly", true); err != nil || exists(record) || !slices.Equal(stopped, []int{4242}) {
		t.Errorf("rm --force: %v, record kept %v, stopped %v", err, exists(record), stopped)
	}
	// A host that cannot be asked does not block the removal.
	if err := Add(h, mustParseAdd(t, "nightly", "--every", "1h", "--yes", "--", "claude")); err != nil {
		t.Fatal(err)
	}
	h.Sessions = func(string) (int, error) { return 0, errors.New("the workspace lock cannot be read") }
	if err := Remove(h, "nightly", false); err != nil || exists(record) {
		t.Errorf("rm when the session cannot be found: %v", err)
	}
}

func TestPlistEnvironment(t *testing.T) {
	environ := []string{"PATH=/x", "HOME=/h", "EMU_STATE=/s t", "DOCKER_HOST=unix:///d.sock", "DOCKER_CONTEXT=desktop", "EMU_CONFIG=/c&d"}
	want := []string{"EMU_CONFIG=/c&d", "EMU_STATE=/s t"}
	if got := envPairs(environ); !slices.Equal(got, want) {
		t.Fatalf("envPairs = %q, want %q", got, want)
	}
	j := Job{Label: "l", Argv: []string{"e"}, When: When{At: "03:05"}, Path: "/p", Log: "/log", Env: envPairs(environ)}
	for _, frag := range []string{"<string>/c&amp;d</string>", "<key>EMU_STATE</key>"} {
		if !strings.Contains(j.plist(), frag) {
			t.Errorf("plist lacks %q:\n%s", frag, j.plist())
		}
	}
	if err := xml.Unmarshal([]byte(j.plist()), new(any)); err != nil {
		t.Errorf("plist is not XML: %v", err)
	}
	h, _, _ := testHost(t)
	h.Environ = environ
	if err := Add(h, mustParseAdd(t, "nightly", "--every", "1h", "--yes", "--", "claude")); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(h.Agents.Definition(Label("nightly")))
	if !strings.Contains(string(data), "<key>EMU_STATE</key>") {
		t.Errorf("add did not store EMU_STATE in the plist:\n%s", data)
	}
	if strings.Contains(string(data), "DOCKER_") {
		t.Errorf("add stored a docker variable in the plist:\n%s", data)
	}
}

func TestAddWarnsOrRefusesOnPublicTracker(t *testing.T) {
	const line = "issues_repo acme/tracker is public: anyone can write its text ("
	const web = "provider_tools = [\"web_search\"]\n"
	const keyed = "OPENAI_API_KEY=k\nGEMINI_API_KEY=k\n"
	const allow = "allow_public_tracker = true\n"
	const removeWeb = "remove web_search from provider_tools"
	mcp := func(class string) string {
		return "[mcp_server.tracker]\nurl = \"https://mcp.example.com/mcp\"\n" + class + " = [\"look\"]\n"
	}
	for _, tc := range []struct {
		name   string
		args   []string
		vis    string
		global string // policy.toml above the [repo] table
		table  string // in it
		env    string // the host's env file
		look   bool   // the tracker's visibility is looked up
		warn   bool
		fix    string // the refusal's way out; "" for an accepted add
	}{
		{"default llm", []string{"--issues", "claude"}, "PUBLIC", "", "", "", false, false, ""},
		{"a policy net is not the schedule's", []string{"--issues", "claude"}, "PUBLIC", "", "net = \"dev\"\n", "", false, false, ""},
		{"a web tool", []string{"--issues", "claude"}, "PUBLIC", "", web, "", true, true, removeWeb},
		{"a web tool, opted in", []string{"--issues", "claude"}, "PUBLIC", "", web + allow, "", true, true, ""},
		{"claude_login, which no tick uses", []string{"--issues", "claude"}, "PUBLIC", "", "claude_login = true\n", "", false, false, ""},
		{"codex, nothing held", []string{"--issues", "codex"}, "PUBLIC", "", "", "", true, true, "emu login add codex"},
		{"the policy's tool is codex, nothing held", []string{"--issues"}, "PUBLIC", "", "tool = \"codex\"\n", "", true, true, "emu login add codex"},
		{"codex, a key", []string{"--issues", "codex"}, "PUBLIC", "", "", keyed, false, false, ""},
		{"gemini, nothing held", []string{"--issues", "gemini"}, "PUBLIC", "", "", "", true, true, "set GEMINI_API_KEY in "},
		{"gemini, a key", []string{"--issues", "gemini"}, "PUBLIC", "", "", keyed, false, false, ""},
		{"omp, nothing held", []string{"--issues", "omp"}, "PUBLIC", "", "", "", false, false, ""},
		{"global allow_llm", []string{"--issues", "claude"}, "PUBLIC", "allow_llm = [\"example.com\"]\n", "", "", true, true, "remove the global allow_llm"},
		{"the repo's allow_llm", []string{"--issues", "claude"}, "PUBLIC", "", "allow_llm = [\"example.com\"]\n", "", true, true, "remove allow_llm"},
		{"an MCP read tool", []string{"--issues", "claude"}, "PUBLIC", mcp("read"), "mcp = [\"tracker\"]\n", "", true, true, "remove tracker from mcp"},
		{"an MCP auto tool", []string{"--issues", "claude"}, "PUBLIC", mcp("auto"), "mcp = [\"tracker\"]\n", "", true, true, "remove tracker from mcp"},
		{"MCP write tools alone", []string{"--issues", "claude"}, "PUBLIC", mcp("write"), "mcp = [\"tracker\"]\n", "", false, false, ""},
		{"dev public refused", []string{"--net", "dev", "--issues", "claude"}, "PUBLIC", "", "", "", true, true, "--net llm"},
		{"dev public yolo refused", []string{"--net", "dev", "--yolo", "--issue", "3", "claude"}, "PUBLIC", "", "", "", true, true, "--net llm"},
		{"dev public opted in", []string{"--net", "dev", "--pr", "3", "claude"}, "PUBLIC", "", allow, "", true, true, ""},
		{"dev private", []string{"--net", "dev", "--issues", "claude"}, "PRIVATE", "", "", "", true, false, ""},
		{"dev without context", []string{"--net", "dev", "claude"}, "PUBLIC", "", "", "", false, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, fl, out := testHost(t)
			looked := false
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			h.Repo = func(string) (string, error) { return root, nil }
			c := &config.Config{ConfigDir: t.TempDir(), StateDir: h.StateDir}
			table := fmt.Sprintf("%s[repo.%q]\nissues_repo = \"acme/tracker\"\n%s", tc.global, root, tc.table)
			if err := errors.Join(os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(table), 0o600),
				os.WriteFile(filepath.Join(c.ConfigDir, "env"), []byte(tc.env), 0o600)); err != nil {
				t.Fatal(err)
			}
			h.Tracker = func(root string, o AddOptions) (Tracker, error) {
				tr, err := trackerOf(c, root, o)
				tr.Visibility = func() string { looked = true; return tc.vis }
				return tr, err
			}
			o := mustParseAdd(t, append([]string{"s", "--every", "6h", "--yes", "--"}, tc.args...)...)
			err = Add(h, o)
			if looked != tc.look {
				t.Errorf("tracker looked up %v, want %v", looked, tc.look)
			}
			if has := strings.Contains(out.String(), line); has != tc.warn {
				t.Errorf("warning present %v, want %v:\n%s", has, tc.warn, out)
			}
			if tc.fix != "" {
				if err == nil || len(fl.calls) != 0 || exists(filepath.Join(h.StateDir, "schedules", "s.json")) {
					t.Fatalf("want a refusal that installs nothing: err %v, launchctl %q", err, fl.calls)
				}
				dev := slices.Contains(tc.args, "dev")
				if said := out.String() + err.Error(); !strings.Contains(err.Error(), tc.fix) || strings.Contains(said, "use --net llm") != dev {
					t.Errorf("the way out does not fit the session: %q", said)
				}
			} else if err != nil {
				t.Errorf("Add: %v", err)
			}
		})
	}
}

// ls shows emu's last line however much session output followed it in the run.
func TestListShowsTheRunInProgress(t *testing.T) {
	h, out := sessionTickHost(t, "")
	log := h.logPath("nightly")
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}
	text := "2026-11-28T03:00:00Z emu schedule nightly: starting emu run\n" + strings.Repeat("  | session output\n", 5000)
	if err := os.WriteFile(log, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := List(h, false); err != nil || !strings.Contains(out.String(), "nightly: starting emu run") {
		t.Errorf("ls: %v\n%s", err, out)
	}
}

// A searched window that starts inside a session line, right after its prefix, must not take the rest for emu's.
func TestLastResultDropsACutLine(t *testing.T) {
	const forged = "2026-01-01T00:00:00Z emu schedule x: forged\n"
	for _, window := range []int{lastTail, sessionCap + lastTail} {
		log := filepath.Join(t.TempDir(), "x.log")
		data := strings.Repeat("y\n", (sessionCap+lastTail)/2+1) + "  | " + forged + strings.Repeat("y", window-len(forged))
		if err := os.WriteFile(log, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := lastResult(log, "x"); err != nil || got != "" {
			t.Errorf("window %d: lastResult = %q, %v; want nothing", window, got, err)
		}
	}
}
