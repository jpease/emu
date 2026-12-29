// Package clipintest writes agent CLI overrides (clipin) for tests of the packages that build from them.
package clipintest

import (
	"encoding/json"
	"strings"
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

// Answer is what the lock generator (clipin's lockgen.js) prints for its request req when npm resolves every changed
// pin to itself: the request's lock with the root pinning what its package.json does and each changed package at its
// new version, resolved from the request's registry, the platform packages that share its old version moved with it.
func Answer(tb testing.TB, req []byte) []byte {
	tb.Helper()
	var r struct {
		Package, Lock, Registry string
	}
	if err := json.Unmarshal(req, &r); err != nil {
		tb.Fatal(err)
	}
	var pkg struct{ Dependencies, OptionalDependencies map[string]string }
	if err := json.Unmarshal([]byte(r.Package), &pkg); err != nil {
		tb.Fatal(err)
	}
	var l map[string]any
	if err := json.Unmarshal([]byte(r.Lock), &l); err != nil {
		tb.Fatal(err)
	}
	ps := l["packages"].(map[string]any)
	root := ps[""].(map[string]any)
	root["dependencies"], root["optionalDependencies"] = pkg.Dependencies, pkg.OptionalDependencies
	var moved []string
	for _, deps := range []map[string]string{pkg.Dependencies, pkg.OptionalDependencies} {
		for name, v := range deps {
			e := ps["node_modules/"+name].(map[string]any)
			if e["version"] != v {
				moved = append(moved, e["version"].(string), v)
				e["version"], e["integrity"], e["resolved"] = v, "sha512-new", r.Registry+name+"/-/x-"+v+".tgz"
			}
		}
	}
	lock, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		tb.Fatal(err)
	}
	out, err := json.Marshal(map[string]string{"lock": strings.NewReplacer(moved...).Replace(string(lock))})
	if err != nil {
		tb.Fatal(err)
	}
	return out
}

// Override writes an override of t at v into hostState's store and returns it as it is active.
func Override(tb testing.TB, hostState string, t tool.Tool, v string) clipin.Active {
	tb.Helper()
	emb, f := Files(tb, t, v)
	cur, _, err := clipin.Load(hostState)
	if err != nil {
		tb.Fatal(err)
	}
	a, err := clipin.Pending(emb, cur.Files, f)
	if err != nil {
		tb.Fatal(err)
	}
	if err := clipin.Open(hostState).Commit(a); err != nil {
		tb.Fatal(err)
	}
	return a
}
