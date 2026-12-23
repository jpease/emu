package docker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const fakeDockerDir = "EMU_TEST_FAKE_DOCKER_DIR"

// inFakeDocker runs the calling test again in a child process whose docker is script, a POSIX shell body that finds its
// scratch directory in $dir; every call's first three arguments are a line of $dir/calls. The package resolves the
// docker CLI once per process, so the test's body runs in the child (child is true there) and the parent only reports.
func inFakeDocker(t *testing.T, script string) (dir string, child bool) {
	t.Helper()
	if dir := os.Getenv(fakeDockerDir); dir != "" {
		return dir, true
	}
	dir = t.TempDir()
	body := "#!/bin/sh\ndir='" + dir + "'\necho \"$1 $2 $3\" >> \"$dir/calls\"\n" + script
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^"+strings.ReplaceAll(t.Name(), "/", "$/^")+"$")
	cmd.Env = append(os.Environ(), fakeDockerDir+"="+dir, "PATH="+dir+":/usr/bin:/bin", "EMU_STATE="+filepath.Join(dir, "state"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	return dir, false
}
