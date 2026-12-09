package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
)

// issues_repo names the tracker --issue, --pr, --issues and emu outbox use; it comes only from the host's policy
// file, per repo, never globally.
func TestIssuesRepoIsARepoKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\nissues_repo = \"jpease/gpy-issues\"\n")
	if err != nil {
		t.Fatal(err)
	}
	want := ghctx.Repo{Owner: "jpease", Name: "gpy-issues"}
	if got := p.Repo("/r/app").IssuesRepo; got != want {
		t.Errorf("Repo().IssuesRepo = %v, want %v", got, want)
	}
	var o driver.RunOptions
	es := p.Apply(&o, "/r/app", driver.Defaults{})
	if o.IssuesRepo != want || !slices.Contains(es, Effective{"issues_repo", "jpease/gpy-issues", FromRepo}) {
		t.Errorf("Apply: %v %v", o.IssuesRepo, es)
	}
	var other driver.RunOptions
	for _, e := range p.Apply(&other, "/r/other", driver.Defaults{}) {
		if e.Key == "issues_repo" {
			t.Errorf("another repo got %v", e)
		}
	}
	if !other.IssuesRepo.IsZero() || !p.Repo("/r/other").IssuesRepo.IsZero() {
		t.Errorf("another repo got an issues_repo")
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global", `issues_repo = "a/b"`, "issues_repo: only allowed inside a [repo"},
		{"url", "[repo.\"/r\"]\nissues_repo = \"https://github.com/a/b\"", `[repo."/r"]: issues_repo:`},
		{"no owner", "[repo.\"/r\"]\nissues_repo = \"gpy\"", `[repo."/r"]: issues_repo:`},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}

// allow_public_tracker is a per-repo opt-in and gh_host a global pin; each is refused at the other level and when
// malformed (#211).
func TestPublicTrackerAndGHHostKeys(t *testing.T) {
	p, err := ParsePolicy("p.toml", "gh_host = \"GHE.example.com\"\n[repo.\"/r/app\"]\nallow_public_tracker = true\n")
	if err != nil {
		t.Fatal(err)
	}
	if p.GHHost != "ghe.example.com" || !p.Repo("/r/app").PublicTracker || p.Repo("/r/other").PublicTracker {
		t.Errorf("host %q, app %v, other %v", p.GHHost, p.Repo("/r/app").PublicTracker, p.Repo("/r/other").PublicTracker)
	}
	var o driver.RunOptions
	es := p.Apply(&o, "/r/app", driver.Defaults{})
	if !o.AllowPublicTracker || o.GHHost != "ghe.example.com" ||
		!slices.Contains(es, Effective{"allow_public_tracker", "true", FromRepo}) || !slices.Contains(es, Effective{"gh_host", "ghe.example.com", FromGlobal}) {
		t.Errorf("Apply: %+v %v", o, es)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global allow", "allow_public_tracker = true", "allow_public_tracker: only allowed inside a [repo"},
		{"repo host", "[repo.\"/r\"]\ngh_host = \"a.com\"", "unknown key"},
		{"bad host", "gh_host = \"https://a.com\"", "gh_host:"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}
