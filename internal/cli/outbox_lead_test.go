package cli

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// writeLeadDraft puts a draft in the lead agent's outbox of slug, as the control surface's outbox_draft does.
func writeLeadDraft(t *testing.T, f taskOutbox, name, text string) ghctx.Draft {
	t.Helper()
	d, err := ghctx.ParseDraft(name, []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if err := workspace.WriteLeadDraft(f.c, f.parent, d, []byte(text)); err != nil {
		t.Fatal(err)
	}
	return d
}

// emu outbox --lead lists, shows and files the lead agent's drafts, marked as the lead's and apart from the repo's own
// and its tasks' outboxes: every command it names carries --lead, filing asks (or needs --yes with the reviewed
// checksum and the repo's unattended_overrides), and what was sent goes to the lead outbox's own record. A plain
// emu outbox of the repo says the lead left drafts and how to list them.
func TestOutboxLeadListsAndFilesTheLeadAgentsDrafts(t *testing.T) {
	f := newTaskOutbox(t)
	if obs, err := loadLeadOutbox(f.c, f.root); err != nil || len(obs) != 1 || len(obs[0].drafts) != 0 {
		t.Fatalf("an empty lead outbox: %+v, %v; want one outbox with no drafts", obs, err)
	}
	var note bytes.Buffer
	noteLeadDrafts(f.c, f.root, nil, &note)
	if note.Len() != 0 {
		t.Errorf("a note with no lead drafts: %q", note.String())
	}
	d := writeLeadDraft(t, f, "lead.md", "---\ntitle: \"Export check\"\n---\nThe export check exits 0.\n")

	noteLeadDrafts(f.c, f.root, nil, &note)
	if !strings.Contains(note.String(), "the lead agent left 1 draft(s) for "+f.root) || !strings.Contains(note.String(), "emu outbox --lead "+f.root) {
		t.Errorf("the repo's outbox note: %q", note.String())
	}
	note.Reset()
	noteLeadDrafts(f.c, f.root, &f.name, &note)
	if note.Len() != 0 {
		t.Errorf("a task's outbox notes the lead's drafts: %q", note.String())
	}

	obs, err := loadLeadOutbox(f.c, f.root)
	if err != nil || len(obs) != 1 {
		t.Fatalf("loadLeadOutbox: %d, %v", len(obs), err)
	}
	ob := obs[0]
	ob.scan = func(string) ghctx.ScanResult { return ghctx.ScanResult{} }
	var out bytes.Buffer
	ob.list(&out)
	if !strings.Contains(out.String(), "# outbox of the lead agent of "+f.root+" (") || !strings.Contains(out.String(), "ready    lead.md") {
		t.Errorf("list:\n%s", out.String())
	}
	doc := ob.doc()
	if !doc.Lead || doc.Task != "" || len(doc.AllowedActions) != 1 || doc.AllowedActions[0].Command != "emu outbox --file --lead "+f.root {
		t.Errorf("--json: lead %v, task %q, actions %+v", doc.Lead, doc.Task, doc.AllowedActions)
	}

	gh := &recordingGH{}
	ob.gh = gh
	var r sys.Refusal
	if err := ob.file(false, reviewedSet{}, quietConsole()); !errors.As(err, &r) || r.Try != "emu outbox --show lead.md --lead "+f.root || len(gh.created) != 0 {
		t.Errorf("--file without a terminal: %v, %d sent; want a refusal naming the lead's --show and nothing sent", err, len(gh.created))
	}
	if err := ob.file(true, reviewedSet{}, quietConsole()); err == nil || len(gh.created) != 0 {
		t.Errorf("--file --yes with nothing reviewed: %v, %d sent; want a refusal", err, len(gh.created))
	}
	if err := ob.file(true, reviewedSet{sums: map[string]string{d.File: d.Sum}}, quietConsole()); err != nil || len(gh.created) != 1 {
		t.Fatalf("--file --yes with the reviewed checksum: %v, %d sent; want the draft sent", err, len(gh.created))
	}
	if filed, err := ghctx.LoadFiled(workspace.LeadOutboxRecordPath(f.c, f.parent)); err != nil || filed[d.Sum] == "" {
		t.Errorf("the lead outbox's record = %v, %v; want the draft filed", filed, err)
	}
	if _, err := os.Stat(workspace.OutboxRecordPath(f.c, f.parent)); !os.IsNotExist(err) {
		t.Errorf("the repo's own record was written: %v", err)
	}
	again, err := loadLeadOutbox(f.c, f.root)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	again[0].list(&out)
	if !strings.Contains(out.String(), "filed    lead.md") {
		t.Errorf("after filing:\n%s", out.String())
	}
	note.Reset()
	noteLeadDrafts(f.c, f.root, nil, &note)
	if note.Len() != 0 {
		t.Errorf("a note with every lead draft filed: %q", note.String())
	}
	writeLeadDraft(t, f, "next.md", "---\ntitle: Next\n---\nb\n")
	noteLeadDrafts(f.c, f.root, nil, &note)
	if !strings.Contains(note.String(), "left 1 draft(s)") {
		t.Errorf("the note with one draft filed and one waiting: %q", note.String())
	}
}

// A lead draft that changed since the owner read it is not sent, and the error names the lead's outbox: the plain
// emu outbox lists other drafts.
func TestOutboxLeadChangedDraftNamesTheLeadOutbox(t *testing.T) {
	f := newTaskOutbox(t)
	d := writeLeadDraft(t, f, "lead.md", "---\ntitle: t\n---\nb\n")
	obs, err := loadLeadOutbox(f.c, f.root)
	if err != nil || len(obs) != 1 {
		t.Fatalf("loadLeadOutbox: %d, %v", len(obs), err)
	}
	ob, gh := obs[0], &recordingGH{}
	ob.gh, ob.scan = gh, func(string) ghctx.ScanResult { return ghctx.ScanResult{} }
	err = ob.file(true, reviewedSet{sums: map[string]string{d.File: strings.Repeat("0", 64)}}, quietConsole())
	if err == nil || len(gh.created) != 0 || !strings.Contains(err.Error(), "changed since review") ||
		!strings.Contains(err.Error(), "emu outbox --lead "+f.root) || !strings.Contains(err.Error(), "emu outbox --show NAME --lead "+f.root) {
		t.Errorf("--file --yes with another checksum: %v, %d sent; want nothing sent and the --lead commands", err, len(gh.created))
	}
}

// A quarantined repo's lead drafts are listed but not filed, and --json offers no file action; --lead and --task do
// not go together.
func TestOutboxLeadRefusals(t *testing.T) {
	f := newTaskOutbox(t)
	d := writeLeadDraft(t, f, "lead.md", "---\ntitle: t\n---\nb\n")
	if _, err := workspace.SetQuarantine(f.c, f.parent, repo.Path{Root: f.root}); err != nil {
		t.Fatal(err)
	}
	obs, err := loadLeadOutbox(f.c, f.root)
	if err != nil || len(obs) != 1 {
		t.Fatalf("loadLeadOutbox: %d, %v", len(obs), err)
	}
	ob := obs[0]
	gh := &recordingGH{}
	ob.gh, ob.scan = gh, func(string) ghctx.ScanResult { return ghctx.ScanResult{} }
	var r sys.Refusal
	if err := ob.file(true, reviewedSet{sums: map[string]string{d.File: d.Sum}}, quietConsole()); !errors.As(err, &r) ||
		!strings.Contains(r.What, "quarantined") || len(gh.created) != 0 {
		t.Errorf("--file --yes while quarantined: %v, %d sent; want the quarantine refusal", err, len(gh.created))
	}
	if acts := ob.doc().AllowedActions; len(acts) != 0 {
		t.Errorf("--json while quarantined offers %+v", acts)
	}
	var out bytes.Buffer
	ob.list(&out)
	if !strings.Contains(out.String(), "lead.md") {
		t.Errorf("listing while quarantined:\n%s", out.String())
	}

	if _, err := parseOutboxCommand([]string{"--lead", "--task", "x", f.root}); err == nil || !strings.Contains(err.Error(), "--lead and --task") {
		t.Errorf("--lead --task: %v; want a usage error", err)
	}
	if c, err := parseOutboxCommand([]string{"--lead", "--json", f.root}); err != nil || !c.(outboxCommand).lead {
		t.Errorf("--lead --json: %+v, %v", c, err)
	}
}
