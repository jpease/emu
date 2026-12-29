//go:build integration

package docker

import (
	"os/exec"
	"testing"
	"time"

	"github.com/jpease/emu/internal/testinstance"
)

// claude starts at a terminal in a new workspace with a held subscription token, asks about the folder, and takes a
// prompt, whose request reaches the upstream with the key. Its welcome screens would end it here, as they ask
// api.anthropic.com for an answer and the session does not reach that host. It starts again in the same HOME and a new
// clone, where the folder's answer is kept.
func TestKeyProxyClaudeStartsAtATerminal(t *testing.T) {
	needContainerRoute(t)
	testinstance.WritesDisk(t)
	key := keyTestKey(t, "sk-ant-oat01-")
	up := startKeyUpstream(t, 0)
	repo := newRepo(t, "go.mod")
	start := func(flags ...string) (*terminal, *keySession) {
		t.Helper()
		tm := openTerminal(t)
		// home_seed is set, so that emu does not offer files of this host's HOME at the terminal.
		return tm, startKeySessionAt(t, tm, up, repo, "CLAUDE_CODE_OAUTH_TOKEN="+key, "home_seed = []\n", "claude",
			append(flags, "--timeout", "4m", "claude")...)
	}
	prompts := func() (n int) {
		for _, r := range up.records(t) {
			if r.Prompt && r.path() == "/v1/messages" && r.Headers["authorization"] == "Bearer "+key {
				n++
			}
		}
		return n
	}
	ask := func(tm *terminal, s *keySession, from int) {
		t.Helper()
		before := prompts()
		claudePrompt(tm, from, s.done)
		for began := time.Now(); prompts() == before; time.Sleep(500 * time.Millisecond) {
			if time.Since(began) > time.Minute {
				t.Fatalf("the prompt never reached the upstream:\n%q", tm.text())
			}
		}
	}

	tm, s := start()
	ask(tm, s, trustFolder(tm, s.done))
	s.detachUpstream()
	_ = exec.Command("docker", "rm", "-f", s.name).Run()
	select {
	case <-s.done:
	case <-time.After(time.Minute):
		t.Fatalf("emu run did not exit after its container was removed:\n%q", tm.text())
	}

	tm, s = start("--fresh", "--force")
	ask(tm, s, 0)
}

// trustFolder answers claude's question about the folder with yes, its second choice, and returns the length of the
// output then.
func trustFolder(tm *terminal, done <-chan struct{}) int {
	tm.t.Helper()
	n := tm.await("trust?", 0, done)
	time.Sleep(time.Second) // the question is drawn before it takes keys
	tm.press("\x1b[B")
	n = tm.await("trust", n, done) // the choice is drawn again once it is the marked one
	tm.press("\r")
	return n
}

// claudePrompt waits for claude's input line past from and sends keyTestPrompt.
func claudePrompt(tm *terminal, from int, done <-chan struct{}) {
	tm.t.Helper()
	n := tm.await("shift+tab", from, done)
	tm.press(keyTestPrompt)
	tm.await(keyTestPrompt, n, done) // Enter in the same read as text would be a line break in a paste
	tm.press("\r")
}
