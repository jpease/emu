// Package testgit keeps a package's git-backed tests off the machine's own git configuration.
package testgit

import (
	"fmt"
	"os"
	"testing"
)

// Main runs m with git cut off from the global and system config and given a fixed identity, then exits with the
// result. A package whose tests run git calls it from TestMain:
//
//	func TestMain(m *testing.M) { testgit.Main(m) }
//
// Without it, `git commit` in a test reads the owner's ~/.gitconfig: a commit.gpgsign=true there makes every test commit
// run gpg, which fails when the agent is locked or the machine is short of memory, and a hook or alias there changes
// what the test sees. The identity is in the environment, which outranks user.name and user.email in any config a test
// sets with -c, so a commit's author is "test" whatever the test passes.
func Main(m *testing.M) {
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "test",
		"GIT_AUTHOR_EMAIL":    "test@localhost",
		"GIT_COMMITTER_NAME":  "test",
		"GIT_COMMITTER_EMAIL": "test@localhost",
	} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "testgit:", err)
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}
