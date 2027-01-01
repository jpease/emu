package importer

import (
	"errors"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// When stdout is read by a program, emu review --branch puts the commit list and the diff, the session's text,
// between BEGIN and END lines carrying the run's marker; the report's own lines stay outside.
func TestReviewTextFencesSessionTextWhenNotATerminal(t *testing.T) {
	// Serial: sys.SetOutputFence is the whole process's.
	useScanner(t, &fakeScanner{missing: true})
	host, _ := importedBranch(t)
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil || len(heads) != 1 {
		t.Fatalf("importedHeads = %+v, %v", heads, err)
	}
	defer sys.SetOutputFence(sys.OutputFence())
	sys.SetOutputFence(sys.Fence{Nonce: "n0nce"})
	text, err := reviewText(host, heads[0], Acceptance{})
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range []string{"COMMITS", "DIFF"} {
		begin := "-----BEGIN SESSION-AUTHORED " + block + " n0nce-----\n"
		end := "-----END SESSION-AUTHORED " + block + " n0nce-----\n"
		i, j := strings.Index(text, begin), strings.Index(text, end)
		if i < 0 || j < i {
			t.Errorf("%s is not fenced:\n%s", block, text)
		}
	}
	commits := text[strings.Index(text, "BEGIN SESSION-AUTHORED COMMITS"):strings.Index(text, "END SESSION-AUTHORED COMMITS")]
	if !strings.Contains(commits, "agent work") {
		t.Errorf("the commit subject is outside the fence:\n%s", text)
	}
	if h := strings.Index(text, "== feat:"); h < 0 || h > strings.Index(text, "-----BEGIN") {
		t.Errorf("the report header is inside the fence:\n%s", text)
	}

	sys.SetOutputFence(sys.Fence{})
	plain, err := reviewText(host, heads[0], Acceptance{})
	if err != nil || strings.Contains(plain, "SESSION-AUTHORED") {
		t.Errorf("at a terminal nothing is fenced: %v\n%s", err, plain)
	}
}

// A blocked import's try line is the review of the blocked branch, never a flag that overrides the block.
func TestBlockedRefusalNamesTheReview(t *testing.T) {
	t.Parallel()
	for _, cause := range []blockCause{{risky: true}, {secret: true, listable: true}, {risky: true, secret: true}} {
		err := blockedRefusal("/r", []head{{branch: "f", sha: "abc"}, {branch: "g", sha: "def"}}, cause, "")
		var r sys.Refusal
		if !errors.As(err, &r) || r.Try != "git -C /r log -p --root --diff-merges=separate --ignore-submodules=none --text --no-ext-diff --no-textconv HEAD..abc" {
			t.Errorf("%+v: refusal = %#v", cause, err)
		}
	}
}
