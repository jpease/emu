package workspace

import (
	"bufio"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
)

// appendEnv names the record the helper process appends to; appendLines is how many lines each process writes.
const (
	appendEnv   = "EMU_TEST_APPEND_SESSIONS"
	appendLines = 300
)

// TestAppendSessionHelper is the child of TestConcurrentAppendsKeepWholeLines: it appends appendLines long lines.
func TestAppendSessionHelper(t *testing.T) {
	dir := os.Getenv(appendEnv)
	if dir == "" {
		t.Skip("helper process only")
	}
	c := &config.Config{StateDir: dir}
	who := os.Getenv(appendEnv + "_WHO")
	for i := range appendLines {
		// Long enough that a torn write would show: several pipe buffers' worth per line.
		e := SessionEvent{Event: EventStart, Session: who + "-" + strconv.Itoa(i), Repo: "/r/" + strings.Repeat(who, 20000), Slug: "s"}
		if err := AppendSession(c, e); err != nil {
			t.Fatal(err)
		}
	}
}

// Two processes appending at once leave only whole lines: each line goes out in one write to an O_APPEND file.
func TestConcurrentAppendsKeepWholeLines(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	outs := make([][]byte, 2)
	for i, who := range []string{"a", "b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestAppendSessionHelper$", "-test.count=1")
			cmd.Env = append(os.Environ(), appendEnv+"="+dir, appendEnv+"_WHO="+who)
			outs[i], errs[i] = cmd.CombinedOutput()
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("helper %d: %v\n%s", i, err, outs[i])
		}
	}
	c := &config.Config{StateDir: dir}
	f, err := os.Open(SessionsPath(c))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("record mode = %v, %v; want 0600", st.Mode(), err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	seen := map[string]int{}
	n := 0
	for sc.Scan() {
		n++
		var e SessionEvent
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("line %d is not whole: %v", n, err)
		}
		who := e.Session[:1]
		if e.Repo != "/r/"+strings.Repeat(who, 20000) {
			t.Fatalf("line %d mixes writers", n)
		}
		seen[who]++
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if seen["a"] != appendLines || seen["b"] != appendLines {
		t.Errorf("lines per writer = %v, want %d each", seen, appendLines)
	}
}

