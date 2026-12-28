package emu

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// seedOfferFor is an offer over a fresh home, which writes a real policy file in the returned config directory.
func seedOfferFor(t *testing.T, con sys.Console) (seedOffer, *config.Config) {
	t.Helper()
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), HostStateDir: filepath.Join(t.TempDir(), "host")}
	return seedOffer{con: con, home: t.TempDir(), extra: []string{c.ConfigDir}, env: func(string) string { return "" },
		declined: filepath.Join(c.HostStateDir, seedDeclinedFile), policyFile: filepath.Join(c.ConfigDir, policy.PolicyFile),
		set:  func(es []homeseed.Entry) error { return policy.SetHomeSeed(c, es) },
		scan: func([]homeseed.Source) importer.FileScan { return importer.FileScan{} }}, c
}

func answering(answer string, out io.Writer) sys.Console {
	return sys.Console{In: strings.NewReader(answer), Out: out, TTY: true}
}

func froms(es []homeseed.Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.String())
	}
	return out
}

// Settings, logins, transcripts and tool state in a tool's directory are never offered, for any tool; its
// instructions, skills, commands and agents are.
func TestSeedOfferNeverProposesSettingsOrCredentials(t *testing.T) {
	t.Parallel()
	never := []string{".claude.json", ".claude/settings.json", ".claude/settings.local.json", ".claude/.credentials.json",
		".claude/projects/p/s.jsonl", ".claude/hooks/h.sh", ".claude/plugins/p.json",
		".codex/config.toml", ".codex/auth.json", ".codex/hooks.json", ".codex/history.jsonl", ".codex/skills/.system/imagegen/SKILL.md",
		".gemini/settings.json", ".gemini/oauth_creds.json", ".gemini/google_accounts.json",
		".omp/agent/config.yml", ".omp/agent/models.yml", ".omp/agent/agent.db", ".omp/agent/mcp.json", ".config/emu/env"}
	for tl, want := range map[tool.Tool][]string{
		tool.ToolClaude: {".claude/CLAUDE.md", ".claude/skills", ".claude/commands", ".claude/agents"},
		tool.ToolCodex:  {".codex/AGENTS.md", ".codex/prompts", ".codex/skills/x", ".agents/skills"},
		tool.ToolGemini: {".gemini/GEMINI.md", ".gemini/skills", ".gemini/commands", ".gemini/agents"},
		tool.ToolOmp:    {".omp/agent/AGENTS.md", ".omp/agent/skills", ".omp/agent/commands", ".omp/agent/agents"},
		tool.ToolShell:  nil,
	} {
		home := t.TempDir()
		writeAll(t, home, never...)
		for i, w := range want {
			if strings.HasSuffix(w, ".md") {
				writeAll(t, home, w)
			} else {
				writeAll(t, home, w+"/x/SKILL.md")
			}
			want[i] = "~/" + w
		}
		found, left, err := homeseed.Offer(home, nil, seedCandidates(tl, home, func(string) string { return "" }))
		if err != nil || len(left) != 0 {
			t.Fatalf("%s: left out %v, %v", tl, left, err)
		}
		if got := froms(found); !slices.Equal(got, want) {
			t.Errorf("%s: offered %q, want %q", tl, got, want)
		}
		s, err := homeseed.Check(home, nil, found)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range s.Files() {
			if slices.Contains(never, f) {
				t.Errorf("%s: the offer seeds %s", tl, f)
			}
		}
	}
}

