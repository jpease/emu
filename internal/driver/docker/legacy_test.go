package docker

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func legacyGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// The report finds a volume whose branch is absent from the host repo, counts the commits the host lacks and the
// uncommitted files, and its container has no network and a read-only mount of the volume.
func TestScanLegacyFindsBranchAbsentFromHost(t *testing.T) {
	host := t.TempDir()
	legacyGit(t, host, "init", "-q", "-b", "main")
	legacyGit(t, host, "commit", "-q", "--allow-empty", "-m", "base")
	base := legacyGit(t, host, "rev-parse", "HEAD")
	const lost = "1111111111111111111111111111111111111111"
	const lost2 = "2222222222222222222222222222222222222222"

	var runs [][]string
	h := legacyHost{
		Volumes: func(context.Context) (map[string]string, error) {
			return map[string]string{"emu-ws-app-1": host, "emu-ws-bare-2": ""}, nil
		},
		Git: func(_ context.Context, args []string) ([]byte, error) {
			runs = append(runs, args)
			if slices.Contains(args, "type=volume,source=emu-ws-bare-2,destination=/work,readonly") {
				return []byte("dirty 0\nref " + base + " refs/heads/main\ncommit " + base + "\n"), nil
			}
			return []byte("dirty 4\nref " + base + " refs/heads/main\nref " + lost + " refs/heads/feature/x\nref " + lost2 +
				" refs/remotes/origin/y\ncommit " + base + "\ncommit " + lost + "\ncommit " + lost2 + "\nend\n"), nil
		},
		Lacks: hostLacks,
	}
	got := map[string]LegacyVolume{}
	if err := scanLegacy(context.Background(), h, "emu:test", func(v LegacyVolume) { got[v.Volume] = v }); err != nil {
		t.Fatal(err)
	}
	v := got["emu-ws-app-1"]
	if v.Repo != host || v.Missing != 2 || !slices.Equal(v.Branches, []string{"feature/x"}) || v.Uncommitted != 4 || v.Problem != "" {
		t.Errorf("app volume: %+v", v)
	}
	if b := got["emu-ws-bare-2"]; b.Problem == "" {
		t.Errorf("a volume with no repo label is compared with nothing: %+v", b)
	}
	if len(runs) != 2 {
		t.Fatalf("%d containers, want 2", len(runs))
	}
	for _, args := range runs {
		j := strings.Join(args, " ")
		if !strings.Contains(j, "--network none") || !strings.Contains(j, ",destination=/work,readonly") || strings.Contains(j, " -v ") {
			t.Errorf("container is not offline with a read-only mount: %s", j)
		}
		if !strings.Contains(j, " -w /work/repo ") {
			t.Errorf("container does not start in the old route's clone: %s", j)
		}
	}
}

// A git command that fails in the container is a Problem, never a clean volume: a failed `git status` or `git rev-list`
// used to print nothing and read as 0 uncommitted files and 0 commits.
func TestScanLegacyGitFailureIsAProblem(t *testing.T) {
	host := t.TempDir()
	legacyGit(t, host, "init", "-q", "-b", "main")
	for name, out := range map[string]string{
		"status":   "fail git status\n",
		"rev-list": "dirty 0\nfail git rev-list\n",
		"cut off":  "dirty 0\nref " + strings.Repeat("a", 40) + " refs/heads/main\n", // no "end": the script died
	} {
		h := legacyHost{
			Volumes: func(context.Context) (map[string]string, error) { return map[string]string{"emu-ws-app-1": host}, nil },
			Git:     func(context.Context, []string) ([]byte, error) { return []byte(out), nil },
			Lacks:   hostLacks,
		}
		var got LegacyVolume
		if err := scanLegacy(context.Background(), h, "emu:test", func(v LegacyVolume) { got = v }); err != nil {
			t.Fatal(err)
		}
		if got.Problem == "" {
			t.Errorf("%s: read as clean: %+v", name, got)
		}
	}
}

// The script itself: on a clone whose objects are damaged it prints a fail line, and on a good one it ends with "end".
func TestLegacyScriptReportsGitFailure(t *testing.T) {
	run := func(dir string) string {
		cmd := exec.Command("sh", "-c", legacyScript)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("script: %v", err)
		}
		return string(out)
	}
	repo := t.TempDir()
	legacyGit(t, repo, "init", "-q", "-b", "main")
	legacyGit(t, repo, "commit", "-q", "--allow-empty", "-m", "base")
	if out := run(repo); !strings.Contains(out, "dirty 0\n") || !strings.Contains(out, "commit ") || !strings.HasSuffix(out, "end\n") {
		t.Errorf("good clone: %q", out)
	}
	// Corrupt the branch's commit object: rev-list fails, and so must the report.
	head := legacyGit(t, repo, "rev-parse", "HEAD")
	obj := repo + "/.git/objects/" + head[:2] + "/" + head[2:]
	if err := os.Chmod(obj, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(obj, []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := run(repo); !strings.Contains(out, "fail git ") || strings.Contains(out, "\nend\n") {
		t.Errorf("damaged clone: %q", out)
	}
}
