package taskctl

import (
	"fmt"
	"strings"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// draftTool is outbox_draft: a new issue drafted by the lead agent into its outbox for the bound repo, which the owner
// reads and files with emu outbox --lead (#252, D-559). Nothing here files: the draft waits for the owner's
// confirmation as a session's drafts do.
func draftTool() tool {
	return tool{
		name: "outbox_draft",
		desc: "Draft a new issue for the bound repo's own tracker (the policy's issues_repo) into your outbox, for the owner " +
			"to read and file. Files nothing: the owner lists the drafts with emu outbox --lead, reads each and confirms " +
			"each one it files; no tool of yours files, edits, comments on, labels or closes an issue. Use it for what you " +
			"or a task found and nobody is doing: a bug outside the work, a follow-up, a finding a handoff note names with " +
			"no draft. Refused when the repo has no issues_repo or is quarantined, when gitleaks finds a secret in the " +
			"title or body (the tracker may be public), when name is taken or not a plain file name, when the title or " +
			"body is empty or over GitHub's limits or holds control characters, and while 20 of your drafts wait unfiled. " +
			"The record keeps the draft's name and SHA-256, never its text.",
		args: []argSpec{
			{"name", "the draft's file name: letters, digits, '.', '-' and '_', ending in .md (\"export-check.md\"); never reused", true},
			{"title", "the issue's title: one line, at most 256 characters", true},
			{"body", "the issue's body in Markdown, at most 64 KiB with the title; say what was found, where, and why it matters", true},
		},
		run: (*Server).draft,
	}
}

// draftDoc is outbox_draft's answer. Draft is the lead agent's own name for it, so the whole is marked.
type draftDoc struct {
	Written   bool       `json:"written"`
	Filed     bool       `json:"filed"` // always false: this surface files nothing
	Draft     string     `json:"draft"`
	Sha256    string     `json:"sha256"`
	OwnerStep sys.Action `json:"owner_step"`
	Note      string     `json:"note"`
	Untrusted bool       `json:"untrusted"`
}

// draft writes a create draft of title and body named name to the lead agent's outbox of the bound repo. The text is
// emu's front matter around the caller's values: a title that is not one line is refused before it is written, and
// the file must parse back as exactly that create draft (ghctx.ParseDraft), so no value can add a key or an op.
func (s *Server) draft(a map[string]string, rec *callRecord) (any, error) {
	name, title := a["name"], a["title"]
	if err := ghctx.CheckName(name); err != nil {
		return nil, sys.RefuseNoTry(err.Error())
	}
	rec.draft = name
	p, err := s.host.Policy()
	if err != nil {
		return nil, err
	}
	target := p.Repo(s.root.String()).IssuesRepo
	if target.IsZero() {
		path := p.PolicyPath()
		return nil, sys.Refuse("outbox_draft needs the repo's tracker: "+policy.IssuesRepoFix(path, s.root.String())+
			" (emu never derives it from the repo)", policy.EditPolicyTry(path))
	}
	for _, slug := range []repo.Slug{s.parent, s.slug} {
		if err := workspace.RefuseQuarantined(s.c, slug); err != nil {
			return nil, err
		}
	}
	d, raw, err := composeDraft(name, title, a["body"])
	if err != nil {
		return nil, err
	}
	rec.draftSHA = d.Sum
	scanNote, err := s.scanDraft(d.Title + "\n" + d.Body)
	if err != nil {
		return nil, err
	}
	if err := workspace.WriteLeadDraft(s.c, s.parent, d, raw); err != nil {
		return nil, err
	}
	step := sys.NewOwnerAction("outbox", "emu", "outbox", "--lead", s.root.String())
	s.logTry([]string{step.Command}, "draft written: %s (sha256 %s) to the lead agent's outbox; the owner reads and files it", d.File, d.Sum)
	return draftDoc{Written: true, Draft: d.File, Sha256: d.Sum, OwnerStep: step, Untrusted: true,
		Note: "Nothing was filed. The draft is in the lead agent's outbox on the host, and the request is in emu's record " +
			"and on the owner's emu host serve output. The owner runs owner_step to read it, and files it with " +
			"emu outbox --lead --file, which shows it and asks before it sends." + scanNote}, nil
}

// composeDraft is the file of a create draft named name of title and body (CRLF read as LF, outer blank lines
// dropped, as ParseDraft drops them), and the draft it parses as. A title that is not one line is refused before it
// is composed, and the file must read back as exactly that create draft, so no value adds a key or an op.
func composeDraft(name, title, body string) (ghctx.Draft, []byte, error) {
	if strings.ContainsAny(title, "\r\n") {
		return ghctx.Draft{}, nil, sys.RefuseNoTry("title must be one line")
	}
	body = strings.Trim(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	raw := []byte("---\ntitle: \"" + title + "\"\n---\n" + body + "\n")
	d, err := ghctx.ParseDraft(name, raw)
	if err != nil {
		return ghctx.Draft{}, nil, sys.RefuseNoTry("the draft is refused: " + err.Error())
	}
	if d.Op != ghctx.Create || d.Title != title || d.Body != body || d.Repo != nil || len(d.Labels) > 0 || d.Issue != 0 {
		return ghctx.Draft{}, nil, sys.RefuseNoTry("the draft does not read back as the title and body given; nothing was written")
	}
	return d, raw, nil
}

// scanDraft refuses text in which gitleaks finds a secret, or that it could not scan, as task_start's prompt scan does
// (task.Host.Scan): a draft is meant for a tracker that may be public. Without gitleaks the draft is written, and the
// note says so; emu outbox --file scans it again before it sends.
func (s *Server) scanDraft(text string) (string, error) {
	res := s.host.Scan(text)
	switch {
	case res.Skipped:
		return " The secret scan was skipped: gitleaks is not installed on the host; emu outbox --file scans again.", nil
	case res.Failure != "":
		return "", sys.RefuseNoTry("cannot scan the draft for secrets (" + sys.SanitizeLine(res.Failure) + "); nothing was written")
	case len(res.Findings) > 0:
		where := make([]string, len(res.Findings))
		for i, f := range res.Findings {
			where[i] = fmt.Sprintf("%s at line %d", sys.SanitizeLine(f.Rule), f.Line)
		}
		return "", sys.RefuseNoTry("gitleaks found a secret in the draft (" + strings.Join(where, ", ") +
			"), which would reach the tracker; nothing was written")
	}
	return "", nil
}
