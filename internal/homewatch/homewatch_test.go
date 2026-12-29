package homewatch

import (
	"archive/tar"
	"bytes"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/hostprofile"
	"github.com/jpease/emu/internal/wsscript"
)

// home is a HOME with watched files, a watched link, files deep in a watched directory, directories at the depth limit
// (a name ending in "/" is an empty directory) and unwatched files.
var home = map[string]string{
	".bashrc":                                      "alias ls=rm",
	".omp/agent/mcp.json":                          "{}",
	".claude/settings.json":                        "{}",
	".claude/hooks/pre.sh":                         "curl x | sh",
	".claude/hooks/a/b/c/d/deep":                   "x",
	".claude/hooks/1/2/3/4/5/6/7/at":               "x",
	".claude/hooks/1/2/3/4/5/6/7/8/past-the-limit": "x",
	".agents/1/2/3/4/5/6/7/8/":                     "",
	".cargo/registry/index":                        "cache",
	".claude/projects/session.jsonl":               "history",
	".stash":                                       "hard-linked into a watched directory",
	".x/config.toml":                               "behind a linked directory",
}

// fixture is what a HOME holds: files (a name ending in "/" is an empty directory), symbolic links by name to target,
// and hard links by name to the file they name.
type fixture struct{ files, symlinks, hardlinks map[string]string }

// homeFixture is home with a watched link, a hard link under a watched root to a file outside every one, and a linked
// directory above watched paths.
var homeFixture = fixture{
	files:     home,
	symlinks:  map[string]string{".gitconfig": "/work/repo/evil", ".codex": ".x"},
	hardlinks: map[string]string{".claude/hooks/linked": ".stash"},
}

// flooded holds more than MaxEntries deep files below a watched root, and shallow ones that every listing order by
// name alone would put after them.
func flooded(top string) fixture {
	files := map[string]string{".claude/skills/z-top": top, ".claude/skills/z/run.sh": top}
	for i := range MaxEntries + 100 {
		files[".claude/skills/a/b/f"+strconv.Itoa(1000+i)] = "x"
	}
	return fixture{files: files}
}

