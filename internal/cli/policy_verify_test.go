package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/workspace"
)

// policy show lists a repo's verify command with its source, in the text and in --json, and only for that repo.
func TestPolicyShowListsVerify(t *testing.T) {
	c := allowConfig(t)
	text := commentedPolicy + "verify = \"just check-repo\"\n"
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadPolicy(c.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		dir  string
		want bool
	}{{"/", true}, {"/other", false}} {
		opts, _, err := emu.ScanRunArgs(nil)
		if err != nil {
			t.Fatal(err)
		}
		v := buildPolicyShow(c, p, &opts, tt.dir, workspace.KindContainer, driver.Defaults{})
		var got []settingDoc
		for _, s := range v.doc().Settings {
			if s.Key == "verify" {
				got = append(got, s)
			}
		}
		switch {
		case !tt.want && len(got) != 0:
			t.Errorf("%s: verify leaked from another repo: %+v", tt.dir, got)
		case tt.want && (len(got) != 1 || got[0] != (settingDoc{"verify", "just check-repo", "policy [repo]"})):
			t.Errorf("%s: verify = %+v, want just check-repo from policy [repo]", tt.dir, got)
		case tt.want && !strings.Contains(v.text(), "just check-repo"):
			t.Errorf("%s: text lacks verify:\n%s", tt.dir, v.text())
		}
	}
}
