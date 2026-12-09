package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// noInputSet reports whether a console made now refuses to ask, restoring the switch after the test.
func noInputSet(t *testing.T) bool {
	t.Helper()
	t.Cleanup(func() { sys.SetNoInput(false); sys.SetInvocation(nil, nil) })
	return sys.StdConsole().NoInput
}

// Every command takes --no-input, before the command name or after it, and it never reaches the command's own parser.
func TestEveryCommandTakesNoInput(t *testing.T) {
	for _, l := range leaves(commandRoot, nil) {
		name := strings.Join(l.path, " ")
		// the arguments the command parses without --no-input
		args := slices.Clone(l.path)
		for _, o := range l.spec.operands {
			args = append(args, sample(o))
		}
		if len(l.path) == 1 && l.path[0] == "gc" {
			args = append(args, "--older-than", "30d")
		}
		_, base := ParseCommand(args)
		for label, with := range map[string][]string{
			"before": append([]string{"--no-input"}, args...),
			"after":  append(slices.Clone(args), "--no-input"),
			"middle": append(append(slices.Clone(l.path), "--no-input"), args[len(l.path):]...),
		} {
			_, err := ParseCommand(with)
			if (err == nil) != (base == nil) {
				t.Errorf("%s --no-input %s: err %v, without it %v", name, label, err, base)
			}
			if !noInputSet(t) {
				t.Errorf("%s --no-input %s: console still asks", name, label)
			}
		}
		_, _ = ParseCommand(args)
		if noInputSet(t) {
			t.Errorf("%s: --no-input stuck from an earlier parse", name)
		}
	}
}

// What follows -- is a tool's command line, not emu's.
func TestNoInputStopsAtDoubleDash(t *testing.T) {
	got, found := stripNoInput([]string{"run", "--no-input", "shell", "--", "tool", "--no-input"})
	if !found || !slices.Equal(got, []string{"run", "shell", "--", "tool", "--no-input"}) {
		t.Errorf("stripNoInput = %q, %v", got, found)
	}
	if got, found := stripNoInput([]string{"run", "shell", "--", "--no-input"}); found || len(got) != 4 {
		t.Errorf("after --: %q, %v", got, found)
	}
}

func TestParseCommandRecordsTheInvocation(t *testing.T) {
	noInputSet(t)
	if _, err := ParseCommand([]string{"rm", "--no-input", "/r"}); err != nil {
		t.Fatal(err)
	}
	if got, want := sys.Rerun("--force"), "emu rm --force /r"; got != want {
		t.Errorf("Rerun = %q, want %q", got, want)
	}
}

func TestCompletionOffersNoInputOnEveryCommand(t *testing.T) {
	zsh, fish := completionScript(shellZsh, commandRoot), completionScript(shellFish, commandRoot)
	for _, l := range leaves(commandRoot, nil) {
		fn := "_emu_" + strings.Join(l.path, "_") + "() {"
		i := strings.Index(zsh, fn)
		if i < 0 || !strings.Contains(zsh[i:i+strings.Index(zsh[i:], "\n}\n")], "'--no-input[") {
			t.Errorf("zsh: %s lacks --no-input", strings.Join(l.path, " "))
		}
	}
	if strings.Count(fish, "-l no-input ") != len(leaves(commandRoot, nil)) {
		t.Errorf("fish: --no-input on %d commands, want %d", strings.Count(fish, "-l no-input "), len(leaves(commandRoot, nil)))
	}
}
