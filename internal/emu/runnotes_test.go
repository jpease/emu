package emu

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/driver/vm"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/tool"
)

func TestNoteNoCredential(t *testing.T) {
	c := &config.Config{ConfigDir: t.TempDir()}
	cases := []struct {
		name string
		env  string
		tool tool.Tool
		st   stagedLogin
		note bool
	}{
		{"no env file", "", tool.ToolClaude, stagedLogin{}, true},
		{"env file without the tool's key", "OPENAI_API_KEY=sk-x\n", tool.ToolClaude, stagedLogin{}, true},
		{"key held", "ANTHROPIC_API_KEY=sk-x\n", tool.ToolClaude, stagedLogin{}, false},
		{"shared login staged", "", tool.ToolCodex, stagedLogin{dir: "/x"}, false},
		{"shell takes no key", "", tool.ToolShell, stagedLogin{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			envPath := filepath.Join(c.ConfigDir, "env")
			_ = os.Remove(envPath)
			if tc.env != "" {
				if err := os.WriteFile(envPath, []byte(tc.env), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := captureStderr(t, func() { noteNoCredential(c, &driver.RunOptions{Tool: tc.tool}, tc.st) })
			if has := strings.Count(got, "note: no "+string(tc.tool)+" key") == 1; has != tc.note {
				t.Errorf("output %q, want note = %v", got, tc.note)
			}
		})
	}
}

// A login file in HOME gets one warning that names it and what keeps the login on the host. A HOME without one gets
// nothing, and neither does a codex session whose staged auth.json replaces the file.
func TestWarnHomeLogin(t *testing.T) {
	c := &config.Config{ConfigDir: t.TempDir()}
	env := filepath.Join(c.ConfigDir, "env")
	slug := repopkg.SlugFor("/r/s")
	for _, tc := range []struct {
		name string
		tool tool.Tool
		env  string
		st   stagedLogin
		held string // the file HOME holds
		fail error  // why the look at HOME fails
		want []string
	}{
		{name: "claude", tool: tool.ToolClaude, held: ".claude/.credentials.json",
			want: []string{"~/.claude/.credentials.json", "CLAUDE_CODE_OAUTH_TOKEN in " + env, "emu clean --home " + slug.String()}},
		{name: "codex", tool: tool.ToolCodex, held: ".codex/auth.json",
			want: []string{"~/.codex/auth.json", "emu login add codex", "emu clean --home " + slug.String()}},
		{name: "gemini", tool: tool.ToolGemini, held: ".gemini/oauth_creds.json",
			want: []string{"~/.gemini/oauth_creds.json", "GEMINI_API_KEY in " + env}},
		{name: "a key is held already", tool: tool.ToolClaude, env: "ANTHROPIC_API_KEY=sk-x\n", held: ".claude/.credentials.json",
			want: []string{"~/.claude/.credentials.json", "this session does not use it", "emu clean --home " + slug.String()}},
		{name: "no login", tool: tool.ToolClaude},
		{name: "another tool's login", tool: tool.ToolClaude, held: ".codex/auth.json"},
		{name: "the staged codex auth.json replaces it", tool: tool.ToolCodex, st: stagedLogin{dir: "/x"}, held: ".codex/auth.json"},
		{name: "shell", tool: tool.ToolShell, held: ".claude/.credentials.json"},
		{name: "omp", tool: tool.ToolOmp, held: ".omp/agent/agent.db"},
		{name: "a failed look", tool: tool.ToolClaude, fail: errors.New("no volume"), want: []string{"no volume"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(env, []byte(tc.env), 0o600); err != nil {
				t.Fatal(err)
			}
			holds := func(rel string) (bool, error) { return rel == tc.held, tc.fail }
			got := captureStderr(t, func() { warnHomeLogin(c, &driver.RunOptions{Tool: tc.tool}, slug, tc.st, holds) })
			if (got != "") != (tc.want != nil) || strings.Count(got, "HOME holds") > 1 {
				t.Errorf("output %q", got)
			}
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("output %q lacks %q", got, w)
				}
			}
		})
	}
}

// checkHomeLogin looks in the HOME of the session's own backend: here a VM route's store without a HOME yet.
func TestNoteHomeLoginNewHome(t *testing.T) {
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir()}
	got := captureStderr(t, func() {
		if err := checkHomeLogin(context.Background(), c, vm.NewLinux(c), &driver.RunOptions{Tool: tool.ToolClaude}, repopkg.SlugFor("/r/s"), stagedLogin{}); err != nil {
			t.Error(err)
		}
	})
	if got != "" {
		t.Errorf("output %q for a new HOME", got)
	}
}

func TestClaudeLoginNeedsOptIn(t *testing.T) {
	slug := repopkg.SlugFor("/r/s")
	found := func(string) (bool, error) { return true, nil }
	none := func(string) (bool, error) { return false, nil }
	unreadable := func(string) (bool, error) { return false, errors.New("boom") }
	const envLine = "ANTHROPIC_API_KEY=sk-x\n"
	claude := driver.RunOptions{Tool: tool.ToolClaude}
	optedIn := driver.RunOptions{Tool: tool.ToolClaude, ClaudeLogin: true}
	task := driver.RunOptions{Tool: tool.ToolClaude, ClaudeLogin: true, Task: true}
	for _, tc := range []struct {
		name, env            string
		o                    driver.RunOptions
		tick                 bool
		holds                func(string) (bool, error)
		own, keyOK, loginsOK bool
	}{
		{"no key", "", claude, false, none, false, false, true},
		{"no key, opted in", "", optedIn, false, found, true, true, true},
		{"key, opted in", envLine, optedIn, false, found, true, true, true},
		{"no key, opted-in task", "", task, false, none, false, false, true},
		{"no key, opted-in scheduled run", "", optedIn, true, found, false, false, true},
		{"key, opted-in scheduled run", envLine, optedIn, true, found, false, true, true},
		{"key, no stored login", envLine, claude, false, none, false, true, true},
		{"key, stored login", envLine, claude, false, found, false, true, false},
		{"HOME unreadable", envLine, claude, false, unreadable, false, true, false},
		{"shell", "", driver.RunOptions{Tool: tool.ToolShell, ClaudeLogin: true}, false, found, false, true, true},
		{"codex", "", driver.RunOptions{Tool: tool.ToolCodex}, false, found, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{ConfigDir: t.TempDir()}
			if err := os.WriteFile(filepath.Join(c.ConfigDir, "env"), []byte(tc.env), 0o600); err != nil {
				t.Fatal(err)
			}
			o := tc.o
			if o.OwnLogin = ownLogin(&o, tc.tick); o.OwnLogin != tc.own {
				t.Errorf("ownLogin = %v", o.OwnLogin)
			}
			if err := requireClaudeKey(c, &o); (err == nil) != tc.keyOK {
				t.Errorf("requireClaudeKey = %v", err)
			}
			var err error
			captureStderr(t, func() { err = homeLogin(c, &o, slug, stagedLogin{}, tc.holds) })
			if (err == nil) != tc.loginsOK {
				t.Errorf("homeLogin = %v", err)
			}
		})
	}
}
