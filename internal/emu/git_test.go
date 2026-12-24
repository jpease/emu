package emu

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/wsscript"
)

// runExport runs exportScript against a scratch repo instead of the container's /work/repo, with the given
// build-output patterns and no haves, and returns the bundle path.
func runExport(t *testing.T, repo string, patterns ...string) (string, error) {
	t.Helper()
	return exportWith(t, repo, nil, patterns...)
}

// exportWith is runExport with haves on the script's stdin, as emu import gives them.
func exportWith(t *testing.T, repo string, haves []string, patterns ...string) (string, error) {
	t.Helper()
	bundle, stderr, err := exportOutput(t, repo, haves, patterns...)
	if err != nil {
		t.Logf("export stderr: %s", stderr)
	}
	return bundle, err
}

// exportOutput is exportWith that also returns what the script printed on stderr.
func exportOutput(t *testing.T, repo string, haves []string, patterns ...string) (bundle, diagnostics string, err error) {
	t.Helper()
	tmp := t.TempDir()
	bundle = filepath.Join(tmp, "export.bundle")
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
	return bundle, stderr.String(), err
}

// A repository of its own in the workspace is left out of the export and named; a gitlink the session committed stays.
func TestExportLeavesOutNestedRepos(t *testing.T) {
	t.Parallel()
	_, agent := agentClone(t)
	nestedRepo(t, filepath.Join(agent, "link"), true)
	gitT(t, agent, "add", "link")
	gitT(t, agent, "commit", "-qm", "link")
	writeFile(t, agent, "work.txt")
	nestedRepo(t, filepath.Join(agent, "scratch"), false)

	_, stderr, err := exportOutput(t, agent, nil)
	if err != nil {
		t.Fatalf("export: %v\n%s", err, stderr)
	}
	files := strings.Split(gitT(t, agent, "ls-tree", "-r", "--name-only", "emu-wip-export"), "\n")
	if want := []string{"f.txt", "link", "work.txt"}; !slices.Equal(files, want) {
		t.Errorf("exported %q, want %q", files, want)
	}
	for _, name := range []string{"scratch", "link"} {
		if !strings.Contains(stderr, "/"+name+" is a git repository of its own; its files and history are not exported") {
			t.Errorf("stderr does not name %s:\n%s", name, stderr)
		}
	}
}

// An export stopped before it removed its temporary branch leaves it behind; the next one overwrites it. With HEAD on
// a branch, a branch of that name is the session's and stays.
func TestExportAfterAnInterruptedOne(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, ref string
		setup     func(t *testing.T, agent string)
		kept      bool
	}{
		{"detached HEAD", "refs/heads/emu-detached-head", func(t *testing.T, agent string) {
			gitT(t, agent, "checkout", "-q", "--detach")
			gitT(t, agent, "update-ref", "refs/heads/emu-detached-head", "HEAD")
			gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "det")
		}, false},
		{"mid-rebase", "refs/heads/emu-rebasing-head", func(t *testing.T, agent string) {
			for _, branch := range []string{"side", "main"} {
				gitT(t, agent, "checkout", "-q", "-B", branch, "origin/main")
				if err := os.WriteFile(filepath.Join(agent, "f.txt"), []byte(branch+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				gitT(t, agent, "commit", "-qam", branch)
			}
			gitT(t, agent, "checkout", "-q", "side")
			if out, err := exec.Command("git", "-C", agent, "rebase", "main").CombinedOutput(); err == nil {
				t.Fatalf("rebase did not stop: %s", out)
			}
			gitT(t, agent, "update-ref", "refs/heads/emu-rebasing-head", "HEAD~1")
		}, false},
		{"HEAD on a branch", "refs/heads/emu-detached-head", func(t *testing.T, agent string) {
			gitT(t, agent, "branch", "emu-detached-head")
			gitT(t, agent, "commit", "-q", "--allow-empty", "-m", "on main")
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, agent := agentClone(t)
			tc.setup(t, agent)
			want := gitT(t, agent, "rev-parse", "HEAD")
			if tc.kept {
				want = gitT(t, agent, "rev-parse", tc.ref)
			}
			bundle, err := runExport(t, agent)
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			if heads := gitT(t, agent, "bundle", "list-heads", bundle); !strings.Contains(heads, want+" "+tc.ref) {
				t.Errorf("bundle heads lack %s at %s:\n%s", tc.ref, want, heads)
			}
			if got := gitT(t, agent, "for-each-ref", tc.ref); (got != "") != tc.kept {
				t.Errorf("%s in the clone after export = %q, want kept=%v", tc.ref, got, tc.kept)
			}
		})
	}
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

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, dir, name string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
