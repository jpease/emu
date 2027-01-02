package importer

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The pre-check in the workspace and emu import on the host agree on one range: the same flags with the same
// reasons (a hook added and removed again, a build script added and removed again, agent config, an accepted path),
// the same hidden characters, the same touched paths and commits, and the same verdict.
func TestPrecheckAgreesWithImport(t *testing.T) {
	useScanner(t, &fakeScanner{out: "[]"})
	host, agent := agentClone(t)
	commitFile(t, agent, ".claude/settings.json", "{}\n")
	commitFile(t, agent, "AGENTS.md", "be nice\n")
	commitFile(t, agent, ".husky/pre-commit", "#!/bin/sh\n")
	removeCommit(t, agent, ".husky/pre-commit")
	commitFile(t, agent, "build.rs", "fn main() {}\n")
	removeCommit(t, agent, "build.rs")
	commitFile(t, agent, "notes.md", "a\u200bb\n")
	p := NewPrecheckPolicy(Acceptance{Paths: []string{"AGENTS.md"}}, gitT(t, host, "rev-parse", "HEAD"))

	gitT(t, host, "fetch", "-q", agent, "HEAD:refs/agent/s/main")
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil || len(heads) != 1 {
		t.Fatalf("importedHeads = %+v, %v", heads, err)
	}
	imp, err := readBranch(host, heads[0], "main", p.acceptance())
	if err != nil {
		t.Fatal(err)
	}
	pre, err := precheckReports(agent, p.HostHead, p.acceptance())
	if err != nil || len(pre) != 1 {
		t.Fatalf("precheckReports = %d reports, %v", len(pre), err)
	}
	got := pre[0]
	if !reflect.DeepEqual(got.v, imp.v) || !reflect.DeepEqual(got.touched, imp.touched) ||
		!reflect.DeepEqual(got.hidden, imp.hidden) || !reflect.DeepEqual(got.large, imp.large) ||
		!reflect.DeepEqual(got.secrets, imp.secrets) || got.blocks() != imp.blocks() {
		t.Fatalf("pre-check and import disagree:\npre-check %+v\nimport    %+v", got, imp)
	}
	if len(imp.v.block) != 2 || len(imp.v.accepted) != 1 || len(imp.v.review) != 1 || len(imp.hidden) != 1 {
		t.Fatalf("fixture lost a flag: %+v hidden %v", imp.v, imp.hidden)
	}
	var out strings.Builder
	blocks, err := Precheck(&out, agent, p, "")
	if err != nil || !blocks {
		t.Fatalf("Precheck = %v, %v", blocks, err)
	}
	for _, want := range []string{imp.flagsText(), "accept_risky_paths (host policy;", "AGENTS.md\n", "emu import would refuse this workspace: main blocks"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("pre-check output lacks %q:\n%s", want, out.String())
		}
	}
}

// A commit touching .claude/settings.json is reported before it is made, with the reason emu import gives for it once
// it is; an amend that takes it back out is clean again, and an accepted path is shown without blocking.
func TestPrecheckStagedReportsAgentConfig(t *testing.T) {
	useScanner(t, &fakeScanner{out: "[]"})
	host, agent := agentClone(t)
	p := NewPrecheckPolicy(Acceptance{Paths: []string{"AGENTS.md"}}, gitT(t, host, "rev-parse", "HEAD"))
	writeFile(t, agent, ".claude/settings.json")
	gitT(t, agent, "add", ".claude/settings.json")
	var out strings.Builder
	blocks, err := PrecheckStaged(&out, agent, p)
	if err != nil || !blocks {
		t.Fatalf("PrecheckStaged = %v, %v\n%s", blocks, err, out.String())
	}

	gitT(t, agent, "commit", "-qm", "settings")
	gitT(t, host, "fetch", "-q", agent, "HEAD:refs/agent/s/main")
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil {
		t.Fatal(err)
	}
	imp, err := readBranch(host, heads[0], "main", p.acceptance())
	if err != nil {
		t.Fatal(err)
	}
	f, ok := flagFor(imp.v.block, ".claude/settings.json")
	if !ok {
		t.Fatalf("import does not block .claude/settings.json: %+v", imp.v)
	}
	if want := ".claude/settings.json  (" + f.why + ")"; !strings.Contains(out.String(), want) {
		t.Errorf("staged report lacks the import's reason %q:\n%s", want, out.String())
	}

	gitT(t, agent, "rm", "-q", "--cached", ".claude/settings.json")
	out.Reset()
	if blocks, err := PrecheckStaged(&out, agent, p); err != nil || blocks || out.Len() != 0 {
		t.Errorf("amend without the file: blocks %v, err %v, report %q", blocks, err, out.String())
	}

	writeFile(t, agent, "AGENTS.md")
	gitT(t, agent, "add", "AGENTS.md")
	out.Reset()
	if blocks, err := PrecheckStaged(&out, agent, p); err != nil || blocks || !strings.Contains(out.String(), "AGENTS.md  (agent config; accept_risky_paths AGENTS.md)") {
		t.Errorf("accepted path: blocks %v, err %v\n%s", blocks, err, out.String())
	}
}

