package importer

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	repopkg "github.com/jpease/emu/internal/repo"
)

// pasted is the entries TOML reads from the lines of AcknowledgeText or AcknowledgeEntry, as the owner pastes them.
func pasted(t *testing.T, lines string) []string {
	t.Helper()
	var doc struct{ V []string }
	if _, err := toml.Decode("v = [\n"+lines+"\n]", &doc); err != nil {
		t.Fatalf("%q does not paste into a TOML array: %v", lines, err)
	}
	return doc.V
}

// pasteLines is the lines of a report that AcknowledgeText wrote for pasting.
func pasteLines(report string) string {
	_, after, _ := strings.Cut(report, "host policy file:\n")
	return after
}

func scanReport(t *testing.T, fs ...SecretFinding) string {
	t.Helper()
	type finding struct {
		RuleID, File, Commit string
		StartLine            int
	}
	out := []finding{}
	for _, f := range fs {
		out = append(out, finding{f.Rule, f.File, f.Commit, f.Line})
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// An entry acknowledges the one finding it names: another commit, path, rule or line stays open.
func TestSplitAcknowledgedMatchesTheWholeFingerprint(t *testing.T) {
	t.Parallel()
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	f := SecretFinding{Rule: "private-key", File: "testdata/x.pem", Commit: a, Line: 3}
	with := func(edit func(*SecretFinding)) SecretFinding {
		g := f
		edit(&g)
		return g
	}
	list := []string{a + ":testdata/x.pem:private-key:3"}
	for _, tc := range []struct {
		name  string
		f     SecretFinding
		acked bool
	}{
		{"listed", f, true},
		{"commit", with(func(g *SecretFinding) { g.Commit = b }), false},
		{"path", with(func(g *SecretFinding) { g.File = "testdata/y.pem" }), false},
		{"path case", with(func(g *SecretFinding) { g.File = "testdata/X.pem" }), false},
		{"rule", with(func(g *SecretFinding) { g.Rule = "jwt" }), false},
		{"line", with(func(g *SecretFinding) { g.Line = 4 }), false},
		{"no commit", with(func(g *SecretFinding) { g.Commit = "" }), false},
		{"temporary or doubtful commit", with(func(g *SecretFinding) { g.NoAck = true }), false},
	} {
		open, acked := SplitAcknowledged([]SecretFinding{tc.f}, list)
		if len(open)+len(acked) != 1 || (len(acked) == 1) != tc.acked {
			t.Errorf("%s: open %v, acknowledged %v", tc.name, open, acked)
		}
	}
	if open, acked := SplitAcknowledged([]SecretFinding{{Rule: "jwt", File: "x", Line: 1}}, []string{"", ":x:jwt:1"}); len(open) != 1 || acked != nil {
		t.Errorf("a finding without a commit: open %v, acknowledged %v", open, acked)
	}
}

// What the report prints for a finding, pasted into the policy file, names that finding, whatever its path holds.
func TestAcknowledgeEntryRoundTripsOddPaths(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("a", 40)
	for _, file := range []string{"plain.txt", `a:b:1 "q".txt`, `back\slash`, "tab\tnew\nline\r", "esc\x1b[31m\x7f", "\u202ebidi\u200b", "tag\U000e0041", "é/日本.txt", "x:jwt:7"} {
		f := SecretFinding{Rule: "jwt", File: file, Commit: commit, Line: 7}
		entry := f.AcknowledgeEntry()
		if strings.ContainsAny(entry, "\x1b\x7f\n\r\t\u202e\u200b\U000e0041") {
			t.Errorf("%q: the line carries a raw control or invisible character: %q", file, entry)
		}
		got := pasted(t, entry+",")
		if len(got) != 1 || got[0] != commit+":"+file+":jwt:7" {
			t.Errorf("%q: pasted as %q", file, got)
			continue
		}
		if err := CheckAcknowledged(got[0]); err != nil {
			t.Errorf("%q: the policy refuses it: %v", file, err)
		}
		if open, _ := SplitAcknowledged([]SecretFinding{f}, got); len(open) != 0 {
			t.Errorf("%q: still open once pasted", file)
		}
	}
	for name, f := range map[string]SecretFinding{
		"not UTF-8":     {Rule: "jwt", File: "a\xff", Commit: commit, Line: 1},
		"replaced byte": {Rule: "jwt", File: "a\ufffd", Commit: commit, Line: 1},
		"no commit":     {Rule: "jwt", File: "a", Line: 1},
		"colon in rule": {Rule: "x:jwt", File: "a", Commit: commit, Line: 1},
	} {
		if e := f.AcknowledgeEntry(); e != "" {
			t.Errorf("%s: entry %q, want none", name, e)
		}
	}
	twice := SecretFinding{Rule: "jwt", File: "a", Commit: commit, Line: 1}
	if got := pasted(t, pasteLines(AcknowledgeText([]SecretFinding{twice, twice}))); len(got) != 1 {
		t.Errorf("two secrets of one rule on one line gave %q, want one entry", got)
	}
}

func TestCheckAcknowledgedRefusesMalformedEntries(t *testing.T) {
	t.Parallel()
	c := strings.Repeat("a", 40)
	for _, tc := range []struct{ entry, want string }{
		{"", "40 lower-case hex"},
		{c[:12] + ":a:jwt:1", "40 lower-case hex"},
		{strings.ToUpper(c) + ":a:jwt:1", "40 lower-case hex"},
		{"a:jwt:1", "40 lower-case hex"},
		{c, "line number"},
		{c + ":a:jwt", "line number"},
		{c + ":a:jwt:", "line number"},
		{c + ":a:jwt:-1", "line number"},
		{c + ":a:jwt:01", "line number"},
		{c + ":a:jwt:1 ", "line number"},
		{c + ":a::1", "no rule"},
		{c + ":jwt:1", "no rule"},
		{c + "::jwt:1", "relative path"},
		{c + ":/a:jwt:1", "relative path"},
		{c + ":../a:jwt:1", "relative path"},
		{c + ":a/:jwt:1", "relative path"},
		{c + ":a\ufffd:jwt:1", "relative path"},
		{strings.Repeat("a", 64) + ":a:b:1", "40 lower-case hex"},
	} {
		if err := CheckAcknowledged(tc.entry); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.entry, err, tc.want)
		}
	}
}

