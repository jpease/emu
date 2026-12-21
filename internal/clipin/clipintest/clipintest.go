// Package clipintest writes agent CLI overrides (clipin) for tests of the packages that build from them.
package clipintest

import (
	"encoding/json"
	"testing"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/tool"
)

// Files is the embedded image/clis with t at v: package.json edited, and the embedded lock with its root's pin
// edited to agree (not a lock npm would write, which no test needs).
func Files(tb testing.TB, t tool.Tool, v string) (emb, f clipin.Files) {
	tb.Helper()
	emb, err := clipin.Embedded()
	if err != nil {
		tb.Fatal(err)
	}
	pkg, _ := clipin.Package(t)
	f.Package, err = clipin.SetVersion(emb.Package, pkg, v)
	if err != nil {
		tb.Fatal(err)
	}
	var l map[string]any
	if err := json.Unmarshal(emb.Lock, &l); err != nil {
		tb.Fatal(err)
	}
	l["packages"].(map[string]any)[""].(map[string]any)["dependencies"].(map[string]any)[pkg] = v
	if f.Lock, err = json.MarshalIndent(l, "", "  "); err != nil {
		tb.Fatal(err)
	}
	return emb, f
}

// Override writes an override of t at v into hostState's store and returns it as it is active.
func Override(tb testing.TB, hostState string, t tool.Tool, v string) clipin.Active {
	tb.Helper()
	emb, f := Files(tb, t, v)
	a, err := clipin.Pending(emb, f)
	if err != nil {
		tb.Fatal(err)
	}
	if err := clipin.Open(hostState).Commit(a); err != nil {
		tb.Fatal(err)
	}
	return a
}
