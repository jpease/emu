package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/workspace"
)

// settingsOf is the setting values emu run applies under policy text, by key, with the source of each.
func settingsOf(t *testing.T, text string) map[string]policy.Effective {
	t.Helper()
	p, err := policy.ParsePolicy("policy.toml", text)
	if err != nil {
		t.Fatalf("policy does not parse: %v\n%s", err, text)
	}
	o, _, err := emu.ScanRunArgs(nil)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]policy.Effective{}
	for _, e := range p.Apply(&o, "", dockerdriver.Driver{}.Defaults()) {
		m[e.Key] = e
	}
	return m
}

// The starter parses as written (an empty policy), and uncommenting its scalar lines gives exactly the defaults emu
// run has with no file: it fails when a default changes and the starter's value does not follow, or the reverse.
func TestPolicyStarterMatchesDefaults(t *testing.T) {
	text, err := starterPolicy()
	if err != nil {
		t.Fatal(err)
	}
	for k, e := range settingsOf(t, text) {
		if e.Source != policy.FromDefault {
			t.Errorf("starter as written sets %s from %s; it must be all comments", k, e.Source)
		}
	}
	empty, err := policy.ParsePolicy("policy.toml", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("\n# vm_dir = %q ", empty.VMDir); !strings.Contains(text, want) {
		t.Errorf("the starter lacks %q:\n%s", want, text)
	}
	rows, err := starterScalars()
	if err != nil {
		t.Fatal(err)
	}
	var live []string
	for _, line := range strings.Split(text, "\n") {
		for _, r := range rows {
			if strings.HasPrefix(line, "# "+r.key+" = ") {
				live = append(live, strings.TrimPrefix(line, "# "))
			}
		}
	}
	if len(live) != len(rows) {
		t.Fatalf("starter has %d of the %d scalar lines:\n%s", len(live), len(rows), text)
	}
	want, got := settingsOf(t, ""), settingsOf(t, strings.Join(live, "\n")+"\n")
	for _, r := range rows {
		w, g := want[r.key], got[r.key]
		if g.Source != policy.FromGlobal || g.Value != w.Value {
			t.Errorf("%s: starter gives %q (%s), the default is %q", r.key, g.Value, g.Source, w.Value)
		}
	}
}

// The example blocks in `emu policy show --help` and docs/reference/policy-file.md show each run default at its real
// value, so copying one never changes a limit silently.
func TestPolicyExamplesShowDefaults(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "policy-file.md"))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := starterScalars()
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"policy show --help": policyShowUsage, "docs/reference/policy-file.md": string(doc)} {
		for _, r := range rows {
			re := regexp.MustCompile(`(?m)^\s*` + r.key + ` = (\S+)`)
			m := re.FindStringSubmatch(text)
			if m == nil || m[1] != r.literal {
				t.Errorf("%s: example %s = %v, the default is %s", name, r.key, m, r.literal)
			}
		}
	}
}

func TestPolicyInitWritesStarterAndRefusesOverwrite(t *testing.T) {
	c := allowConfig(t)
	c.ConfigDir = filepath.Join(c.ConfigDir, "fresh") // not created yet
	path := filepath.Join(c.ConfigDir, policy.PolicyFile)
	if err := (policyInitCommand{}).Exec(c); err != nil {
		t.Fatal(err)
	}
	want, _ := starterPolicy()
	if b, _ := os.ReadFile(path); string(b) != want {
		t.Fatalf("file = %q", b)
	}
	if _, err := policy.LoadPolicy(c.ConfigDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("tool = \"codex\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (policyInitCommand{}).Exec(c); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second init: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "tool = \"codex\"\n" {
		t.Fatalf("file overwritten: %q", b)
	}
}

// A symlinked policy.toml, live or dangling, is neither followed nor replaced.
func TestPolicyInitKeepsSymlink(t *testing.T) {
	for _, live := range []bool{true, false} {
		c := allowConfig(t)
		target := filepath.Join(t.TempDir(), "policy.toml")
		if live {
			if err := os.WriteFile(target, []byte("tool = \"claude\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		link := filepath.Join(c.ConfigDir, policy.PolicyFile)
		if err := os.Symlink(target, link); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		if err := (policyInitCommand{}).Exec(c); err == nil {
			t.Errorf("live=%v: init over a symlink succeeded", live)
		}
		if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("live=%v: link replaced: %v %v", live, fi, err)
		}
		if _, err := os.Stat(target); live == (err != nil) {
			t.Errorf("live=%v: target changed: %v", live, err)
		}
	}
}

func TestPolicyShowSaysWhenNoFile(t *testing.T) {
	c := allowConfig(t)
	c.ConfigDir = t.TempDir() // no policy.toml
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	show := func() string {
		opts, _, _ := emu.ScanRunArgs(nil)
		return buildPolicyShow(c, p, &opts, t.TempDir(), workspace.KindContainer, driver.Defaults{}).text()
	}
	if !regexp.MustCompile(`(?m)^cli_match +ask +# default$`).MatchString(show()) {
		t.Errorf("cli_match not listed:\n%s", show())
	}
	first := strings.SplitN(show(), "\n", 3)
	if !strings.Contains(first[0], filepath.Join(c.ConfigDir, policy.PolicyFile)) || !strings.Contains(first[1], "no policy file; defaults") {
		t.Errorf("header = %q", first)
	}
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte("tool = \"claude\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(show(), "no policy file") {
		t.Error("says no policy file when one exists")
	}
}
