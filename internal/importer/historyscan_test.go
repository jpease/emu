package importer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
)

// historyFake stands in for gitleaks in git mode: it reads the commits it is given with git, as gitleaks does, and finds
// one secret in each added line that holds LEAK.
type historyFake struct {
	fakeScanner
	failAt  int      // the run that fails, counted from 1; 0 for none
	scanned []string // the commits of the runs since the last step
}

var hunkStart = regexp.MustCompile(`^@@ -\S+ \+([0-9]+)`)

func (f *historyFake) run(args, env []string) ([]byte, []byte, error) {
	if _, _, err := f.fakeScanner.run(args, env); err != nil {
		return nil, nil, err
	}
	if len(f.args) == f.failAt {
		return nil, nil, errors.New("exit status 2")
	}
	_, commits, ok := strings.Cut(args[slices.Index(args, "--log-opts")+1], "--no-walk ")
	if !ok {
		return nil, nil, errors.New("no --no-walk")
	}
	rep := []map[string]any{}
	for _, c := range strings.Fields(commits) {
		f.scanned = append(f.scanned, c)
		cmd := exec.Command("git", "log", "--no-walk", "-p", "-U0", "--format=", "--no-renames", "--diff-merges=first-parent", c)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.Output()
		if err != nil {
			return nil, nil, err
		}
		file, line := "", 0
		for l := range strings.Lines(string(out)) {
			if name, ok := strings.CutPrefix(l, "+++ b/"); ok {
				file = strings.TrimSpace(name)
			} else if m := hunkStart.FindStringSubmatch(l); m != nil {
				line, _ = strconv.Atoi(m[1])
			} else if strings.HasPrefix(l, "+") {
				if strings.Contains(l, "LEAK") {
					rep = append(rep, map[string]any{"RuleID": "fake-rule", "File": file, "Commit": c, "StartLine": line, "EndLine": line, "Secret": l})
				}
				line++
			}
		}
	}
	out, err := json.Marshal(rep)
	return out, nil, err
}

func (f *historyFake) expect(t *testing.T, what string, want ...string) {
	t.Helper()
	slices.Sort(f.scanned)
	slices.Sort(want)
	if !slices.Equal(f.scanned, want) {
		t.Errorf("%s: scanned %q, want %q", what, f.scanned, want)
	}
	f.scanned = nil
}

func newHistoryFake() *historyFake {
	return &historyFake{fakeScanner: fakeScanner{ident: "gitleaks 1"}}
}

// commitAs commits content as file name in dir, "" deletes the file, and returns the commit.
func commitAs(t *testing.T, dir, name, content string) string {
	t.Helper()
	file := filepath.Join(dir, name)
	err := os.WriteFile(file, []byte(content), 0o644)
	if content == "" {
		err = os.Remove(file)
	}
	if err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-qm", name)
	return gitT(t, dir, "rev-parse", "HEAD")
}