// Each run applies its own acknowledged_secrets to the kept analysis: an entry lets the finding through with no new
// scan, and taking it out blocks again.
func TestAcknowledgedFindingFollowsThePolicyThroughTheCache(t *testing.T) {
	t.Parallel()
	f := newAnalysisFixture(t)
	const file = `a:b "q".txt`
	sha := f.branch(t, "a", file, "x\n")
	f.scanner.out = scanReport(t, SecretFinding{Rule: "jwt", File: file, Commit: sha, Line: 1})
	first := f.read(t, Acceptance{})[0]
	if !first.blocks() {
		t.Fatal("an unlisted finding does not block")
	}
	list := pasted(t, pasteLines(first.String()))
	if len(list) != 1 {
		t.Fatalf("the report gives %q to paste:\n%s", list, first.String())
	}
	other := []string{strings.Repeat("b", 40) + ":" + file + ":jwt:1"}
	for i, step := range []struct {
		list   []string
		blocks bool
	}{{list, false}, {nil, true}, {other, true}, {append(other, list...), false}, {nil, true}} {
		a := Acceptance{Acknowledged: step.list}
		r := f.read(t, a)
		if r[0].blocks() != step.blocks || len(f.scanner.args) != 1 {
			t.Errorf("step %d: blocks = %v (want %v) after %d scans (want 1)", i, r[0].blocks(), step.blocks, len(f.scanner.args))
		}
		if said := strings.Contains(r[0].String(), "acknowledged by host policy (acknowledged_secrets): 1\n"); said == step.blocks {
			t.Errorf("step %d: report:\n%s", i, r[0].String())
		}
		sameReports(t, r, f.fresh(t, a))
	}
}

// A failed scan blocks whatever the list holds, and its findings stay open.
func TestFailedScanIsNotAcknowledged(t *testing.T) {
	t.Parallel()
	f := newAnalysisFixture(t)
	sha := f.branch(t, "a", "a.txt", "x\n")
	finding := SecretFinding{Rule: "jwt", File: "a.txt", Commit: sha, Line: 1}
	a := Acceptance{Acknowledged: pasted(t, finding.AcknowledgeEntry())}
	f.scanner.out, f.scanner.err = scanReport(t, finding), "fatal: bad object"
	if r := f.read(t, a)[0]; !r.blocks() || r.secrets.state != scanFailed {
		t.Errorf("a failed scan passed:\n%s", r.String())
	}
	s := a.acknowledge(head{branch: "a", sha: sha}, secretScan{state: scanFailed, failure: "x", findings: []SecretFinding{finding}})
	if !s.blocks() || len(s.findings) != 1 || s.acknowledged != nil {
		t.Errorf("a failed scan with a listed finding = %+v", s)
	}
}

// The commit emu makes of uncommitted changes is never acknowledged, on any route; a commit below it is.
func TestUncommittedTipIsNotAcknowledged(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"emu-wip-export", "emu-wip-worktree/side", "emu-macos/emu-wip-export"} {
		f := newAnalysisFixture(t)
		below := SecretFinding{Rule: "jwt", File: "a.txt", Commit: f.branch(t, name, "a.txt", "x\n"), Line: 1}
		tip := SecretFinding{Rule: "jwt", File: "b.txt", Commit: f.branch(t, name, "b.txt", "x\n"), Line: 1}
		f.scanner.out = scanReport(t, below, tip)
		list := pasted(t, below.AcknowledgeEntry()+","+tip.AcknowledgeEntry())
		for range 2 { // the second answer is from the cache
			r := f.read(t, Acceptance{Acknowledged: list})[0]
			if !r.blocks() || len(r.secrets.findings) != 1 || r.secrets.findings[0].Commit != tip.Commit || len(r.secrets.acknowledged) != 1 {
				t.Errorf("%s: open %v, acknowledged %v", name, r.secrets.findings, r.secrets.acknowledged)
			}
			if got := pasteLines(r.String()); got != "" {
				t.Errorf("%s: the report offers a line for the temporary commit: %s", name, got)
			}
		}
	}
}

