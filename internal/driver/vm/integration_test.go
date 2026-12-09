//go:build integration

package vm

import (
	"os"
	"os/exec"
	"testing"
)

// The vm-pf grant must stay exactly the four command lines: an argument wildcard or a bare path would let any
// process running as the owner pass vm-pf arguments as root. Runs only where `emu vm install` has been run.
func TestSudoGrantsOnlyTheVMPFCommands(t *testing.T) {
	if _, err := os.Stat(helperPath); err != nil {
		t.Skipf("%s not installed (emu vm install): %v", helperPath, err)
	}
	out, err := exec.Command("sudo", "-n", "-l").CombinedOutput()
	if err != nil {
		t.Fatalf("sudo -n -l: %v\n%s", err, out)
	}
	if problems := grantProblems(parseSudoList(string(out))); len(problems) > 0 {
		t.Errorf("vm-pf grant: %q\n%s", problems, out)
	}
}