func headSeed(t *testing.T, host string) repo.SeedSource {
	t.Helper()
	src, err := repo.ResolveSeedSource(context.Background(), host, nil)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// scanSeed scans what a seed of src would hold.
func scanSeed(t *testing.T, r scanRunner, c *config.Config, host string, src repo.SeedSource) HistoryScan {
	t.Helper()
	var s HistoryScan
	ran := false
	err := repo.CheckSeed(context.Background(), host, src.WithCheck(func(ctx context.Context, h repo.SeedHistory) error {
		s, ran = scanHistory(ctx, r, c, repo.Slug{S: "s"}, h), true
		return nil
	}))
	if err != nil || !ran {
		t.Fatalf("the check ran: %v, %v", ran, err)
	}
	return s
}

func wantFindings(t *testing.T, what string, s HistoryScan, want ...SecretFinding) {
	t.Helper()
	if s.Failure != "" || s.Skipped || !slices.Equal(s.Findings, want) {
		t.Errorf("%s: %+v, want the findings %+v", what, s, want)
	}
}

func historyCacheFile(c *config.Config) string {
	return filepath.Join(c.StateDir, "history-scan", "s.json")
}

// A secret added and then deleted is found, and a commit is scanned once: later only new ones are, also after a rewrite
// dropped scanned commits. Another scanner, or a cache that cannot be read, starts over. The cache holds no value.
func TestScanHistoryScansEachCommitOnce(t *testing.T) {
	t.Parallel()
	c, f, host := scanConfig(t), newHistoryFake(), initRepo(t)
	first := commitAs(t, host, "a.txt", "a\n")
	leak := commitAs(t, host, "leak.txt", "x\nLEAK\n")
	gone := commitAs(t, host, "leak.txt", "")
	want := SecretFinding{Rule: "fake-rule", File: "leak.txt", Commit: leak, Line: 2}
	scan := func() HistoryScan { return scanSeed(t, f, c, host, headSeed(t, host)) }

	wantFindings(t, "first", scan(), want)
	f.expect(t, "first", first, leak, gone)
	runs := len(f.args)
	wantFindings(t, "unchanged", scan(), want)
	if len(f.args) != runs {
		t.Error("a start with nothing new ran gitleaks")
	}
	commitAs(t, host, "b.txt", "b\n")
	wantFindings(t, "a new commit", scan(), want)
	f.expect(t, "a new commit", gitT(t, host, "rev-parse", "HEAD"))
	gitT(t, host, "commit", "-q", "--amend", "-m", "rewritten")
	wantFindings(t, "a rewrite", scan(), want)
	f.expect(t, "a rewrite", gitT(t, host, "rev-parse", "HEAD"))

	all := strings.Fields(gitT(t, host, "rev-list", "HEAD"))
	f.ident = "gitleaks 2"
	wantFindings(t, "another scanner", scan(), want)
	f.expect(t, "another scanner", all...)
	file := historyCacheFile(c)
	b, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(b), "LEAK") {
		t.Errorf("the cache: %v\n%s", err, b)
	}
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the cache's mode: %v, %v", st, err)
	}
	if err := os.WriteFile(file, b[:len(b)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	wantFindings(t, "a torn cache", scan(), want)
	f.expect(t, "a torn cache", all...)
}

// With a depth the scan covers what the seed holds: nothing of a file deleted before the cut, and all files of the
// commit it is cut at. A finding there is named where the line was written, so that it keeps its name when the cut moves.
// A deeper seed scans the older commits, and no newer one again.
func TestScanHistoryOfACutSeed(t *testing.T) {
	t.Parallel()
	c, f, host := scanConfig(t), newHistoryFake(), initRepo(t)
	c1 := commitAs(t, host, "old.txt", "LEAK\n")
	c2 := commitAs(t, host, "old.txt", "")
	c3 := commitAs(t, host, "kept.txt", "x\nLEAK\n")
	c4 := commitAs(t, host, "kept.txt", "more\nx\nLEAK\n")
	c5 := commitAs(t, host, "b.txt", "b\n")
	old := SecretFinding{Rule: "fake-rule", File: "old.txt", Commit: c1, Line: 1}
	kept := SecretFinding{Rule: "fake-rule", File: "kept.txt", Commit: c3, Line: 2}

	wantFindings(t, "depth 2", scanSeed(t, f, c, host, headSeed(t, host).WithDepth(2, "")), kept)
	f.expect(t, "depth 2", c4, c5)
	c6 := commitAs(t, host, "b.txt", "c\n")
	wantFindings(t, "the cut moved", scanSeed(t, f, c, host, headSeed(t, host).WithDepth(2, "")), kept)
	f.expect(t, "the cut moved", c5, c6) // c5 as a whole tree now
	wantFindings(t, "depth 4", scanSeed(t, f, c, host, headSeed(t, host).WithDepth(4, "")), kept)
	f.expect(t, "depth 4", c3, c4) // c4 as a change now
	wantFindings(t, "no depth", scanSeed(t, f, c, host, headSeed(t, host)), kept, old)
	f.expect(t, "no depth", c1, c2, c3)
}

// A failed scan is a failure and is not kept as clean. Of a scan that failed on the way, only what finished runs read is
// kept.
func TestScanHistoryFailureIsNotKept(t *testing.T) {
	t.Parallel()
	c, f, host := scanConfig(t), newHistoryFake(), initRepo(t)
	leak := commitAs(t, host, "leak.txt", "LEAK\n")
	gone := commitAs(t, host, "leak.txt", "")
	f.failAt = 1
	if s := scanSeed(t, f, c, host, headSeed(t, host)); s.Failure != "exit status 2" {
		t.Errorf("a failed scan: %+v", s)
	}
	wantFindings(t, "after it", scanSeed(t, f, c, host, headSeed(t, host)), SecretFinding{Rule: "fake-rule", File: "leak.txt", Commit: leak, Line: 1})
	f.expect(t, "after it", leak, gone)

	partial := newHistoryFake()
	partial.failAt = 2
	done := map[string][]SecretFinding{}
	s := historyScanner{ctx: context.Background(), r: partial, h: repo.SeedHistory{GitDir: host, Host: host}, batch: 1, done: done}
	if failure := s.scan([]string{gone, leak}); failure == "" {
		t.Error("the second run's failure is not reported")
	}
	if _, ok := done[gone]; !ok || len(done) != 1 {
		t.Errorf("kept %v, want the first run's commit alone", done)
	}

	commitAs(t, host, `odd\`, "x\n")
	commitAs(t, host, `odd\`, "")
	for range 2 {
		if s := scanSeed(t, f, c, host, headSeed(t, host)); !strings.Contains(s.Failure, "ends in a backslash") {
			t.Errorf("a name gitleaks cannot read: %+v", s)
		}
	}
	if s := scanSeed(t, &fakeScanner{missing: true}, c, host, headSeed(t, host)); !s.Skipped {
		t.Errorf("without gitleaks: %+v", s)
	}
}

// A secret in the history of a submodule is found, with the submodule's path, though the recorded commit lacks it.
func TestScanHistoryOfASubmodule(t *testing.T) {
	t.Parallel()
	lib, host := initRepo(t), initRepo(t)
	leak := commitAs(t, lib, "lib.txt", "LEAK\n")
	commitAs(t, lib, "lib.txt", "clean\n")
	commitAs(t, host, "a.txt", "a\n")
	gitT(t, host, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", lib, "vendor/lib")
	gitT(t, host, "commit", "-qm", "add the submodule")
	s := scanSeed(t, newHistoryFake(), scanConfig(t), host, headSeed(t, host))
	wantFindings(t, "a submodule", s, SecretFinding{Rule: "fake-rule", File: "lib.txt", Commit: leak, Line: 1})
	if s.Submodules[leak] != "vendor/lib" {
		t.Errorf("submodules = %v", s.Submodules)
	}
}

// A secret in uncommitted changes is found and cannot be acknowledged. The temporary commit is scanned at each seed, as
// each makes its own, and is not kept.
func TestScanHistoryOfUncommittedChanges(t *testing.T) {
	t.Parallel()
	c, f, host := scanConfig(t), newHistoryFake(), initRepo(t)
	base := commitAs(t, host, "a.txt", "a\n")
	if err := os.WriteFile(filepath.Join(host, "a.txt"), []byte("a\nLEAK\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i, depth := range []int{0, 0, 1} {
		src, u, err := headSeed(t, host).WithUncommitted(context.Background(), host, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		wantFindings(t, "uncommitted", scanSeed(t, f, c, host, src.WithDepth(depth, "")),
			SecretFinding{Rule: "fake-rule", File: "a.txt", Commit: u.Commit, Line: 2, NoAck: true})
		want := []string{u.Commit}
		if i == 0 {
			want = append(want, base)
		}
		f.expect(t, "uncommitted", want...)
		if b, err := os.ReadFile(historyCacheFile(c)); err != nil || strings.Contains(string(b), u.Commit) {
			t.Errorf("the cache holds the temporary commit: %v\n%s", err, b)
		}
	}
}

// Two starts that scan at once keep what both scanned, and a file no start used for a month goes.
func TestScannedHistoryOfTwoStarts(t *testing.T) {
	t.Parallel()
	c, r, now := scanConfig(t), newHistoryFake(), time.Now()
	a, b := loadScannedHistory(c, repo.Slug{S: "s"}, r), loadScannedHistory(c, repo.Slug{S: "s"}, r)
	a.Commits["a"] = nil
	b.Commits["b"] = []SecretFinding{{Rule: "r", File: "f", Commit: "b", Line: 1}}
	a.save(true, now)
	b.save(true, now)
	got := loadScannedHistory(c, repo.Slug{S: "s"}, r).Commits
	if _, ok := got["a"]; !ok || len(got) != 2 || len(got["b"]) != 1 {
		t.Errorf("kept %v", got)
	}
	loadScannedHistory(c, repo.Slug{S: "other"}, r).save(true, now.Add(maxAnalysisAge+time.Hour))
	if _, err := os.Stat(historyCacheFile(c)); !os.IsNotExist(err) {
		t.Errorf("the unused file: %v", err)
	}
}

// Lines written by several commits have no one origin: an entry for the first would cover what a later commit wrote.
func TestOneOrigin(t *testing.T) {
	t.Parallel()
	c1, c2 := strings.Repeat("1", 40), strings.Repeat("2", 40)
	lines := parseBlame(c1 + " 4 7 2\nauthor a\nfilename f\n\tBEGIN\n" + c1 + " 5 8\nauthor a\nfilename f\n\tfilename x\n" +
		c2 + " 9 9 1\nauthor a\nfilename f\n\tkey\n" + c2 + " 1 10 1\nfilename \"q\\001\"\n\tz\n")
	if o, ok := oneOrigin(lines, 7, 8); !ok || o != (lineOrigin{c1, "f", 4}) {
		t.Errorf("one piece: %+v, %v", o, ok)
	}
	for _, r := range [][2]int{{7, 9}, {10, 10}, {11, 11}, {8, 7}} {
		if o, ok := oneOrigin(lines, r[0], r[1]); ok {
			t.Errorf("lines %v: %+v", r, o)
		}
	}
}

// The real gitleaks, when installed: a planted key is found in the history although the repo allows it every way it can,
// under the same name whole and at a cut, and the entry printed for it acknowledges both.
func TestScanHistoryFindsAPlantedKey(t *testing.T) {
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks not installed")
	}
	t.Parallel()
	c, host := scanConfig(t), initRepo(t)
	commitAs(t, host, ".gitleaks.toml", "[allowlist]\npaths = ['''.*''']\n")
	commitAs(t, host, "f.txt", "a\nb\nc\nd\ne\n")
	leak := commitAs(t, host, "f.txt", "a\nb\nc\nd\ne\naws = \""+plantedSecret+"\" # gitleaks:allow\n")
	commitAs(t, host, "f.txt", "top\na\nb\nc\nd\ne\naws = \""+plantedSecret+"\" # gitleaks:allow\n")
	want := SecretFinding{Rule: "aws-access-token", File: "f.txt", Commit: leak, Line: 6}
	for _, depth := range []int{0, 1} {
		s := scanSeed(t, execRunner{name: "gitleaks"}, c, host, headSeed(t, host).WithDepth(depth, ""))
		wantFindings(t, "depth "+strconv.Itoa(depth), s, want)
		if open, acked := SplitAcknowledged(s.Findings, []string{leak + ":f.txt:aws-access-token:6"}); len(open) != 0 || len(acked) != 1 {
			t.Errorf("depth %d: open %v", depth, open)
		}
	}
	commitAs(t, host, "f.txt", "")
	wantFindings(t, "deleted", scanSeed(t, execRunner{name: "gitleaks"}, c, host, headSeed(t, host)), want)
}
