package emu

import (
	"fmt"
	"strings"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/sys"
)

// showHandoff prints, at the end of a session run at a terminal, the note its agent left for the owner
// (docs/design/host-tasks.md section 5.3): the one file ~/emu-handoff.md, read by read (the backend's helper). It
// prints nothing when stdout is not a terminal (a program reading it gets the note from emu task result, fenced and
// marked) or when the agent wrote none, and says so when the note could not be read. The text is the session's: it
// is cut at the limit, sanitized, labelled as the agent's, and only shown.
func showHandoff(con sys.Console, read func() ([]byte, error)) {
	if !con.OutTTY {
		return
	}
	raw, err := read()
	if err != nil {
		sys.Say(con.Out, sys.NoteLine, "cannot read the agent's handoff note: %s", sys.SanitizeLine(err.Error()))
		return
	}
	n, ok := ghctx.ParseNote(raw)
	if !ok {
		return
	}
	sys.Section(con.Out, "the agent's handoff note (its words, not emu's; ~/%s):\n", ghctx.HandoffName)
	_, _ = fmt.Fprintf(con.Out, "%s\n\n", strings.TrimRight(n.Show(sys.Fence{}), "\n"))
}
