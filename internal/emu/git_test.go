package emu

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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
