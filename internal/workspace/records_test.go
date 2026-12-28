package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// The narrowest profile sticks once seen; GitHub text and --yolo, once used, stay recorded.
func TestHomeUseWith(t *testing.T) {
	var u Use
	u = u.With(proxy.NetDev, false, false)
	if u != (Use{Narrowest: proxy.NetDev}) {
		t.Errorf("first dev session: %+v", u)
	}
	u = u.With(proxy.NetLLM, true, false).With(proxy.NetDev, false, true)
	if u != (Use{Narrowest: proxy.NetLLM, GitHub: true, Yolo: true}) {
		t.Errorf("after llm with GitHub text, then dev --yolo: %+v", u)
	}
}

// Opening with dev warns after an llm session or staged GitHub text; llm never warns; a dev-only HOME never does.
func TestHomeUseWarnsFor(t *testing.T) {
	for _, tc := range []struct {
		use  Use
		net  proxy.NetProfile
		want bool
	}{
		{Use{}, proxy.NetDev, false},
		{Use{Narrowest: proxy.NetDev, Yolo: true}, proxy.NetDev, false},
		{Use{Narrowest: proxy.NetLLM}, proxy.NetDev, true},
		{Use{Narrowest: proxy.NetDev, GitHub: true}, proxy.NetDev, true},
		{Use{Narrowest: proxy.NetLLM, GitHub: true}, proxy.NetLLM, false},
	} {
		if got := tc.use.WarnsFor(tc.net); got != tc.want {
			t.Errorf("%+v opened with %s: warns %v, want %v", tc.use, tc.net, got, tc.want)
		}
	}
}

// A session's use is recorded beside the identity, survives Admit (--fresh keeps HOME) and goes with ResetHome,
// which keeps the identity and drops the outbox record and the manifest.
func TestHomeUseRecordAndReset(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	a := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if prev, err := NoteHomeUse(c, slug, proxy.NetLLM, false, false); err != nil || prev != (Use{}) {
		t.Fatalf("no record: %+v, %v", prev, err)
	}
	if _, have := LoadRecords(c)[slug]; have {
		t.Fatal("NoteHomeUse made a record without Admit")
	}
	if err := Admit(context.Background(), c, slug, a, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := NoteHomeUse(c, slug, proxy.NetLLM, true, false); err != nil {
		t.Fatal(err)
	}
	if err := Admit(context.Background(), c, slug, a, true, true); err != nil {
		t.Fatal(err)
	}
	prev, err := NoteHomeUse(c, slug, proxy.NetDev, false, false)
	if err != nil || prev != (Use{Narrowest: proxy.NetLLM, GitHub: true}) || !prev.WarnsFor(proxy.NetDev) {
		t.Fatalf("second session sees %+v, %v", prev, err)
	}
	for _, p := range []string{OutboxRecordPath(c, slug), HomeManifestPath(c, slug)} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := ResetHome(c, slug); err != nil {
		t.Fatal(err)
	}
	r := LoadRecords(c)[slug]
	if r.Home != (Use{}) || r.Roots == "" || r.LastUsed.Before(time.Now().Add(-time.Hour)) {
		t.Errorf("after reset: %+v", r)
	}
	for _, p := range []string{OutboxRecordPath(c, slug), HomeManifestPath(c, slug)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s survived the reset: %v", p, err)
		}
	}
}

// A clone's use is recorded per route beside the HOME's. A new clone starts over; emu clean --home leaves the clones'
// record, and a workspace made for another repository drops it.
func TestCloneUseRecord(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	a := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if err := Admit(context.Background(), c, slug, a, false, true); err != nil {
		t.Fatal(err)
	}
	note := func(k Kind, made bool, net proxy.NetProfile, github bool, want Use) {
		t.Helper()
		if prev, err := NoteCloneUse(c, slug, k, made, net, github, false); err != nil || prev != want {
			t.Errorf("%s clone (made %v): used %+v before, %v; want %+v", k, made, prev, err, want)
		}
	}
	tainted := Use{Narrowest: proxy.NetLLM, GitHub: true}
	note(KindContainer, true, proxy.NetLLM, true, Use{})
	note(KindMacOS, true, proxy.NetDev, false, Use{})
	if err := ResetHome(c, slug); err != nil {
		t.Fatal(err)
	}
	note(KindContainer, false, proxy.NetDev, false, tainted)
	note(KindMacOS, false, proxy.NetDev, false, Use{Narrowest: proxy.NetDev})
	if r := LoadRecords(c)[slug]; r.Home != (Use{}) {
		t.Errorf("a clone's use reached the HOME's: %+v", r.Home)
	}
	note(KindContainer, true, proxy.NetDev, false, Use{})
	note(KindContainer, false, proxy.NetDev, false, Use{Narrowest: proxy.NetDev})
	if err := Replace(c, slug, a); err != nil {
		t.Fatal(err)
	}
	note(KindMacOS, false, proxy.NetDev, false, Use{})
}

