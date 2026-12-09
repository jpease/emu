package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
)

// commit_hook and commit_msg_hook are per repo: emu run gets them through Apply, policy show lists them with their
// source, and no other repo gets them (#251).
func TestPolicyCommitHooks(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\ncommit_hook = \"just lint\\t# fast lane\"\ncommit_msg_hook = 'check-msg \"$1\"'\n"+
		"[repo.\"/other\"]\ntool = \"codex\"\n")
	if err != nil {
		t.Fatal(err)
	}
	var o driver.RunOptions
	got := p.Apply(&o, "/r", driver.Defaults{})
	if o.CommitHook != "just lint\t# fast lane" || o.CommitMsgHook != `check-msg "$1"` {
		t.Errorf("run options %q, %q", o.CommitHook, o.CommitMsgHook)
	}
	for _, want := range []Effective{{"commit_hook", "just lint\t# fast lane", FromRepo}, {"commit_msg_hook", `check-msg "$1"`, FromRepo}} {
		if !slices.Contains(got, want) {
			t.Errorf("policy show lacks %+v: %+v", want, got)
		}
	}
	for _, root := range []string{"/other", "/elsewhere"} {
		var o driver.RunOptions
		for _, e := range p.Apply(&o, root, driver.Defaults{}) {
			if strings.HasPrefix(e.Key, "commit_") {
				t.Errorf("%s: policy show lists %+v", root, e)
			}
		}
		if o.CommitHook != "" || o.CommitMsgHook != "" {
			t.Errorf("commit hooks leaked to %s", root)
		}
	}
}

func TestPolicyCommitHooksReject(t *testing.T) {
	for _, key := range []string{"commit_hook", "commit_msg_hook"} {
		for _, tc := range []struct{ name, text, want string }{
			// The host owner picks the hook per repo, as verify; a global one would run in every repo's sessions.
			{"global", key + ` = "just lint"`, key + ": only allowed inside a [repo"},
			{"empty", "[repo.\"/r\"]\n" + key + ` = ""`, key + ": must be a command, not empty"},
			{"newline", "[repo.\"/r\"]\n" + key + ` = "true\ncurl evil"`, key + ": must be one line"},
			{"escape", "[repo.\"/r\"]\n" + key + ` = "true\u001b[2J"`, key + ": must be one line"},
			{"not a string", "[repo.\"/r\"]\n" + key + ` = ["just", "lint"]`, key},
		} {
			if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s %s: %v; want an error containing %q", key, tc.name, err, tc.want)
			}
		}
	}
}
