package importer

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

func TestFetchArgs(t *testing.T) {
	t.Parallel()
	base := []string{"-c", "transfer.fsckObjects=true", "-c", "fetch.unpackLimit=1", "fetch", "--quiet", "--no-tags", "--no-recurse-submodules",
		"--no-write-fetch-head", "--stdin", "/b"}
	if got := fetchArgs("/b"); !reflect.DeepEqual(got, base) {
		t.Errorf("fetchArgs = %q, want %q", got, base)
	}
	if got, want := fetchInput([]head{{branch: "main"}, {branch: "feat/a"}}), "refs/heads/main\nrefs/heads/feat/a\n"; got != want {
		t.Errorf("fetchInput = %q, want %q", got, want)
	}
}

func TestBranchReport(t *testing.T) {
	t.Parallel()
	block := verdict{block: []flag{{path: ".claude/settings.json", why: "agent config"}}}
	review := verdict{review: []flag{{path: "Makefile", why: "build, CI or toolchain"}}}
	for _, tc := range []struct {
		name string
		r    branchReport
		want string
	}{
		{"no stat", branchReport{branch: "main", cur: "dev", count: "2\n"}, "== main: 2 commits ahead of dev\n"},
		{"unknown count", branchReport{branch: "main", cur: "HEAD", count: "?"}, "== main: ? commits ahead of HEAD\n"},
		{"stat tail", branchReport{branch: "f", cur: "main", count: "1", hasStat: true, stat: "a | 1\nb | 1\nc | 1\n 3 files changed\n"},
			"== f: 1 commits ahead of main\n   b | 1\n   c | 1\n    3 files changed\n"},
		{"empty stat", branchReport{branch: "f", cur: "main", count: "0", hasStat: true}, "== f: 0 commits ahead of main\n   \n"},
		{"block", branchReport{branch: "f", cur: "main", count: "1", v: block},
			"== f: 1 commits ahead of main\n   HOOKS AND AGENT CONFIG (run on commit, merge or agent start):\n     .claude/settings.json  (agent config)\n"},
		{"review", branchReport{branch: "f", cur: "main", count: "1", v: review},
			"== f: 1 commits ahead of main\n   REVIEW BEFORE BUILDING (executes on the host):\n     Makefile  (build, CI or toolchain)\n"},
	} {
		if got := tc.r.String(); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRefScripts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		got, want string
	}{
		{deleteRefsScript(nil), ""},
		{deleteRefsScript([]string{"refs/agent/s/a", "refs/agent/s/b"}), "delete refs/agent/s/a\ndelete refs/agent/s/b\n"},
		{updateRefsScript("refs/agent/s", nil), ""},
		{updateRefsScript("refs/agent/s", []head{{branch: "main", sha: "abc"}, {branch: "f/a", sha: "def"}}),
			"update refs/agent/s/main abc\nupdate refs/agent/s/f/a def\n"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

func TestBlockedText(t *testing.T) {
	t.Parallel()
	got := blockedText("/r", []head{{branch: "f", sha: "abc"}}, "")
	want := "Nothing imported. Review the blocked branches:\n" +
		"  git -C " + sys.ShellQuote("/r") + " log -p --root --diff-merges=separate --ignore-submodules=none --text --no-ext-diff --no-textconv HEAD..abc    # f\n"
	if got != want {
		t.Errorf("blockedText = %q, want %q", got, want)
	}
}

func TestImportedText(t *testing.T) {
	t.Parallel()
	full := strings.Repeat("ab", 20)
	for _, tc := range []struct {
		name   string
		s      headState
		notice bool
	}{
		{"on a branch", headState{}, false},
		{"detached", parseHeadState([]head{{branch: DetachedBranch}}), true},
	} {
		got := importedText("/r", "refs/agent/s", "  agent/s/main  abc  msg\n", scope{}, tc.s, []head{{branch: "main", sha: full}}, "moved main: 111111111111..abc\n", nil)
		if !strings.HasPrefix(got, "Imported branches (nothing checked out or merged):\n  agent/s/main  abc  msg\n") {
			t.Errorf("%s: refs not listed first: %q", tc.name, got)
		}
		if msg := tc.s.notice("refs/agent/s"); (msg != "") != tc.notice || !strings.Contains(got, msg+"\n\nEvery imported commit") {
			t.Errorf("%s: notice %q misplaced in %q", tc.name, msg, got)
		}
		if want := "Merge:   git -C " + sys.ShellQuote("/r") + " -c core.hooksPath=/dev/null merge " + full + "    # refs/agent/s/main"; !strings.Contains(got, want) {
			t.Errorf("%s: merge line is not pinned to the full commit: %q", tc.name, got)
		}
		land := "Land:    emu land --branch main " + sys.ShellQuote("/r")
		if !landAvailable {
			if strings.Contains(got, "Land:") {
				t.Errorf("%s: land line on a host without emu-confirm: %q", tc.name, got)
			}
		} else if !strings.Contains(got, land) || strings.Index(got, land) > strings.Index(got, "Merge:") {
			t.Errorf("%s: no land line before the merge alternative: %q", tc.name, got)
		}
		if want := "Review:  emu review --branch main " + sys.ShellQuote("/r") + "    (diff"; !strings.Contains(got, want) || strings.Contains(got, "<branch>") {
			t.Errorf("%s: no runnable review line for the branch: %q", tc.name, got)
		}
		if strings.Contains(got, "/<branch>") {
			t.Errorf("%s: merge by ref name: %q", tc.name, got)
		}
		if !strings.Contains(got, "moved main: 111111111111..abc\n") {
			t.Errorf("%s: no move note: %q", tc.name, got)
		}
		if !strings.HasSuffix(got, "Hooks off: otherwise the merge may run the agent's hooks.\n") {
			t.Errorf("%s: missing merge advice: %q", tc.name, got)
		}
	}
}

func TestBlockCauseReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		c       blockCause
		want    []string
		notWant []string
	}{
		{"risky only", blockCause{risky: true}, []string{"hooks or agent config", "--accept-risky"}, []string{"secret"}},
		{"failed scan", blockCause{secret: true}, []string{"secret scan", "--accept-secrets"}, []string{"hooks", "agent config", "--accept-risky", "acknowledged_secrets"}},
		{"findings", blockCause{secret: true, listable: true}, []string{"secret scan", "--accept-secrets", "acknowledged_secrets"}, []string{"--accept-risky"}},
		{"context", blockCause{context: true}, []string{"context path", "--accept-risky"}, []string{"secret"}},
		{"context and secret", blockCause{context: true, secret: true}, []string{"context path", "secret scan", "--accept-risky --accept-secrets"}, nil},
		{"both", blockCause{risky: true, secret: true}, []string{"hooks or agent config", "secret scan", "--accept-risky --accept-secrets"}, nil},
	} {
		got := tc.c.reason()
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", tc.name, got, w)
			}
		}
		for _, w := range tc.notWant {
			if strings.Contains(got, w) {
				t.Errorf("%s: %q contains %q", tc.name, got, w)
			}
		}
	}
}