// The warning names the command for each part that was used, and no other.
func TestTaintWarning(t *testing.T) {
	for _, tc := range []struct{ home, clone bool }{{}, {home: true}, {clone: true}, {true, true}} {
		w := TaintWarning(&config.Config{StateDir: t.TempDir()}, repo.Slug{S: "app-1a2b3c"}, tc.home, tc.clone)
		if strings.Contains(w, "try: emu clean --home") != tc.home || strings.Contains(w, "try: emu run --fresh") != tc.clone ||
			(w == "") != (!tc.home && !tc.clone) {
			t.Errorf("%+v: %q", tc, w)
		}
	}
}

// The warning's commands act on the workspace that was used: a named one's by its name, a task's by its slug. emu run
// takes no task, so a task's clone goes with emu rm, which takes the HOME too.
func TestTaintWarningNamesItsWorkspace(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	root := initRepo(t, filepath.Join(t.TempDir(), "app"), "one")
	named, err := SlugOf(c, root, wsName(t, "two"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeRecord(c, named, wsRecord{Repo: root.String(), LastUsed: time.Now()}); err != nil {
		t.Fatal(err)
	}
	task, _ := mustOpen(t, c, root, "fix-login")
	s := task.Slug.String()
	for _, tc := range []struct {
		slug        repo.Slug
		home, clone bool
		want        []string
	}{
		{named, true, true, []string{"try: emu clean --home --workspace two", "try: emu run --fresh --workspace two"}},
		{task.Slug, true, false, []string{"try: emu clean --home " + s}},
		{task.Slug, false, true, []string{"try: emu rm " + s}},
		{task.Slug, true, true, []string{"try: emu rm " + s}},
	} {
		var got []string
		for l := range strings.SplitSeq(TaintWarning(c, tc.slug, tc.home, tc.clone), "\n") {
			if l = strings.TrimSpace(l); strings.HasPrefix(l, "try: ") {
				got = append(got, l)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%+v: %q", tc, got)
		}
	}
}

// emu quarantine's mark refuses emu run (also with --fresh), emu import, emu sync and emu clean, each naming the
// session record as the review step and never the lift; gc passes the workspace over; other record writes keep the
// mark; a second quarantine keeps the first date; the lift lets Admit through again.
func TestQuarantineMarkRefusesEachCommand(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	root := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if err := Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	q, err := SetQuarantine(c, slug, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NoteHomeUse(c, slug, proxy.NetLLM, true, false); err != nil {
		t.Fatal(err)
	}
	if got, ok := Quarantined(c, slug); !ok || !got.Since.Equal(q.Since) {
		t.Fatalf("mark after a HOME note = %+v, %v; want %+v kept", got, ok, q)
	}
	want := "emu log " + sys.ShellQuote(dir)
	for name, err := range map[string]error{
		"run":         Admit(context.Background(), c, slug, root, false, true),
		"run --fresh": Admit(context.Background(), c, slug, root, true, true),
		"import":      Admit(context.Background(), c, slug, root, false, true),
		"sync":        Admit(context.Background(), c, slug, root, false, false),
		"clean":       RefuseQuarantined(c, slug),
	} {
		var r sys.Refusal
		switch {
		case !errors.As(err, &r):
			t.Errorf("%s: %v, want a refusal", name, err)
		case r.Try != want || !strings.Contains(r.What, "quarantined") || strings.Contains(r.Try, "--lift"):
			t.Errorf("%s: refusal %q / try %q, want the quarantine and try %q", name, r.What, r.Try, want)
		}
	}
	w := WithRecords([]Info{{Kind: KindContainer, Slug: slug, Sized: true, Size: 1 << 40}}, LoadRecords(c))[0]
	gc, err := ParseGC([]string{"--larger-than", "1g"})
	if err != nil {
		t.Fatal(err)
	}
	if !w.Quarantined || gc.Policy.Selects(w, time.Now().Add(1000*time.Hour)) {
		t.Errorf("gc selects the quarantined %+v", w)
	}
	if again, err := SetQuarantine(c, slug, root); err != nil || !again.Since.Equal(q.Since) {
		t.Errorf("second quarantine = %+v, %v; want the first date kept", again, err)
	}
	if err := LiftQuarantine(c, slug); err != nil {
		t.Fatal(err)
	}
	if err := Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Errorf("Admit after the lift: %v", err)
	}
	var r sys.Refusal
	if err := LiftQuarantine(c, slug); !errors.As(err, &r) {
		t.Errorf("lifting an unquarantined workspace: %v, want a refusal", err)
	}
}

// A repo with no workspace yet can be quarantined, so its first emu run is refused too; a record of another
// repository at the path is refused like Admit refuses it.
func TestQuarantineWithoutRecord(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	root := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if _, err := SetQuarantine(c, slug, root); err != nil {
		t.Fatal(err)
	}
	if err := Admit(context.Background(), c, slug, root, false, true); err == nil {
		t.Error("the first run of a quarantined repo was admitted")
	}
	other := t.TempDir() + "/app"
	initRepo(t, other, "repo B")
	if _, err := SetQuarantine(c, slug, repo.Path{Root: other}); err == nil {
		t.Error("quarantined a record of another repository")
	}
}

// LockHolder names the process holding a workspace's lock, and nothing once it is released.
func TestLockHolder(t *testing.T) {
	c := &config.Config{TmpDir: t.TempDir()}
	slug := repo.SlugFor("/r/a")
	if pid, err := LockHolder(c, slug); err != nil || pid != 0 {
		t.Fatalf("no lock file: %d, %v", pid, err)
	}
	l, err := LockWorkspace(c, slug)
	if err != nil {
		t.Fatal(err)
	}
	if pid, err := LockHolder(c, slug); err != nil || pid != os.Getpid() {
		t.Errorf("held: %d, %v; want %d", pid, err, os.Getpid())
	}
	l.Release()
	if pid, err := LockHolder(c, slug); err != nil || pid != 0 {
		t.Errorf("released: %d, %v; want 0", pid, err)
	}
}

// An Admit that is reading the repo while it is quarantined refuses, and the mark stays. A git on PATH holds Admit's
// root-commit read until the mark is set.
func TestAdmitKeepsAMarkSetMeanwhile(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	root := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if err := Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	waiting, release := filepath.Join(bin, "waiting"), filepath.Join(bin, "release")
	// Only the first root-commit read waits: the quarantine's own goes through.
	script := "#!/bin/sh\ncase \"$*\" in *'rev-list --max-parents=0'*)\n" +
		"if mkdir '" + filepath.Join(bin, "once") + "' 2>/dev/null; then\n" +
		"  : >'" + waiting + "'\n  while [ ! -e '" + release + "' ]; do sleep 0.01; done\nfi;;\nesac\n" +
		"exec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	admitted := make(chan error, 1)
	go func() { admitted <- Admit(context.Background(), c, slug, root, false, true) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, err := os.Stat(waiting); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Admit never read the root commits")
		}
	}
	_, _, qerr := QuarantineRepo(c, slug, root)
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-admitted; err == nil || !strings.Contains(err.Error(), "quarantined") {
		t.Errorf("Admit = %v, want the quarantine refusal", err)
	}
	if qerr != nil {
		t.Fatal(qerr)
	}
	if _, marked := Quarantined(c, slug); !marked {
		t.Error("Admit erased the quarantine mark")
	}
}

// Writes of one record that run side by side each keep what the others wrote.
func TestRecordWritesKeepEachOther(t *testing.T) {
	c := &config.Config{StateDir: t.TempDir()}
	dir := t.TempDir() + "/app"
	root := initRepo(t, dir, "repo A")
	slug := repo.SlugFor(dir)
	if err := Admit(context.Background(), c, slug, root, false, true); err != nil {
		t.Fatal(err)
	}
	base := LoadRecords(c)[slug]
	for round := range 50 {
		if err := writeRecord(c, slug, base); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := NoteHomeUse(c, slug, proxy.NetLLM, true, true); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if err := SetHostHead(c, slug, KindMacOS, "abc"); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if _, err := SetQuarantine(c, slug, root); err != nil {
				t.Error(err)
			}
		})
		wg.Wait()
		r := LoadRecords(c)[slug]
		if r.Quarantine == nil || r.HostHeads[KindMacOS] != "abc" || r.Home != (Use{Narrowest: proxy.NetLLM, GitHub: true, Yolo: true}) {
			t.Fatalf("round %d lost a write: %+v", round, r)
		}
	}
}
