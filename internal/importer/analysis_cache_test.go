package importer

import (
	"bytes"
	"context"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	repopkg "github.com/jpease/emu/internal/repo"
)

// analysisFixture is a host repo on main with imported branches under refs/agent/<slug>/, a cache file and a fake
// scanner whose calls are counted.
type analysisFixture struct {
	repo, cache string
	scanner     *fakeScanner
}

func newAnalysisFixture(t *testing.T) *analysisFixture {
	t.Helper()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, repo, "README")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-qm", "base")
	f := &analysisFixture{repo: repo, cache: filepath.Join(t.TempDir(), "analysis", "s.gob"), scanner: &fakeScanner{out: "[]", ident: "gitleaks 1"}}
	return f
}

// commitOn adds a commit that writes content to file on top of rev, and returns it.
func (f *analysisFixture) commitOn(t *testing.T, rev, file, content string) string {
	t.Helper()
	gitT(t, f.repo, "checkout", "-q", "-b", "tmp", rev)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(f.repo, file)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.repo, file), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, f.repo, "add", "-A")
	gitT(t, f.repo, "commit", "-qm", "add "+file)
	sha := gitT(t, f.repo, "rev-parse", "HEAD")
	gitT(t, f.repo, "checkout", "-q", "main")
	gitT(t, f.repo, "branch", "-qD", "tmp")
	return sha
}

// branch imports a branch (refs/agent/s/<name>) with one commit on top of base, or of the branch's own tip when it has one.
func (f *analysisFixture) branch(t *testing.T, name, file, content string) string {
	t.Helper()
	rev := "main"
	if tip, err := exec.Command("git", "-C", f.repo, "rev-parse", "--verify", "-q", "refs/agent/s/"+name).Output(); err == nil {
		rev = strings.TrimSpace(string(tip))
	}
	sha := f.commitOn(t, rev, file, content)
	gitT(t, f.repo, "update-ref", "refs/agent/s/"+name, sha)
	return sha
}

func (f *analysisFixture) heads(t *testing.T) []head {
	t.Helper()
	hs, err := importedHeads(f.repo, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	return hs
}

// read is the report of every branch, through a cache loaded from the file and saved after, as a command run does.
func (f *analysisFixture) read(t *testing.T, a Acceptance) []branchReport {
	t.Helper()
	a.analyses, a.scanner = loadAnalyses(f.cache), f.scanner
	defer a.analyses.save()
	var out []branchReport
	for _, h := range f.heads(t) {
		r, err := readBranch(f.repo, h, "main", a)
		if err != nil {
			t.Fatal(err)
		}
		r.sha = h.sha
		out = append(out, r)
	}
	return out
}

// fresh is read without a cache; its scans are not counted.
func (f *analysisFixture) fresh(t *testing.T, a Acceptance) []branchReport {
	t.Helper()
	a.analyses, a.scanner = nil, f.scanner
	scans := len(f.scanner.args)
	defer func() { f.scanner.args = f.scanner.args[:scans] }()
	var out []branchReport
	for _, h := range f.heads(t) {
		r, err := readBranch(f.repo, h, "main", a)
		if err != nil {
			t.Fatal(err)
		}
		r.sha = h.sha
		out = append(out, r)
	}
	return out
}

func sameReports(t *testing.T, got, want []branchReport) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d reports, want %d", len(got), len(want))
	}
	for i := range got {
		g, w := got[i], want[i]
		gd, _ := json.Marshal(g.doc(g.sha))
		wd, _ := json.Marshal(w.doc(w.sha))
		if g.String() != w.String() || string(gd) != string(wd) || fmt.Sprint(g.touched) != fmt.Sprint(w.touched) ||
			g.blocks() != w.blocks() || fmt.Sprint(g.hidden, g.large, g.secrets) != fmt.Sprint(w.hidden, w.large, w.secrets) {
			t.Errorf("report %d from the cache differs from a fresh one:\n%s\nwant:\n%s", i, g.String(), w.String())
		}
	}
}

// gitLog counts the git processes of the code under test: PATH holds a git that logs its subcommand and runs the real one.
type gitLog struct{ file string }

func newGitLog(t *testing.T) *gitLog {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	l := &gitLog{file: filepath.Join(dir, "log")}
	shim := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\nexec %q \"$@\"\n", l.file, real)
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	old := os.Getenv("PATH")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+old)
	return l
}

