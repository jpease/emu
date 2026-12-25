// Package testgit keeps a package's git-backed tests off the machine's own git configuration.
package testgit

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// Main runs m with git cut off from the global and system config and the config in the environment, and given a
// fixed identity, then exits with the result. A package whose tests run git calls it from TestMain:
//
//	func TestMain(m *testing.M) { testgit.Main(m) }
//
// Without it, `git commit` in a test reads the owner's ~/.gitconfig: a commit.gpgsign=true there makes every test commit
// run gpg, which fails when the agent is locked or the machine is short of memory, and a hook or alias there changes
// what the test sees. The identity is in the environment, which outranks user.name and user.email in any config a test
// sets with -c, so a commit's author is "test" whatever the test passes.
func Main(m *testing.M) {
	if err := isolate(); err != nil {
		fmt.Fprintln(os.Stderr, "testgit: error:", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// isolate sets the environment Main runs the tests in. It drops the config git reads from the environment
// (GIT_CONFIG_COUNT with GIT_CONFIG_KEY_n/GIT_CONFIG_VALUE_n, and GIT_CONFIG_PARAMETERS, which a git hook's child
// inherits from git -c): an emu session sets them for its registry filter and commit hooks, and a test's repository
// would otherwise clean its uv.lock through that filter, run the session's hooks, and show the filter in the git
// config the code under test lists (#49).
func isolate() error {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "GIT_CONFIG_COUNT" || k == "GIT_CONFIG_PARAMETERS" ||
			strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_") {
			if err := os.Unsetenv(k); err != nil {
				return err
			}
		}
	}
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "test",
		"GIT_AUTHOR_EMAIL":    "test@localhost",
		"GIT_COMMITTER_NAME":  "test",
		"GIT_COMMITTER_EMAIL": "test@localhost",
	} {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}
