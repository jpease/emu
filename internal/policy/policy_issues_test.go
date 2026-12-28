package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
)

// issues_repo names the tracker --issue, --pr, --issues and emu outbox use; it comes only from the host's policy
// file, per repo, never globally.
func TestIssuesRepoIsARepoKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\nissues_repo = \"acme/app-issues\"\n")
	if err != nil {
		t.Fatal(err)
	}
	want := ghctx.Repo{Owner: "acme", Name: "app-issues"}
	if got := p.Repo("/r/app").IssuesRepo; got != want {
		t.Errorf("Repo().IssuesRepo = %v, want %v", got, want)
	}
	var o driver.RunOptions
	es := p.Apply(&o, "/r/app", driver.Defaults{})
	if o.IssuesRepo != want || !slices.Contains(es, Effective{"issues_repo", "acme/app-issues", FromRepo}) {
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
		{"no owner", "[repo.\"/r\"]\nissues_repo = \"app\"", `[repo."/r"]: issues_repo:`},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}

// raw_terminal is a per-repo opt-in: it reaches that repo's sessions alone, and policy show lists it when true.
func TestRawTerminalKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\nraw_terminal = true\n[repo.\"/r/off\"]\nraw_terminal = false\n")
	if err != nil {
		t.Fatal(err)
	}
	for root, want := range map[string]bool{"/r/app": true, "/r/off": false, "/r/other": false} {
		var o driver.RunOptions
		es := p.Apply(&o, root, driver.Defaults{})
		if o.RawTerminal != want || slices.Contains(es, Effective{"raw_terminal", "true", FromRepo}) != want {
			t.Errorf("%s: raw terminal %v, want %v; %v", root, o.RawTerminal, want, es)
		}
	}
	if _, err := ParsePolicy("p.toml", "raw_terminal = true"); err == nil || !strings.Contains(err.Error(), "raw_terminal: only allowed inside a [repo") {
		t.Errorf("global: err %v", err)
	}
}

// host_git_identity is a per-repo opt-in: it reaches that repo's sessions alone, policy show lists it when true, and a
// global one or a value that is no boolean is refused.
func TestHostGitIdentityKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\nhost_git_identity = true\n[repo.\"/r/off\"]\nhost_git_identity = false\n")
	if err != nil {
		t.Fatal(err)
	}
	for root, want := range map[string]bool{"/r/app": true, "/r/off": false, "/r/other": false} {
		var o driver.RunOptions
		es := p.Apply(&o, root, driver.Defaults{})
		if o.HostGitIdentity != want || slices.Contains(es, Effective{"host_git_identity", "true", FromRepo}) != want {
			t.Errorf("%s: host identity %v, want %v; %v", root, o.HostGitIdentity, want, es)
		}
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global", "host_git_identity = true", "host_git_identity: only allowed inside a [repo"},
		{"not a boolean", "[repo.\"/r\"]\nhost_git_identity = \"yes\"", "host_git_identity"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}

// seed_uncommitted is a per-repo opt-in for the checked-out branch: a run with --branch seeds commits only.
func TestSeedUncommittedKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\nseed_uncommitted = true\n[repo.\"/r/off\"]\nseed_uncommitted = false\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		root string
		o    driver.RunOptions
		want policySource // "" when only commits are seeded
	}{
		{"/r/app", driver.RunOptions{}, FromRepo},
		{"/r/app", driver.RunOptions{Uncommitted: true, Given: map[string]bool{"--uncommitted": true}}, FromFlag},
		{"/r/app", driver.RunOptions{Branch: &repo.BranchName{Name: "x"}}, ""},
		{"/r/off", driver.RunOptions{}, ""},
		{"/r/off", driver.RunOptions{Uncommitted: true, Given: map[string]bool{"--uncommitted": true}}, FromFlag},
		{"/r/other", driver.RunOptions{}, ""},
	} {
		es := p.Apply(&tc.o, tc.root, driver.Defaults{})
		shown := slices.Contains(es, Effective{"seed_uncommitted", "true", tc.want})
		if tc.o.Uncommitted != (tc.want != "") || shown != (tc.want != "") {
			t.Errorf("%s %+v: uncommitted %v, shown %v; want it from %q", tc.root, tc.o.Branch, tc.o.Uncommitted, shown, tc.want)
		}
	}
	if _, err := ParsePolicy("p.toml", "seed_uncommitted = true"); err == nil || !strings.Contains(err.Error(), "seed_uncommitted: only allowed inside a [repo") {
		t.Errorf("global: err %v", err)
	}
}

// seed_depth is a repo's own number of commits, at least one.
func TestSeedDepthKey(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r/app\"]\nseed_depth = 50\n")
	if err != nil {
		t.Fatal(err)
	}
	for root, want := range map[string]int{"/r/app": 50, "/r/other": 0} {
		var o driver.RunOptions
		es := p.Apply(&o, root, driver.Defaults{})
		if o.SeedDepth != want || p.Repo(root).SeedDepth != want || slices.Contains(es, Effective{"seed_depth", "50", FromRepo}) != (want > 0) {
			t.Errorf("%s: depth %d and %d, want %d; %v", root, o.SeedDepth, p.Repo(root).SeedDepth, want, es)
		}
	}
	for text, want := range map[string]string{
		"seed_depth = 5":                      "seed_depth: only allowed inside a [repo",
		"[repo.\"/r\"]\nseed_depth = 0":       "seed_depth: must be 1 or more",
		"[repo.\"/r\"]\nseed_depth = \"all\"": "seed_depth",
	} {
		if _, err := ParsePolicy("p.toml", text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err %v, want it to contain %q", text, err, want)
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
