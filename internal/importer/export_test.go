package importer

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/wsscript"
)

func TestParseHeadState(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name  string
		heads []head
		want  headState
	}{
		{"branches only", []head{{branch: "main", sha: sha}, {branch: "feat", sha: sha}}, headState{onBranch, ""}},
		{"no heads", nil, headState{onBranch, ""}},
		{"detached", []head{{branch: "main", sha: sha}, {branch: DetachedBranch, sha: sha}}, headState{detached, sha}},
		{"rebasing", []head{{branch: "main", sha: sha}, {branch: rebasingBranch, sha: sha}}, headState{rebasing, sha}},
		{"rebasing wins over detached", []head{{branch: DetachedBranch, sha: "d"}, {branch: rebasingBranch, sha: sha}}, headState{rebasing, sha}},
	} {
		if got := parseHeadState(tc.heads); got != tc.want {
			t.Errorf("%s: parseHeadState = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestHeadStateNotice(t *testing.T) {
	t.Parallel()
	const ns = "refs/agent/s"
	for _, tc := range []struct {
		state headState
		want  string
	}{
		{headState{onBranch, ""}, ""},
		{headState{detached, "x"}, "refs/agent/s/emu-detached-head"},
		{headState{rebasing, "x"}, "refs/agent/s/emu-rebasing-head"},
	} {
		got := tc.state.notice(ns)
		if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("notice(%+v) = %q, want it to mention %q", tc.state, got, tc.want)
		}
	}
}

// runExport runs exportScript against a scratch repo instead of the container's /work/repo, with the given
// build-output patterns and no haves, and returns the bundle path.
func runExport(t *testing.T, repo string, patterns ...string) (string, error) {
	t.Helper()
	return exportWith(t, repo, nil, patterns...)
}

// exportWith is runExport with haves on the script's stdin, as emu import gives them.
func exportWith(t *testing.T, repo string, haves []string, patterns ...string) (string, error) {
	t.Helper()
	tmp := t.TempDir()
	bundle := filepath.Join(tmp, "export.bundle")
	script := strings.NewReplacer("/work/repo", repo, "/tmp/emu-index", filepath.Join(tmp, "index")).Replace(wsscript.ExportScript)
	f, err := os.Create(bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var stderr bytes.Buffer
	cmd := exec.Command("bash", append([]string{"-c", script, "emu"}, patterns...)...)
	cmd.Stdout, cmd.Stderr = f, &stderr // the script prints the bundle on stdout
	if haves != nil {
		cmd.Stdin = strings.NewReader(strings.Join(haves, "\n") + "\n")
	}
	err = cmd.Run()
	if err != nil {
		t.Logf("export stderr: %s", stderr.String())
	}
	return bundle, err
}

// agentClone makes a host repo with one commit and a clone of it standing in for the agent's workspace.
func agentClone(t *testing.T) (host, agent string) {
	t.Helper()
	host, agent = t.TempDir(), filepath.Join(t.TempDir(), "agent")
	gitT(t, host, "init", "-q", "-b", "main")
	writeFile(t, host, "f.txt")
	gitT(t, host, "add", "-A")
	gitT(t, host, "commit", "-qm", "base")
	gitT(t, host, "clone", "-q", host, agent)
	return host, agent
}

func exportedHeads(t *testing.T, repo, bundle string) []head {
	t.Helper()
	hs, err := parseHeads(gitT(t, repo, "bundle", "list-heads", bundle))
	if err != nil {
		t.Fatal(err)
	}
	return hs
}

func TestExportDetachedHead(t *testing.T) {
	host, agent := agentClone(t)
	gitT(t, agent, "checkout", "-q", "--detach")
	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "detached work")
	tip := gitT(t, agent, "rev-parse", "HEAD")

	bundle, err := runExport(t, agent)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if got := parseHeadState(exportedHeads(t, agent, bundle)); got != (headState{detached, tip}) {
		t.Errorf("state = %+v, want detached at %s", got, tip)
	}
	if got := gitT(t, agent, "for-each-ref", "--format=%(refname)", "refs/heads/emu-*"); got != "" {
		t.Errorf("transient branch left behind: %q", got)
	}
	if err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if got := gitT(t, host, "rev-parse", "refs/agent/s/"+DetachedBranch); got != tip {
		t.Errorf("imported %s = %s, want %s", DetachedBranch, got, tip)
	}
}

func TestExportMidRebase(t *testing.T) {
	host, agent := agentClone(t)
	commitFile := func(name, content, msg string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(agent, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		gitT(t, agent, "add", "-A")
		gitT(t, agent, "commit", "-qm", msg)
	}
	gitT(t, agent, "checkout", "-q", "-b", "feat")
	commitFile("g.txt", "g\n", "g")
	commitFile("f.txt", "feat\n", "conflicts")
	gitT(t, agent, "checkout", "-q", "main")
	commitFile("f.txt", "main\n", "main edits f")
	gitT(t, agent, "checkout", "-q", "feat")
	// The rebase replays "g" cleanly, then stops on "conflicts": HEAD is the rewritten "g", which is on no branch.
	if out, err := exec.Command("git", "-C", agent, "rebase", "main").CombinedOutput(); err == nil {
		t.Fatalf("rebase unexpectedly succeeded: %s", out)
	}
	tip := gitT(t, agent, "rev-parse", "HEAD")

	bundle, err := runExport(t, agent)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if got := parseHeadState(exportedHeads(t, agent, bundle)); got != (headState{rebasing, tip}) {
		t.Errorf("state = %+v, want rebasing at %s", got, tip)
	}
	if err := ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{}, Verification{}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if got := gitT(t, host, "rev-parse", "refs/agent/s/"+rebasingBranch); got != tip {
		t.Errorf("imported %s = %s, want %s", rebasingBranch, got, tip)
	}
}

func TestExportOnBranchAddsNothing(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "work")
	bundle, err := runExport(t, agent)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if got := parseHeadState(exportedHeads(t, agent, bundle)); got.kind != onBranch {
		t.Errorf("state = %+v, want on a branch", got)
	}
}

// Work that only a branch of the agent's under the transient name holds is exported beside HEAD, and stays in the clone.
func TestExportKeepsBranchWithTransientName(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	gitT(t, agent, "checkout", "-q", "-b", DetachedBranch)
	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "the agent's branch")
	kept := gitT(t, agent, "rev-parse", "HEAD")
	gitT(t, agent, "checkout", "-q", "--detach", "HEAD~1")
	gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "detached work")
	bundle, err := runExport(t, agent)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	heads := exportedHeads(t, agent, bundle)
	if got := parseHeadState(heads); got != (headState{detached, gitT(t, agent, "rev-parse", "HEAD")}) {
		t.Errorf("state = %+v, want detached at HEAD", got)
	}
	earlier := "emu-earlier-head/" + kept
	if !slices.ContainsFunc(heads, func(h head) bool { return h.branch == earlier && h.sha == kept }) || gitT(t, agent, "rev-parse", earlier) != kept {
		t.Errorf("the agent's branch is not kept: %+v", heads)
	}
}
