package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
)

// publish is a repo-only key; --publish adds to it, and emu policy show lists each source's ports.
func TestPublishIsARepoKeyTheFlagAddsTo(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\npublish = [3000, 5173]\n")
	if err != nil {
		t.Fatal(err)
	}
	o := driver.RunOptions{Publish: []int{8080, 3000}}
	es := p.Apply(&o, "/r/app", driver.Defaults{})
	if !slices.Equal(o.RepoPublish, []int{3000, 5173}) || !slices.Equal(o.PublishPorts(), []int{3000, 5173, 8080}) {
		t.Errorf("RepoPublish %v, PublishPorts %v", o.RepoPublish, o.PublishPorts())
	}
	for _, want := range []Effective{{"publish", "3000 5173", FromRepo}, {"publish", "8080", FromFlag}} {
		if !slices.Contains(es, want) {
			t.Errorf("Apply lacks %v: %v", want, es)
		}
	}
	var other driver.RunOptions
	for _, e := range p.Apply(&other, "/r/other", driver.Defaults{}) {
		if e.Key == "publish" {
			t.Errorf("another repo got %v", e)
		}
	}
	if len(other.RepoPublish) != 0 {
		t.Errorf("another repo publishes %v", other.RepoPublish)
	}
	flagOnly := driver.RunOptions{Publish: []int{3000}}
	if es := p.Apply(&flagOnly, "/r/other", driver.Defaults{}); !slices.Contains(es, Effective{"publish", "3000", FromFlag}) {
		t.Errorf("--publish alone: %v", es)
	}
}

func TestPublishRejects(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"global", `publish = [3000]`, "publish: only allowed inside a [repo"},
		{"zero", "[repo.\"/r\"]\npublish = [0]", `[repo."/r"]: publish: 0 is not a TCP port`},
		{"too big", "[repo.\"/r\"]\npublish = [65536]", `[repo."/r"]: publish: 65536 is not a TCP port`},
		{"twice", "[repo.\"/r\"]\npublish = [3000, 8080, 3000]", `[repo."/r"]: publish: 3000 is listed twice`},
		{"a string", "[repo.\"/r\"]\npublish = [\"3000\"]", "p.toml"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}
