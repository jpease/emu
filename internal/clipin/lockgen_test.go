package clipin

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/tool"
)

const proxyRegistry = "http://127.0.0.1:3150/npm/"

// fakeGen stands in for the build environment's npm: it records each request and answers with answer's result.
type fakeGen struct {
	t        *testing.T
	registry string
	reqs     []genRequest
	answer   func(genRequest) genResult
}

func (g *fakeGen) Registry() string { return g.registry }

func (g *fakeGen) Node(_ context.Context, script string, stdin []byte) ([]byte, error) {
	if script != lockScript {
		g.t.Errorf("ran another script")
	}
	var r genRequest
	if err := json.Unmarshal(stdin, &r); err != nil {
		g.t.Fatal(err)
	}
	g.reqs = append(g.reqs, r)
	return json.Marshal(g.answer(r))
}

// npmLike is what npm would write for req: req.lock with the root and each package at req.package's pins (an entry
// it lacks is added), resolved from reg, plus extra entries.
func npmLike(t *testing.T, req genRequest, reg string, extra map[string]map[string]any) string {
	t.Helper()
	var pkg struct {
		Dependencies, OptionalDependencies map[string]string
	}
	if err := json.Unmarshal([]byte(req.Package), &pkg); err != nil {
		t.Fatal(err)
	}
	var l map[string]any
	if err := json.Unmarshal([]byte(req.Lock), &l); err != nil {
		t.Fatal(err)
	}
	ps := l["packages"].(map[string]any)
	root := ps[""].(map[string]any)
	root["dependencies"], root["optionalDependencies"] = pkg.Dependencies, pkg.OptionalDependencies
	for name, v := range mergeMaps(pkg.Dependencies, pkg.OptionalDependencies) {
		e, _ := ps["node_modules/"+name].(map[string]any)
		if e == nil {
			e = map[string]any{}
			ps["node_modules/"+name] = e
		}
		if e["version"] != v {
			e["version"], e["integrity"] = v, "sha512-new"
			e["resolved"] = reg + name + "/-/x-" + v + ".tgz"
		}
	}
	for p, e := range extra {
		cur, _ := ps[p].(map[string]any)
		if cur == nil {
			cur = map[string]any{"integrity": "sha512-x", "resolved": reg + p}
			ps[p] = cur
		}
		for k, v := range e {
			cur[k] = v
		}
	}
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// moved is lock, a lock as npmLike wrote it, with everything at the version cur pins pkg at moved to v: the platform
// packages npm resolves along with it.
func moved(t *testing.T, cur Active, lock, pkg, v string) string {
	t.Helper()
	m, err := ParseManifest(cur.Package)
	if err != nil {
		t.Fatal(err)
	}
	old := mergeMaps(m.Dependencies, m.OptionalDependencies)[pkg]
	if old == "" {
		t.Fatalf("no pin of %s", pkg)
	}
	return strings.ReplaceAll(lock, old, v)
}

func mergeMaps(a, b map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func current(t *testing.T) Active {
	emb, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	return Active{Files: emb, Embedded: emb}
}

// A match asks npm for a lock starting from the current one, with --before at the matched version's publish time,
// through the environment's registry, and stores resolved URLs under registry.npmjs.org; the result is a Pending
// overriding codex, and the diff names the change.
func TestMatchGeneratesFromTheCurrentLock(t *testing.T) {
	cur := current(t)
	g := &fakeGen{t: t, registry: proxyRegistry}
	g.answer = func(r genRequest) genResult {
		return genResult{Lock: moved(t, cur, npmLike(t, r, proxyRegistry, nil), "@openai/codex", "0.179.0")}
	}
	a, diff, err := Match(context.Background(), g, cur, tool.ToolCodex, "0.179.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.reqs) != 1 || g.reqs[0].Lock != string(cur.Lock) || g.reqs[0].Registry != proxyRegistry ||
		!slices.Equal(g.reqs[0].Cutoff["@openai/codex"], []string{
			"0.179.0", "0.179.0-linux-arm64", "0.179.0-linux-x64", "0.179.0-darwin-arm64"}) || len(g.reqs[0].Cutoff) != 1 {
		t.Errorf("requests %+v", g.reqs)
	}
	if a.Overrides[tool.ToolCodex] != "0.179.0" || len(a.Overrides) != 1 {
		t.Errorf("overrides %v", a.Overrides)
	}
	if strings.Contains(string(a.Lock), proxyRegistry) || !strings.Contains(string(a.Lock), NPMRegistry+"@openai/codex/") {
		t.Error("the lock keeps the proxy's URLs")
	}
	if !slices.ContainsFunc(diff.Changed, func(c string) bool {
		return strings.HasPrefix(c, "@openai/codex ") && strings.HasSuffix(c, "-> 0.179.0")
	}) {
		t.Errorf("diff %+v", diff)
	}
}

// Each way the build environment or its lock falls short refuses the match with a MatchError naming why.
func TestMatchRefusals(t *testing.T) {
	cur := current(t)
	for _, tc := range []struct {
		name   string
		tool   tool.Tool
		answer func(genRequest) genResult
		want   string
	}{
		{"missing version", tool.ToolCodex, func(genRequest) genResult { return genResult{Missing: "@openai/codex@9.9.9"} }, "npm has no @openai/codex@9.9.9"},
		{"npm error", tool.ToolCodex, func(genRequest) genResult { return genResult{Error: "ETARGET"} }, "npm failed in the build environment: ETARGET"},
		{"lockfile v2", tool.ToolCodex, func(r genRequest) genResult {
			return genResult{Lock: strings.Replace(npmLike(t, r, NPMRegistry, nil), `"lockfileVersion": 3`, `"lockfileVersion": 2`, 1)}
		}, "lockfileVersion 2"},
		{"other registry", tool.ToolCodex, func(r genRequest) genResult {
			return genResult{Lock: npmLike(t, r, "https://mirror.example/", nil)}
		}, "not " + NPMRegistry},
		{"a link entry", tool.ToolCodex, func(r genRequest) genResult {
			return genResult{Lock: npmLike(t, r, NPMRegistry, map[string]map[string]any{
				"node_modules/local-thing": {"link": true, "resolved": "../local-thing"}})}
		}, "links node_modules/local-thing to a local path"},
		{"claude without its platforms", tool.ToolClaude, func(r genRequest) genResult {
			return genResult{Lock: npmLike(t, r, NPMRegistry, nil)}
		}, "does not list @anthropic-ai/claude-code-linux-arm64"},
		{"unreadable engines.bun", tool.ToolOmp, func(r genRequest) genResult {
			return genResult{Lock: npmLike(t, r, NPMRegistry, map[string]map[string]any{
				"node_modules/@oh-my-pi/pi-coding-agent": {"engines": map[string]string{"bun": "latest"}}})}
		}, "which emu cannot read"},
		{"bun pinned above the range", tool.ToolOmp, func(r genRequest) genResult {
			return genResult{Lock: npmLike(t, r, NPMRegistry, map[string]map[string]any{
				"node_modules/@oh-my-pi/pi-coding-agent": {"engines": map[string]string{"bun": "<1.0.0"}}})}
		}, "above what that allows"},
	} {
		g := &fakeGen{t: t, registry: NPMRegistry, answer: tc.answer}
		_, _, err := Match(context.Background(), g, cur, tc.tool, "99.1.0")
		var me MatchError
		if !errors.As(err, &me) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want a MatchError containing %q", tc.name, err, tc.want)
		}
	}
}

// A new claude-code that lists its platform packages at its own version passes.
func TestMatchClaudeWithItsPlatforms(t *testing.T) {
	g := &fakeGen{t: t, registry: NPMRegistry}
	g.answer = func(r genRequest) genResult {
		extra := map[string]map[string]any{}
		opt := map[string]string{}
		for _, p := range platforms {
			opt["@anthropic-ai/claude-code-"+p] = "2.1.352"
			extra["node_modules/@anthropic-ai/claude-code-"+p] = map[string]any{"version": "2.1.352"}
		}
		extra["node_modules/@anthropic-ai/claude-code"] = map[string]any{"optionalDependencies": opt}
		return genResult{Lock: npmLike(t, r, NPMRegistry, extra)}
	}
	if _, _, err := Match(context.Background(), g, current(t), tool.ToolClaude, "2.1.352"); err != nil {
		t.Fatal(err)
	}
}

// A CLI whose platform packages were published after it still gets a lock holding all of them: the cutoff names each,
// so --before is no earlier than the last one.
func TestMatchAdmitsPlatformsPublishedAfterTheCLI(t *testing.T) {
	cur := current(t)
	for _, tc := range []struct {
		tool   tool.Tool
		pkg, v string
	}{
		{tool.ToolClaude, "@anthropic-ai/claude-code", "2.1.358"},
		{tool.ToolCodex, "@openai/codex", "0.180.0"},
		{tool.ToolOmp, "@oh-my-pi/pi-coding-agent", "19.8.6"},
	} {
		g := &fakeGen{t: t, registry: NPMRegistry}
		g.answer = func(r genRequest) genResult {
			lock := moved(t, cur, npmLike(t, r, NPMRegistry, nil), tc.pkg, tc.v)
			var l map[string]any
			if err := json.Unmarshal([]byte(lock), &l); err != nil {
				t.Fatal(err)
			}
			// npm --before drops, without an error, an optional dependency published after the cutoff.
			for _, p := range platformPins(tc.tool, tc.v) {
				if !slices.Contains(r.Cutoff[p.name], p.version) {
					delete(l["packages"].(map[string]any), "node_modules/"+p.dep)
				}
			}
			b, err := json.MarshalIndent(l, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			return genResult{Lock: string(b)}
		}
		a, _, err := Match(context.Background(), g, cur, tc.tool, tc.v)
		if err != nil {
			t.Errorf("%s: %v", tc.pkg, err)
			continue
		}
		l, err := parseLock(a.Lock)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range platformPins(tc.tool, tc.v) {
			if got := l.Packages["node_modules/"+p.dep].Version; got != p.version {
				t.Errorf("%s: the lock holds %s %q", tc.pkg, p.dep, got)
			}
		}
	}
}

// A new omp whose engines.bun the pinned Bun does not meet moves the three Bun packages to the range's floor and
// generates again; one the pinned Bun meets moves nothing.
func TestMatchMovesBunForOmp(t *testing.T) {
	cur := current(t)
	pinned := cur.Manifest().Bun()
	for _, tc := range []struct {
		rng   string
		moved bool
	}{{">=" + pinned, false}, {">=99.0.0", true}, {"^99.0.0", true}} {
		g := &fakeGen{t: t, registry: NPMRegistry}
		g.answer = func(r genRequest) genResult {
			return genResult{Lock: moved(t, cur, npmLike(t, r, NPMRegistry, map[string]map[string]any{
				"node_modules/@oh-my-pi/pi-coding-agent": {"engines": map[string]string{"bun": tc.rng}}}),
				"@oh-my-pi/pi-coding-agent", "19.8.6")}
		}
		a, _, err := Match(context.Background(), g, cur, tool.ToolOmp, "19.8.6")
		if err != nil {
			t.Fatalf("%s: %v", tc.rng, err)
		}
		m := a.Manifest()
		for _, p := range BunPackages {
			if want := map[bool]string{false: pinned, true: "99.0.0"}[tc.moved]; m.OptionalDependencies[p] != want {
				t.Errorf("%s: %s at %s, want %s", tc.rng, p, m.OptionalDependencies[p], want)
			}
		}
		if want := map[bool]int{false: 1, true: 2}[tc.moved]; len(g.reqs) != want {
			t.Fatalf("%s: %d generations, want %d", tc.rng, len(g.reqs), want)
		}
		if tc.moved {
			// --before is the later of the two publish times, so a Bun floor newer than the omp still resolves.
			if c := g.reqs[1].Cutoff; !slices.Equal(c["@oh-my-pi/pi-coding-agent"], []string{"19.8.6"}) ||
				slices.ContainsFunc(BunPackages, func(p string) bool { return !slices.Equal(c[p], []string{"99.0.0"}) }) {
				t.Errorf("%s: the second generation's cutoff is %v", tc.rng, c)
			}
		}
	}
}

func TestSatisfies(t *testing.T) {
	for _, tc := range []struct {
		v, rng string
		want   bool
	}{
		{"1.4.5", ">=1.4.4", true},
		{"1.4.3", ">=1.4.4", false},
		{"1.4.5", "^1.4.0", true},
		{"2.0.0", "^1.4.0", false},
		{"1.5.0", "~1.4.0", false},
		{"1.4.9", ">=1.4.0 <1.5.0", true},
		{"1.0.0", "<1.0.0 || >=1.4.0", false},
		{"1.4.0", "1.4.0", true},
	} {
		if got, err := satisfies(tc.v, tc.rng); err != nil || got != tc.want {
			t.Errorf("satisfies(%s, %q) = %v, %v", tc.v, tc.rng, got, err)
		}
	}
	if _, err := satisfies("1.0.0", "1.x"); err == nil {
		t.Error("an x-range read")
	}
	if f, ok := rangeFloor(">=1.4.4 <2.0.0"); !ok || f != "1.4.4" {
		t.Errorf("rangeFloor = %s, %v", f, ok)
	}
}

// The diff is package-level: added, removed and changed, and a new install script flagged.
func TestDiff(t *testing.T) {
	old := `{"lockfileVersion":3,"packages":{"":{},"node_modules/a":{"version":"1.0.0"},"node_modules/b":{"version":"1.0.0"},"node_modules/c":{"version":"1.0.0"}}}`
	new := `{"lockfileVersion":3,"packages":{"":{},"node_modules/a":{"version":"1.0.0"},"node_modules/b":{"version":"2.0.0","hasInstallScript":true},"node_modules/d":{"version":"1.0.0"}}}`
	d, err := Diff([]byte(old), []byte(new))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(d.Added, ",") != "d 1.0.0" || strings.Join(d.Removed, ",") != "c 1.0.0" ||
		strings.Join(d.Changed, ",") != "b 1.0.0 -> 2.0.0" || strings.Join(d.Scripts, ",") != "b 2.0.0" {
		t.Errorf("diff %+v", d)
	}
	if s := d.String(); !strings.Contains(s, "1 added, 1 removed, 1 changed") || !strings.Contains(s, "new install script") {
		t.Errorf("String: %s", s)
	}
}

// matchIn is a match of t at v on hostState's active pins, its lock as npm would write it.
func matchIn(t *testing.T, hostState string, tl tool.Tool, v string) Active {
	t.Helper()
	cur, _, err := Load(hostState)
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGen{t: t, registry: NPMRegistry}
	g.answer = func(r genRequest) genResult {
		lock := npmLike(t, r, NPMRegistry, nil)
		if tl == tool.ToolCodex {
			lock = moved(t, cur, lock, "@openai/codex", v)
		}
		return genResult{Lock: lock}
	}
	a, _, err := Match(context.Background(), g, cur, tl, v)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// The store is host-wide and a match holds no lock while it builds: a match or a reset that lands meanwhile makes
// the slower match's Commit refuse, writing nothing, instead of silently undoing it.
func TestCommitRefusesWhenThePinsMoved(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	slow, fast := matchIn(t, dir, tool.ToolCodex, "0.179.0"), matchIn(t, dir, tool.ToolGemini, "0.73.0")
	if err := s.Commit(fast); err != nil {
		t.Fatal(err)
	}
	var me MatchError
	if err := s.Commit(slow); !errors.As(err, &me) {
		t.Fatalf("a match begun before another landed: %v", err)
	}
	if a, _, _ := Load(dir); a.Summary() != "gemini 0.73.0" {
		t.Errorf("after the refused commit: %q", a.Summary())
	}
	onTop := matchIn(t, dir, tool.ToolCodex, "0.179.0")
	if _, err := s.Reset(nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Commit(onTop); !errors.As(err, &me) {
		t.Fatalf("a match begun before a reset: %v", err)
	}
	if a, _, _ := Load(dir); a.Overridden() {
		t.Errorf("the reset was undone: %q", a.Summary())
	}
}
