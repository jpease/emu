package driver

import (
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// The cap an oom end names is the one recorded with the first reason; a later reason never replaces it, and a
// session another reason ended has no cap.
func TestSessionNotesCarryTheCapOfAnOOMEnd(t *testing.T) {
	n := &SessionNotes{}
	n.EndOOM(MemCap{Size: sys.Mem(6 * sys.GiB), Default: true})
	n.End(EndDeadline)
	if c := n.OOMCap(); n.Reason() != EndOOM || c == nil || c.Size != sys.Mem(6*sys.GiB) || !c.Default {
		t.Errorf("reason %q, cap %+v; want oom with the default 6g", n.Reason(), c)
	}
	m := &SessionNotes{}
	m.End(EndIdle)
	m.EndOOM(MemCap{Size: sys.Mem(sys.GiB)})
	if m.Reason() != EndIdle || m.OOMCap() != nil {
		t.Errorf("reason %q, cap %+v; want idle-timeout with no cap", m.Reason(), m.OOMCap())
	}
}