// Concluding a merge of the host's branch reports nothing of the owner's changes or findings; what the session stages
// on top is still reported.
func TestPrecheckStagedMergeOfTheHostBranch(t *testing.T) {
	useScanner(t, &fakeScanner{out: `[{"RuleID":"aws-access-token","StartLine":1,"File":"AGENTS.md","Commit":"x"}]`})
	host, agent := hostAndBranch(t)
	p := NewPrecheckPolicy(Acceptance{}, gitT(t, host, "rev-parse", "HEAD"))
	gitT(t, agent, "merge", "-q", "--no-commit", "origin/main")
	var out strings.Builder
	if blocks, err := PrecheckStaged(&out, agent, p); err != nil || blocks || out.Len() != 0 {
		t.Fatalf("merge of the host's branch: blocks %v, err %v\n%s", blocks, err, out.String())
	}
	writeFile(t, agent, ".husky/x")
	gitT(t, agent, "add", ".husky/x")
	blocks, err := PrecheckStaged(&out, agent, p)
	if err != nil || !blocks || !strings.Contains(out.String(), ".husky/x") || strings.Contains(out.String(), "AGENTS.md") {
		t.Errorf("with a hook staged: blocks %v, err %v\n%s", blocks, err, out.String())
	}
}

// Each path gets the import's answer, and the host policy's accept_risky_paths are listed.
func TestPrecheckPaths(t *testing.T) {
	t.Parallel()
	p := NewPrecheckPolicy(Acceptance{Paths: []string{"AGENTS.md", ".agents"}, Block: []string{"secrets"}}, "")
	var out strings.Builder
	blocks, err := PrecheckPaths(&out, p, []string{".claude/settings.json", "AGENTS.md", "go.mod", "src/main.go", "secrets/x"})
	if err != nil || !blocks {
		t.Fatalf("PrecheckPaths = %v, %v", blocks, err)
	}
	want := ".claude/settings.json: blocks emu import (agent config)\n" +
		"AGENTS.md: passes emu import, accepted by the host policy (agent config; accept_risky_paths AGENTS.md); listed for the owner's review\n" +
		"go.mod: passes emu import, listed for the owner's review before building (build, CI or toolchain)\n" +
		"src/main.go: passes emu import\n" +
		"secrets/x: blocks emu import (block_paths secrets)\n" +
		"accept_risky_paths (host policy; changes below these pass emu import and are listed for the owner's review): AGENTS.md, .agents\n"
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
}

// A host HEAD the workspace does not hold leaves the range unknown: the check says so and names --base, which then
// sets it.
func TestPrecheckNeedsHostHead(t *testing.T) {
	useScanner(t, &fakeScanner{missing: true})
	host, agent := agentClone(t)
	commitFile(t, host, "later.txt", "x\n")
	commitFile(t, agent, ".mcp.json", "{}\n")
	p := NewPrecheckPolicy(Acceptance{}, gitT(t, host, "rev-parse", "HEAD"))
	if _, err := Precheck(&strings.Builder{}, agent, p, ""); err == nil || !strings.Contains(err.Error(), "--base") {
		t.Fatalf("Precheck with a missing host HEAD: %v", err)
	}
	var out strings.Builder
	if blocks, err := Precheck(&out, agent, p, "HEAD~1"); err != nil || !blocks || !strings.Contains(out.String(), ".mcp.json  (agent config)") {
		t.Errorf("--base HEAD~1: blocks %v, err %v\n%s", blocks, err, out.String())
	}
}

// A finding the host policy acknowledges does not block the session's pre-check either (#585), so it never advises
// rewriting the commit, which would end the acknowledgement.
func TestPrecheckKnowsAcknowledgedSecrets(t *testing.T) {
	t.Parallel()
	f := newAnalysisFixture(t)
	head := gitT(t, f.repo, "rev-parse", "HEAD")
	sha := f.branch(t, "a", "a.txt", "x\n")
	gitT(t, f.repo, "branch", "work", sha) // the pre-check reads the session's local branches
	finding := SecretFinding{Rule: "jwt", File: "a.txt", Commit: sha, Line: 1}
	staged, err := json.Marshal(NewPrecheckPolicy(Acceptance{Acknowledged: pasted(t, finding.AcknowledgeEntry())}, head))
	if err != nil {
		t.Fatal(err)
	}
	var p PrecheckPolicy
	if err := json.Unmarshal(staged, &p); err != nil {
		t.Fatal(err)
	}
	a := p.acceptance()
	f.scanner.out = scanReport(t, finding)
	a.scanner = f.scanner
	rs, err := precheckReports(f.repo, head, a)
	if err != nil || len(rs) != 1 || rs[0].precheckBlocks() || len(rs[0].secrets.acknowledged) != 1 {
		t.Fatalf("precheckReports = %+v, %v; want one passing report with an acknowledged finding", rs, err)
	}
}