// subcommands is the subcommand of every git run so far, then forgets them.
func (l *gitLog) subcommands(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(l.file)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(l.file)
	var subs []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		args := strings.Fields(line)
		for i := 0; i < len(args); i++ {
			if args[i] == "-C" || args[i] == "-c" {
				i++
				continue
			}
			if !strings.HasPrefix(args[i], "-") {
				subs = append(subs, args[i])
				break
			}
		}
	}
	return subs
}

// An unchanged branch is not analysed again (no gitleaks, and of git only the merge base that names its key and the
// config read once per run); a branch that moved is, and the others still are not.
func TestAnalysisCacheReusesUnchangedBranches(t *testing.T) {
	setLargeBlob(t, 100)
	f := newAnalysisFixture(t)
	f.branch(t, "a", "a.txt", "a\n")
	f.branch(t, "b", ".githooks/pre-commit", "#!/bin/sh\n")
	f.branch(t, "c", "c.txt", "hidden \u202e here\n"+strings.Repeat("x", 500))
	git := newGitLog(t)

	cold := f.read(t, Acceptance{})
	if n := len(f.scanner.args); n != 3 {
		t.Fatalf("cold run scanned %d branches, want 3", n)
	}
	if subs := git.subcommands(t); !slices.Contains(subs, "log") || !slices.Contains(subs, "rev-list") {
		t.Fatalf("cold run ran git %v", subs)
	}
	if !cold[1].blocks() || len(cold[2].hidden) == 0 || len(cold[2].large) == 0 {
		t.Fatalf("fixture lacks a blocked, a hidden-character and a large branch: %+v", cold)
	}
	st1, _ := os.Stat(f.cache)

	warm := f.read(t, Acceptance{})
	if n := len(f.scanner.args); n != 3 {
		t.Errorf("an unchanged re-run started %d more gitleaks processes", n-3)
	}
	for _, sub := range git.subcommands(t) {
		if sub != "merge-base" && sub != "config" && sub != "for-each-ref" { // for-each-ref lists the heads, as a command does
			t.Errorf("an unchanged re-run ran git %s", sub)
		}
	}
	sameReports(t, warm, cold)
	sameReports(t, warm, f.fresh(t, Acceptance{}))
	if st2, _ := os.Stat(f.cache); !st2.ModTime().Equal(st1.ModTime()) {
		t.Error("a run that only hit rewrote the cache file")
	}

	f.branch(t, "a", "a2.txt", "more\n") // only a moves
	f.read(t, Acceptance{})
	if n := len(f.scanner.args); n != 4 {
		t.Errorf("after one branch moved the scanner ran %d times in all, want 4", n)
	}
	f.read(t, Acceptance{})
	if n := len(f.scanner.args); n != 4 {
		t.Errorf("the moved branch was not kept: %d scans", n)
	}
}

