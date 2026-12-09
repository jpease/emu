package repo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Slugs name workspaces, so the rule must not change between the Bash and Go versions. The expected values were
// computed outside Go: the base name with unsafe characters replaced by "_", then the first six hex digits of
// `printf %s PATH | shasum`.
func TestSlugMatchesBashVersion(t *testing.T) {
	cases := map[string]string{
		"/work/example/repo":        "repo-ea6a6e",
		"/work/example dir/my repo": "my_repo-225842",
		"/work/exämple/répo":        "r_po-b84204",
	}
	for path, want := range cases {
		if got := SlugFor(path).String(); got != want {
			t.Errorf("slugFor(%q) = %q, want %q", path, got, want)
		}
	}
	if got := SlugFor("/a/we ird:name").String(); !strings.HasPrefix(got, "we_ird_name-") {
		t.Errorf("unsafe characters not replaced: %q", got)
	}
}

func TestCleanInclude(t *testing.T) {
	tests := []struct {
		raw, want string
		ok        bool
	}{
		{"ok", "ok", true},
		{"dir/file", "dir/file", true},
		{"./dir//file/", "dir/file", true},
		{"a/../b", "b", true},
		{".gitignore", ".gitignore", true},
		{".github/x", ".github/x", true},
		{"sub/.gitkeep", "sub/.gitkeep", true},
		{"", "", false},
		{".", "", false},
		{"./", "", false},
		{"a/..", "", false},
		{"..", "", false},
		{"../x", "", false},
		{"a/../../x", "", false},
		{"/etc/passwd", "", false},
		{".git", "", false},
		{"./.git", "", false},
		{".git/", "", false},
		{".git/config", "", false},
		{"./.git/config", "", false},
		{".GIT/config", "", false},
		{".Git", "", false},
		{"a/.git/config", "", false},
		{"a/../.git/config", "", false},
		{"a\x00b", "", false},
	}
	for _, tc := range tests {
		got, err := cleanInclude("--include", tc.raw)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("cleanInclude(%q) = %q, %v; want %q ok=%v", tc.raw, got, err, tc.want, tc.ok)
		}
	}
}

func TestParseIncludePath(t *testing.T) {
	repo, outside := t.TempDir(), t.TempDir()
	for _, d := range []string{"dir", ".git"} {
		if err := os.MkdirAll(filepath.Join(repo, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"ok", "dir/file", ".git/config"} {
		if err := os.WriteFile(filepath.Join(repo, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "secret"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"linkdir":  outside,
		"leaklink": filepath.Join(outside, "secret"),
		"gitlink":  ".git",
		"rootlink": ".",
		"dirlink":  "dir",
		"deadlink": "nowhere",
	} {
		if err := os.Symlink(target, filepath.Join(repo, link)); err != nil {
			t.Fatal(err)
		}
	}
	root := Path{Root: repo}
	tests := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"ok", "ok", true},
		{"./dir/file", "dir/file", true},
		{"dirlink", "dirlink", true},
		{"dirlink/file", "dirlink/file", true},
		{"missing", "", false},
		{"deadlink", "", false},
		{".", "", false},
		{"./.git", "", false},
		{"./.git/config", "", false},
		{".GIT/config", "", false},
		{"..", "", false},
		{"linkdir", "", false},
		{"linkdir/secret", "", false},
		{"leaklink", "", false},
		{"gitlink", "", false},
		{"gitlink/config", "", false},
		{"rootlink", "", false},
		{"rootlink/.git/config", "", false},
	}
	for _, tc := range tests {
		got, err := ParseIncludePath(root, "--include", tc.raw)
		if (err == nil) != tc.ok || got.String() != tc.want {
			t.Errorf("ParseIncludePath(%q) = %q, %v; want %q ok=%v", tc.raw, got, err, tc.want, tc.ok)
		}
	}
}

func TestDetectRoute(t *testing.T) {
	const xcodegen = "name: App\ntargets:\n  App:\n    type: application\n"
	const doFunctions = "parameters: {}\npackages:\n  - name: sample\n    functions:\n      - name: hello\n"
	tests := []struct {
		name    string
		tracked []string
		files   map[string]string
		want    Route
	}{
		{"empty", nil, nil, RouteLinux},
		{"plain go", []string{"go.mod", "src/main.go"}, nil, RouteLinux},
		{"package.swift", []string{"Package.swift"}, nil, RouteApple},
		{"nested package.swift", []string{"sub/Package.swift"}, nil, RouteApple},
		{"xcodeproj", []string{"App.xcodeproj/project.pbxproj"}, nil, RouteApple},
		{"xcworkspace", []string{"App.xcworkspace/contents.xcworkspacedata"}, nil, RouteApple},
		{"nested xcodeproj", []string{"ios/App.xcodeproj/project.pbxproj"}, nil, RouteApple},
		{"xcodegen project.yml", []string{"project.yml"}, map[string]string{"project.yml": xcodegen}, RouteApple},
		{"nested xcodegen project.yml", []string{"sub/project.yml"}, map[string]string{"sub/project.yml": xcodegen}, RouteApple},
		{"xcodegen targets only", []string{"project.yml"}, map[string]string{"project.yml": "targets:\n  App: {}\n"}, RouteApple},
		{"generic project.yml", []string{"project.yml"}, map[string]string{"project.yml": doFunctions}, RouteLinux},
		{"empty project.yml", []string{"project.yml"}, map[string]string{"project.yml": ""}, RouteLinux},
		{"unreadable project.yml", []string{"project.yml"}, nil, RouteLinux},
		{"indented name is not a key", []string{"project.yml"}, map[string]string{"project.yml": "x:\n  name: a\n  targets: b\n"}, RouteLinux},
		{"generic project.yml beside Go", []string{"go.mod", "project.yml"}, map[string]string{"project.yml": doFunctions}, RouteLinux},
		{"too deep", []string{"a/b/Package.swift", "a/b/c/App.xcodeproj/x"}, nil, RouteLinux},
		{"node_modules", []string{"node_modules/dep/Package.swift", "web/node_modules/Package.swift"}, nil, RouteLinux},
		{"directory name is not a file marker", []string{"Package.swift/x"}, nil, RouteLinux},
		{"file named like a bundle", []string{"App.xcodeproj"}, nil, RouteLinux},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			read := func(p string) string { return tc.files[p] }
			if got := DetectRoute(tc.tracked, read); got != tc.want {
				t.Errorf("DetectRoute(%v) = %v, want %v", tc.tracked, got, tc.want)
			}
		})
	}
}

func TestRouteOfIgnoresUntracked(t *testing.T) {
	d := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", d}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(d, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\n")
	write("Package.swift", "")
	git("add", "main.go")
	if got := RouteOf(context.Background(), d); got != RouteLinux {
		t.Errorf("untracked Package.swift routed to %v", got)
	}
	git("add", "Package.swift")
	if got := RouteOf(context.Background(), d); got != RouteApple {
		t.Errorf("tracked Package.swift routed to %v", got)
	}
}