// Accepting writes the listed entries to the policy file; a directory holding a denied file is named and left out.
func TestSeedOfferAccepted(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	s, c := seedOfferFor(t, answering("y\nfor the session", &out))
	if err := os.WriteFile(s.policyFile, []byte("# mine\nnet = \"dev\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeAll(t, s.home, ".claude/CLAUDE.md", ".claude/skills/review/SKILL.md", ".claude/agents/a.md", ".claude/agents/.env")
	if err := os.MkdirAll(filepath.Join(s.home, ".claude/commands"), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := s.run(tool.ToolClaude)
	want := []string{"~/.claude/CLAUDE.md", "~/.claude/skills"}
	if err != nil || !slices.Equal(froms(got), want) {
		t.Fatalf("accepted %q, %v; want %q", froms(got), err, want)
	}
	p, err := policy.Load(c)
	if err != nil || !slices.Equal(froms(p.HomeSeed), want) {
		t.Errorf("policy home_seed %q, %v", froms(p.HomeSeed), err)
	}
	if b, _ := os.ReadFile(s.policyFile); !strings.HasSuffix(string(b), "]\n\n# mine\nnet = \"dev\"\n") {
		t.Errorf("the rest of the policy file changed:\n%s", b)
	}
	for _, line := range []string{"~/.claude/CLAUDE.md", "left out: ~/.claude/agents", ".env", "can edit that copy", "[y/N]"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("the offer lacks %q:\n%s", line, &out)
		}
	}
	if strings.Contains(out.String(), "commands\n") {
		t.Errorf("an empty directory was offered:\n%s", &out)
	}
	if rest, _ := io.ReadAll(s.con.In); string(rest) != "for the session" {
		t.Errorf("the offer left %q of the session's input", rest)
	}
}

// An entry with a secret is named and left out, since a start would refuse it. Files that cannot be scanned are not
// offered.
func TestSeedOfferLeavesOutSecrets(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	s, _ := seedOfferFor(t, answering("y\n", &out))
	writeAll(t, s.home, ".claude/CLAUDE.md", ".claude/skills/a/SKILL.md", ".claude/skills/b/SKILL.md")
	s.scan = func(files []homeseed.Source) importer.FileScan {
		var res importer.FileScan
		for i, f := range files {
			if strings.HasSuffix(f.Path, "/b/SKILL.md") {
				res.Findings = append(res.Findings, importer.FileFinding{File: i, TextFinding: importer.TextFinding{Rule: "github-pat", Line: 7}})
			}
		}
		return res
	}
	got, err := s.run(tool.ToolClaude)
	if err != nil || !slices.Equal(froms(got), []string{"~/.claude/CLAUDE.md"}) {
		t.Errorf("accepted %q, %v", froms(got), err)
	}
	if o := out.String(); !strings.Contains(o, "left out: ~/.claude/skills\n") || !strings.Contains(o, "skills/b/SKILL.md:7  github-pat") {
		t.Errorf("the offer does not name the secret:\n%s", o)
	}
	out.Reset()
	s, _ = seedOfferFor(t, sys.Console{In: failReader{t}, Out: &out, TTY: true})
	writeAll(t, s.home, ".claude/CLAUDE.md")
	s.scan = func([]homeseed.Source) importer.FileScan { return importer.FileScan{Failure: "exit status 2"} }
	if got, err := s.run(tool.ToolClaude); err != nil || got != nil || !strings.Contains(out.String(), "exit status 2") {
		t.Errorf("a failed scan: %q, %v:\n%s", froms(got), err, &out)
	}
}

// Declining writes nothing to the policy, and the question does not return for any tool.
func TestSeedOfferDeclined(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"n\n", "\n"} {
		s, _ := seedOfferFor(t, answering(answer, io.Discard))
		writeAll(t, s.home, ".claude/CLAUDE.md", ".codex/AGENTS.md")
		if got, err := s.run(tool.ToolClaude); err != nil || got != nil {
			t.Fatalf("%q: %q, %v", answer, froms(got), err)
		}
		if _, err := os.Stat(s.policyFile); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%q: the policy file was written: %v", answer, err)
		}
		s.con.In = failReader{t}
		for _, tl := range []tool.Tool{tool.ToolClaude, tool.ToolCodex} {
			if got, err := s.run(tl); err != nil || got != nil {
				t.Errorf("%q, then %s: %q, %v", answer, tl, froms(got), err)
			}
		}
	}
}

// Without a terminal, under --no-input, or with nothing to offer, nothing is asked or said, and nothing is remembered.
func TestSeedOfferAsksNothing(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		con   sys.Console
		files []string
	}{
		"no terminal": {sys.Console{}, []string{".claude/CLAUDE.md"}},
		"--no-input":  {sys.Console{TTY: true, NoInput: true}, []string{".claude/CLAUDE.md"}},
		"nothing":     {sys.Console{TTY: true}, []string{".claude/settings.json"}},
	} {
		var out bytes.Buffer
		tc.con.In, tc.con.Out = failReader{t}, &out
		s, _ := seedOfferFor(t, tc.con)
		writeAll(t, s.home, tc.files...)
		if got, err := s.run(tool.ToolClaude); err != nil || got != nil || out.Len() != 0 {
			t.Errorf("%s: %q, %v, said %q", name, froms(got), err, &out)
		}
		if _, err := os.Stat(s.declined); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: recorded as declined", name)
		}
	}
}

