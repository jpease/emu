package importer

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	repopkg "github.com/jpease/emu/internal/repo"
)

// importedBranch gives host refs/agent/s/feat: one agent commit adding notes.txt (one line), a binary and
// .claude/settings.json.
func importedBranch(t *testing.T) (host, sha string) {
	t.Helper()
	host, agent := agentClone(t)
	writeFile(t, agent, "notes.txt")
	writeFile(t, agent, ".claude/settings.json")
	if err := os.WriteFile(filepath.Join(agent, "blob.bin"), []byte{0, 1, 2, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "agent work")
	sha = gitT(t, agent, "rev-parse", "HEAD")
	gitT(t, host, "fetch", "-q", agent, "main:refs/agent/s/feat")
	return host, sha
}

func decodeReview(t *testing.T, b []byte) ReviewDoc {
	t.Helper()
	var doc ReviewDoc
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return doc
}

func TestReviewJSONBranch(t *testing.T) {
	t.Parallel()
	host, sha := importedBranch(t)
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := reviewJSON(&out, host, "main", heads, noScan, nil, ownScope); err != nil {
		t.Fatal(err)
	}
	doc := decodeReview(t, out.Bytes())
	if doc.Repo != host || doc.Current != "main" || len(doc.Branches) != 1 {
		t.Fatalf("doc = %+v", doc)
	}
	b := doc.Branches[0]
	if b.Branch != "feat" || b.Commit != sha || b.CommitsAhead == nil || *b.CommitsAhead != 1 {
		t.Errorf("branch = %+v", b)
	}
	if len(b.Commits) != 1 || b.Commits[0].Hash != sha || b.Commits[0].Subject != "agent work" || b.Commits[0].Author != "test" || b.Commits[0].Date == "" {
		t.Errorf("commits = %+v", b.Commits)
	}
	files := map[string]FileDoc{}
	for _, f := range b.Files {
		files[f.Path] = f
	}
	if n := files["notes.txt"]; n.Added == nil || *n.Added != 1 || n.Deleted == nil || *n.Deleted != 0 {
		t.Errorf("notes.txt = %+v", n)
	}
	if bin, ok := files["blob.bin"]; !ok || bin.Added != nil || bin.Deleted != nil {
		t.Errorf("a binary file has null counts: %+v", bin)
	}
	if len(b.Blocking) != 1 || b.Blocking[0].Path != ".claude/settings.json" || b.Blocking[0].Why == "" {
		t.Errorf("blocking = %+v", b.Blocking)
	}
	if b.Accepted == nil || b.Review == nil || b.Secrets.Findings == nil || b.Secrets.State != "skipped" {
		t.Errorf("empty lists must be [] and gitleaks absent skipped: %+v", b)
	}
	// Everything holding the session's text says so (#188).
	if !b.Untrusted || !b.Commits[0].Untrusted || !files["notes.txt"].Untrusted || !b.Blocking[0].Untrusted || !b.Verify.Untrusted {
		t.Errorf("session text not marked untrusted: %+v", b)
	}
}

func TestReviewJSONAcceptedAndSecretFindings(t *testing.T) {
	t.Parallel()
	host, sha := importedBranch(t)
	scanner := &fakeScanner{out: leakReport(sha)}
	heads, _ := importedHeads(host, "refs/agent/s")
	var out bytes.Buffer
	if err := reviewJSON(&out, host, "main", heads, Acceptance{Paths: []string{".claude/settings.json"}, scanner: scanner}, nil, ownScope); err != nil {
		t.Fatal(err)
	}
	b := decodeReview(t, out.Bytes()).Branches[0]
	if len(b.Blocking) != 0 || len(b.Accepted) != 1 || b.Accepted[0].Path != ".claude/settings.json" {
		t.Errorf("blocking %+v accepted %+v", b.Blocking, b.Accepted)
	}
	want := FindingDoc{File: "config/prod.env", Line: 1, Rule: "aws-access-token", Commit: sha, Untrusted: true}
	if b.Secrets.State != "findings" || len(b.Secrets.Findings) != 1 || b.Secrets.Findings[0] != want {
		t.Errorf("secrets = %+v", b.Secrets)
	}
	if bytes.Contains(out.Bytes(), []byte(plantedSecret)) {
		t.Error("the JSON carries the secret")
	}
}

func TestReviewJSONNoBranchesIsAnEmptyArray(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := reviewJSON(&out, "/r", "main", nil, noScan, nil, ownScope); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte(`"branches": []`)) {
		t.Errorf("got %s", out.Bytes())
	}
}

func TestParseReviewJSON(t *testing.T) {
	t.Parallel()
	o, err := ParseReview([]string{"--json", "--branch", "feat", "/r"})
	if err != nil || !o.JSON || o.Branch == nil || o.Branch.String() != "feat" || o.RepoArg != "/r" {
		t.Errorf("ParseReview = %+v, %v", o, err)
	}
	if o, err = ParseReview(nil); err != nil || o.JSON || o.RepoArg != "." {
		t.Errorf("ParseReview(nil) = %+v, %v", o, err)
	}
}

