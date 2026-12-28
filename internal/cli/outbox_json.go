package cli

import (
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/sys"
)

// outboxDoc is one route's outbox in `emu outbox --json`. Task is "" for the repo's own outbox, IssuesRepo "" when
// unset, Route "" when the workspace has state on one route only.
type outboxDoc struct {
	Repo string `json:"repo"`
	Task string `json:"task"`
	// WorkspaceName is the named workspace whose HOME holds the drafts; "" for the repo's own and a task's.
	WorkspaceName string `json:"workspace_name"`
	// Lead is true for the lead agent's outbox (emu outbox --lead, D-559): drafts the lead agent wrote with
	// outbox_draft, not a session.
	Lead       bool   `json:"lead"`
	Route      string `json:"route"`
	Dir        string `json:"dir"`
	IssuesRepo string `json:"issues_repo"`
	// Visibility is the issues_repo's PUBLIC, PRIVATE or INTERNAL as gh reports it; "" when unset or gh cannot say.
	Visibility string       `json:"visibility"`
	Drafts     []draftDoc   `json:"drafts"`
	Refused    []refusedDoc `json:"refused"`
	Skipped    int          `json:"skipped"`
	// Reviewed is the digest --file --yes --reviewed takes: one over the (name, sha256) pairs of the ready drafts; "" with none.
	Reviewed string `json:"reviewed"`
	// AllowedActions are the commands next valid for the outbox: file when a draft is ready and filing is not refused
	// (it confirms each draft at a terminal; the override --yes is never listed). Empty otherwise.
	AllowedActions []sys.Action `json:"allowed_actions"`
}

// draftDoc is one draft. Issue is 0 for create. Untrusted is always true: File, Title, Labels and Body are the
// session's text, sanitized as the text listing shows them.
type draftDoc struct {
	File   string   `json:"file"`
	Op     string   `json:"op"`
	Issue  int      `json:"issue"`
	Title  string   `json:"title"`
	Labels []string `json:"labels"`
	Body   string   `json:"body"`
	Status string   `json:"status"`
	Detail string   `json:"detail"`
	Sha256 string   `json:"sha256"`
	// SecretScan is the gitleaks scan --file runs: clean, flagged (--file refuses the draft), failed or skipped
	// (gitleaks is not installed); SecretDetail names the rules and places, never values.
	SecretScan   string `json:"secret_scan"`
	SecretDetail string `json:"secret_detail"`
	Untrusted    bool   `json:"untrusted"`
}

// refusedDoc is a draft emu refused to read; Name is the session's file name, quoted.
type refusedDoc struct {
	Name      string `json:"name"`
	Reason    string `json:"reason"`
	Untrusted bool   `json:"untrusted"`
}

func (ob outbox) doc() outboxDoc {
	d := outboxDoc{Repo: ob.root.String(), WorkspaceName: ob.name.String(), Route: ob.route, Dir: ob.dir, Drafts: make([]draftDoc, 0, len(ob.drafts)),
		Refused: make([]refusedDoc, 0, len(ob.refused)), Skipped: ob.skipped, AllowedActions: ob.actions()}
	if ob.task != nil {
		d.Task = ob.task.String()
	}
	d.Lead = ob.lead
	if !ob.target.IsZero() {
		d.IssuesRepo = ob.target.String()
		d.Visibility = ob.vis
	}
	for _, dr := range ob.drafts {
		status, detail := ghctx.Status(dr, ob.target, ob.filed)
		labels := make([]string, len(dr.Labels))
		for i, l := range dr.Labels {
			labels[i] = sys.Sanitize(l)
		}
		d.Drafts = append(d.Drafts, draftDoc{File: dr.File, Op: string(dr.Op), Issue: dr.Issue, Title: sys.Sanitize(dr.Title),
			Labels: labels, Body: sys.Sanitize(dr.Body), Status: status, Detail: sys.Sanitize(detail), Sha256: dr.Sum, Untrusted: true,
			SecretScan: ob.scans[dr.File].state, SecretDetail: sys.Sanitize(ob.scans[dr.File].why)})
	}
	if ready := ob.ready(); len(ready) > 0 {
		d.Reviewed = ghctx.ReviewDigest(ready)
	}
	for _, r := range ob.refused {
		d.Refused = append(d.Refused, refusedDoc{Name: r.Name, Reason: r.Reason, Untrusted: true})
	}
	return d
}

// actions is what a lead agent may run next on the outbox: --file, only while a draft is ready and refuseFiling
// does not stop it. Never --yes, --sum, --reviewed or --accept-secret, which are overrides or hand a program the way
// past a review.
func (ob outbox) actions() []sys.Action {
	if ob.refuseFiling() != nil || len(ob.ready()) == 0 {
		return []sys.Action{}
	}
	return []sys.Action{ob.command("file", "--file")}
}