// Each input of the analysis that is not the branch itself, changed, makes the kept result unusable; the parts of the
// Acceptance that do not shape a verdict do not.
func TestAnalysisCacheKeyCoversTheInputs(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, f *analysisFixture, a *Acceptance)
		stale  bool // the change must not be answered from the kept result
	}{
		{"accept_risky_paths", func(_ *testing.T, _ *analysisFixture, a *Acceptance) { a.Paths = []string{".githooks"} }, true},
		{"block_paths", func(_ *testing.T, _ *analysisFixture, a *Acceptance) { a.Block = []string{"docs"} }, true},
		{"context paths", func(_ *testing.T, _ *analysisFixture, a *Acceptance) { a.Context = []string{"docs"} }, true},
		{"gitleaks", func(t *testing.T, f *analysisFixture, _ *Acceptance) {
			f.scanner.ident = "gitleaks 2"
		}, true},
		{"git config", func(t *testing.T, f *analysisFixture, _ *Acceptance) {
			gitT(t, f.repo, "config", "diff.renames", "false")
		}, true},
		{"git environment", func(t *testing.T, _ *analysisFixture, _ *Acceptance) {
			lc := "C.UTF-8" // a value other than the one the tests run with, which is C.UTF-8 in an emu session (#49)
			if os.Getenv("LC_ALL") == lc {
				lc = "C"
			}
			t.Setenv("LC_ALL", lc)
		}, true},
		{"rule list", func(t *testing.T, _ *analysisFixture, _ *Acceptance) {
			old := rules
			t.Cleanup(func() { rules = old })
			rules = append(slices.Clone(rules), pathRule(riskBlock, "x", `^zzz$`))
		}, true},
		{"executable paths", func(t *testing.T, _ *analysisFixture, _ *Acceptance) {
			old := executablePaths
			t.Cleanup(func() { executablePaths = old })
			executablePaths = append(slices.Clone(executablePaths), []string{"zzz"})
		}, true},
		{"maxRawLen", func(t *testing.T, _ *analysisFixture, _ *Acceptance) {
			old := maxRawLen
			t.Cleanup(func() { maxRawLen = old })
			maxRawLen--
		}, true},
		{"maxRawEntries", func(t *testing.T, _ *analysisFixture, _ *Acceptance) {
			old := maxRawEntries
			t.Cleanup(func() { maxRawEntries = old })
			maxRawEntries--
		}, true},
		{"largeBlobBytes", func(t *testing.T, _ *analysisFixture, _ *Acceptance) { setLargeBlob(t, largeBlobBytes-1) }, true},
		{"hiddenScanMaxBytes", func(t *testing.T, _ *analysisFixture, _ *Acceptance) {
			old := hiddenScanMaxBytes
			t.Cleanup(func() { hiddenScanMaxBytes = old })
			hiddenScanMaxBytes--
		}, true},
		{"--accept-risky --accept-secrets", func(_ *testing.T, _ *analysisFixture, a *Acceptance) {
			a.Accept = Overrides{Risky: true, Secrets: true}
		}, false},
		{"MaxNewBytes", func(_ *testing.T, _ *analysisFixture, a *Acceptance) { a.MaxNewBytes = 1 }, false},
		{"acknowledged_secrets", func(_ *testing.T, _ *analysisFixture, a *Acceptance) {
			a.Acknowledged = []string{strings.Repeat("a", 40) + ":a:jwt:1"}
		}, false},
		{"nothing", func(*testing.T, *analysisFixture, *Acceptance) {}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newAnalysisFixture(t)
			f.branch(t, "a", ".githooks/pre-commit", "#!/bin/sh\n")
			f.read(t, Acceptance{})
			before := len(f.scanner.args)
			a := Acceptance{}
			tc.change(t, f, &a)
			got := f.read(t, a)
			scans := len(f.scanner.args) - before
			if tc.stale && scans != 1 {
				t.Errorf("a changed %s was answered from the kept analysis (%d scans)", tc.name, scans)
			}
			if !tc.stale && scans != 0 {
				t.Errorf("%s does not shape the analysis but it was done again (%d scans)", tc.name, scans)
			}
			sameReports(t, got, f.fresh(t, a))
		})
	}
}

// The tip and the merge base are in the key: a merge base that moves with the tip unchanged is analysed again.
func TestAnalysisCacheKeyCoversTipAndMergeBase(t *testing.T) {
	t.Parallel()
	f := newAnalysisFixture(t)
	x1 := f.branch(t, "x", "x1.txt", "1\n")
	f.branch(t, "x", "x2.txt", "2\n")
	if r := f.read(t, Acceptance{}); strings.TrimSpace(r[0].count) != "2" || len(f.scanner.args) != 1 {
		t.Fatalf("count = %q after %d scans, want 2 after 1", r[0].count, len(f.scanner.args))
	}
	gitT(t, f.repo, "merge", "-q", "--ff-only", x1) // main now holds x1: the branch is assessed from there
	r := f.read(t, Acceptance{})
	if strings.TrimSpace(r[0].count) != "1" || len(f.scanner.args) != 2 {
		t.Errorf("after the merge base moved: count = %q, %d scans; want 1 and 2", r[0].count, len(f.scanner.args))
	}
	sameReports(t, r, f.fresh(t, Acceptance{}))
}