// gitleaks may name the wrong commit in a range with a file name it cannot read, a deleted one included, so a finding
// there is not acknowledged.
func TestMisnamedRangeIsNotAcknowledged(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("a", 40)
	finding := SecretFinding{Rule: "jwt", File: "a.txt", Commit: commit, Line: 1}
	scanner := &fakeScanner{out: scanReport(t, finding)}
	deleted := []commitChange{{commit: commit, change: change{path: `gone\`, oldMode: 0o100644}}}
	s := scanBranch(scanner, initRepo(t), "abc", deleted, nil)
	s = Acceptance{Acknowledged: []string{commit + ":a.txt:jwt:1"}}.acknowledge(head{branch: "a", sha: commit}, s)
	if s.state != scanDone || !s.blocks() || s.acknowledged != nil {
		t.Errorf("scan = %+v", s)
	}
}

// emu import takes a branch whose only finding host policy acknowledges, and records how many there were.
func TestImportBundleHonoursAcknowledgedSecrets(t *testing.T) {
	host, agent := agentClone(t)
	commitFile(t, agent, "config/prod.env", "x\n")
	sha := gitT(t, agent, "rev-parse", "HEAD")
	bundle := t.TempDir() + "/export.bundle"
	gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
	entry := sha + ":config/prod.env:aws-access-token:1"
	for _, tc := range []struct {
		name     string
		list     []string
		imported bool
	}{{"another line", []string{sha + ":config/prod.env:aws-access-token:2"}, false}, {"listed", []string{entry}, true}} {
		var recorded []BranchRecord
		a := Acceptance{Acknowledged: tc.list, scanner: &fakeScanner{out: leakReport(sha)},
			Record: func(bs []BranchRecord, _ bool) { recorded = bs }}
		out, err := importInto(t, host, bundle, a)
		if (err == nil) != tc.imported || (agentRefs(t, host) != "") != tc.imported {
			t.Fatalf("%s: import err = %v, want imported=%v\n%s", tc.name, err, tc.imported, out)
		}
		want := BranchRecord{SecretScan: "findings"}
		if tc.imported {
			want = BranchRecord{SecretScan: "clean", Acknowledged: 1}
		}
		if len(recorded) != 1 || recorded[0].SecretScan != want.SecretScan || recorded[0].Acknowledged != want.Acknowledged {
			t.Errorf("%s: recorded %+v, want %+v", tc.name, recorded, want)
		}
	}
}

// The landing window counts an acknowledged finding as no open one and lists it among what host policy accepted.
func TestConfirmationListsAcknowledgedSecrets(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	tip := f.commit(t, "notes.txt")
	target := []LandTarget{{Root: f.host, Parent: f.slug, Slug: f.slug, Branch: "feat", RepoArg: "."}}
	a := Acceptance{scanner: &fakeScanner{out: leakReport(tip)}}
	for _, listed := range []bool{false, true} {
		state, open, accepted := "findings", 1, 0
		if listed {
			a.Acknowledged = []string{tip + ":config/prod.env:aws-access-token:1"}
			state, open, accepted = "clean", 0, 1
		}
		p, err := PrepareLand(target, a, func(repopkg.Slug) Verification { return f.v })
		if err != nil {
			t.Fatal(err)
		}
		u := p.Confirmation.Landings[0].Untrusted
		i := slices.IndexFunc(u.Lists, func(l ConfirmList) bool { return l.ID == ListAcceptedByPolicy })
		got := u.Lists[i].Entries
		if u.Secrets.State != state || len(u.Secrets.Findings) != open || len(got) != accepted {
			t.Errorf("listed %v: secrets %+v, accepted %q", listed, u.Secrets, got)
		}
		if listed && !strings.Contains(strings.Join(got, ""), "config/prod.env:1  aws-access-token") {
			t.Errorf("accepted %q does not name the finding", got)
		}
	}
}

// The real gitleaks, when installed: the line printed for a finding in a file whose name holds a colon and quotes
// acknowledges that finding.
func TestGitleaksFindingInAnOddPathIsAcknowledged(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks not installed")
	}
	host, agent := agentClone(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	commitFile(t, agent, `a:b "q".txt`, "aws = \""+plantedSecret+"\"\n")
	sha := gitT(t, agent, "rev-parse", "HEAD")
	gitT(t, host, "fetch", "-q", agent, "main:refs/agent/s/main")
	s := scanSecrets(execRunner{name: "gitleaks"}, host, base+".."+sha)
	if s.state != scanDone || len(s.findings) == 0 {
		t.Fatalf("scan = %+v", s)
	}
	if open, _ := SplitAcknowledged(s.findings, pasted(t, pasteLines(AcknowledgeText(s.findings)))); len(open) != 0 {
		t.Errorf("still open: %v", open)
	}
}