// ReadSessions keeps one repo's events in order and skips lines that do not parse.
func TestReadSessionsFiltersBySlug(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	a, b := repo.SlugFor("/r/a"), repo.SlugFor("/r/b")
	for _, e := range []SessionEvent{
		{Event: EventStart, Session: "s1", Slug: a.String()},
		{Event: EventStart, Session: "s2", Slug: b.String()},
		{Event: EventEnd, Session: "s1", Slug: a.String()},
	} {
		NoteSession(c, e)
	}
	f, err := os.OpenFile(SessionsPath(c), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{torn\n")
	_ = f.Close()
	got, err := ReadSessions(c, a)
	if err != nil || len(got) != 2 || got[0].Event != EventStart || got[1].Event != EventEnd || got[0].Time.IsZero() {
		t.Errorf("events of a = %+v, %v", got, err)
	}
	if none, err := ReadSessions(&config.Config{StateDir: t.TempDir()}, a); err != nil || none != nil {
		t.Errorf("no record = %v, %v", none, err)
	}
}

// A line longer than the limit is skipped and warned about once; the events around it are read, an unterminated last
// line included.
func TestReadSessionsSkipsAnOverlongLine(t *testing.T) {
	old, oldErr := maxSessionLine, os.Stderr
	t.Cleanup(func() { maxSessionLine, os.Stderr = old, oldErr; longLinesSaid.Store(false) })
	maxSessionLine = 100 << 10
	longLinesSaid.Store(false)
	c := &config.Config{StateDir: t.TempDir()}
	event := func(id string) string { return `{"event":"start","session":"` + id + `"}` }
	body := event("s1") + "\n" + strings.Repeat("x", maxSessionLine+1) + "\n" + event("s2") + "\n" + event("s3")
	if err := os.WriteFile(SessionsPath(c), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	warnings, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = warnings.Close() }()
	os.Stderr = warnings
	for range 2 {
		got, err := ReadSessions(c, repo.Slug{})
		if err != nil || len(got) != 3 || got[0].Session != "s1" || got[1].Session != "s2" || got[2].Session != "s3" {
			t.Fatalf("events = %+v, %v", got, err)
		}
	}
	said, err := os.ReadFile(warnings.Name())
	if err != nil || string(said) != "warning: skipped 1 lines of the session record that are too long to read\n" {
		t.Errorf("stderr = %q, %v", said, err)
	}
}

// The resolver names the container session whose subnet held a client while it ran; a later session on a reused
// subnet wins after the first ended; a macOS VM's guest address is not a subnet and matches nothing.
func TestSessionResolver(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	who := Resolver([]SessionEvent{
		{Event: EventStart, Session: "one", Addr: "172.30.1.0/24", Time: t0},
		{Event: EventStart, Session: "vm", Addr: "192.168.64.5", Time: t0},
		{Event: EventEnd, Session: "one", Time: t0.Add(time.Hour)},
		{Event: EventStart, Session: "two", Addr: "172.30.1.0/24", Time: t0.Add(2 * time.Hour)},
	}, "")
	for _, tc := range []struct {
		client string
		at     time.Time
		want   string
	}{
		{"172.30.1.7", t0.Add(time.Minute), "one"},
		{"172.30.1.7", t0.Add(90 * time.Minute), ""},
		{"172.30.1.7", t0.Add(3 * time.Hour), "two"},
		{"172.30.2.7", t0.Add(time.Minute), ""},
		{"192.168.64.5", t0.Add(time.Minute), ""},
		{"not-an-ip", t0.Add(time.Minute), ""},
	} {
		if got := who(tc.client, 0, tc.at); got != tc.want {
			t.Errorf("%s at %s = %q, want %q", tc.client, tc.at.Format(time.Kitchen), got, tc.want)
		}
	}
}

// The macOS VM route's client address is the macOS session that ran at the time, else VM background; with no known
// address nothing is background.
func TestSessionResolverVMRoute(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	evs := []SessionEvent{
		{Event: EventStart, Session: "mac", Route: string(KindMacOS), Addr: "192.168.64.5", Time: t0},
		{Event: EventEnd, Session: "mac", Time: t0.Add(time.Hour)},
		{Event: EventStart, Session: "one", Route: string(KindContainer), Addr: "172.30.1.0/28", Time: t0},
	}
	who := Resolver(evs, "172.20.0.1")
	for _, tc := range []struct {
		client string
		at     time.Time
		want   string
	}{
		{"172.20.0.1", t0.Add(time.Minute), "mac"},
		{"172.20.0.1", t0.Add(2 * time.Hour), proxy.VMBackground},
		{"172.20.0.1", t0.Add(-time.Hour), proxy.VMBackground},
		{"172.30.1.4", t0.Add(time.Minute), "one"},
		{"172.20.0.9", t0.Add(2 * time.Hour), ""},
	} {
		if got := who(tc.client, 0, tc.at); got != tc.want {
			t.Errorf("%s at +%s = %q, want %q", tc.client, tc.at.Sub(t0), got, tc.want)
		}
	}
	if got := Resolver(evs, "")("172.20.0.1", 0, t0.Add(2*time.Hour)); got != "" {
		t.Errorf("unknown gateway: %q, want none", got)
	}
}

// Two macOS VM sessions running at once (D-188): a request is the session's whose VM slot owns the listener it came
// in on, though both come from the gateway and the later session started last; a slot with no session then is
// background. A request on a listener no slot owns (keys), or logged without a port, falls back to the latest session.
func TestSessionResolverVMSlots(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	zero, one := 0, 1
	evs := []SessionEvent{
		{Event: EventStart, Session: "mac-a", Route: string(KindMacOS), VMSlot: &zero, Time: t0},
		{Event: EventStart, Session: "mac-b", Route: string(KindMacOS), VMSlot: &one, Time: t0.Add(time.Minute)},
		{Event: EventEnd, Session: "mac-b", Time: t0.Add(time.Hour)},
	}
	gw := "172.20.0.1"
	slot0 := proxy.VMListener(0, proxy.NetDev, proxy.ClassOf("shell", false)).Port
	slot1 := proxy.VMListener(1, proxy.NetLLM, proxy.ClassOf("claude", true)).Port
	who := Resolver(evs, gw)
	for _, tc := range []struct {
		port int
		at   time.Duration
		want string
	}{
		{slot0, 30 * time.Minute, "mac-a"},
		{slot1, 30 * time.Minute, "mac-b"},
		{slot1, 2 * time.Hour, proxy.VMBackground},
		{slot0, 2 * time.Hour, "mac-a"},
		{proxy.ListenerKeys.Port, 30 * time.Minute, "mac-b"},
		{0, 30 * time.Minute, "mac-b"},
	} {
		if got := who(gw, tc.port, t0.Add(tc.at)); got != tc.want {
			t.Errorf("port %d at +%s = %q, want %q", tc.port, tc.at, got, tc.want)
		}
	}
	// A start line written before the slot was recorded matches any slot's listener.
	old := Resolver([]SessionEvent{{Event: EventStart, Session: "mac-old", Route: string(KindMacOS), Time: t0}}, gw)
	if got := old(gw, slot1, t0.Add(time.Minute)); got != "mac-old" {
		t.Errorf("a session without a slot: %q, want mac-old", got)
	}
}

func TestFilterSessions(t *testing.T) {
	a, b := repo.Slug{S: "repo-a"}, repo.Slug{S: "repo-b"}
	evs := []SessionEvent{
		{Event: EventStart, Session: "a1", Slug: a.String()},
		{Event: EventEnd, Session: "a1", Slug: a.String()},
		{Event: EventStart, Session: "a2", Slug: a.String()},
		{Event: EventStart, Session: "b1", Slug: b.String()},
		{Event: EventImport, Session: "b2", Slug: b.String()},
	}
	keys := func(m map[string]bool) string { return strings.Join(slices.Sorted(maps.Keys(m)), ",") }
	for _, tc := range []struct {
		session string
		slug    repo.Slug
		byRepo  bool
		want    string
	}{
		{"", a, true, "a1,a2"},
		{"", b, true, "b1"},
		{"a2", repo.Slug{}, false, "a2"},
		{"a2", b, true, ""},
		{"zzz", repo.Slug{}, false, ""},
	} {
		if got := FilterSessions(evs, tc.session, tc.slug, tc.byRepo); keys(got) != tc.want {
			t.Errorf("%q %v %v = %v, want %s", tc.session, tc.slug, tc.byRepo, got, tc.want)
		}
	}
}
