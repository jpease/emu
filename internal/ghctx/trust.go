package ghctx

import (
	"context"
	"fmt"
	"slices"
)

// trustedAssociations are the author_association values of people with a role in the repository: its owner, an
// organization's members and invited collaborators. Anyone else (CONTRIBUTOR, NONE, a value gh did not give) is a
// stranger as far as a public tracker's rule goes.
var trustedAssociations = []string{"OWNER", "MEMBER", "COLLABORATOR"}

// IssuesOnly reports a request for numbered issues alone. Only such a request can have every part of its text
// attributed to an author (--pr adds branch names and the commits behind them, --issues carries no association), so
// only it can be let through a public tracker's rule on who wrote it.
func (q Request) IssuesOnly() bool { return len(q.Issues) > 0 && len(q.PRs) == 0 && !q.List }

// association is how a stranger's part names its author's association: a value from GitHub's list, else "unknown", so
// a refusal quotes nothing the author wrote (no login, title or text).
func association(a string) string {
	if slices.Contains(associations, a) {
		return a
	}
	return "unknown"
}

// strangersOf names each part of issue it of r that someone other than an owner, member or collaborator of r wrote, or
// that emu cannot attribute: the issue, each comment, and each sub-issue, whose title the text holds. A sub-issue in
// another repository counts as a stranger's, since its author's association is with that repository. The words are
// emu's own, with numbers and a value from GitHub's list of associations, so they are safe to show a host agent. Empty
// when every part is by a trusted author.
func strangersOf(r Repo, it ghItem) []string {
	var out []string
	if !slices.Contains(trustedAssociations, it.AuthorAssociation) {
		out = append(out, fmt.Sprintf("issue #%d is by an author associated as %s", it.Number, association(it.AuthorAssociation)))
	}
	for i, c := range it.Comments {
		if !slices.Contains(trustedAssociations, c.AuthorAssociation) {
			out = append(out, fmt.Sprintf("comment %d of issue #%d is by an author associated as %s", i+1, it.Number, association(c.AuthorAssociation)))
		}
	}
	return append(out, strangeSubIssues(r, it)...)
}

func strangeSubIssues(r Repo, it ghItem) []string {
	if it.SubIssues == nil {
		return nil
	}
	if !it.Linked {
		if it.SubIssues.TotalCount == 0 && len(it.SubIssues.Nodes) == 0 {
			return nil
		}
		return []string{fmt.Sprintf("GitHub did not say who wrote the sub-issues of issue #%d", it.Number)}
	}
	var out []string
	missing := it.SubIssues.TotalCount - len(it.SubIssues.Nodes)
	for _, s := range it.SubIssues.Nodes {
		switch {
		case s.Number == 0: // null: one the host's gh login may not read
			missing++
		case !inRepo(s.Repository.NameWithOwner, r):
			out = append(out, fmt.Sprintf("sub-issue #%d of issue #%d is in another repository", s.Number, it.Number))
		case !slices.Contains(trustedAssociations, s.AuthorAssociation):
			out = append(out, fmt.Sprintf("sub-issue #%d of issue #%d is by an author associated as %s", s.Number, it.Number, association(s.AuthorAssociation)))
		}
	}
	if missing > 0 {
		out = append(out, fmt.Sprintf("GitHub did not return %d of the sub-issues of issue #%d", missing, it.Number))
	}
	return out
}

// Strangers is strangersOf for issues nums of r, fetched as Fetch does and not rendered: what a task's start reads to
// decide before any session exists. Fetch reports the same of what it stages.
func Strangers(ctx context.Context, gh Runner, r Repo, nums []int) ([]string, error) {
	var out []string
	for _, n := range nums {
		it, err := viewIssue(ctx, gh, r, n)
		if err != nil {
			return nil, err
		}
		out = append(out, strangersOf(r, it)...)
	}
	return out, nil
}
