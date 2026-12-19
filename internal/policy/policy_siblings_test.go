package policy

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
)

func TestSiblingsKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/a\"]\nsiblings = [\"../../acme/scripts\", \"../x/\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	var o driver.RunOptions
	eff := p.Apply(&o, "/a", driver.Defaults{})
	if got := strings.Join(o.Siblings, "|"); got != "../../acme/scripts|../x" {
		t.Errorf("o.Siblings = %q", got)
	}
	shown := false
	for _, e := range eff {
		if e.Key == "siblings" {
			shown = true
			if e.Value != `["../../acme/scripts", "../x"]` || e.Source != FromRepo {
				t.Errorf("policy show: %+v", e)
			}
		}
	}
	if !shown {
		t.Errorf("policy show lacks siblings: %+v", eff)
	}
	var other driver.RunOptions
	for _, e := range p.Apply(&other, "/b", driver.Defaults{}) {
		if e.Key == "siblings" {
			t.Errorf("another repo lists siblings: %+v", e)
		}
	}
	if len(other.Siblings) != 0 {
		t.Errorf("another repo got %v", other.Siblings)
	}
}

func TestSiblingsKeyRefusals(t *testing.T) {
	for name, text := range map[string]string{
		"global only":  "siblings = [\"../x\"]\n",
		"absolute":     "[repo.\"/a\"]\nsiblings = [\"/etc\"]\n",
		"inside":       "[repo.\"/a\"]\nsiblings = [\"vendor\"]\n",
		"the parent":   "[repo.\"/a\"]\nsiblings = [\"..\"]\n",
		"glob":         "[repo.\"/a\"]\nsiblings = [\"../*\"]\n",
		"empty string": "[repo.\"/a\"]\nsiblings = [\"\"]\n",
	} {
		if _, err := ParsePolicy("p.toml", text); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	_, err := ParsePolicy("p.toml", "siblings = [\"../x\"]\n")
	if err == nil || !strings.Contains(err.Error(), "siblings: only allowed inside a [repo") {
		t.Errorf("global: %v", err)
	}
}

// "../NAME" lands beside the repo in the workspace: fine, unless emu uses NAME there.
func TestSiblingsKeyBesideTheRepo(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/a\"]\nsiblings = [\"../tools\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	var o driver.RunOptions
	p.Apply(&o, "/a", driver.Defaults{})
	if len(o.Siblings) != 1 || o.Siblings[0] != "../tools" {
		t.Errorf("o.Siblings = %v", o.Siblings)
	}
	for _, name := range []string{"repo", ".emu-verify-repo", ".emu-verify-home", ".emu-verify.lock", ".seed", ".context.x1", "emu-verify.bundle", "Repo"} {
		if _, err := ParsePolicy("p.toml", "[repo.\"/a\"]\nsiblings = [\"../"+name+"\"]\n"); err == nil {
			t.Errorf("../%s: no error", name)
		}
	}
}