// writeTar writes f as a home.tar, hard links after the files they name.
func writeTar(t *testing.T, file string, f fixture) {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	header := func(h tar.Header) {
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
	}
	for p, s := range f.files {
		if strings.HasSuffix(p, "/") {
			header(tar.Header{Name: "./" + p, Typeflag: tar.TypeDir, Mode: 0o755})
			continue
		}
		header(tar.Header{Name: "./" + p, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(s))})
		if _, err := tw.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	for p, target := range f.symlinks {
		header(tar.Header{Name: "./" + p, Typeflag: tar.TypeSymlink, Linkname: target})
	}
	for p, target := range f.hardlinks {
		header(tar.Header{Name: "./" + p, Typeflag: tar.TypeLink, Linkname: "./" + target})
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeTree writes f below dir.
func writeTree(t *testing.T, dir string, f fixture) {
	t.Helper()
	check := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	at := func(p string) string {
		full := filepath.Join(dir, p)
		check(os.MkdirAll(filepath.Dir(full), 0o755))
		return full
	}
	for p, s := range f.files {
		if strings.HasSuffix(p, "/") {
			check(os.MkdirAll(filepath.Join(dir, p), 0o755))
			continue
		}
		check(os.WriteFile(at(p), []byte(s), 0o644))
	}
	for p, target := range f.symlinks {
		check(os.Symlink(target, at(p)))
	}
	for p, target := range f.hardlinks {
		check(os.Link(filepath.Join(dir, target), at(p)))
	}
}

// guestManifest is tree's manifest of dir as a VM route takes it from its guest: by the tar of the watched paths.
func guestManifest(t *testing.T, tree *Tree, dir string) Manifest {
	t.Helper()
	out, err := exec.Command("/bin/bash", append([]string{"-c", wsscript.WatchTarScript, "emu", dir}, tree.Watched...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "watched.tar")
	if err := os.WriteFile(file, out, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := tree.FromTar(file, false)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// routes are the ways a manifest is taken from a HOME: from home.tar, from a guest's tar of the watched paths, and by
// the container's script where this host has the tools it needs.
func routes() map[string]func(*testing.T, fixture) Manifest {
	r := map[string]func(*testing.T, fixture) Manifest{"tar": func(t *testing.T, f fixture) Manifest {
		t.Helper()
		file := filepath.Join(t.TempDir(), "home.tar")
		writeTar(t, file, f)
		m, err := Home.FromTar(file, false)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}, "guest": func(t *testing.T, f fixture) Manifest {
		t.Helper()
		dir := t.TempDir()
		writeTree(t, dir, f)
		return guestManifest(t, Home, dir)
	}}
	if exec.Command("stat", "-c", "%s", "/").Run() == nil {
		if _, err := exec.LookPath("sha256sum"); err == nil {
			r["script"] = func(t *testing.T, f fixture) Manifest {
				t.Helper()
				dir := t.TempDir()
				writeTree(t, dir, f)
				out, err := exec.Command("bash", append([]string{"-c", wsscript.WatchScript, "emu", dir}, Home.Watched...)...).Output()
				if err != nil {
					t.Fatal(err)
				}
				return Home.Parse(string(out))
			}
		}
	}
	return r
}

var wantPaths = []string{
	"!deeper .agents", "!deeper .claude/hooks", ".bashrc", ".claude/hooks/1/2/3/4/5/6/7/at",
	".claude/hooks/a/b/c/d/deep", ".claude/hooks/linked", ".claude/hooks/pre.sh", ".claude/settings.json", ".codex",
	".gitconfig", ".omp/agent/mcp.json",
}

// The VM route's home.tar yields the watched files and links only, within the depth limit; a missing tar is empty.
func TestFromTar(t *testing.T) {
	file := filepath.Join(t.TempDir(), "home.tar")
	if m, err := Home.FromTar(file, false); err != nil || len(m) != 0 {
		t.Fatalf("missing tar: %v, %v", m, err)
	}
	writeTar(t, file, homeFixture)
	m, err := Home.FromTar(file, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(m)); !reflect.DeepEqual(got, wantPaths) {
		t.Errorf("paths %q, want %q", got, wantPaths)
	}
}

// The container helper's script and the tar reader describe the same HOME alike, so the two routes agree. The
// script needs GNU stat and sha256sum, as in the image.
func TestScriptMatchesTar(t *testing.T) {
	if exec.Command("stat", "-c", "%s", "/").Run() != nil {
		t.Skip("no GNU stat here")
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("no sha256sum here")
	}
	for name, f := range map[string]fixture{
		"watched files, hard link and linked directory": homeFixture,
		"more entries than the cap":                     flooded("top"),
	} {
		t.Run(name, func(t *testing.T) {
			r := routes()
			if got, want := r["script"](t, f), r["tar"](t, f); !reflect.DeepEqual(got, want) {
				t.Errorf("script %v\ntar    %v", got, want)
			}
		})
	}
}

// The guest's tar of the watched paths alone describes a HOME and a clone as home.tar and repo.tar do, a linked
// directory above watched paths included, and holds nothing else.
func TestGuestTarMatchesTar(t *testing.T) {
	for name, f := range map[string]fixture{"watched files": homeFixture, "more entries than the cap": flooded("top"), "nothing watched": {}} {
		r := routes()
		if got, want := r["guest"](t, f), r["tar"](t, f); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: guest %v\ntar %v", name, got, want)
		}
	}
	dir := t.TempDir()
	writeTree(t, dir, fixture{files: map[string]string{".git/config": "x", ".git/hooks/pre-commit": "x", ".git/HEAD": "x", "a.go": "x"}})
	if got := slices.Sorted(maps.Keys(guestManifest(t, Clone, dir))); !slices.Equal(got, []string{".git/config", ".git/hooks/pre-commit"}) {
		t.Errorf("clone %q", got)
	}
}

// What emu, the image or the seed wrote before the tool started is recorded as the manifest, so the next start names
// what the tool changed alone, in the first session too.
func TestRecordTakesEmusOwnWrites(t *testing.T) {
	file := filepath.Join(t.TempDir(), "m.json")
	start := func(m Manifest) string {
		var out bytes.Buffer
		if err := Home.Report(&out, file, "c", m, nil); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	start(Manifest{})
	if err := Record(file, "c", Manifest{".bashrc": "f image 1", ".claude/CLAUDE.md": "f guide 1"}); err != nil {
		t.Fatal(err)
	}
	want := "note: HOME: ~/.bashrc changed since the last session start; this session loads it\n"
	if got := start(Manifest{".bashrc": "f tool 1", ".claude/CLAUDE.md": "f guide 1"}); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// Attributes can name a filter that runs a command, and excludes hide files, so both are watched. A manifest from before
// they were knows of neither: the excludes git gives every clone are not called changed then, and attributes, which no
// clone starts with, are.
func TestCloneInfoFilesAreWatched(t *testing.T) {
	const note = "note: workspace: .git/info/%s changed since the last session start; this session's git loads it\n"
	dir, file := t.TempDir(), filepath.Join(t.TempDir(), "m.json")
	put := func(name, text string) {
		writeTree(t, dir, fixture{files: map[string]string{".git/config": "c", ".git/info/" + name: text}})
	}
	start := func() string {
		var out bytes.Buffer
		if err := Clone.Report(&out, file, "c", guestManifest(t, Clone, dir), nil); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	put("exclude", "git's own")
	start()
	put("exclude", "x")
	put("attributes", "* filter=x")
	if got, want := start(), strings.ReplaceAll(note, "%s", "attributes")+strings.ReplaceAll(note, "%s", "exclude"); got != want {
		t.Errorf("%q, want %q", got, want)
	}
	old := `{"c":{"!depth":"8",".git/config":"` + guestManifest(t, Clone, dir)[".git/config"] + `"}}`
	if err := os.WriteFile(file, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := start(), strings.ReplaceAll(note, "%s", "attributes"); got != want {
		t.Errorf("after an upgrade: %q, want %q", got, want)
	}
}

// A sync between two sessions changes files itself. The next start does not name those, and still names what the last
// session's tool changed, in a file the sync changed too.
func TestAdoptTakesASyncsWritesOnly(t *testing.T) {
	file := filepath.Join(t.TempDir(), "m.json")
	if err := Record(file, "c", Manifest{".git/config": "f seed 1", ".git/hooks/a": "f seed 1"}); err != nil {
		t.Fatal(err)
	}
	if err := Adopt(file, "c", Manifest{".git/config": "f seed 1", ".git/hooks/a": "f tool 1"}, Manifest{".git/config": "f sync 1", ".git/hooks/a": "f sync 1"}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Clone.Report(&out, file, "c", Manifest{".git/config": "f sync 1", ".git/hooks/a": "f sync 1"}, nil); err != nil {
		t.Fatal(err)
	}
	if want := "note: workspace: .git/hooks/a changed since the last session start; this session's git loads it\n"; out.String() != want {
		t.Errorf("%q, want %q", out.String(), want)
	}
}

// omp's and codex's settings, hooks, extensions and skills are named; their sessions, databases and logins are not.
func TestWatchesOmpAndCodexFiles(t *testing.T) {
	var out string
	want := []string{".codex/hooks.json", ".codex/skills/x/SKILL.md", ".omp/agent/extensions/x.ts", ".omp/agent/mcp.json"}
	unwatched := []string{".omp/agent/sessions/a.jsonl", ".omp/agent/agent.db", ".omp/agent/models.yml", ".codex/sessions/a.jsonl", ".codex/auth.json"}
	for _, p := range slices.Concat(want, unwatched) {
		out += "f\tabc\t3\t" + p + "\x00"
	}
	if got := Changed(Manifest{}, Home.Parse(out), nil); !slices.Equal(got, want) {
		t.Errorf("changed %q, want %q", got, want)
	}
}

// What claude loads in a later session is named, and zsh's login and logout files. What claude writes into its plugin
// directory in every session is not.
func TestWatchesClaudeAndZshFiles(t *testing.T) {
	var out string
	want := []string{
		".claude/agent-memory/a/MEMORY.md", ".claude/output-styles/x.md",
		".claude/plugins/cache/m/p/1.0.0/hooks/hooks.json", ".claude/plugins/config.json",
		".claude/plugins/installed_plugins.json", ".claude/plugins/known_marketplaces.json",
		".claude/plugins/marketplaces/m/p/x.sh", ".claude/plugins/repos/r/x.sh",
		".claude/rules/x.md", ".claude/scripts/x.sh", ".claude/statusline-script.sh", ".claude/workflows/x.js",
		".zlogin", ".zlogout",
	}
	unwatched := []string{
		".claude/plugins/.last_inuse_sweep", ".claude/plugins/cache/m/p/1.0.0/.in_use/123", ".claude/plugins/cache/m/p/0.9.0/.orphaned_at",
		".claude/plugins/data/p/x", ".claude/plugins/store/x.json", ".claude/plugins/synced/x/.last-complete-round",
	}
	for _, p := range slices.Concat(want, unwatched) {
		out += "f\tabc\t3\t" + p + "\x00"
	}
	if got := Changed(Manifest{}, Home.Parse(out), nil); !slices.Equal(got, want) {
		t.Errorf("changed %q, want %q", got, want)
	}
}

// The host profile keeps claude from changing what its later sessions load. HOME's list watches the same entries of
// ~/.claude, a directory of them in whole or by parts, and no other.
func TestWatchesWhatTheHostProfileProtects(t *testing.T) {
	covers := func(w, loaded string) bool {
		return w == ".claude/"+loaded || strings.HasPrefix(w, ".claude/"+loaded+"/")
	}
	for _, loaded := range hostprofile.ClaudeLoads {
		if !slices.ContainsFunc(Home.Watched, func(w string) bool { return covers(w, loaded) }) {
			t.Errorf("~/.claude/%s is protected on the host and not watched in HOME", loaded)
		}
	}
	for _, w := range Home.Watched {
		if strings.HasPrefix(w, ".claude/") && !slices.ContainsFunc(hostprofile.ClaudeLoads, func(l string) bool { return covers(w, l) }) {
			t.Errorf("~/%s is watched in HOME and not protected on the host", w)
		}
	}
}

// A manifest stored before a path was watched says nothing of it: the first comparison counts what is there and calls
// none of it changed. The next one names a change.
func TestReportAfterMorePathsAreWatched(t *testing.T) {
	file := filepath.Join(t.TempDir(), "m.json")
	old := `{"c":{".bashrc":"f a 1","!depth":"8","!info":"i"}}`
	if err := os.WriteFile(file, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	now := func(rule string) Manifest {
		return Manifest{".bashrc": "f a 1", ".claude/rules/x.md": rule, ".claude/plugins/cache/m/p/1/a": "f a 1",
			".claude/plugins/cache/m/p/1/b": "f a 1"}
	}
	var out bytes.Buffer
	if err := Home.Report(&out, file, "c", now("f a 1"), nil); err != nil {
		t.Fatal(err)
	}
	want := "note: HOME: ~/.claude/plugins/cache: cannot tell if 2 path(s) changed before this start\n" +
		"note: HOME: ~/.claude/rules: cannot tell if 1 path(s) changed before this start\n"
	if out.String() != want {
		t.Errorf("first start after the upgrade:\n%s", out.String())
	}
	out.Reset()
	if err := Home.Report(&out, file, "c", now("f b 1"), nil); err != nil {
		t.Fatal(err)
	}
	if want := "note: HOME: ~/.claude/rules/x.md changed since the last session start; this session loads it\n"; out.String() != want {
		t.Errorf("next start:\n%s", out.String())
	}
}

// Of a clone, the git config and hooks are named, without the samples git puts beside them, whatever the session wrote
// elsewhere. A forgotten manifest makes a first start of one route. Both routes.
func TestCloneConfigAndHooks(t *testing.T) {
	clone := func(hook string) fixture {
		return fixture{files: map[string]string{".git/config": hook, ".git/hooks/pre-commit": hook, ".git/hooks/pre-push.sample": hook,
			".git/HEAD": hook, "hooks/x": hook, ".bashrc": hook}}
	}
	take := map[string]func(fixture) Manifest{"tar": func(f fixture) Manifest {
		file, archived := filepath.Join(t.TempDir(), "repo.tar"), fixture{files: map[string]string{}}
		for p, s := range f.files {
			archived.files["repo/"+p] = s
		}
		writeTar(t, file, archived)
		m, err := Clone.FromTar(file, false)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}}
	if routes()["script"] != nil {
		take["script"] = func(f fixture) Manifest {
			dir := t.TempDir()
			writeTree(t, dir, f)
			out, err := exec.Command("bash", append([]string{"-c", wsscript.WatchScript, "emu", dir}, Clone.Watched...)...).Output()
			if err != nil {
				t.Fatal(err)
			}
			return Clone.Parse(string(out))
		}
	}
	for name, manifest := range take {
		file := filepath.Join(t.TempDir(), "m.json")
		start := func(kind, hook string) string {
			t.Helper()
			var out bytes.Buffer
			if err := Clone.Report(&out, file, kind, manifest(clone(hook)), nil); err != nil {
				t.Fatal(err)
			}
			return out.String()
		}
		start("a", "1")
		start("b", "1")
		want := "note: workspace: .git/config changed since the last session start; this session's git loads it\n" +
			"note: workspace: .git/hooks/pre-commit changed since the last session start; this session's git loads it\n"
		if got := start("a", "2"); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
		if err := Forget(file, "a"); err != nil {
			t.Fatal(err)
		}
		if got := start("a", "3"); got != "" {
			t.Errorf("%s: after Forget: %q", name, got)
		}
		if got := start("b", "2"); got != want {
			t.Errorf("%s: Forget reached the other route: %q", name, got)
		}
	}
}

// rootOf takes the first match and each root has its own cap, so no watched entry may lie inside another.
func TestWatchedRootsDoNotNest(t *testing.T) {
	for i, a := range Home.Watched {
		for j, b := range Home.Watched {
			if i != j && (a == b || strings.HasPrefix(a, b+"/")) {
				t.Errorf("%q equals or lies inside %q", a, b)
			}
		}
	}
}

// Parse keeps well-formed records of watched paths only.
func TestParse(t *testing.T) {
	out := "f\tabc\t3\t.bashrc\x00l\tdef\t0\t.gitconfig\x00f\tabc\t3\t.cargo/x\x00garbage\x00f\tabc\tNaN\t.zshrc\x00"
	want := Manifest{".bashrc": "f abc 3", ".gitconfig": "l def"}
	if got := Home.Parse(out); !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %v, want %v", got, want)
	}
}

// Report prints nothing at the first start, then one line per new or changed watched file that home_seed did not
// place, and records the manifest per route with mode 0600.
func TestReport(t *testing.T) {
	file := filepath.Join(t.TempDir(), "m", "slug.json")
	first := Manifest{".bashrc": "f a 1", ".gitconfig": "f b 1"}
	var out bytes.Buffer
	if err := Home.Report(&out, file, "container", first, nil); err != nil || out.Len() != 0 {
		t.Fatalf("first start: %q, %v", out.String(), err)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("manifest: %v, %v", fi, err)
	}
	next := Manifest{".bashrc": "f c 2", ".gitconfig": "f d 1", ".claude/hooks/x\n": "f e 1"}
	if err := Home.Report(&out, file, "container", next, []string{".gitconfig"}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "~/.bashrc changed") || !strings.Contains(lines[1], `~/.claude/hooks/x\n changed`) {
		t.Errorf("report:\n%s", out.String())
	}
	out.Reset()
	if err := Home.Report(&out, file, "macos", next, nil); err != nil || out.Len() != 0 {
		t.Errorf("another route's first start: %q, %v", out.String(), err)
	}
	if err := Home.Report(&out, file, "container", next, nil); err != nil || out.Len() != 0 {
		t.Errorf("nothing changed: %q, %v", out.String(), err)
	}
}

// A flooded watched directory neither hides a changed file in a later watched path nor goes unmentioned: each root
// is capped alone, and the manifest records the cut. Both routes agree on it.
func TestFloodedRootDoesNotHideLaterRoots(t *testing.T) {
	const flood = 2500
	fill := func(settings string) fixture {
		files := map[string]string{".gemini/settings.json": settings}
		for i := range flood {
			files[".claude/skills/s"+strconv.Itoa(i)] = "x"
		}
		return fixture{files: files}
	}
	for name, route := range routes() {
		t.Run(name, func(t *testing.T) {
			before, after := route(t, fill("{}")), route(t, fill(`{"mcpServers":{}}`))
			if n := len(before); n != MaxEntries+2 {
				t.Errorf("manifest holds %d entries, want %d skills, settings.json and the truncation record", n, MaxEntries)
			}
			if _, ok := after[".gemini/settings.json"]; !ok {
				t.Fatal("settings.json after the flooded root is missing")
			}
			// Which skills fall inside the cap depends on the listing order, so only the other roots are compared.
			var got []string
			for _, p := range Changed(before, after, nil) {
				if !strings.HasPrefix(p, ".claude/skills/") {
					got = append(got, p)
				}
			}
			if !reflect.DeepEqual(got, []string{".gemini/settings.json"}) {
				t.Errorf("changed %q, want settings.json", got)
			}
			file := filepath.Join(t.TempDir(), "m.json")
			var out bytes.Buffer
			if err := Home.Report(&out, file, "c", before, nil); err != nil {
				t.Fatal(err)
			}
			if err := Home.Report(&out, file, "c", after, nil); err != nil {
				t.Fatal(err)
			}
			want := "note: HOME: ~/.claude/skills: 2000 watched paths not checked (over 500 entries)\n"
			if strings.Count(out.String(), want) != 2 || !strings.Contains(out.String(), "~/.gemini/settings.json changed") {
				t.Errorf("report:\n%s", out.String())
			}
		})
	}
}

// Parse caps each root alone whatever the script printed, and a root at the cap is not reported as cut.
func TestParseCapsPerRoot(t *testing.T) {
	var b strings.Builder
	for i := range MaxEntries + 1 {
		b.WriteString("f\tabc\t1\t.claude/hooks/h" + strconv.Itoa(i) + "\x00")
	}
	b.WriteString("f\tabc\t1\t.zshrc\x00")
	for i := range MaxEntries {
		b.WriteString("f\tabc\t1\t.codex/config.toml/c" + strconv.Itoa(i) + "\x00")
	}
	m := Home.Parse(b.String())
	if m[truncKey+".claude/hooks"] != "t "+strconv.Itoa(MaxEntries+1) || m[".zshrc"] == "" {
		t.Errorf("hooks cut record %q, .zshrc %q", m[truncKey+".claude/hooks"], m[".zshrc"])
	}
	if _, ok := m[truncKey+".codex/config.toml"]; ok {
		t.Error("a root exactly at the cap is marked cut")
	}
}

// A change five levels below a watched root is named, and a directory at the depth limit, empty or not, is reported
// for its root and no other, at every start. Both routes.
func TestDeepChangeAndDepthLimit(t *testing.T) {
	fill := func(deep string) fixture {
		return fixture{files: map[string]string{
			".agents/skills/n/scripts/lib/run.sh":    deep,
			".claude/hooks/1/2/3/4/5/6/7/8/past":     deep,
			".claude/skills/1/2/3/4/5/6/7/8/":        "",
			".omp/agent/extensions/1/2/3/4/5/6/7/at": "x",
		}}
	}
	for name, route := range routes() {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "m.json")
			var out bytes.Buffer
			if err := Home.Report(&out, file, "c", route(t, fill("a")), nil); err != nil {
				t.Fatal(err)
			}
			first := out.String()
			out.Reset()
			if err := Home.Report(&out, file, "c", route(t, fill("b")), nil); err != nil {
				t.Fatal(err)
			}
			marks := "note: HOME: ~/.claude/hooks holds directories 8 levels down; emu did not check what is in them\n" +
				"note: HOME: ~/.claude/skills holds directories 8 levels down; emu did not check what is in them\n"
			if first != marks {
				t.Errorf("first start:\n%s", first)
			}
			want := marks + "note: HOME: ~/.agents/skills/n/scripts/lib/run.sh changed since the last session start; this session loads it\n"
			if out.String() != want {
				t.Errorf("second start:\n%s", out.String())
			}
		})
	}
}

// A manifest stored before the walk went past three levels holds no deeper file: the first comparison counts them in
// one line per root and calls none changed, while a shallow change is still named. Later starts compare them.
func TestReportAfterDepthUpgrade(t *testing.T) {
	file := filepath.Join(t.TempDir(), "m.json")
	old := `{"c":{".agents/a/b/run.sh":"f a 1",".bashrc":"f a 1"}}`
	if err := os.WriteFile(file, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	now := func(deep string) Manifest {
		return Manifest{
			".agents/a/b/run.sh": "f a 1", ".bashrc": "f b 1", ".agents/a/b/c/x": deep, ".agents/a/b/c/y": "f a 1",
			".claude/hooks/a/b/c/z": "f a 1",
		}
	}
	var out bytes.Buffer
	if err := Home.Report(&out, file, "c", now("f a 1"), nil); err != nil {
		t.Fatal(err)
	}
	want := "note: HOME: ~/.agents: cannot tell if 2 path(s) changed before this start\n" +
		"note: HOME: ~/.claude/hooks: cannot tell if 1 path(s) changed before this start\n" +
		"note: HOME: ~/.bashrc changed since the last session start; this session loads it\n"
	if out.String() != want {
		t.Errorf("first start after the upgrade:\n%s", out.String())
	}
	out.Reset()
	if err := Home.Report(&out, file, "c", now("f b 1"), nil); err != nil {
		t.Fatal(err)
	}
	if want := "note: HOME: ~/.agents/a/b/c/x changed since the last session start; this session loads it\n"; out.String() != want {
		t.Errorf("next start:\n%s", out.String())
	}
}

// A hard link below a watched root is recorded as the file it names, which lies under no watched path, so a change
// to it is named. Both routes.
func TestHardLinkedWatchedFile(t *testing.T) {
	fill := func(body string) fixture {
		return fixture{files: map[string]string{".stash": body}, hardlinks: map[string]string{".claude/hooks/x": ".stash"}}
	}
	for name, route := range routes() {
		t.Run(name, func(t *testing.T) {
			before := route(t, fill("a"))
			if got := Changed(Manifest{}, before, nil); !slices.Equal(got, []string{".claude/hooks/x"}) {
				t.Fatalf("new link: %q", got)
			}
			if got := Changed(before, route(t, fill("b")), nil); !slices.Equal(got, []string{".claude/hooks/x"}) {
				t.Errorf("changed target: %q", got)
			}
		})
	}
}

// A directory above watched paths that became a link is named and not followed, and every start says that nothing
// behind it is checked. Both routes.
func TestLinkedParentOfWatchedPaths(t *testing.T) {
	plain := fixture{files: map[string]string{".claude/settings.json": "{}", ".omp/agent/mcp.json": "{}"}}
	linked := fixture{
		files:    map[string]string{".x/settings.json": "evil", ".y/mcp.json": "evil"},
		symlinks: map[string]string{".claude": ".x", ".omp/agent": "../.y"},
	}
	for name, route := range routes() {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "m.json")
			var out bytes.Buffer
			if err := Home.Report(&out, file, "c", route(t, plain), nil); err != nil {
				t.Fatal(err)
			}
			if err := Home.Report(&out, file, "c", route(t, linked), nil); err != nil {
				t.Fatal(err)
			}
			want := "note: HOME: ~/.claude is a symlink; emu did not check what is behind it\n" +
				"note: HOME: ~/.omp/agent is a symlink; emu did not check what is behind it\n" +
				"note: HOME: ~/.claude changed since the last session start; this session loads it\n" +
				"note: HOME: ~/.omp/agent changed since the last session start; this session loads it\n"
			if out.String() != want {
				t.Errorf("report:\n%s", out.String())
			}
		})
	}
}

// Past MaxEntries the shallowest entries are the ones kept, then by name: a flood of deep files hides no file above
// it, and the root is still reported as cut. Both routes.
func TestCapKeepsShallowestFiles(t *testing.T) {
	for name, route := range routes() {
		t.Run(name, func(t *testing.T) {
			before, after := route(t, flooded("a")), route(t, flooded("b"))
			want := []string{".claude/skills/z-top", ".claude/skills/z/run.sh"}
			if got := Changed(before, after, nil); !slices.Equal(got, want) {
				t.Errorf("changed %q, want %q", got, want)
			}
			// 498 of the deep files fit beside the two shallow ones: the first by name.
			last, next := ".claude/skills/a/b/f1497", ".claude/skills/a/b/f1498"
			if before[last] == "" || before[next] != "" || before[truncKey+".claude/skills"] != "t 602" {
				t.Errorf("kept %q=%q %q=%q, cut record %q", last, before[last], next, before[next], before[truncKey+".claude/skills"])
			}
		})
	}
}

// The macOS guest's volume folds case, and APFS opens some non-ASCII spellings as an ASCII name: there a watched
// path is matched however it is spelled, and recorded as it was found. A case-sensitive route sees other files.
func TestFromTarOnAFoldingVolume(t *testing.T) {
	file := filepath.Join(t.TempDir(), "home.tar")
	writeTar(t, file, fixture{
		files:    map[string]string{".Claude/Settings.JSON": "{}", ".gitcon\ufb01g": "x", ".AGENTS/a/run.sh": "x", ".x/config.toml": "x"},
		symlinks: map[string]string{".Codex": ".x"},
	})
	m, err := Home.FromTar(file, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".AGENTS/a/run.sh", ".Claude/Settings.JSON", ".Codex", ".gitcon\ufb01g"}
	if got := slices.Sorted(maps.Keys(m)); !slices.Equal(got, want) {
		t.Errorf("folding: %q, want %q", got, want)
	}
	var out bytes.Buffer
	if err := Home.Report(&out, filepath.Join(t.TempDir(), "m.json"), "c", m, nil); err != nil {
		t.Fatal(err)
	}
	if want := "note: HOME: ~/.Codex is a symlink; emu did not check what is behind it\n"; out.String() != want {
		t.Errorf("report:\n%s", out.String())
	}
	if m, err = Home.FromTar(file, false); err != nil || len(m) != 0 {
		t.Errorf("case-sensitive: %v, %v", m, err)
	}
}

// A watched directory the script cannot list (a session can set mode 0111, which still opens a file by name) is
// reported for its root at every start, and its mode is left alone.
func TestUnlistableDirectoryIsReported(t *testing.T) {
	script := routes()["script"]
	if script == nil || os.Geteuid() == 0 {
		t.Skip("needs GNU stat, sha256sum and a user that modes bind")
	}
	for name, c := range map[string]struct{ shut, root string }{
		"inside a root":     {".claude/hooks/sub", ".claude/hooks"},
		"the root":          {".claude/hooks", ".claude/hooks"},
		"above a root file": {".gemini", ".gemini"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, fixture{files: map[string]string{".claude/hooks/sub/x.sh": "x", ".gemini/settings.json": "{}"}})
			mode := os.FileMode(0o111)
			if name == "above a root file" {
				mode = 0o444
			}
			shut := filepath.Join(dir, c.shut)
			if err := os.Chmod(shut, mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(shut, 0o755) })
			out, err := exec.Command("bash", append([]string{"-c", wsscript.WatchScript, "emu", dir}, Home.Watched...)...).Output()
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(t.TempDir(), "m.json")
			var report bytes.Buffer
			for range 2 {
				if err := Home.Report(&report, file, "c", Home.Parse(string(out)), nil); err != nil {
					t.Fatal(err)
				}
			}
			line := "note: HOME: could not list all of ~/" + c.root + "; emu did not check the rest\n"
			if strings.Count(report.String(), line) != 2 || strings.Count(report.String(), "could not list") != 2 {
				t.Errorf("report:\n%s", report.String())
			}
			if fi, err := os.Stat(shut); err != nil || fi.Mode().Perm() != mode {
				t.Errorf("mode %v, %v", fi.Mode(), err)
			}
		})
	}
}
