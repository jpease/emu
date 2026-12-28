package importer

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// An import replaces the refs of its own route: the plain names for the repo's own, and what that route wrote under its
// prefix before it became the repo's own; the prefixed ones alone for another.
func TestSourceHolds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		src  Source
		want string // the names held, of the three below
	}{
		{Source{}, "main"},
		{Source{Route: workspace.KindMacOS}, "main emu-macos/main"},
		{Source{Route: workspace.KindLinuxVM, Other: true}, "emu-linux-vm/main"},
		{Source{Route: workspace.KindMacOS, Other: true}, "emu-macos/main"},
	} {
		var got []string
		for _, b := range []string{"main", "emu-macos/main", "emu-linux-vm/main"} {
			if tc.src.holds(b) {
				got = append(got, b)
			}
		}
		if s := strings.Join(got, " "); s != tc.want {
			t.Errorf("%+v holds %q, want %q", tc.src, s, tc.want)
		}
	}
}

// A session cannot name a branch into another route's refs, on either route and in any case.
func TestImportRefusesABranchNamedLikeARoute(t *testing.T) {
	useScanner(t, &fakeScanner{out: "[]"})
	for _, branch := range []string{"emu-linux-vm/main", "Emu-Linux-VM/main", "emu-container", "emu-macos/x"} {
		for _, src := range []Source{{Route: workspace.KindMacOS}, {Route: workspace.KindLinuxVM, Other: true}} {
			host, agent, bundle, _ := agentBundle(t)
			gitT(t, agent, "branch", branch)
			gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
			err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{Source: src}, Verification{})
			if err == nil || !strings.Contains(err.Error(), "has a name emu keeps") {
				t.Errorf("%s from %+v: %v; want a refusal", branch, src, err)
			}
			if refs := gitT(t, host, "for-each-ref", "refs/agent/"); refs != "" {
				t.Errorf("%s: refs written: %s", branch, refs)
			}
		}
	}
}

// What the two routes' imports share by branch name or commit works for both: the verify results of one survive the
// other's import, a flagged branch is the agent's under the agent's own name, a detached HEAD's notice names the ref,
// and another route's snapshot is a snapshot.
func TestImportFromTwoRoutes(t *testing.T) {
	host, _, bundle, sha := agentWork(t)
	v := verification(t, &fakeVerifier{exit: 2})
	importWith(t, host, bundle, v)

	other := t.TempDir()
	gitT(t, other, "clone", "-q", host, "a")
	agent := other + "/a"
	commitFile(t, agent, "src/linux.go", "package lib\n")
	gitT(t, agent, "branch", DetachedBranch)
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	v.Resume = func(text string) string { return "emu run --force-linux claude -- " + text }
	var err error
	out := captureStdout(t, func() {
		err = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{Source: Source{Route: workspace.KindLinuxVM, Other: true}}, v)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"imported as refs/agent/s/emu-linux-vm/" + DetachedBranch, "failed on your branch " + DetachedBranch + ": "} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "agent/s/main ") || strings.Contains(out, "removed ") {
		t.Errorf("the report lists or removes the other route's branch:\n%s", out)
	}
	stored, err := loadVerifyResults(v.Store)
	linux := gitT(t, host, "rev-parse", "refs/agent/s/emu-linux-vm/main")
	if err != nil || !stored[sha].Ran || !stored[linux].Ran || len(stored) != 2 {
		t.Errorf("stored results %v, %v; want both routes' tips", stored, err)
	}
	for branch, want := range map[string]bool{"emu-linux-vm/emu-wip-export": true, "emu-macos/emu-stash/0": true, "emu-linux-vm/main": false} {
		if IsSnapshot(branch) != want {
			t.Errorf("IsSnapshot(%q) = %v", branch, !want)
		}
	}
}
