package taskctl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/workspace"
)

// draftArgs is outbox_draft's arguments as one JSON object.
func draftArgs(name, title, body string) string {
	b, _ := json.Marshal(map[string]string{"name": name, "title": title, "body": body})
	return string(b)
}

// leadDrafts is the files in the bound repo's lead outbox.
func (f *fixture) leadDrafts(t *testing.T) []string {
	t.Helper()
	names, err := workspace.LeadDrafts(f.c, f.parent)
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// outbox_draft writes a create draft of exactly the title and body given to the lead agent's outbox of the bound
// repo, owner-only, and returns the owner's step; it files nothing. The record and the owner's log name the draft
// and its SHA-256, never its text. A body that looks like front matter stays body.
func TestOutboxDraftWritesADraftTheOwnerFiles(t *testing.T) {
	f := newFixture(t, false)
	f.setBoundPolicy(t, "issues_repo = \"acme/tracker\"\n")
	cl := f.dial(t)
	cl.initialize()
	title := `Export check: "wrong" exit code`
	body := "BODY-MARKER: the export check exits 0 on failure.\n\n---\nop: close\nissue: 1\n---\nSeen in task fix-login."
	doc := cl.ok("outbox_draft", draftArgs("export-check.md", title, body))
	if doc["written"] != true || doc["filed"] != false || doc["draft"] != "export-check.md" || doc["untrusted"] != true ||
		at(doc, "owner_step", "command") != "emu outbox --lead "+f.root || at(doc, "owner_step", "owner_step") != true {
		t.Fatalf("outbox_draft = %v", doc)
	}
	path := filepath.Join(workspace.LeadOutboxDir(f.c, f.parent), "export-check.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the draft's mode: %v %v; want 0600", fi.Mode(), err)
	}
	d, err := ghctx.ParseDraft("export-check.md", raw)
	if err != nil || d.Op != ghctx.Create || d.Title != title || d.Body != body || d.Issue != 0 || len(d.Labels) != 0 {
		t.Errorf("the written draft parses as %+v, %v; want a create of the title and body given", d, err)
	}
	if doc["sha256"] != d.Sum {
		t.Errorf("sha256 %v; want the file's %s", doc["sha256"], d.Sum)
	}
	evs, err := workspace.ReadRepoSessions(f.c, f.parent)
	if err != nil {
		t.Fatal(err)
	}
	var call *workspace.SessionEvent
	for i, e := range evs {
		if e.Call == "outbox_draft" {
			call = &evs[i]
		}
		if e.Event == workspace.EventOutbox {
			t.Errorf("outbox_draft filed something: %+v", e)
		}
	}
	if call == nil || call.Draft != "export-check.md" || call.DraftSHA256 != d.Sum || call.Error != "" {
		t.Errorf("the call line %+v; want the draft's name and SHA-256", call)
	}
	rec, err := os.ReadFile(workspace.SessionsPath(f.c))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rec, []byte("BODY-MARKER")) {
		t.Error("the session record holds the draft's text")
	}
	if l := f.log.String(); !strings.Contains(l, "draft written: export-check.md") || !strings.Contains(l, "emu outbox --lead") {
		t.Errorf("the owner's log lacks the draft:\n%s", l)
	}
}

