package tool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
)

func TestEnvFileMustBePrivate(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{ConfigDir: dir}
	env := filepath.Join(dir, "env")
	if err := os.WriteFile(env, []byte("ANTHROPIC_API_KEY=v\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ProviderEnv(context.Background(), cfg, ToolClaude); err == nil {
		t.Error("world-readable env file must be refused")
	}
	if err := os.Chmod(env, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ProviderEnv(context.Background(), cfg, ToolClaude)
	if err != nil || !slices.Equal(got, []string{"ANTHROPIC_API_KEY=v"}) {
		t.Errorf("0600 env file should yield the claude key: %v %v", got, err)
	}
}

func writeEnv(t *testing.T, body string) *config.Config {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "env"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return &config.Config{ConfigDir: dir}
}

// A NAME!=COMMAND line yields NAME=<trimmed output>; only the running tool's keys run, and a literal line for
// another key is untouched.
func TestProviderEnvCommandKey(t *testing.T) {
	cfg := writeEnv(t, "OPENAI_API_KEY!=never-run\nANTHROPIC_API_KEY!=op read op://v/i/k\n")
	var ran []string
	run := func(c string) ([]byte, error) { ran = append(ran, c); return []byte("  sk-value \n"), nil }
	got, err := providerEnv(cfg, ToolClaude, run)
	if err != nil || !slices.Equal(got, []string{"ANTHROPIC_API_KEY=sk-value"}) {
		t.Errorf("= %q, %v", got, err)
	}
	if !slices.Equal(ran, []string{"op read op://v/i/k"}) {
		t.Errorf("ran %q; only the claude key's command may run", ran)
	}
}

func TestProviderEnvCommandFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		out  string
		err  error
		want string
	}{
		"fails":   {"ANTHROPIC_API_KEY!=x\n", "", errors.New("exit status 1"), "ANTHROPIC_API_KEY"},
		"empty":   {"ANTHROPIC_API_KEY!=x\n", " \n", nil, "printed nothing"},
		"multi":   {"ANTHROPIC_API_KEY!=x\n", "a\nb\n", nil, "more than one line"},
		"both":    {"ANTHROPIC_API_KEY=lit\nANTHROPIC_API_KEY!=x\n", "v", nil, "more than once"},
		"nocmd":   {"ANTHROPIC_API_KEY!=\n", "v", nil, "no command"},
		"twocmds": {"ANTHROPIC_API_KEY!=x\nANTHROPIC_API_KEY!=y\n", "v", nil, "more than once"},
	} {
		cfg := writeEnv(t, tc.file)
		_, err := providerEnv(cfg, ToolClaude, func(string) ([]byte, error) { return []byte(tc.out), tc.err })
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want one containing %q", name, err, tc.want)
		} else if tc.out != "" && strings.Contains(err.Error(), strings.TrimSpace(tc.out)) && len(strings.TrimSpace(tc.out)) > 1 {
			t.Errorf("%s: error leaks the output: %v", name, err)
		}
	}
}

func TestRunKeyCommand(t *testing.T) {
	out, err := runKeyCommand(context.Background(), "printf 'abc\\n'")
	if err != nil || string(out) != "abc\n" {
		t.Errorf("= %q, %v", out, err)
	}
	if _, err := runKeyCommand(context.Background(), "exit 3"); err == nil {
		t.Error("a failing command must fail")
	}
}

// The limit holds for a pipeline or a list, whose children outlive the killed shell, and a process left holding the
// output fails the command with none of the output.
func TestRunKeyCommandForBoundsChildren(t *testing.T) {
	// A command whose children must be cut off gets a short grace, and must be back before its sleep ends. One that must
	// finish by itself gets ample, which no host is too slow for: the call returns as soon as the command is done.
	const short, ample = 200 * time.Millisecond, time.Minute
	for _, tc := range []struct {
		command      string
		limit, grace time.Duration
		out, err     string
	}{
		{"sleep 5 | cat", short, short, "", "timed out after 200ms"},
		{"sleep 5; true", short, short, "", "timed out after 200ms"},
		{"sleep 5 & echo k", ample, short, "", "holding its output open"},
		{"(sleep 0.05; echo k) &", ample, ample, "k\n", ""},
		{"exit 3", ample, ample, "", "exit status 3"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			out, err := runKeyCommandFor(context.Background(), tc.command, tc.limit, tc.grace)
			if d := time.Since(start); tc.grace == short && d > 3*time.Second {
				t.Errorf("took %v", d)
			}
			if string(out) != tc.out || (err == nil) != (tc.err == "") || (err != nil && !strings.Contains(err.Error(), tc.err)) {
				t.Errorf("%q, %v; want %q, error %q", out, err, tc.out, tc.err)
			}
		})
	}
}
