package repo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A tracked project.yml that links elsewhere is never followed: BuildOf reads nothing through it.
func TestBuildOfDoesNotFollowSymlink(t *testing.T) {
	target := filepath.Join(t.TempDir(), "manifest.yml")
	if err := os.WriteFile(target, []byte("name: App\ntargets:\n  App: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := trackedRepo(t, func(dir string) {
		if err := os.Symlink(target, filepath.Join(dir, "project.yml")); err != nil {
			t.Fatal(err)
		}
	})
	if got := BuildOf(context.Background(), dir, nil).Langs; len(got) != 0 {
		t.Errorf("BuildOf with a symlinked project.yml = %v, want none", got)
	}
}

// BuildOf reads as much of project.yml as RouteOf: a key past the cap is not seen.
func TestBuildOfCapsProjectYML(t *testing.T) {
	dir := trackedRepo(t, func(dir string) {
		pad := strings.Repeat("# padding\n", maxRouteFile/len("# padding\n")+1)
		if err := os.WriteFile(filepath.Join(dir, "project.yml"), []byte(pad+"name: App\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if got := BuildOf(context.Background(), dir, nil).Langs; len(got) != 0 {
		t.Errorf("BuildOf with the key past the cap = %v, want none", got)
	}
}

func TestPolicyTable(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range allLangs() {
		p := l.Policy()
		if p.Name == "" || seen[p.Name] || len(p.Markers) == 0 || len(p.Home) == 0 {
			t.Errorf("lang %d: policy %+v is incomplete or repeats a name", l, p)
		}
		seen[p.Name] = true
		for _, pat := range p.Output {
			name := strings.Trim(pat, "/")
			if !strings.HasSuffix(pat, "/") || name == "" || strings.Contains(name, "/") || strings.HasPrefix(pat, "!") {
				t.Errorf("%s: output pattern %q is not a single directory name with a trailing slash", p.Name, pat)
			}
		}
		for _, h := range p.Home {
			if filepath.IsAbs(h) || h != filepath.Clean(h) || strings.HasPrefix(h, "..") {
				t.Errorf("%s: home directory %q is not a clean relative path", p.Name, h)
			}
		}
		if got, err := ParseLang(p.Name); err != nil || got != l {
			t.Errorf("ParseLang(%q) = %v, %v; want %v", p.Name, got, err, l)
		}
	}
	if got := Lang(langCount).Policy(); !reflect.DeepEqual(got, CachePolicy{}) {
		t.Errorf("a value outside the table has policy %+v", got)
	}
}

func TestParseLangs(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []Lang
	}{
		{"rust", []Lang{LangRust}},
		{"go,node,go", []Lang{LangGo, LangNode}},
	} {
		if got, err := ParseLangs(tc.in); err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseLangs(%q) = %v, %v; want %v", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "Rust", "c", "rust,", "rust,,go"} {
		if _, err := ParseLangs(bad); err == nil {
			t.Errorf("parseLangs(%q) accepted", bad)
		}
	}
}

func TestDetectLangs(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tracked []string
		want    []Lang
	}{
		{"none", []string{"README.md", "src/main.c"}, nil},
		{"rust", []string{"Cargo.toml", "src/main.rs"}, []Lang{LangRust}},
		{"one level down", []string{"web/package.json", "api/mix.exs"}, []Lang{LangNode, LangElixir}},
		{"too deep", []string{"a/b/Cargo.toml", "a/b/c/go.mod"}, nil},
		{"policy order", []string{"pyproject.toml", "go.mod", "Package.swift", "package.json", "Cargo.toml"},
			[]Lang{LangRust, LangNode, LangSwift, LangGo, LangPython}},
		{"a directory is not a marker", []string{"Cargo.toml/x", "pkg/mix.exs/y"}, nil},
		{"xcodegen only, nested package too", []string{"project.yml", "tools/lint/sub/Package.swift", "App/main.swift"}, []Lang{LangSwift}},
		{"xcodeproj directory", []string{"App.xcodeproj/project.pbxproj"}, []Lang{LangSwift}},
		{"any python marker", []string{"requirements.txt"}, []Lang{LangPython}},
	} {
		if got := DetectLangs(tc.tracked, func(string) string { return "name: App\ntargets: {}\n" }); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: DetectLangs(%q) = %v, want %v", tc.name, tc.tracked, got, tc.want)
		}
	}
}