// An accept_risky_paths entry that lets a path through, or stops doing so, is seen on the next run: a stale hit
// would import what the owner no longer accepts, or refuse what they accept.
func TestAnalysisCachePolicyChangesTheVerdict(t *testing.T) {
	t.Parallel()
	f := newAnalysisFixture(t)
	f.branch(t, "hook", ".githooks/pre-commit", "#!/bin/sh\n")
	accept := Acceptance{Paths: []string{".githooks/pre-commit"}}
	for i, step := range []struct {
		a       Acceptance
		blocks  bool
		scanned int // gitleaks runs in all, after the step
	}{{Acceptance{}, true, 1}, {accept, false, 2}, {Acceptance{}, true, 2}, {accept, false, 2}} {
		r := f.read(t, step.a)
		if r[0].blocks() != step.blocks || len(f.scanner.args) != step.scanned {
			t.Fatalf("step %d: blocks = %v (want %v), %d scans (want %d)", i, r[0].blocks(), step.blocks, len(f.scanner.args), step.scanned)
		}
	}
}

// A scan that did not finish, or did not run, is never kept: the next run makes it again.
func TestAnalysisCacheKeepsOnlyFinishedScans(t *testing.T) {
	t.Parallel()
	f := newAnalysisFixture(t)
	f.branch(t, "a", "a.txt", "a\n")
	f.scanner.err = "fatal: bad object"
	if r := f.read(t, Acceptance{}); !r[0].blocks() {
		t.Fatal("a failed scan does not block")
	}
	f.scanner.err = ""
	if r := f.read(t, Acceptance{}); r[0].blocks() || len(f.scanner.args) != 2 {
		t.Errorf("the failed scan was kept: blocks=%v, %d scans", r[0].blocks(), len(f.scanner.args))
	}

	f.scanner.missing = true // gitleaks removed: nothing may be answered from a run that had it, or kept without it
	if r := f.read(t, Acceptance{}); r[0].secrets.state != scanSkipped {
		t.Errorf("secret scan state = %v, want skipped", r[0].secrets.state)
	}
	f.scanner.missing = false
	f.read(t, Acceptance{})
	if len(f.scanner.args) != 2 {
		t.Errorf("a skipped scan displaced the kept one: %d scans", len(f.scanner.args))
	}
}

// emu review with unchanged refs starts no gitleaks process, in the text and in the JSON report.
func TestReviewReusesTheAnalysis(t *testing.T) {
	t.Parallel()
	f := newAnalysisFixture(t)
	f.branch(t, "a", "a.txt", "a\n")
	f.branch(t, "b", "b.txt", "b\n")
	root, err := repopkg.ResolveRepo(context.Background(), f.repo)
	if err != nil {
		t.Fatal(err)
	}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range f.heads(t) {
		gitT(t, f.repo, "update-ref", "refs/agent/"+slug.String()+"/"+h.branch, h.sha)
	}
	dir := t.TempDir()
	verify := func(string, repopkg.Slug) Verification {
		return Verification{Store: filepath.Join(dir, "verify.json"), Reviewed: filepath.Join(dir, "reviewed.json"), Analyses: f.cache}
	}
	run := func(json bool) {
		t.Helper()
		if err := Review(ReviewOptions{RepoArg: f.repo, JSON: json}, func(string) Acceptance { return Acceptance{scanner: f.scanner} }, verify,
			func(repopkg.Path, ReviewOptions) (repopkg.Slug, error) { return slug, nil }); err != nil {
			t.Fatal(err)
		}
	}
	run(false)
	if n := len(f.scanner.args); n != 2 {
		t.Fatalf("first review scanned %d branches, want 2", n)
	}
	run(false)
	run(true)
	if n := len(f.scanner.args); n != 2 {
		t.Errorf("re-running emu review started %d gitleaks processes", n-2)
	}
}