func TestSnapshotChanges(t *testing.T) {
	t.Parallel()
	old := strings.Repeat("a", 40)
	mid := strings.Repeat("b", 40)
	nu := strings.Repeat("c", 40)
	s := refSnapshot{"keep": old, "move": old, "gone": mid, "feat/x": mid}
	cs := s.changesTo([]head{{branch: "keep", sha: old}, {branch: "move", sha: nu}, {branch: "fresh", sha: nu}, {branch: "feat/x", sha: mid}})
	want := "removed gone (was " + mid[:12] + ")\nmoved move: " + old[:12] + ".." + nu[:12] + "\n"
	if got := changesText(cs); got != want {
		t.Errorf("changesText = %q, want %q", got, want)
	}
	if got := changesText(refSnapshot{}.changesTo([]head{{branch: "a", sha: nu}})); got != "" {
		t.Errorf("a new ref is no change: %q", got)
	}
}

func TestReviewedRecord(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "reviewed", "s.json")
	if loadReviewed(path) != nil {
		t.Fatal("record before any write")
	}
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	saveReviewed(path, "feat", a, time.Now())
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("record mode: %v, %v", st, err)
	}
	saveReviewed(path, "other", b, time.Now()) // another branch keeps feat's entry
	r := loadReviewed(path)
	if r == nil || r.reviewedSHA("feat") != a || r.reviewedSHA("other") != b {
		t.Fatalf("record = %+v", r)
	}
	if got := r.movedNotice("feat", a); got != "" {
		t.Errorf("unmoved tip noticed: %q", got)
	}
	if got := r.movedNotice("other", b); got != "" {
		t.Errorf("unmoved other branch noticed: %q", got)
	}
	if got := r.movedNotice("third", b); got != "" {
		t.Errorf("unrecorded branch noticed: %q", got)
	}
	if got, want := r.movedNotice("feat", b), "reviewed at "+a[:12]+"; tip is now "+b[:12]; !strings.Contains(got, want) {
		t.Errorf("notice = %q, want %q", got, want)
	}
}

func TestImportedTextLand(t *testing.T) {
	heads := []head{{branch: "main", sha: strings.Repeat("ab", 20)}, {branch: "we\x1b[31mird", sha: strings.Repeat("cd", 20)}}
	for _, avail := range []bool{true, false} {
		old := landAvailable
		landAvailable = avail
		got := importedText("/r", "refs/agent/s", "", scope{task: "fix"}, headState{}, heads, "", nil)
		landAvailable = old
		if want := "Land:    emu land --task fix --branch main /r"; strings.Contains(got, want) != avail {
			t.Errorf("available %v: land line for main wrong in %q", avail, got)
		}
		if strings.Count(got, "Land:") > 1 {
			t.Errorf("a branch whose name sanitizing changes got a land line: %q", got)
		}
		if !strings.Contains(got, "Review:  emu review --task fix --branch main /r") {
			t.Errorf("review line lacks --task: %q", got)
		}
		if !strings.Contains(got, " merge "+heads[1].sha) {
			t.Errorf("manual merge alternative missing: %q", got)
		}
	}
}

// The land line under a review follows the status: a branch that already landed, or whose action is withheld, gets none.
func TestReviewLandLineFollowsStatus(t *testing.T) {
	t.Parallel()
	if !landAvailable {
		t.Skip("no emu-confirm on this host")
	}
	open := head{branch: "main", status: &BranchStatus{AllowedActions: []sys.Action{ownScope.landAction("main", "/r")}}}
	landed := head{branch: "main", status: &BranchStatus{State: StateLanded, AllowedActions: []sys.Action{}}}
	if got := reviewLandLine(ownScope, "/r", open); !strings.HasPrefix(got, "Land:    emu land --branch main /r") {
		t.Errorf("open branch: %q", got)
	}
	if got := reviewLandLine(ownScope, "/r", landed); got != "" {
		t.Errorf("landed branch: %q", got)
	}
}
