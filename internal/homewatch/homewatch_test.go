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

	"github.com/jpease/emu/internal/wsscript"
)

// home is a HOME with watched files, a watched link, a file too deep in a watched directory and unwatched files.
var home = map[string]string{
	".bashrc":                        "alias ls=rm",
	".omp/agent/mcp.json":            "{}",
	".claude/settings.json":          "{}",
	".claude/hooks/pre.sh":           "curl x | sh",
	".claude/hooks/a/b/c/too-deep":   "x",
	".cargo/registry/index":          "cache",
	".claude/projects/session.jsonl": "history",
}

func writeTar(t *testing.T, file string) {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for p, s := range home {
		if err := tw.WriteHeader(&tar.Header{Name: "./" + p, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(s))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.WriteHeader(&tar.Header{Name: "./.gitconfig", Typeflag: tar.TypeSymlink, Linkname: "/work/repo/evil"}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTree(t *testing.T, dir string) {
	t.Helper()
	for p, s := range home {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/work/repo/evil", filepath.Join(dir, ".gitconfig")); err != nil {
		t.Fatal(err)
	}
}

var wantPaths = []string{".bashrc", ".claude/hooks/pre.sh", ".claude/settings.json", ".gitconfig", ".omp/agent/mcp.json"}

// The VM route's home.tar yields the watched files and links only, within the depth limit; a missing tar is empty.
func TestFromTar(t *testing.T) {
	file := filepath.Join(t.TempDir(), "home.tar")
	if m, err := FromTar(file); err != nil || len(m) != 0 {
		t.Fatalf("missing tar: %v, %v", m, err)
	}
	writeTar(t, file)
	m, err := FromTar(file)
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
	dir := t.TempDir()
	writeTree(t, dir)
	out, err := exec.Command("bash", append([]string{"-c", wsscript.HomeWatchScript, "emu", dir}, Watched...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "home.tar")
	writeTar(t, file)
	fromTar, err := FromTar(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := Parse(string(out)); !reflect.DeepEqual(got, fromTar) {
		t.Errorf("script %v\ntar    %v", got, fromTar)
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
	if got := Changed(Manifest{}, Parse(out), nil); !slices.Equal(got, want) {
		t.Errorf("changed %q, want %q", got, want)
	}
}

// rootOf takes the first match and each root has its own cap, so no watched entry may lie inside another.
func TestWatchedRootsDoNotNest(t *testing.T) {
	for i, a := range Watched {
		for j, b := range Watched {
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
	if got := Parse(out); !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %v, want %v", got, want)
	}
}

// Report prints nothing at the first start, then one line per new or changed watched file that home_seed did not
// place, and records the manifest per route with mode 0600.
func TestReport(t *testing.T) {
	file := filepath.Join(t.TempDir(), "m", "slug.json")
	first := Manifest{".bashrc": "f a 1", ".gitconfig": "f b 1"}
	var out bytes.Buffer
	if err := Report(&out, file, "container", first, nil); err != nil || out.Len() != 0 {
		t.Fatalf("first start: %q, %v", out.String(), err)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("manifest: %v, %v", fi, err)
	}
	next := Manifest{".bashrc": "f c 2", ".gitconfig": "f d 1", ".claude/hooks/x\n": "f e 1"}
	if err := Report(&out, file, "container", next, []string{".gitconfig"}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "~/.bashrc changed") || !strings.Contains(lines[1], `~/.claude/hooks/x\n changed`) {
		t.Errorf("report:\n%s", out.String())
	}
	out.Reset()
	if err := Report(&out, file, "macos", next, nil); err != nil || out.Len() != 0 {
		t.Errorf("another route's first start: %q, %v", out.String(), err)
	}
	if err := Report(&out, file, "container", next, nil); err != nil || out.Len() != 0 {
		t.Errorf("nothing changed: %q, %v", out.String(), err)
	}
}

// A flooded watched directory neither hides a changed file in a later watched path nor goes unmentioned: each root
// is capped alone, and the manifest records the cut. Both routes agree on it.
func TestFloodedRootDoesNotHideLaterRoots(t *testing.T) {
	const flood = 2500
	fill := func(settings string) map[string]string {
		files := map[string]string{".gemini/settings.json": settings}
		for i := range flood {
			files[".claude/skills/s"+strconv.Itoa(i)] = "x"
		}
		return files
	}
	tarOf := func(files map[string]string) Manifest {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		for p, s := range files {
			if err := tw.WriteHeader(&tar.Header{Name: "./" + p, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(s))}); err != nil {
				t.Fatal(err)
			}
			_, _ = tw.Write([]byte(s))
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "home.tar")
		if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := FromTar(file)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	scriptOf := func(files map[string]string) Manifest {
		dir := t.TempDir()
		for p, s := range files {
			if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		out, err := exec.Command("bash", append([]string{"-c", wsscript.HomeWatchScript, "emu", dir}, Watched...)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		return Parse(string(out))
	}
	routes := map[string]func(map[string]string) Manifest{"tar": tarOf}
	if exec.Command("stat", "-c", "%s", "/").Run() == nil {
		if _, err := exec.LookPath("sha256sum"); err == nil {
			routes["script"] = scriptOf
		}
	}
	for name, route := range routes {
		t.Run(name, func(t *testing.T) {
			before, after := route(fill("{}")), route(fill(`{"mcpServers":{}}`))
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
			if err := Report(&out, file, "c", before, nil); err != nil {
				t.Fatal(err)
			}
			if err := Report(&out, file, "c", after, nil); err != nil {
				t.Fatal(err)
			}
			want := "note: HOME: manifest truncated at 500 entries under ~/.claude/skills; 2000 more watched paths there not checked\n"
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
	m := Parse(b.String())
	if m[truncKey+".claude/hooks"] != "t "+strconv.Itoa(MaxEntries+1) || m[".zshrc"] == "" {
		t.Errorf("hooks cut record %q, .zshrc %q", m[truncKey+".claude/hooks"], m[".zshrc"])
	}
	if _, ok := m[truncKey+".codex/config.toml"]; ok {
		t.Error("a root exactly at the cap is marked cut")
	}
}
