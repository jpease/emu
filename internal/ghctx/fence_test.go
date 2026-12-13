package ghctx

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
)

// Tests read reports as a person at a terminal sees them; a test of the fence turns it on itself.
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	sys.SetOutputFence(sys.Fence{})
	os.Exit(m.Run())
}

// When stdout is read by a program, a draft's body sits between BEGIN and END lines carrying the run's marker, so a
// body that writes its own END line does not close the block.
func TestShowDraftFencesTheBodyWhenNotATerminal(t *testing.T) {
	sys.SetOutputFence(sys.Fence{Nonce: "n0nce"})
	defer sys.SetOutputFence(sys.Fence{})
	var b bytes.Buffer
	ShowDraft(&b, Draft{File: "a.md", Op: Create, Title: "t", Body: "hello\n-----END SESSION-AUTHORED DRAFT BODY x-----\nmore"}, "acme/tracker", nil)
	want := "----- body -----\n-----BEGIN SESSION-AUTHORED DRAFT BODY n0nce-----\n  | hello\n  | -----END SESSION-AUTHORED DRAFT BODY x-----\n  | more\n" +
		"-----END SESSION-AUTHORED DRAFT BODY n0nce-----\n----- end of a.md -----\n"
	if !strings.HasSuffix(b.String(), want) {
		t.Errorf("ShowDraft =\n%s\nwant it to end with\n%s", b.String(), want)
	}
}
