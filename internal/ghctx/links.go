package ghctx

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// linksQuery reads what gh issue view's JSON lacks: who wrote each sub-issue and where it lives, and the blockers of
// the issue and of each sub-issue. GitHub allows an issue 100 sub-issues, so one page holds them all.
const linksQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){issue(number:$number){` +
	`blockedBy(first:50){totalCount nodes{number state repository{nameWithOwner}}} ` +
	`subIssues(first:100){totalCount nodes{number title state authorAssociation repository{nameWithOwner} ` +
	`blockedBy(first:20){totalCount nodes{number state repository{nameWithOwner}}}}}}}}`

type ghBlocker struct {
	Number     int
	State      string
	Repository struct{ NameWithOwner string }
}

type ghBlockers struct {
	TotalCount int
	Nodes      []ghBlocker
}

type ghSubIssue struct {
	Number            int
	Title, State      string
	AuthorAssociation string
	Repository        struct{ NameWithOwner string }
	BlockedBy         *ghBlockers
}

// viewIssue is view for an issue, with its links. The sub-issues come from the links query alone, so the titles that
// are rendered are the ones strangersOf attributed. A links query that fails leaves gh's list with Linked false, whose
// authors and blockers are unknown: an attended run still stages it, and strangersOf refuses it.
func viewIssue(ctx context.Context, gh Runner, r Repo, n int) (ghItem, error) {
	it, err := view(ctx, gh, "issue", r, n, issueFields)
	if err != nil {
		return ghItem{}, err
	}
	out, err := gh.Run(ctx, nil, "api", "graphql", "-f", "query="+linksQuery, "-f", "owner="+r.Owner, "-f", "name="+r.Name,
		"-F", "number="+strconv.Itoa(n))
	if err != nil {
		return it, nil
	}
	var doc struct {
		Data struct {
			Repository struct {
				Issue *struct {
					BlockedBy *ghBlockers
					SubIssues *ghSubIssues
				}
			}
		}
	}
	if json.Unmarshal(out, &doc) != nil {
		return it, nil
	}
	links := doc.Data.Repository.Issue
	if links == nil || links.BlockedBy == nil || links.SubIssues == nil {
		return it, nil
	}
	it.BlockedBy, it.SubIssues, it.Linked = links.BlockedBy, links.SubIssues, true
	return it, nil
}

// inRepo reports whether nameWithOwner, as GitHub gives it, is r. GitHub states an author's association with the
// repository that holds the issue, so an outsider is the OWNER of a sub-issue in a repository of their own.
func inRepo(nameWithOwner string, r Repo) bool { return strings.EqualFold(nameWithOwner, r.String()) }

// blockersText lists b by number and state alone: a blocker's title is another issue's text, which nothing here
// attributes. openOnly leaves out the closed ones.
func blockersText(b *ghBlockers, r Repo, openOnly bool) string {
	if b == nil {
		return "unknown"
	}
	var parts []string
	for _, n := range b.Nodes {
		if openOnly && n.State == "CLOSED" {
			continue
		}
		name := "#" + strconv.Itoa(n.Number)
		if !inRepo(n.Repository.NameWithOwner, r) {
			name = "an issue in another repository"
		}
		parts = append(parts, name+" ("+line(n.State)+")")
	}
	if more := b.TotalCount - len(b.Nodes); more > 0 {
		parts = append(parts, fmt.Sprintf("%d more not returned by GitHub", more))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}
