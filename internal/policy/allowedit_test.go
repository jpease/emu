package policy

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/proxy"
)

// editConfig is what a policy edit needs: the config directory and somewhere for its lock.
func editConfig(t *testing.T, dir string) *config.Config {
	return &config.Config{ConfigDir: dir, TmpDir: t.TempDir()}
}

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
	if err := AddAllowHost(editConfig(t, dir), "allow_dev", "new.io"); err != nil {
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
	if err := AddAllowHost(editConfig(t, dir), "allow_llm", "x.io"); err != nil {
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
	if err := AddAllowHost(editConfig(t, dir), "allow_dev", "new.io"); err != nil {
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
	if err := AddAllowHost(editConfig(t, dir), "allow_dev", "new.io"); err != nil {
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
	if err := AddAllowHost(editConfig(t, dir2), "allow_dev", "new.io"); err == nil {
		t.Fatal("no refusal")
	}
	if fi, err := os.Lstat(link2); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", fi, err)
	}
}

// A repo table's key is extended in place, or added right under the table's header, before its sub-tables; a file
// without the table gets it at the end. Other tables and the global keys stay as written.
func TestInsertRepoAllowHost(t *testing.T) {
	tests := []struct {
		name, in, table string
		exists          bool
		key, want       string
	}{
		{"new table", "tool = \"claude\"\n", "/r", false, "allow_dev",
			"tool = \"claude\"\n\n[repo.\"/r\"]\nallow_dev = [\"x.io\"]\n"},
		{"new table, no newline", "tool = \"claude\"", "/r", false, "allow_llm",
			"tool = \"claude\"\n\n[repo.\"/r\"]\nallow_llm = [\"x.io\"]\n"},
		{"new table, empty file", "", "/r", false, "allow_dev", "[repo.\"/r\"]\nallow_dev = [\"x.io\"]\n"},
		{"key added under the header", "allow_dev = [\"g.io\"]\n[repo.\"/o\"]\nallow_dev = [\"o.io\"]\n[repo.\"/r\"] # mine\ntool = \"codex\"\n[repo.\"/r\".env]\nA = \"1\"\n",
			"/r", true, "allow_dev",
			"allow_dev = [\"g.io\"]\n[repo.\"/o\"]\nallow_dev = [\"o.io\"]\n[repo.\"/r\"] # mine\nallow_dev = [\"x.io\"]\ntool = \"codex\"\n[repo.\"/r\".env]\nA = \"1\"\n"},
		{"array extended", "[repo.\"/r\"]\nallow_llm = [\n  \"a.io\", # why\n]\n[repo.\"/o\"]\nallow_llm = [\"o.io\"]\n", "/r", true, "allow_llm",
			"[repo.\"/r\"]\nallow_llm = [\n  \"a.io\", # why\n  \"x.io\",\n]\n[repo.\"/o\"]\nallow_llm = [\"o.io\"]\n"},
		{"literal-string header at the end", "[repo.'/r']", "/r", true, "allow_dev", "[repo.'/r']\nallow_dev = [\"x.io\"]\n"},
	}
	for _, tt := range tests {
		got, err := insertRepoAllowHost(tt.in, tt.table, tt.exists, tt.key, "x.io")
		if err != nil || got != tt.want {
			t.Errorf("%s:\n got %q, %v\nwant %q", tt.name, got, err, tt.want)
		}
	}
	if _, err := insertRepoAllowHost("repo = { \"/r\" = { tool = \"codex\" } }\n", "/r", true, "allow_dev", "x.io"); err == nil {
		t.Error("a table without a header line must be refused, not guessed at")
	}
}

// AddRepoAllowHost writes into the table that names the repo, found by its resolved path whatever the table's spelling,
// and keeps the global list as it was.
func TestAddRepoAllowHostExistingTable(t *testing.T) {
	dir := t.TempDir()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	in := "allow_dev = [\"g.io\"]\n\n[repo.\"" + root + "/\"]\ntool = \"codex\"\n"
	if err := os.WriteFile(filepath.Join(dir, PolicyFile), []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	table, err := AddRepoAllowHost(editConfig(t, dir), root, "allow_dev", "new.io")
	if err != nil || table != root+"/" {
		t.Fatalf("table %q, %v", table, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, PolicyFile))
	if want := strings.Replace(in, "tool = \"codex\"\n", "allow_dev = [\"new.io\"]\ntool = \"codex\"\n", 1); string(b) != want {
		t.Errorf("got %q, want %q", b, want)
	}
	p, err := LoadPolicy(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, dev := p.RepoAllow(root); len(dev) != 1 || dev[0] != "new.io" || len(p.AllowDev) != 1 {
		t.Errorf("repo %v, global %v", dev, p.AllowDev)
	}
	if _, err := AddRepoAllowHost(editConfig(t, dir), root, "allow_dev", "crates.io"); err == nil || !strings.Contains(err.Error(), "read-only registry proxy") {
		t.Errorf("registry host: %v", err)
	}
}

// SetIssuesRepo adds the one line to the repo's table, above its keys and sub-tables, or appends a table, and leaves
// the rest of the file as it was; a table that already names a tracker keeps it.
func TestSetIssuesRepo(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := ghctx.Repo{Owner: "acme", Name: "app"}
	const line = "issues_repo = \"acme/app\"\n"
	header := "[repo.\"" + root + "\"]\n"
	for _, tc := range []struct{ name, in, want string }{
		{"no file", "", header + line},
		{"no table", "# mine\ntool = \"claude\"\n", "# mine\ntool = \"claude\"\n\n" + header + line},
		{"a table with a sub-table", "tool = \"claude\"\n" + header + "mem = \"4g\" # why\n[repo.\"" + root + "\".env]\nA = \"b\"\n",
			"tool = \"claude\"\n" + header + line + "mem = \"4g\" # why\n[repo.\"" + root + "\".env]\nA = \"b\"\n"},
		{"already set", header + "issues_repo = \"acme/other\"\n", ""},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, PolicyFile)
		if tc.in != "" {
			if err := os.WriteFile(path, []byte(tc.in), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		_, err := SetIssuesRepo(editConfig(t, dir), root, r)
		want := tc.want
		if want == "" {
			want = tc.in
		}
		if b, _ := os.ReadFile(path); string(b) != want || (err != nil) != (tc.want == "") {
			t.Errorf("%s: err %v, got %q, want %q", tc.name, err, b, want)
		}
	}
}

// Parallel edits each land: without the lock one reads the file another is about to replace, and its host is lost, or
// a second table is appended for the repo and the result does not parse.
func TestParallelAllowHostsAllLand(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hosts := []proxy.Host{"a.example.com", "b.example.com", "c.example.com", "d.example.com"}
	for name, add := range map[string]func(*config.Config, proxy.Host) error{
		"global": func(c *config.Config, h proxy.Host) error { return AddAllowHost(c, "allow_dev", h) },
		"repo": func(c *config.Config, h proxy.Host) error {
			_, err := AddRepoAllowHost(c, root, "allow_dev", h)
			return err
		},
	} {
		c := editConfig(t, t.TempDir())
		var wg sync.WaitGroup
		for _, h := range hosts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := add(c, h); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			}()
		}
		wg.Wait()
		p, err := LoadPolicy(c.ConfigDir)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := p.AllowDev
		if name == "repo" {
			_, got = p.RepoAllow(root)
		}
		if len(got) != len(hosts) {
			t.Errorf("%s: allow_dev = %v, want all of %v", name, got, hosts)
		}
	}
}