func TestBuildPatternsAndHomeDirs(t *testing.T) {
	patterns := func(langs []Lang) []string { return NewBuild(langs, nil).Patterns() }
	if got := patterns(nil); got != nil {
		t.Errorf("patterns(nil) = %v", got)
	}
	if got := patterns([]Lang{LangGo}); got != nil {
		t.Errorf("Go keeps no build output in the clone, got %v", got)
	}
	want := []string{"/target/", "node_modules/", "/.build/", "/build/", "DerivedData*/", "*.xcresult/", "*.xcodeproj/", "/_build/", "/deps/", "/.venv/", "__pycache__/"}
	if got := patterns(allLangs()); !reflect.DeepEqual(got, want) {
		t.Errorf("patterns(all) = %v, want %v", got, want)
	}
	if got := patterns([]Lang{LangRust, LangRust}); !reflect.DeepEqual(got, []string{"/target/"}) {
		t.Errorf("repeated language: %v", got)
	}
	if got := HomeDirs([]Lang{LangRust, LangGo}); !reflect.DeepEqual(got, []string{".cargo/registry", ".cargo/git", ".rustup", "go/pkg/mod", ".cache/go-build"}) {
		t.Errorf("HomeDirs = %v", got)
	}
}

func TestInOutputDir(t *testing.T) {
	for _, tc := range []struct {
		pattern, rel string
		want         bool
	}{
		{"/target/", "target", true},
		{"/target/", "target/debug/x", true},
		{"/target/", "Target", true},
		{"/target/", "src/target", false},
		{"/target/", "targets", false},
		{"node_modules/", "node_modules", true},
		{"node_modules/", "web/node_modules/left-pad", true},
		{"node_modules/", "web/node_modules_x", false},
		{"/.build/", ".build/checkouts", true},
		{"/.build/", "docs/.build", false},
		{"DerivedData*/", "DerivedData", true},
		{"DerivedData*/", "DerivedData-device/Build/x", true},
		{"DerivedData*/", "app/DerivedData-x", true},
		{"/build/", "build/out", true},
		{"/build/", "src/build/x.swift", false},
		{"*.xcresult/", "logs/t.xcresult/a", true},
	} {
		if got := inOutputDir(tc.pattern, tc.rel); got != tc.want {
			t.Errorf("inOutputDir(%q, %q) = %v, want %v", tc.pattern, tc.rel, got, tc.want)
		}
	}
}

func TestRefuseOutputIncludes(t *testing.T) {
	inc := func(rels ...string) []IncludePath {
		var ps []IncludePath
		for _, r := range rels {
			ps = append(ps, IncludePath{rel: r, label: "--include"})
		}
		return ps
	}
	for _, tc := range []struct {
		langs []Lang
		paths []IncludePath
		bad   bool
	}{
		{[]Lang{LangNode}, inc("node_modules"), true},
		{[]Lang{LangNode}, inc("data", "web/node_modules/x"), true},
		{[]Lang{LangRust}, inc("target"), true},
		{[]Lang{LangRust}, inc("node_modules"), false},
		{[]Lang{LangRust}, inc("data", "src/target"), false},
		{[]Lang{LangGo}, inc("vendor", "target"), false},
		{nil, inc("node_modules"), false},
	} {
		if err := NewBuild(tc.langs, nil).RefuseIncludes(tc.paths); (err != nil) != tc.bad {
			t.Errorf("refuseOutputIncludes(%v, %v) = %v, want error: %v", tc.langs, tc.paths, err, tc.bad)
		}
	}
}

func TestCleanArgs(t *testing.T) {
	langs := []Lang{LangRust, LangGo}
	if got, want := NewBuild(langs, nil).CleanArgs(false), []string{"/target/", "--"}; !reflect.DeepEqual(got, want) {
		t.Errorf("cleanArgs(no caches) = %v, want %v", got, want)
	}
	want := []string{"/target/", "--", ".cargo/registry", ".cargo/git", ".rustup", "go/pkg/mod", ".cache/go-build"}
	if got := NewBuild(langs, nil).CleanArgs(true); !reflect.DeepEqual(got, want) {
		t.Errorf("cleanArgs(caches) = %v, want %v", got, want)
	}
}

