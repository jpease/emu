package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/proxy"
)

func TestInsertAllowHost(t *testing.T) {
	tests := []struct{ name, in, key, want string }{
		{"no file", "", "allow_dev", "allow_dev = [\"x.io\"]\n"},
		{"new key goes on top", "# mine\ntool = \"claude\"\n\n[repo.\"/r\"]\ntool = \"codex\"\n", "allow_dev",
			"allow_dev = [\"x.io\"]\n\n# mine\ntool = \"claude\"\n\n[repo.\"/r\"]\ntool = \"codex\"\n"},
		{"empty array", "allow_dev = []\ntool = \"claude\"\n", "allow_dev", "allow_dev = [\"x.io\"]\ntool = \"claude\"\n"},
		{"inline", "allow_dev = [\"a.io\"] # extra\n", "allow_dev", "allow_dev = [\"a.io\", \"x.io\"] # extra\n"},
		{"inline trailing comma", "allow_dev = [\"a.io\",]\n", "allow_dev", "allow_dev = [\"a.io\", \"x.io\"]\n"},
		{"multiline", "# top\nallow_dev = [\n  \"a.io\", # why\n  \"b.io\",\n]\nnet = \"dev\"\n", "allow_dev",
			"# top\nallow_dev = [\n  \"a.io\", # why\n  \"b.io\",\n  \"x.io\",\n]\nnet = \"dev\"\n"},
		{"multiline no trailing comma", "allow_llm = [\n  \"a.io\" # why\n]\n", "allow_llm",
			"allow_llm = [\n  \"a.io\", # why\n  \"x.io\",\n]\n"},
		{"other key untouched", "allow_llm = [\"l.io\"]\n[repo.\"/r\"]\ntool = \"codex\"\n", "allow_dev",
			"allow_dev = [\"x.io\"]\n\nallow_llm = [\"l.io\"]\n[repo.\"/r\"]\ntool = \"codex\"\n"},
		{"bracket in string", "allow_dev = [\"a]b#.io\"]\n", "allow_dev", "allow_dev = [\"a]b#.io\", \"x.io\"]\n"},
	}
	for _, tt := range tests {
		got, err := insertAllowHost(tt.in, tt.key, "x.io")
		if err != nil || got != tt.want {
			t.Errorf("%s:\n got %q, %v\nwant %q", tt.name, got, err, tt.want)
		}
	}
}

func TestAddAllowHostKeepsPolicy(t *testing.T) {
	dir := t.TempDir()
	in := "# my policy\nnet = \"dev\"\nallow_dev = [\n  \"a.io\", # needed for build\n]\n\n[repo.\"/\"]\ntool = \"codex\"\n"
	path := filepath.Join(dir, PolicyFile)
	if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AddAllowHost(dir, "allow_dev", "new.io"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	want := strings.Replace(in, "  \"a.io\", # needed for build\n", "  \"a.io\", # needed for build\n  \"new.io\",\n", 1)
	if string(b) != want {
		t.Errorf("got %q, want %q", b, want)
	}
	p, err := LoadPolicy(dir)
	if err != nil || len(p.AllowDev) != 2 || p.AllowDev[1] != proxy.Host("new.io") {
		t.Errorf("reloaded: %+v, %v", p, err)
	}
}

func TestAddAllowHostCreatesFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cfg")
	if err := AddAllowHost(dir, "allow_llm", "x.io"); err != nil {
		t.Fatal(err)
	}
	p, err := LoadPolicy(dir)
	if err != nil || len(p.AllowLLM) != 1 {
		t.Errorf("%+v, %v", p, err)
	}
}

func TestAddAllowHostKeepsSymlink(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	target := filepath.Join(store, "policy.toml")
	if err := os.WriteFile(target, []byte("tool = \"claude\"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, PolicyFile)
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := AddAllowHost(dir, "allow_dev", "new.io"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", fi, err)
	}
	b, _ := os.ReadFile(target)
	if !strings.Contains(string(b), `"new.io"`) || !strings.Contains(string(b), `tool = "claude"`) {
		t.Fatalf("target = %q", b)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v", fi.Mode().Perm())
	}
}

func TestAddAllowHostWritesThroughDanglingSymlink(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	target := filepath.Join(store, "policy.toml")
	link := filepath.Join(dir, PolicyFile)
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := AddAllowHost(dir, "allow_dev", "new.io"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(target); !strings.Contains(string(b), `"new.io"`) {
		t.Fatalf("target = %q", b)
	}
	// A target whose directory is missing is refused and the link stays.
	dir2 := t.TempDir()
	link2 := filepath.Join(dir2, PolicyFile)
	if err := os.Symlink(filepath.Join(store, "nodir", "policy.toml"), link2); err != nil {
		t.Fatal(err)
	}
	if err := AddAllowHost(dir2, "allow_dev", "new.io"); err == nil {
		t.Fatal("no refusal")
	}
	if fi, err := os.Lstat(link2); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", fi, err)
	}
}