func TestReviewJSONReviewedCommit(t *testing.T) {
	t.Parallel()
	host, sha := importedBranch(t)
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Repeat("a", 40)
	for _, tc := range []struct {
		rec   *reviewedRecord
		want  *string
		moved bool
	}{
		{nil, nil, false},
		{&reviewedRecord{Branches: map[string]reviewedEntry{"other": {SHA: old}}}, nil, false},
		{&reviewedRecord{Branches: map[string]reviewedEntry{"feat": {SHA: sha}}}, &sha, false},
		{&reviewedRecord{Branches: map[string]reviewedEntry{"feat": {SHA: old}}}, &old, true},
	} {
		var out bytes.Buffer
		if err := reviewJSON(&out, host, "main", heads, noScan, tc.rec, ownScope); err != nil {
			t.Fatal(err)
		}
		b := decodeReview(t, out.Bytes()).Branches[0]
		if (b.ReviewedCommit == nil) != (tc.want == nil) || (tc.want != nil && *b.ReviewedCommit != *tc.want) || b.MovedSinceReview != tc.moved {
			t.Errorf("rec %+v: reviewed_commit %v moved %v, want %v %v", tc.rec, b.ReviewedCommit, b.MovedSinceReview, tc.want, tc.moved)
		}
	}
}

// evil is text a session writes to be read as instructions or to hide its shape: a right-to-left override, a tag
// character, a C1 control and a zero-width space.
const evil = "x\u202e\U000E0041\u009b\u200by"

// evilShown is evil as sys.SanitizeLine writes it.
const evilShown = "x<U+202E><U+E0041><U+009B><U+200B>y"

// noRawEvil fails when s still holds one of evil's characters.
func noRawEvil(t *testing.T, what, s string) {
	t.Helper()
	for _, r := range evil {
		if r != 'x' && r != 'y' && strings.ContainsRune(s, r) {
			t.Errorf("%s holds U+%04X raw: %q", what, r, s)
		}
	}
}