func TestXcodeGenRepoOutputIsExportedNeverTracked(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("project.yml", "name: App\ntargets:\n  App: {}\n")
	write("tools/x/y/Package.swift", "// deep\n")
	write("build/keep.txt", "tracked")
	git("add", "-A")
	git("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init")
	write("DerivedData-device/Build/o", "x")
	write("build/new.o", "x")
	write("src/new.swift", "x")

	b := BuildOf(context.Background(), dir, nil)
	if !slices.Contains(b.Langs, LangSwift) {
		t.Fatalf("BuildOf langs = %v, want swift", b.Langs)
	}
	excl := filepath.Join(t.TempDir(), "excl")
	if err := os.WriteFile(excl, []byte(strings.Join(b.Patterns(), "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("git", "-C", dir, "ls-files", "-o", "--exclude-from="+excl, "--exclude-standard").Output()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Fields(string(out))
	if !reflect.DeepEqual(got, []string{"src/new.swift"}) {
		t.Errorf("untracked, non-output files = %v, want only src/new.swift", got)
	}
	write("build/keep.txt", "edited")
	st, err := exec.Command("git", "-C", dir, "-c", "core.excludesFile="+excl, "status", "--porcelain", "-uall").Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(st), "build/keep.txt") || strings.Contains(string(st), "build/new.o") {
		t.Errorf("status = %q: tracked build file must count as work, untracked output must not", st)
	}
}

// A crate one directory down (engine/Cargo.toml) has its target/ there: the root-anchored built-in patterns are
// anchored again at each marker's directory, the root ones stay, and a source directory that shares the name
// elsewhere is still source.
func TestDetectBuildAnchorsAtMarkerDirectory(t *testing.T) {
	read := func(string) string { return "" }
	b := DetectBuild([]string{"engine/Cargo.toml", "engine/src/main.rs", "web/package.json", "py/pyproject.toml", "we[ird]/Cargo.toml"}, read, []string{"/output/"})
	want := []string{"/target/", "node_modules/", "/.venv/", "__pycache__/", "/engine/target/", `/we\[ird]/target/`, "/py/.venv/", "/output/"}
	if got := b.Patterns(); !reflect.DeepEqual(got, want) {
		t.Errorf("patterns = %q, want %q", got, want)
	}
	if got := DetectBuild([]string{"Cargo.toml"}, read, nil).Patterns(); !reflect.DeepEqual(got, []string{"/target/"}) {
		t.Errorf("root crate: %q, want only /target/", got)
	}
	for _, tc := range []struct {
		rel  string
		want bool
	}{
		{"engine/target", true}, {"engine/target/debug/x", true}, {"target/x", true}, {"we[ird]/target/x", true},
		{"engine/src/target", false}, {"other/target", false}, {"output/renders/a.wav", true}, {"src/output", false},
	} {
		in := slices.ContainsFunc(b.Patterns(), func(p string) bool { return inOutputDir(p, tc.rel) })
		if in != tc.want {
			t.Errorf("%s is build output: %v, want %v", tc.rel, in, tc.want)
		}
	}
	if err := b.RefuseIncludes([]IncludePath{{rel: "output/x", label: "policy include"}}); err == nil ||
		!strings.Contains(err.Error(), PolicyBuildOutput) {
		t.Errorf("including policy build output: %v", err)
	}
	if b.Empty() || !NewBuild(nil, nil).Empty() || NewBuild(nil, []string{"/output/"}).Empty() {
		t.Error("Empty is wrong")
	}
}

// What git makes of the patterns, on a real repo: the nested crate's target/ and the policy's output/ are not work.
func TestBuildOfNestedCrateWithGit(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	write := func(rel string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("engine/Cargo.toml")
	write("engine/src/lib.rs")
	git("add", "-A")
	git("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init")
	write("engine/target/debug/engine")
	write("output/render.wav")
	write("engine/src/target/mod.rs")
	write("new.rs")
	excl := filepath.Join(t.TempDir(), "excl")
	b := BuildOf(context.Background(), dir, []string{"/output/"})
	if err := os.WriteFile(excl, []byte(strings.Join(b.Patterns(), "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Fields(git("ls-files", "-o", "--exclude-from="+excl))
	if want := []string{"engine/src/target/mod.rs", "new.rs"}; !reflect.DeepEqual(got, want) {
		t.Errorf("untracked work = %v, want %v", got, want)
	}
}