// A tool directory the host's environment moves, and a source that is a symlink out of the home, land where the
// session's tool reads them.
func TestSeedOfferNamesTheDestinationOfAMovedSource(t *testing.T) {
	t.Parallel()
	s, _ := seedOfferFor(t, answering("y\n", io.Discard))
	moved, shared := t.TempDir(), t.TempDir()
	writeAll(t, moved, "CLAUDE.md")
	writeAll(t, shared, "review/SKILL.md")
	if err := os.Symlink(shared, filepath.Join(moved, "skills")); err != nil {
		t.Fatal(err)
	}
	s.env = func(k string) string { return map[string]string{"CLAUDE_CONFIG_DIR": moved}[k] }
	got, err := s.run(tool.ToolClaude)
	want := []string{moved + "/CLAUDE.md -> .claude/CLAUDE.md", moved + "/skills -> .claude/skills"}
	if err != nil || !slices.Equal(froms(got), want) {
		t.Errorf("accepted %q, %v; want %q", froms(got), err, want)
	}
}

// A policy file that cannot be edited does not stop the session: the lines to add are printed.
func TestSeedOfferPrintsTheLinesItCannotWrite(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	s, _ := seedOfferFor(t, answering("y\n", &out))
	s.set = func([]homeseed.Entry) error { return errors.New("read-only file system") }
	writeAll(t, s.home, ".claude/CLAUDE.md")
	got, err := s.run(tool.ToolClaude)
	if err != nil || got != nil || !strings.Contains(out.String(), "read-only file system") ||
		!strings.Contains(out.String(), `{ from = "~/.claude/CLAUDE.md" },`) {
		t.Errorf("%q, %v:\n%s", froms(got), err, &out)
	}
}

// An attended emu run makes the offer when the policy leaves home_seed unset, and what the owner accepts reaches that
// session's seed. A policy that sets home_seed, even to nothing, and a run without a LandFlow ask nothing.
func TestAttendedRunOffersHomeSeed(t *testing.T) {
	root := commitRepo(t, "a.go")
	slug, _ := repo.SlugOf(root)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	writeAll(t, home, ".claude/CLAUDE.md")
	oldNeed, oldDrivers, oldCheck, oldConsole := needDocker, hostDrivers, cliCheck, console
	t.Cleanup(func() { needDocker, hostDrivers, cliCheck, console = oldNeed, oldDrivers, oldCheck, oldConsole })
	needDocker = func(context.Context) error { return nil }
	b := stopAtDoctor{withDefaults{&fakeBackend{kind: workspace.KindContainer}}}
	hostDrivers = func(*config.Config) driver.Registry { return driver.Registry{Container: b} }
	cliCheck = func(context.Context, *config.Config, driver.Driver, *driver.RunOptions, repo.Path) error {
		return errStopRun
	}
	for name, tc := range map[string]struct {
		policy string
		land   LandFlow
		want   []string
	}{
		"unset":      {"", noLand, []string{"~/.claude/CLAUDE.md"}},
		"empty list": {"home_seed = []\n", noLand, nil},
		"task":       {"", nil, nil},
	} {
		var out bytes.Buffer
		console = func() sys.Console { return answering("y\n", &out) }
		c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), HostStateDir: t.TempDir()}
		if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(tc.policy), 0o600); err != nil {
			t.Fatal(err)
		}
		o := &driver.RunOptions{Tool: tool.ToolClaude}
		if _, _, err := runIn(context.Background(), c, o, root, slug, tc.land); !errors.Is(err, errStopRun) {
			t.Fatalf("%s: %v", name, err)
		}
		if got := froms(o.HomeSeed); !slices.Equal(got, tc.want) || (out.Len() > 0) != (tc.want != nil) {
			t.Errorf("%s: home_seed %q, want %q; said %q", name, got, tc.want, &out)
		}
	}

	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir(), HostStateDir: t.TempDir()}
	console = func() sys.Console { return answering("y\n", io.Discard) }
	var r resolvedRun
	if err := offerHomeSeed(c, &driver.RunOptions{Tool: tool.ToolClaude}, &r); err != nil || !slices.Equal(r.homeSeed.Files(), []string{".claude/CLAUDE.md"}) {
		t.Errorf("the session's seed writes %q, %v", r.homeSeed.Files(), err)
	}
}
