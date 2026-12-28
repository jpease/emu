package importer

import (
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// LandDoc is `emu land --json`, written when a landing happened, an interrupted one was dealt with, or emu land with
// no --branch found nothing to land, and not for a refusal, which prints only its message on stderr. Landed holds each
// commit that landed, in order, even when a series then stopped (Stopped says where) and emu land exits 1. Recovery is
// what emu land did first about a landing an earlier emu land left unfinished. Pushed is what emu land --push pushed.
// LeftOut is each branch emu land with no --branch left out of the series it planned, [] otherwise. PRDraft is the
// pull request draft written once a series of two or more commits landed whole (DraftPR), with the git push and gh pr
// create the owner runs; PRDraftError says why a draft that should have been written was not ("" otherwise), which
// fails nothing. Nothing else is pushed, so AllowedActions is [] (git push stays the owner's, and the pull request is
// the owner's to open). Branch names and the messages quoting them are the session's: every string passes
// sys.SanitizeLine and the document is marked "untrusted": true.
type LandDoc struct {
	Repo     string       `json:"repo"`
	Into     string       `json:"into"` // the checked-out branch the commits landed in; "" when only a journal was dealt with
	Landed   []LandedDoc  `json:"landed"`
	Pushed   *PushedDoc   `json:"pushed"`  // null unless emu land --push pushed (or found pushed) the commit
	Stopped  *StoppedDoc  `json:"stopped"` // null unless a series stopped
	Recovery *RecoveryDoc `json:"recovery"`
	// CombinedVerify is the verify result of the tree a confirmed series of two or more commits leaves, as the window
	// showed it (VerifyCombined); null for a single landing, a push and a journal dealt with alone.
	CombinedVerify *CombinedVerifyDoc `json:"combined_verify"`
	LeftOut        []LeftOutDoc       `json:"left_out"`
	PRDraft        *PRDraftDoc        `json:"pr_draft"` // null unless a series of two or more commits landed whole
	PRDraftError   string             `json:"pr_draft_error"`
	AllowedActions []sys.Action       `json:"allowed_actions"`
	Untrusted      bool               `json:"untrusted"`
}

// LandedDoc is one landing: Mode is merge or apply. Result is the checked-out branch's commit after a merge, null for
// an apply, which stages the changes and leaves HEAD where it was.
type LandedDoc struct {
	Branch string `json:"branch"`
	Task   string `json:"task"` // "" for the repo's own workspace and a named one
	// WorkspaceName is the named workspace the commit came from; "" for the repo's own and a task's.
	WorkspaceName string  `json:"workspace_name"`
	Commit        string  `json:"commit"`
	Mode          string  `json:"mode"`
	Result        *string `json:"result"`
	Untrusted     bool    `json:"untrusted"` // Branch is the session's
}

// CombinedVerifyDoc is the verify result of a series' combined tree: Tree is the tree the last commit leaves, Result
// passed, flagged or not_run as a branch's verify_result, and Verify the detail as emu review --json shows a branch's,
// with its base, the checked-out branch's tip, in verify.base. verify.commit is a stand-in commit with that tree that
// no ref holds. Its output is what the command printed: untrusted.
type CombinedVerifyDoc struct {
	Tree   string    `json:"tree"`
	Result string    `json:"result"`
	Verify VerifyDoc `json:"verify"`
}

// combinedDoc is p's combined verify result as LandDoc carries it; nil when p has none.
func combinedDoc(p LandPlan) *CombinedVerifyDoc {
	if p.CombinedVerify == nil {
		return nil
	}
	return &CombinedVerifyDoc{Tree: p.Confirmation.Tree, Result: verifyClass(p.CombinedVerify), Verify: verifyDoc(p.CombinedVerify)}
}

// StoppedDoc is the commit a series stopped at: Position of Of, 1-based, and the commits after it that were not tried.
type StoppedDoc struct {
	Branch       string        `json:"branch"`
	Commit       string        `json:"commit"`
	Position     int           `json:"position"`
	Of           int           `json:"of"`
	NotAttempted []NotTriedDoc `json:"not_attempted"`
	Untrusted    bool          `json:"untrusted"`
}

// NotTriedDoc is a commit of a stopped series that was not attempted.
type NotTriedDoc struct {
	Branch string `json:"branch"`
	Commit string `json:"commit"`
}

// newLandDoc is the empty document of a landing into into at repo.
func newLandDoc(repo, into string) LandDoc {
	return LandDoc{Repo: repo, Into: sys.SanitizeLine(into), Landed: []LandedDoc{}, LeftOut: []LeftOutDoc{}, AllowedActions: []sys.Action{}, Untrusted: true}
}

// NewLandDoc is the document of an emu land that has landed nothing yet.
func NewLandDoc(repo string) LandDoc { return newLandDoc(repo, "") }

func landedDoc(j LandJournal) LandedDoc {
	d := LandedDoc{Branch: sys.SanitizeLine(j.Branch), Task: sys.SanitizeLine(j.Task), WorkspaceName: j.target().name().String(), Commit: j.Commit, Mode: j.Mode, Untrusted: true}
	if j.Mode != workspace.LandApply {
		r := j.Result
		d.Result = &r
	}
	return d
}

func stoppedDoc(p LandPlan, i int) *StoppedDoc {
	s := p.Steps[i]
	d := &StoppedDoc{Branch: sys.SanitizeLine(s.Target.Branch), Commit: s.Commit, Position: i + 1, Of: len(p.Steps), NotAttempted: []NotTriedDoc{}, Untrusted: true}
	for _, r := range p.Steps[i+1:] {
		d.NotAttempted = append(d.NotAttempted, NotTriedDoc{sys.SanitizeLine(r.Target.Branch), r.Commit})
	}
	return d
}