// evilBranch is a host repo with refs/agent/s/<evil> holding one commit whose author, subject and a file's path
// (a blocking one, a hidden-character one, and a changed one) carry evil text.
func evilBranch(t *testing.T) (host string, h head) {
	t.Helper()
	host, agent := agentClone(t)
	for name, body := range map[string]string{
		".claude/" + evil + ".json": "{}\n",
		"hid" + evil + ".txt":       "a\u200bb\n",
	} {
		p := filepath.Join(agent, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "do "+evil, "--author", evil+" <e@example.com>")
	gitT(t, host, "fetch", "-q", agent, "main:refs/agent/s/"+evil)
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil || len(heads) != 1 {
		t.Fatalf("heads = %v, %v", heads, err)
	}
	return host, heads[0]
}

func TestReviewJSONSanitizesSessionText(t *testing.T) {
	t.Parallel()
	host, h := evilBranch(t)
	var out bytes.Buffer
	if err := reviewJSON(&out, host, "main", []head{h}, noScan, nil, ownScope); err != nil {
		t.Fatal(err)
	}
	doc := decodeReview(t, out.Bytes())
	b := doc.Branches[0]
	noRawEvil(t, "review JSON", out.String())
	if b.Branch != evilShown || b.Ref != "" {
		t.Errorf("Branch = %q, Ref = %q (never in the JSON)", b.Branch, b.Ref)
	}
	if c := b.Commits[0]; c.Author != evilShown || c.Subject != "do "+evilShown {
		t.Errorf("commit = %+v", c)
	}
	paths := map[string]bool{}
	for _, f := range b.Files {
		paths[f.Path] = true
	}
	if !paths["hid"+evilShown+".txt"] || !paths[".claude/"+evilShown+".json"] {
		t.Errorf("files = %v", paths)
	}
	if len(b.Hidden) != 1 {
		t.Errorf("hidden = %+v", b.Hidden)
	}
	if len(b.Blocking) != 1 || b.Blocking[0].Path != ".claude/"+evilShown+".json" {
		t.Errorf("blocking = %+v", b.Blocking)
	}
	if len(b.AllowedActions) != 0 {
		t.Errorf("a name that is not shown as it is has no command line naming it: %+v", b.AllowedActions)
	}
}

func TestReviewJSONLeavesPlainTextAlone(t *testing.T) {
	t.Parallel()
	host, agent := agentClone(t)
	const name, subject, author = "feat/héllo-日本", "fix: ünïcode — ok ✓", "Zoë Ångström"
	if err := os.WriteFile(filepath.Join(agent, "日本語 file.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", subject, "--author", author+" <e@example.com>")
	gitT(t, host, "fetch", "-q", agent, "main:refs/agent/s/"+name)
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := reviewJSON(&out, host, "main", heads, noScan, nil, ownScope); err != nil {
		t.Fatal(err)
	}
	b := decodeReview(t, out.Bytes()).Branches[0]
	if b.Branch != name || b.Commits[0].Subject != subject || b.Commits[0].Author != author || b.Files[0].Path != "日本語 file.txt" {
		t.Errorf("plain text changed: %+v", b)
	}
	if len(b.AllowedActions) == 0 {
		t.Errorf("a plain name keeps its actions")
	}
}

func TestSecretsDocSanitizesSessionText(t *testing.T) {
	t.Parallel()
	s := secretScan{state: scanDone, findings: []secretFinding{{file: evil + ".env", rule: evil, line: 3, commit: "abc"}}}
	d := s.doc()
	if f := d.Findings[0]; f.File != evilShown+".env" || f.Rule != evilShown {
		t.Errorf("finding = %+v", f)
	}
	d = secretScan{state: scanFailed, failure: "gitleaks: " + evil + "\nnext line"}.doc()
	if d.Failure != "gitleaks: "+evilShown+`\nnext line` {
		t.Errorf("failure = %q", d.Failure)
	}
}

func TestLargeAndRevertedDocsSanitizePaths(t *testing.T) {
	t.Parallel()
	ds, _ := largeDocs([]largeFile{{path: evil, size: 1}})
	if ds[0].Path != evilShown {
		t.Errorf("large = %+v", ds)
	}
	if got := flagDocs([]flag{{path: evil, why: "w"}}); got[0].Path != evilShown {
		t.Errorf("flag = %+v", got)
	}
}

func TestBranchStatusSanitizesBranchAndKeepsRef(t *testing.T) {
	t.Parallel()
	host, _ := evilBranch(t)
	slug := repopkg.Slug{S: "s"}
	v := Verification{}
	all, err := BranchStates(host, slug, nil, v)
	if err != nil || len(all) != 1 {
		t.Fatalf("states = %v, %v", all, err)
	}
	if all[0].Branch != evilShown || all[0].Ref != evil {
		t.Errorf("status = %+v", all[0])
	}
	if len(all[0].AllowedActions) != 0 {
		t.Errorf("actions = %+v", all[0].AllowedActions)
	}
	raw, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	noRawEvil(t, "status JSON", string(raw))
	// A caller that names the branch by its raw name finds it, and the shown name is not a name to find it by.
	if s, _ := BranchStateOf(host, slug, nil, evil, v); s.State == StateUnimported {
		t.Errorf("raw name not found: %+v", s)
	}
	if s, _ := BranchStateOf(host, slug, nil, evilShown, v); s.State != StateUnimported || s.Branch != evilShown {
		t.Errorf("shown name found the branch: %+v", s)
	}
}

// A submodule pointer git is set to ignore is in the branch's files and its review list all the same.
func TestReviewJSONListsAnIgnoredSubmodule(t *testing.T) {
	t.Parallel()
	for _, ig := range submoduleIgnores {
		t.Run(ig.name, func(t *testing.T) {
			host, agent := agentClone(t)
			ignoredSubmodule(t, host, agent, ig.gitmodules, ig.config)
			bumpSubmodule(t, agent, "2")
			gitT(t, host, "fetch", "-q", agent, "main:refs/agent/s/feat")
			heads, err := importedHeads(host, "refs/agent/s")
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := reviewJSON(&out, host, "main", heads, noScan, nil, ownScope); err != nil {
				t.Fatal(err)
			}
			b := decodeReview(t, out.Bytes()).Branches[0]
			if len(b.Files) != 1 || b.Files[0].Path != "lib" || len(b.Review) != 1 || b.Review[0].Path != "lib" {
				t.Errorf("files %+v, review %+v, want lib in both", b.Files, b.Review)
			}
		})
	}
}

func TestReviewJSONCarriesTheBaseRunsOutput(t *testing.T) {
	t.Parallel()
	host, sha := importedBranch(t)
	v := Verification{Command: "just check-repo", Store: filepath.Join(t.TempDir(), "s.json")}
	base := VerifyResult{Commit: strings.Repeat("e", 40), Command: v.Command, Ran: true, Exit: 1, Output: "base broke"}
	if err := saveVerifyResults(v.Store, []VerifyResult{
		{Commit: sha, Command: v.Command, Key: v.Key(), Ran: true, Exit: 1, Output: "tip broke", Base: &base},
	}); err != nil {
		t.Fatal(err)
	}
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := reviewJSON(&out, host, "main", withVerify(heads, v), noScan, nil, ownScope); err != nil {
		t.Fatal(err)
	}
	got := decodeReview(t, out.Bytes()).Branches[0].Verify.Base
	if got == nil || got.Output != "base broke" || got.Command != v.Command {
		t.Errorf("verify.base = %+v; want the base run's command and output", got)
	}
}