// An import whose bundle moved one branch scans that branch alone, and the ImportDoc built after the refs are written
// (a second analysis of each branch) is answered from the first.
func TestImportScansOnlyMovedBranches(t *testing.T) {
	host, agent := agentClone(t)
	f := &analysisFixture{repo: host, cache: filepath.Join(t.TempDir(), "a.gob"), scanner: &fakeScanner{out: "[]", ident: "gitleaks 1"}}
	useScanner(t, f.scanner)
	bundle := func() string {
		p := filepath.Join(t.TempDir(), "export.bundle")
		gitT(t, agent, "bundle", "create", "-q", p, "--branches")
		return p
	}
	commit := func(branch, file string) {
		t.Helper()
		gitT(t, agent, "checkout", "-q", "-B", branch)
		writeFile(t, agent, file)
		gitT(t, agent, "add", "-A")
		gitT(t, agent, "commit", "-qm", "add "+file)
	}
	commit("one", "one.txt")
	commit("two", "two.txt")
	run := func() {
		t.Helper()
		if err := ImportBundle(host, repopkg.Slug{S: "s"}, bundle(), Acceptance{Doc: func(ImportDoc) {}}, Verification{Analyses: f.cache}); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if n := len(f.scanner.args); n != 3 {
		t.Fatalf("first import scanned %d times, want one per branch (3): the document's second analysis must hit", n)
	}
	run()
	if n := len(f.scanner.args); n != 3 {
		t.Errorf("importing the same branches again scanned %d more times", n-3)
	}
	commit("two", "two-more.txt")
	run()
	if n := len(f.scanner.args); n != 4 {
		t.Errorf("after one branch moved the import scanned %d times in all, want 4", n)
	}
}

// Every field of a branchReport is either kept by the cache or set by the caller of readBranchFrom on a hit; a new one
// has to be placed in one of them, or a hit would return it empty.
func TestAnalysisRecordCoversEveryReportField(t *testing.T) {
	t.Parallel()
	callerSet := map[string]bool{"branch": true, "cur": true, "sha": true, "verify": true, "status": true}
	kept := map[string]bool{"count": true, "stat": true, "hasStat": true, "v": true, "touched": true, "secrets": true, "hidden": true, "large": true}
	typ := reflect.TypeOf(branchReport{})
	for i := range typ.NumField() {
		n := typ.Field(i).Name
		if !callerSet[n] && !kept[n] {
			t.Errorf("branchReport.%s is neither kept by analysisRecord nor set on a hit: add it to one", n)
		}
	}
	if typ.NumField() != len(callerSet)+len(kept) {
		t.Errorf("branchReport has %d fields, this test knows %d", typ.NumField(), len(callerSet)+len(kept))
	}
	r := branchReport{count: "3\n", stat: " a | 1 +\n", hasStat: true,
		v: verdict{block: []flag{{path: "bad\xff/path", why: "git hooks; only in commit abc", context: true}}, accepted: []flag{{path: "a", why: "b"}},
			review: []flag{{path: "c", why: "d"}}},
		touched: []touched{{path: "caf\xe9", commits: []string{"c1", "c2"}, inFinal: true}, {path: "p", commits: []string{"c3"}}},
		hidden:  []hiddenFile{{"h\xfe", 2}}, large: []largeFile{{"l", 1 << 40}},
		secrets: secretScan{state: scanDone, findings: []SecretFinding{{Rule: "aws", File: "f\xff", Commit: "abc", Line: 7, NoAck: true}}}}
	data, err := encodeAnalysis(r)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := decodeAnalysis(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.report(); !reflect.DeepEqual(got, r) {
		t.Errorf("round trip lost something (paths are bytes, not UTF-8):\n got %+v\nwant %+v", got, r)
	}
}

// The rule digest follows every part of the rule list, so changing a rule cannot be answered from an analysis made
// under the old one.
func TestRulesDigestFollowsTheRules(t *testing.T) {
	base := rulesDigest()
	if rulesDigest() != base {
		t.Fatal("digest is not stable")
	}
	oldRules, oldExec := rules, executablePaths
	t.Cleanup(func() { rules, executablePaths = oldRules, oldExec })
	edits := map[string]func(){
		"pattern":        func() { rules = slices.Clone(oldRules); rules[0].pattern += "x" },
		"reason":         func() { rules = slices.Clone(oldRules); rules[1].why += "x" },
		"risk":           func() { rules = slices.Clone(oldRules); rules[len(rules)-1].risk = riskBlock },
		"order":          func() { rules = slices.Clone(oldRules); rules[0], rules[1] = rules[1], rules[0] },
		"removed":        func() { rules = slices.Clone(oldRules[1:]) },
		"executable":     func() { executablePaths = append(slices.Clone(oldExec), []string{"zzz"}) },
		"executable cut": func() { executablePaths = oldExec[1:] },
	}
	for name, edit := range edits {
		rules, executablePaths = oldRules, oldExec
		edit()
		if rulesDigest() == base {
			t.Errorf("editing the rules (%s) leaves the digest unchanged", name)
		}
	}
}

func TestPolicyDigestSeparatesLists(t *testing.T) {
	t.Parallel()
	seen := map[string]Acceptance{}
	for _, a := range []Acceptance{{}, {Paths: []string{"a"}}, {Block: []string{"a"}}, {Context: []string{"a"}}, {Paths: []string{"a", "b"}},
		{Paths: []string{"a"}, Block: []string{"b"}}, {Paths: []string{"ab"}}, {Paths: []string{"b", "a"}}} {
		d := policyDigest(a)
		if prev, dup := seen[d]; dup {
			t.Errorf("%+v and %+v share a digest", a, prev)
		}
		seen[d] = a
	}
	if policyDigest(Acceptance{Accept: Overrides{Risky: true, Secrets: true}, MaxNewBytes: 5}) != policyDigest(Acceptance{}) {
		t.Error("Accept and MaxNewBytes decide what is done with a verdict, not what it is")
	}
}

// The file is bounded and derived: this run's entries come first, then the most recently used, within maxAnalysisFile
// bytes; an unused entry past maxAnalysisAge goes; an entry over maxAnalysisEntry is not kept; a file that is
// damaged, oversize or of another version is an empty cache.
func TestAnalysisCacheBounds(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "d", "s.gob")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	c := loadAnalyses(path)
	c.now = func() time.Time { return now }
	mib6 := 6 << 20
	c.entries["usedOld"] = storedAnalysis{Used: now.Add(-20 * 24 * time.Hour).Unix(), Data: make([]byte, mib6)}
	c.entries["recent"] = storedAnalysis{Used: now.Add(-time.Hour).Unix(), Data: make([]byte, mib6)}
	c.entries["older"] = storedAnalysis{Used: now.Add(-2 * time.Hour).Unix(), Data: make([]byte, mib6)}
	c.entries["expired"] = storedAnalysis{Used: now.Add(-maxAnalysisAge - time.Hour).Unix(), Data: []byte{1}}
	c.entries["usedExpired"] = storedAnalysis{Used: now.Add(-maxAnalysisAge - time.Hour).Unix(), Data: []byte{1}}
	c.used["usedOld"], c.used["usedExpired"], c.dirty = true, true, true
	c.save()

	got := loadAnalyses(path)
	var keys []string
	for k := range got.entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"recent", "usedExpired", "usedOld"}; !slices.Equal(keys, want) {
		t.Errorf("kept %v, want %v", keys, want)
	}
	if e := got.entries["usedOld"]; e.Used != now.Unix() {
		t.Errorf("a used entry keeps its old time %v", time.Unix(e.Used, 0))
	}

	big := branchReport{count: "1", hasStat: true, stat: strings.Repeat("s", maxAnalysisEntry+1), secrets: secretScan{state: scanDone}}
	got.put("big", big)
	if _, kept := got.entries["big"]; kept {
		t.Error("an entry over maxAnalysisEntry was kept")
	}

	for name, content := range map[string][]byte{"damaged": []byte("not a gob"), "empty": nil, "oversize": make([]byte, maxAnalysisFile+maxAnalysisFile/16+1)} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if n := len(loadAnalyses(path).entries); n != 0 {
			t.Errorf("%s file gave %d entries", name, n)
		}
	}
}

// An entry written by another version of the analysis is dropped with its file, not left to age out.
func TestAnalysisCacheDropsOtherVersions(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "s.gob")
	c := loadAnalyses(path)
	c.entries["k"] = storedAnalysis{Used: time.Now().Unix(), Data: []byte{1}}
	c.dirty = true
	c.save()
	if len(loadAnalyses(path).entries) != 1 {
		t.Fatal("the entry was not kept")
	}
	var b bytes.Buffer
	if err := gob.NewEncoder(&b).Encode(analysisFile{Version: analysisVersion + 1, Entries: c.entries}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := len(loadAnalyses(path).entries); n != 0 {
		t.Errorf("a file of another version gave %d entries", n)
	}
}

func TestAnalysisCacheOffWithoutAPath(t *testing.T) {
	t.Parallel()
	c := loadAnalyses("")
	if c != nil || c.branchKey("r", Acceptance{}, "s", "b", true) != "" {
		t.Fatal("an empty path must keep no cache")
	}
	c.put("k", branchReport{}) // a nil cache ignores everything
	c.save()
}