// outbox_draft writes nothing for a repo with no issues_repo or a quarantined one, a name that is not a plain *.md
// name or is taken, a title that is not one line or is empty or too long, an empty or oversized body, control
// characters, a secret gitleaks finds or a scan that fails, an argument it does not name, and while 20 drafts wait
// unfiled; every refusal is recorded.
func TestOutboxDraftRefusals(t *testing.T) {
	f := newFixture(t, false)
	f.srv.host.Scan = func(text string) importer.TextScan {
		switch {
		case strings.Contains(text, "SECRET-MARKER"):
			return importer.TextScan{Findings: []importer.TextFinding{{Rule: "generic-api-key", Line: 2}}}
		case strings.Contains(text, "SCANFAIL-MARKER"):
			return importer.TextScan{Failure: "gitleaks crashed"}
		}
		return importer.TextScan{}
	}
	cl := f.dial(t)
	cl.initialize()
	refused := func(args, want string) {
		t.Helper()
		res := cl.call("outbox_draft", args)
		if res.rpcErr != nil || !res.isError || !strings.Contains(fmt.Sprint(res.doc["error"]), want) {
			t.Errorf("outbox_draft %s = %+v; want a refusal containing %q", args, res, want)
		}
	}
	refused(draftArgs("a.md", "t", "b"), "issues_repo")

	f.setBoundPolicy(t, "issues_repo = \"acme/tracker\"\n")
	for _, name := range []string{"../a.md", "a.txt", ".a.md", "-a.md", "a/b.md", ""} {
		refused(draftArgs(name, "t", "b"), "unsafe draft name")
	}
	refused(draftArgs("inject.md", "Fix\nop: close\nissue: 1", "b"), "one line")
	refused(draftArgs("inject.md", "Fix\r", "b"), "one line")
	refused(draftArgs("ctl.md", "Fix \x1b[2J", "b"), "control character")
	refused(draftArgs("ctl.md", "t", "b \x1b[2J"), "control character")
	refused(draftArgs("empty.md", "", "b"), "title")
	refused(draftArgs("long.md", strings.Repeat("t", 257), "b"), "title")
	refused(draftArgs("empty.md", "t", "\n\n"), "empty body")
	refused(draftArgs("big.md", "t", strings.Repeat("b", 64<<10)), "larger than")
	refused(draftArgs("secret.md", "t", "key\nSECRET-MARKER"), "gitleaks found a secret")
	refused(draftArgs("scan.md", "t", "SCANFAIL-MARKER"), "cannot scan")
	for _, extra := range []string{`"labels":"bug"`, `"op":"close"`, `"issue":"1"`, `"repo":"acme/other"`} {
		res := cl.call("outbox_draft", `{"name":"x.md","title":"t","body":"b",`+extra+`}`)
		if !res.isError {
			t.Errorf("outbox_draft with %s = %v; want a refusal", extra, res.doc)
		}
	}
	if res := cl.call("outbox_draft", `{"name":"x.md","title":"t"}`); !res.isError {
		t.Errorf("outbox_draft without a body = %v; want a refusal", res.doc)
	}
	if names := f.leadDrafts(t); len(names) != 0 {
		t.Fatalf("refused drafts left files: %v", names)
	}

	cl.ok("outbox_draft", draftArgs("first.md", "t", "b"))
	refused(draftArgs("first.md", "another", "body"), "already has a draft first.md")
	if raw, _ := os.ReadFile(filepath.Join(workspace.LeadOutboxDir(f.c, f.parent), "first.md")); !strings.Contains(string(raw), "title: \"t\"") {
		t.Errorf("a refused write replaced the draft: %s", raw)
	}

	for i := 2; i <= workspace.MaxLeadPending; i++ {
		cl.ok("outbox_draft", draftArgs(fmt.Sprintf("d%d.md", i), "t", fmt.Sprintf("body %d", i)))
	}
	refused(draftArgs("over.md", "t", "b"), "not filed")
	// The owner files one: the outbox has room for one more.
	raw, err := os.ReadFile(filepath.Join(workspace.LeadOutboxDir(f.c, f.parent), "d2.md"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := ghctx.ParseDraft("d2.md", raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := (ghctx.Filed{d.Sum: "https://github.com/acme/tracker/issues/99"}).Save(workspace.LeadOutboxRecordPath(f.c, f.parent)); err != nil {
		t.Fatal(err)
	}
	cl.ok("outbox_draft", draftArgs("over.md", "t", "b"))
	refused(draftArgs("over2.md", "t", "b"), "not filed")

	if _, err := workspace.SetQuarantine(f.c, f.parent, repo.Path{Root: f.root}); err != nil {
		t.Fatal(err)
	}
	refused(draftArgs("quarantined.md", "t", "b"), "quarantine")
	for _, n := range f.leadDrafts(t) {
		if n == "quarantined.md" || n == "over2.md" {
			t.Errorf("a refused draft %s was written", n)
		}
	}

	evs, err := workspace.ReadRepoSessions(f.c, f.parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		if e.Call == "outbox_draft" && e.Error == "" && e.Draft == "" {
			t.Errorf("a written draft's call line has no draft: %+v", e)
		}
	}
	rec, err := os.ReadFile(workspace.SessionsPath(f.c))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rec, []byte("SECRET-MARKER")) {
		t.Error("the session record holds a refused draft's text")
	}
}
