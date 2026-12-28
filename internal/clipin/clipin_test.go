package clipin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/tool"
)

// Only exact versions pass: a range, "*", a tag, a file: path or a git URL would resolve code nobody pinned, and a
// "*" would pass agent.sh's version check of any binary.
func TestValidVersion(t *testing.T) {
	for v, ok := range map[string]bool{
		"2.1.352": true, "0.73.0-nightly.20261201": true, "19.8.6": true,
		"": false, "*": false, "^2.1.0": false, "~2.1": false, ">=2.1.0": false, "latest": false, "2.1": false,
		"file:../x": false, "git+https://github.com/a/b.git": false, "2.1.352 || 3": false,
	} {
		if got := ValidVersion(v); got != ok {
			t.Errorf("ValidVersion(%q) = %v, want %v", v, got, ok)
		}
	}
}

func TestCompare(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"2.1.352", "2.1.334", 1},
		{"2.1.334", "2.1.352", -1},
		{"19.10.0", "19.9.9", 1},
		{"1.0.0", "1.0.0", 0},
		{"1.0.0-rc.1", "1.0.0", -1},
		{"1.0.0-rc.2", "1.0.0-rc.10", -1},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-1", "1.0.0-alpha", -1},
		{"1.0.0+build", "1.0.0", 0},
	} {
		if got := Compare(tc.a, tc.b); got != tc.want {
			t.Errorf("Compare(%s, %s) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

// files is an image/clis with claude at claude and the other pins of the embedded files.
func files(t *testing.T, claude string) Files {
	t.Helper()
	emb, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseManifest(emb.Package)
	if err != nil {
		t.Fatal(err)
	}
	f := Files{Package: emb.Package, Lock: emb.Lock}
	if claude == m.Version(tool.ToolClaude) {
		return f
	}
	if f.Package, err = SetVersion(emb.Package, packages[tool.ToolClaude], claude); err != nil {
		t.Fatal(err)
	}
	var l map[string]any
	if err := json.Unmarshal(emb.Lock, &l); err != nil {
		t.Fatal(err)
	}
	l["packages"].(map[string]any)[""].(map[string]any)["dependencies"].(map[string]any)[packages[tool.ToolClaude]] = claude
	if f.Lock, err = json.Marshal(l); err != nil {
		t.Fatal(err)
	}
	return f
}

func embeddedClaude(t *testing.T) string {
	t.Helper()
	emb, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseManifest(emb.Package)
	if err != nil {
		t.Fatal(err)
	}
	return m.Version(tool.ToolClaude)
}

// stateWith is a store state overriding claude at v, its overlay made from emb.
func stateWith(t *testing.T, emb Files, v, pin string) State {
	f := files(t, v)
	return State{Format: stateFormat, Overrides: map[tool.Tool]Override{tool.ToolClaude: {Version: v, Pin: pin}},
		Overlay: &Overlay{Package: string(f.Package), Lock: string(f.Lock), Embedded: emb.Digest()}}
}

// An overlay made from the embedded files applies; one made from other embedded files (an emu upgrade changed
// image/clis) is suspended, so neither a run nor emu build refresh builds from it.
func TestResolveSuspendsAStaleOverlay(t *testing.T) {
	emb := files(t, embeddedClaude(t))
	st := stateWith(t, emb, "2.1.999", embeddedClaude(t))
	a, notes := Resolve(st, emb)
	if !a.Overridden() || a.Overrides[tool.ToolClaude] != "2.1.999" || len(notes) > 0 {
		t.Fatalf("current overlay: overridden %v %v, notes %q", a.Overridden(), a.Overrides, notes)
	}
	if m := a.Manifest(); m.Version(tool.ToolClaude) != "2.1.999" {
		t.Errorf("active package.json pins claude %s", m.Version(tool.ToolClaude))
	}
	upgraded := emb
	upgraded.Lock = append([]byte(" "), emb.Lock...) // the same pins, another lock: still another embedded image/clis
	a, notes = Resolve(st, upgraded)
	if a.Overridden() || string(a.Package) != string(upgraded.Package) {
		t.Errorf("a stale overlay applies: %v", a.Overrides)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "suspended") || !strings.Contains(notes[0], ResetCommand) {
		t.Errorf("notes %q", notes)
	}
}

// An override is dropped once emu's pin moved to it or past it; a downgrade (the host older than the pin) survives
// while the pin stays where it was when the override was written.
func TestDropRule(t *testing.T) {
	pin := embeddedClaude(t)
	emb := files(t, pin)
	down := stateWith(t, emb, "0.0.1", pin)
	if a, notes := Resolve(down, emb); !a.Overridden() || len(notes) > 0 {
		t.Errorf("a downgrade under an unchanged pin does not apply: %v %q", a.Overrides, notes)
	}
	older := stateWith(t, emb, "2.1.999", "2.1.1")
	older.Overlay.Embedded = "0000000000000000" // made under an earlier emu, whose pin was 2.1.1
	newPin := files(t, "2.1.999")               // this emu pins claude at the matched version
	if _, notes := Resolve(older, newPin); len(notes) != 1 || !strings.Contains(notes[0], "no longer applies") {
		t.Errorf("caught-up override: notes %q", notes)
	}
	dir := t.TempDir()
	s := Open(dir)
	if err := s.Update(func(st *State) error { *st = older; return nil }); err != nil {
		t.Fatal(err)
	}
	notes, err := s.Prune(newPin)
	if err != nil || len(notes) != 1 {
		t.Fatalf("Prune: %q, %v", notes, err)
	}
	if st, err := s.Read(); err != nil || len(st.Overrides) > 0 || st.Overlay != nil {
		t.Errorf("after Prune: %+v, %v", st, err)
	}
	if notes, err := s.Prune(newPin); err != nil || len(notes) > 0 {
		t.Errorf("a second Prune says %q again (%v)", notes, err)
	}
}

// The store is written atomically, owner-only, and read back strictly: a version that is not exact or an overlay
// that does not pin its override is refused with the reset command, never used.
func TestStoreRoundTripAndStrictRead(t *testing.T) {
	pin := embeddedClaude(t)
	emb := files(t, pin)
	s := Open(t.TempDir())
	st := stateWith(t, emb, "2.1.999", pin)
	st.Quiet = map[tool.Tool][]string{tool.ToolCodex: {"0.179.0"}}
	if err := s.Update(func(cur *State) error { *cur = st; return nil }); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	got, err := s.Read()
	if err != nil || got.Overrides[tool.ToolClaude].Version != "2.1.999" || !got.Quieted(tool.ToolCodex, "0.179.0") {
		t.Fatalf("read back %+v, %v", got, err)
	}
	for name, edit := range map[string]func(*State){
		"range":         func(s *State) { s.Overrides[tool.ToolClaude] = Override{Version: "^2.1.0", Pin: pin} },
		"unknown tool":  func(s *State) { s.Overrides["shell"] = Override{Version: "1.0.0", Pin: "1.0.0"} },
		"overlay pins":  func(s *State) { s.Overrides[tool.ToolClaude] = Override{Version: "2.1.998", Pin: pin} },
		"file: overlay": func(s *State) { s.Overlay.Package = strings.Replace(s.Overlay.Package, `"2.1.999"`, `"file:../x"`, 1) },
		"format":        func(s *State) { s.Format = 2 },
	} {
		bad := stateWith(t, emb, "2.1.999", pin)
		edit(&bad)
		b, _ := json.Marshal(bad)
		if err := os.WriteFile(s.Path(), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); err == nil || !strings.Contains(err.Error(), ResetCommand) {
			t.Errorf("%s: read %v", name, err)
		}
	}
}

// Reset removes the named tools' overrides and the overlay; with no tool named, every override. Their "stop asking"
// answers go too, so emu run asks again.
func TestReset(t *testing.T) {
	pin := embeddedClaude(t)
	emb := files(t, pin)
	s := Open(t.TempDir())
	if err := s.Update(func(cur *State) error { *cur = stateWith(t, emb, "2.1.999", pin); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Quiet(tool.ToolOmp, "19.8.6"); err != nil {
		t.Fatal(err)
	}
	if removed, err := s.Reset([]tool.Tool{tool.ToolOmp}); err != nil || len(removed) > 0 {
		t.Fatalf("reset omp: %v, %v", removed, err)
	}
	if st, err := s.Read(); err != nil || st.Quieted(tool.ToolOmp, "19.8.6") || st.Overlay == nil {
		t.Fatalf("after reset omp: %+v, %v", st, err)
	}
	removed, err := s.Reset(nil)
	if err != nil || removed[tool.ToolClaude].Version != "2.1.999" {
		t.Fatalf("reset: %v, %v", removed, err)
	}
	if _, err := os.Stat(s.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an empty store left a file: %v", err)
	}
}

// The suspension note names what suspended the override: a reset of another tool's, or a change of emu's pins, which
// still reads so once Prune has removed the stale overlay.
func TestSuspendedNoteNamesItsCause(t *testing.T) {
	pin := embeddedClaude(t)
	emb := files(t, pin)
	m, err := ParseManifest(emb.Package)
	if err != nil {
		t.Fatal(err)
	}
	upgraded := emb
	upgraded.Lock = append([]byte(" "), emb.Lock...)
	note := func(t *testing.T, s Store, emb Files) string {
		t.Helper()
		st, err := s.Read()
		if err != nil {
			t.Fatal(err)
		}
		_, notes := Resolve(st, emb)
		return strings.Join(notes, "\n")
	}
	two := stateWith(t, emb, "2.1.999", pin)
	omp := m.Version(tool.ToolOmp)
	two.Overrides[tool.ToolOmp] = Override{Version: omp, Pin: omp}

	s := Open(t.TempDir())
	if err := s.Update(func(st *State) error { *st = two; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reset([]tool.Tool{tool.ToolClaude}); err != nil {
		t.Fatal(err)
	}
	if got := note(t, s, emb); !strings.Contains(got, "suspended: emu pins reset") || strings.Contains(got, "pins changed") {
		t.Errorf("after a reset: %q", got)
	}

	s = Open(t.TempDir())
	if err := s.Update(func(st *State) error { *st = stateWith(t, emb, "2.1.999", pin); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prune(upgraded); err != nil {
		t.Fatal(err)
	}
	if got := note(t, s, upgraded); !strings.Contains(got, "pins changed") {
		t.Errorf("after a pin change: %q", got)
	}
}

// A version manager's shim is a symlink to one program that answers by the name it was run as, so the probe runs the
// name on PATH.
func TestProberRunsAShimByItsOwnName(t *testing.T) {
	bin := t.TempDir()
	mise := filepath.Join(bin, "mise")
	script := "#!/bin/sh\ncase ${0##*/} in claude) echo 2.1.352 ;; omp) echo 14.0.1 ;; *) echo 2026.12.20 ;; esac\n"
	if err := os.WriteFile(mise, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "omp"} {
		if err := os.Symlink(mise, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	p := NewProber(t.TempDir())
	p.lookPath = func(name string) (string, error) { return filepath.Join(bin, name), nil }
	for range 2 {
		for tl, want := range map[tool.Tool]string{tool.ToolClaude: "2.1.352", tool.ToolOmp: "14.0.1"} {
			if v, _ := p.HostVersion(context.Background(), tl); v != want {
				t.Errorf("%s: version %q, want %q", tl, v, want)
			}
		}
	}
}

// A shim's binary stays the same when the tool's version changes, so its answer is read anew each time.
func TestProberSeesAShimsNewVersion(t *testing.T) {
	bin := t.TempDir()
	mise, installed := filepath.Join(bin, "mise"), filepath.Join(bin, "installed")
	if err := os.WriteFile(mise, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mise, filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	p := Prober{HostState: t.TempDir(),
		lookPath: func(name string) (string, error) { return filepath.Join(bin, name), nil },
		run: func(context.Context, string) string {
			b, err := os.ReadFile(installed)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}}
	for _, want := range []string{"2.1.352", "2.1.400"} {
		if err := os.WriteFile(installed, []byte(want+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if v, _ := p.HostVersion(context.Background(), tool.ToolClaude); v != want {
			t.Errorf("version %q, want %q", v, want)
		}
	}
}

// The probe never runs a binary inside the repo, and runs one outside it once per path, size and modification time.
func TestProberSkipsTheRepoAndCaches(t *testing.T) {
	repo, bin := t.TempDir(), t.TempDir()
	for _, dir := range []string{repo, bin} {
		if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	runs := 0
	p := Prober{HostState: t.TempDir(), Skip: []string{repo},
		run: func(context.Context, string) string { runs++; return "2.1.352 (Claude Code)\n" }}
	p.lookPath = func(string) (string, error) { return filepath.Join(repo, "claude"), nil }
	if v, _ := p.HostVersion(context.Background(), tool.ToolClaude); v != "" || runs != 0 {
		t.Errorf("a binary in the repo ran (%d) or answered %q", runs, v)
	}
	p.lookPath = func(string) (string, error) { return filepath.Join(bin, "claude"), nil }
	for range 2 {
		if v, _ := p.HostVersion(context.Background(), tool.ToolClaude); v != "2.1.352" {
			t.Errorf("version %q", v)
		}
	}
	if runs != 1 {
		t.Errorf("ran %d times for one unchanged binary", runs)
	}
	if v, _ := p.HostVersion(context.Background(), tool.ToolShell); v != "" {
		t.Errorf("shell: %q", v)
	}
}
