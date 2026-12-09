package repo

import (
	"os/exec"
	"strings"
	"testing"
)

func gitT(t *testing.T, dir string, args ...string) string { //nolint:unparam // importer's helper, copied; repo's tests run git only for effect
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
