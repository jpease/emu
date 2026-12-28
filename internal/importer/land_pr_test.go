package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/ghctx"
)

// outsideCode is md with every code span removed as CommonMark reads them: a backtick run opens a span that the next
// run of the same length closes; a run with no closer is literal text.
func outsideCode(md string) string {
	var b strings.Builder
	for i := 0; i < len(md); {
		if md[i] != '`' {
			b.WriteByte(md[i])
			i++
			continue
		}
		j := i
		for j < len(md) && md[j] == '`' {
			j++
		}
		closer := -1
		for k := j; k < len(md); {
			if md[k] != '`' {
				k++
				continue
			}
			m := k
			for m < len(md) && md[m] == '`' {
				m++
			}
			if m-k == j-i {
				closer = k
				break
			}
			k = m
		}
		if closer < 0 {
			b.WriteString(md[i:j])
			i = j
			continue
		}
		i = closer + j - i
	}
	return b.String()
}

// prStep is one landed commit of a test plan: its task, issues, subject, paths, verify result and base.
type prStep struct {
	task          string
	issues        []int
	subject       string
	paths         []string
	verify, base  string
	changesetFile *ChangesetDoc
}

// prPlan is a plan of steps that landed into branch, each commit named by its position.
func prPlan(branch string, steps []prStep) (LandPlan, [][]ChangesetDoc) {
	p := LandPlan{Ref: "refs/heads/" + branch}
	sets := make([][]ChangesetDoc, len(steps))
	for i, s := range steps {
		sha := strings.Repeat(fmt.Sprint(i+1), 40)
		p.Steps = append(p.Steps, LandStep{Target: LandTarget{Task: s.task, Branch: s.task, Issues: s.issues}, Commit: sha, Paths: s.paths})
		p.Confirmation.Landings = append(p.Confirmation.Landings, ConfirmLanding{Commit: sha, Task: s.task,
			Untrusted: ConfirmationText{Commits: []string{sha + " " + s.subject}, Verify: ConfirmVerify{Result: s.verify, Base: s.base}}})
		if s.changesetFile != nil {
			sets[i] = []ChangesetDoc{*s.changesetFile}
		}
	}
	return p, sets
}

// statebloom237 is the series statebloom#237 landed on 2026-12-18 by hand, as emu's plan holds it: seven tasks, one
// per issue; three files two commits change; #210's subject marked breaking; #214's changeset starting **Breaking:**;
// and #232 changing two packages with no changeset. #232's subject carries text a renderer would make active.
func statebloom237() ([]prStep, string) {
	hostile := "fix(view): focus traps claim every Tab; fixes #99, cc @someone <img src=x onerror=alert(1)> [x](https://evil.example) ``code`"
	cs := func(name, pkg, bump, text string) *ChangesetDoc {
		d := parseChangeset(".changeset/"+name+".md", "---\n'"+pkg+"': "+bump+"\n---\n\n"+text+"\n")
		return &d
	}
	return []prStep{
		{"i205", []int{205}, "fix(ui): sb-input latches a secret", []string{".changeset/i205.md", "packages/ui/README.md", "packages/ui/src/input.ts"},
			VerifyPassed, "", cs("i205", "@statebloom/ui", "patch", "sb-input latches a secret")},
		{"i210", []int{210}, "feat(local-first)!: remove BOOT_BUDGET_MS and withinBudget", []string{".changeset/i210.md", "packages/local-first/README.md"},
			VerifyNotRun, "", cs("i210", "@statebloom/local-first", "minor", "Remove the boot budget.")},
		{"i211", []int{211}, "docs(local-first): describe boot timings", []string{".changeset/i211.md", "packages/local-first/README.md"},
			VerifyNotRun, "", cs("i211", "@statebloom/local-first", "patch", "Describe boot timings.")},
		{"i212", []int{212}, "fix(view): an overlay reports each close once", []string{".changeset/i212.md", "packages/view/src/overlays/overlay-element.ts"},
			VerifyNotRun, "", cs("i212", "@statebloom/view", "patch", "Report each close once.")},
		{"i214", []int{214}, "fix(sync): evictProject's entity key is opt-in", []string{".changeset/i214.md", "packages/sync/src/evict.ts"},
			VerifyNotRun, "", cs("i214", "@statebloom/sync", "patch", "**Breaking:** a host must set `idColumn`; see #1 @x")},
		{"i232", []int{232}, hostile, []string{"apps/gallery/checks.ts", "packages/ui/README.md", "packages/view/src/focus.ts",
			"packages/view/src/overlays/overlay-element.ts"}, VerifyFlagged, "failed", nil},
		{"i235", []int{235}, "feat(view): infer validate types from the default", []string{".changeset/i235.md", "packages/view/src/define.ts"},
			VerifyNotRun, "", cs("i235", "@statebloom/view", "minor", "Infer prop types from the default.")},
	}, hostile
}

// A series of seven tasks drafts the body statebloom#237 was written by hand with: a Closes line per issue from the
// tasks' records, each file two commits change listed once with both, the breaking commits (a "!" subject and a
// **Breaking:** changeset), the commit that changes packages with no changeset, and each commit's verify result.
func TestPRDraftLikeStatebloom237(t *testing.T) {
	t.Parallel()
	steps, _ := statebloom237()
	head := "land/205-210-211-212-214-232-235"
	p, sets := prPlan(head, steps)
	tree := treeFacts([]string{".changeset/README.md", "package.json", "packages/ui/package.json", "packages/local-first/package.json",
		"packages/view/package.json", "packages/sync/package.json", "apps/gallery/checks.ts"})
	d := buildPRDraft(p, sets, tree, prTarget{remote: "origin", base: "main"}, "/s/land/pr-land-205.md")
	md := prMarkdown(d)

	closes := "Closes #205\nCloses #210\nCloses #211\nCloses #212\nCloses #214\nCloses #232\nCloses #235\n"
	if !strings.Contains(md, "-->\n\n"+closes+"\n") || strings.Count(md, "Closes") != 7 {
		t.Errorf("the Closes lines are not the seven issues, once each, at the top:\n%s", md)
	}
	name := func(i int) string {
		return fmt.Sprintf("task %s (%s)", steps[i].task, strings.Repeat(fmt.Sprint(i+1), 12))
	}
	for _, shared := range []string{
		"- `packages/local-first/README.md`: " + name(1) + ", " + name(2) + "\n",
		"- `packages/ui/README.md`: " + name(0) + ", " + name(5) + "\n",
		"- `packages/view/src/overlays/overlay-element.ts`: " + name(3) + ", " + name(5) + "\n",
	} {
		if strings.Count(md, shared) != 1 {
			t.Errorf("shared file line %q is not there once:\n%s", shared, md)
		}
	}
	if len(d.SharedFiles) != 3 || !slices.Equal(d.SharedFiles[1].Commits, []string{p.Steps[0].Commit, p.Steps[5].Commit}) {
		t.Errorf("shared files = %+v", d.SharedFiles)
	}
	for _, want := range []string{
		"## Breaking changes\n\n- " + name(1) + ": its subject is marked breaking (`!`).\n- " + name(4) + ": changeset `.changeset/i214.md` starts with **Breaking:**.\n",
		"## Package changes with no changeset\n\n- " + name(5) + " changes `packages/ui`, `packages/view` and adds no changeset.\n",
		"- Changeset `.changeset/i210.md`: `@statebloom/local-first` minor: `Remove the boot budget.`.\n",
		"- Changeset `.changeset/i214.md`: `@statebloom/sync` patch, breaking: ``**Breaking:** a host must set `idColumn`; see #1 @x``.\n" +
			"- Verify: not run.\n",
		"- No changeset, though it changes `packages/ui`, `packages/view`.\n- Verify: flagged (base fails too).\n",
		"- Verify: passed.\n",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("the draft lacks %q:\n%s", want, md)
		}
	}
	if c := d.Commits; !c[1].Breaking || !c[1].BreakingSubject || !c[4].Breaking || c[4].BreakingSubject || c[0].Breaking ||
		!slices.Equal(c[5].PackagesWithoutChangeset, []string{"packages/ui", "packages/view"}) || len(c[0].PackagesWithoutChangeset) != 0 {
		t.Errorf("commits = %+v", c)
	}
	if want := "gh pr create --base main --head " + head + " --title 'Land #205, #210, #211, #212, #214, #232, #235' --body-file /s/land/pr-land-205.md"; d.PRCreate == nil ||
		d.PRCreate.Command != want || d.Push.Command != "git push -u origin "+head || !d.Push.OwnerStep {
		t.Errorf("push %+v, pr create %+v; want %s", d.Push, d.PRCreate, want)
	}
	if b, err := json.Marshal(d); err != nil || !bytes.Contains(b, []byte(`"untrusted":true`)) {
		t.Errorf("--json %s, %v; want it marked untrusted", b, err)
	}
}

// Every subject, path, package and changeset line in the draft is a code span: outside them the draft holds no
// mention, link, HTML or issue reference but emu's own Closes lines, whatever the sessions wrote.
func TestPRDraftQuotesSessionText(t *testing.T) {
	t.Parallel()
	steps, hostile := statebloom237()
	steps[0].paths = append(steps[0].paths, "packages/ui/@owner <b>#7</b>.md")
	steps[5].paths = append(steps[5].paths, "packages/ui/@owner <b>#7</b>.md")
	p, sets := prPlan("land/x", steps)
	tree := treeFacts([]string{".changeset/a.md", "packages/ui/package.json", "packages/view/package.json"})
	md := prMarkdown(buildPRDraft(p, sets, tree, prTarget{remote: "origin"}, "/d.md"))
	if !strings.Contains(md, "\n- "+mdCode(hostile)+"\n") {
		t.Errorf("the hostile subject is not one code span on its line:\n%s", md)
	}
	_, body, _ := strings.Cut(md, "-->\n")
	for _, l := range strings.Split(outsideCode(body), "\n") {
		if strings.HasPrefix(l, "Closes #") {
			continue
		}
		l = strings.TrimLeft(l, "#")
		for _, active := range []string{"#", "@", "<", "](", "http"} {
			if strings.Contains(l, active) {
				t.Errorf("outside the code spans, %q holds %q", l, active)
			}
		}
	}
}

// A repo without a .changeset directory gets no changeset lines and names no package change; a "!" subject is still
// breaking.
func TestPRDraftWithoutChangesets(t *testing.T) {
	t.Parallel()
	steps, _ := statebloom237()
	p, sets := prPlan("land/x", steps)
	d := buildPRDraft(p, make([][]ChangesetDoc, len(sets)), treeFacts([]string{"packages/ui/package.json"}), prTarget{remote: "origin"}, "/d.md")
	md := prMarkdown(d)
	if d.Changesets || strings.Contains(md, "## Package changes") || strings.Contains(md, "- Changeset") || strings.Contains(md, "- No changeset") ||
		len(d.Commits[5].PackagesWithoutChangeset) != 0 || !d.Commits[1].Breaking {
		t.Errorf("draft without .changeset = %+v\n%s", d.Commits, md)
	}
}

func TestMdCode(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"feat: x":      "`feat: x`",
		"a`b":          "``a`b``",
		"`x":           "`` `x ``",
		"x``y`":        "``` x``y` ```",
		" lead":        "`  lead `",
		"":             "(empty)",
		"<b>@a #1</b>": "`<b>@a #1</b>`",
	} {
		if got := mdCode(in); got != want || (in != "" && outsideCode(got) != "") {
			t.Errorf("mdCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseChangeset(t *testing.T) {
	t.Parallel()
	d := parseChangeset(".changeset/a.md", "---\r\n'@s/view': minor\r\n\"@s/ui\": patch\r\nplain: major\r\n'@s/x': huge\r\n---\r\n\r\n**Breaking:** drops `foo`.\r\nMore.\r\n")
	want := []BumpDoc{{"@s/view", "minor"}, {"@s/ui", "patch"}, {"plain", "major"}}
	if !slices.Equal(d.Bumps, want) || !d.Breaking || d.Summary != "**Breaking:** drops `foo`." {
		t.Errorf("changeset = %+v", d)
	}
	if d := parseChangeset(".changeset/b.md", "No front matter.\n---\n"); len(d.Bumps) != 0 || d.Breaking || d.Summary != "No front matter." {
		t.Errorf("no front matter = %+v", d)
	}
	if d := parseChangeset(".changeset/c.md", "---\n'a': patch\n---\nFixes it. **Breaking:** not at the start\n"); d.Breaking {
		t.Errorf("breaking mid-text = %+v", d)
	}
}

func TestPRTargetOf(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, head, from string
		cfg              map[string]string
		want             prTarget
	}{
		{"own branch with its upstream", "main", "main", map[string]string{"branch.main.remote": "origin", "branch.main.merge": "refs/heads/main"},
			prTarget{remote: "origin", base: "main", baseRemote: "origin", own: true}},
		{"new branch, fork pushDefault", "land/1", "main", map[string]string{"branch.main.remote": "upstream", "branch.main.merge": "refs/heads/main",
			"remote.pushDefault": "fork"}, prTarget{remote: "fork", base: "main", baseRemote: "upstream"}},
		{"new branch, the branch's pushRemote first", "land/1", "main", map[string]string{"branch.main.remote": "upstream",
			"branch.main.merge": "refs/heads/trunk", "remote.pushDefault": "fork", "branch.main.pushRemote": "mine"}, prTarget{remote: "mine", base: "trunk", baseRemote: "upstream"}},
		{"new branch, the upstream's remote", "land/1", "main", map[string]string{"branch.main.remote": "github", "branch.main.merge": "refs/heads/main"},
			prTarget{remote: "github", base: "main", baseRemote: "github"}},
		{"another branch tracking main", "integrate", "integrate", map[string]string{"branch.integrate.remote": "origin",
			"branch.integrate.merge": "refs/heads/main"}, prTarget{remote: "origin", base: "main", baseRemote: "origin"}},
		{"no upstream", "land/1", "main", map[string]string{}, prTarget{remote: "origin"}},
		{"an upstream on the repo itself", "land/1", "main", map[string]string{"branch.main.remote": ".", "branch.main.merge": "refs/heads/dev"},
			prTarget{remote: "origin"}},
	} {
		if got := prTargetOf(func(k string) string { return tc.cfg[k] }, tc.head, tc.from); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
	p, sets := prPlan("main", []prStep{{task: "a"}, {task: "b"}})
	d := buildPRDraft(p, sets, prTree{}, prTarget{remote: "origin", base: "main", own: true}, "/d.md")
	if d.PRCreate != nil || !strings.Contains(prDraftText(d), "No pull request: main pushes to its own upstream branch") {
		t.Errorf("own upstream: %+v\n%s", d.PRCreate, prDraftText(d))
	}
}

func TestPRDraftPath(t *testing.T) {
	t.Parallel()
	// A name the sanitising leaves alone is the file name as it is.
	for in, want := range map[string]string{
		"landx":      "pr-landx.md",
		"land_x-1.2": "pr-land_x-1.2.md",
	} {
		if got := PRDraftPath("/s", in); got != filepath.Join("/s", "land", want) {
			t.Errorf("PRDraftPath(%q) = %s, want %s", in, got, want)
		}
	}
	// A name the sanitising changed, or the 200-byte cut shortened, ends in "-" and 12 hex digits of its hash, and
	// stays within 200 bytes (#233).
	for _, in := range []string{"land/205-210", "feat/x y+z@{ä}", strings.Repeat("a", 300), strings.Repeat("a", 200) + "x"} {
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(PRDraftPath("/s", in)), "pr-"), ".md")
		i := strings.LastIndex(name, "-")
		if len(name) > 200 || i < 0 || len(name)-i-1 != 12 || strings.Trim(name[i+1:], "0123456789abcdef") != "" {
			t.Errorf("PRDraftPath(%q) names %q, want a hash-suffixed name of at most 200 bytes", in, name)
		}
	}
}

// Branches that sanitise to the same name get different drafts, so one series' --body-file cannot be another's body (#233).
func TestPRDraftPathKeepsBranchesApart(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 250)
	for _, pair := range [][2]string{
		{"land/x", "land-x"},
		{"a?b", "a_b"},
		{long + "x", long + "y"},
	} {
		if a, b := PRDraftPath("/s", pair[0]), PRDraftPath("/s", pair[1]); a == b {
			t.Errorf("%q and %q both draft to %s", pair[0], pair[1], a)
		}
	}
}

// A series landed into a new branch drafts its body from the git objects: the changesets each commit adds (their
// bumps, one starting **Breaking:**), the package a commit changes with none, and a file both change. emu prints the
// git push and gh pr create with the branch the series started from as the base, and pushes nothing.
func TestDraftPRFromALandedSeries(t *testing.T) {
	t.Parallel()
	f := &landFixture{stateFixture: newStateFixture(t)}
	readme := "# ui\n\nline 1\nline 2\nline 3\nline 4\nline 5\nline 6\n"
	files := map[string]string{".changeset/README.md": "changesets\n", "package.json": "{}\n", "packages/ui/package.json": "{}\n",
		"packages/ui/README.md": readme, "packages/view/package.json": "{}\n", "packages/view/src/focus.ts": "a\n"}
	for name, content := range files {
		write(t, f.host, name, content)
	}
	gitT(t, f.host, "add", "-A")
	gitT(t, f.host, "commit", "-qm", "workspace")
	gitT(t, f.host, "push", "-q", "origin", "main")
	gitT(t, f.agent, "pull", "-q", "--ff-only", f.host, "main")
	base := gitT(t, f.agent, "rev-parse", "HEAD")
	var tips []string
	for _, b := range []struct {
		name, subject string
		files         map[string]string
	}{
		{"a", "feat(ui)!: drop the old input", map[string]string{"packages/ui/README.md": strings.Replace(readme, "line 1", "line one", 1),
			".changeset/a.md": "---\n'@s/ui': major\n---\n\n**Breaking:** the old input is gone.\n"}},
		{"b", "fix(view): trap every Tab", map[string]string{"packages/ui/README.md": strings.Replace(readme, "line 6", "line six", 1),
			"packages/view/src/focus.ts": "b\n"}},
	} {
		gitT(t, f.agent, "checkout", "-q", "-b", b.name, base)
		for name, content := range b.files {
			write(t, f.agent, name, content)
		}
		gitT(t, f.agent, "add", "-A")
		gitT(t, f.agent, "commit", "-qm", b.subject)
		gitT(t, f.host, "fetch", "-q", f.agent, "+HEAD:refs/agent/"+f.slug.String()+"/"+b.name)
		tips = append(tips, gitT(t, f.agent, "rev-parse", "HEAD"))
	}
	ts := []LandTarget{{Root: f.host, Parent: f.slug, Slug: f.slug, Task: "i205", Branch: "a", Issues: []int{205}},
		{Root: f.host, Parent: f.slug, Slug: f.slug, Task: "i232", Branch: "b", Issues: []int{232}}}
	p, err := PrepareLand(ts, noScan, f.verification)
	if err != nil {
		t.Fatal(err)
	}
	f.journal = filepath.Join(t.TempDir(), "land", "j.json")
	if _, err := SwitchNewBranch(&p, "land/205-232", f.journal); err != nil {
		t.Fatal(err)
	}
	if err := f.land(p); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	var out bytes.Buffer
	d, err := DraftPR(&out, state, p, "main", ghctx.Repo{}, "")
	if err != nil {
		t.Fatal(err)
	}
	path := PRDraftPath(state, "land/205-232") // a sanitised name, so it carries its hash (#233)
	push := "git push -u origin land/205-232"
	create := "gh pr create --base main --head land/205-232 --title 'Land #205, #232' --body-file " + path
	if d.Path != path || !strings.Contains(out.String(), "\n  "+push+"\n  "+create+"\n") {
		t.Errorf("printed:\n%s\nwant %s and %s", out.String(), push, create)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != prMarkdown(*d) {
		t.Fatalf("draft file: %v\n%s", err, b)
	}
	a, c := d.Commits[0], d.Commits[1]
	if !slices.Equal(d.Closes, []int{205, 232}) || !d.Changesets || len(a.Changesets) != 1 || !a.Changesets[0].Breaking ||
		!slices.Equal(a.Changesets[0].Bumps, []BumpDoc{{"@s/ui", "major"}}) || !a.BreakingSubject || !slices.Equal(a.Subjects, []string{"feat(ui)!: drop the old input"}) ||
		len(c.Changesets) != 0 || !slices.Equal(c.PackagesWithoutChangeset, []string{"packages/ui", "packages/view"}) || c.Verify != VerifyNotRun {
		t.Errorf("commits = %+v", d.Commits)
	}
	if len(d.SharedFiles) != 1 || d.SharedFiles[0].Path != "packages/ui/README.md" || !slices.Equal(d.SharedFiles[0].Commits, tips) {
		t.Errorf("shared files = %+v; want packages/ui/README.md from both", d.SharedFiles)
	}
	if refs := gitT(t, f.remote, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/main" {
		t.Errorf("the remote holds %q; want main alone: nothing pushed", refs)
	}
}

// write writes content to name under dir, making its directories.
func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A fork as the push remote gets --repo and --head OWNER:BRANCH; the same repository on both keeps the plain line; a URL
// emu cannot read keeps it too, with a note.
func TestPRCreateNamesAFork(t *testing.T) {
	t.Parallel()
	p, sets := prPlan("land/1", []prStep{{task: "a"}, {task: "b"}})
	for _, tc := range []struct {
		name         string
		push, base   string
		wantCommand  string
		wantNote     bool
		pushRemote   string
		baseRemoteIs string
	}{
		{"a fork", "git@github.com:me/app.git", "git@github.com:org/app.git", "gh pr create --repo org/app --base main --head me:land/1 --title", false, "fork", "upstream"},
		{"a fork over https, owner in another case", "https://github.com/Me/app", "ssh://git@github.com/org/app.git", "--repo org/app --base main --head Me:land/1 ", false, "fork", "upstream"},
		{"a fork on an enterprise host", "git@ghe.example.com:me/app.git", "https://ghe.example.com/org/app", "--repo ghe.example.com/org/app --base main --head me:land/1 ", false, "fork", "upstream"},
		{"one repository, two URL forms", "git@github.com:org/app.git", "https://github.com/ORG/app", "gh pr create --base main --head land/1 --title", false, "fork", "upstream"},
		{"one remote", "git@github.com:org/app.git", "git@github.com:org/app.git", "gh pr create --base main --head land/1 --title", false, "origin", "origin"},
		{"one remote, a path", "/srv/app.git", "/srv/app.git", "gh pr create --base main --head land/1 --title", false, "origin", "origin"},
		{"a URL emu cannot read", "git@gitlab.example.com:me/app.git/x", "git@github.com:org/app.git", "gh pr create --base main --head land/1 --title", true, "fork", "upstream"},
		{"two hosts", "git@github.com:me/app.git", "git@ghe.example.com:org/app.git", "gh pr create --base main --head land/1 --title", true, "fork", "upstream"},
		{"no URL", "", "", "gh pr create --base main --head land/1 --title", true, "fork", "upstream"},
	} {
		urls := map[string]string{tc.pushRemote: tc.push, tc.baseRemoteIs: tc.base}
		tg := prTarget{remote: tc.pushRemote, base: "main", baseRemote: tc.baseRemoteIs}.withFork(func(remote string, push bool) string {
			if remote == tc.baseRemoteIs && tc.pushRemote == tc.baseRemoteIs && push {
				return tc.push
			}
			return urls[remote]
		})
		d := buildPRDraft(p, sets, prTree{}, tg, "/d.md")
		if d.PRCreate == nil || !strings.Contains(d.PRCreate.Command, tc.wantCommand) || (d.Note != "") != tc.wantNote {
			t.Errorf("%s: %+v, note %q; want %q (note %v)", tc.name, d.PRCreate, d.Note, tc.wantCommand, tc.wantNote)
		}
		if tc.wantNote && !strings.Contains(prDraftText(d), "note: emu cannot tell whether remote "+tc.pushRemote) {
			t.Errorf("%s: the note is not printed:\n%s", tc.name, prDraftText(d))
		}
	}
}

// The Closes lines and the title name the tracker's issues unless the base repository is known to be the tracker.
func TestPRDraftNamesTheTracker(t *testing.T) {
	t.Parallel()
	p, sets := prPlan("land/5", []prStep{{task: "a", issues: []int{5}}, {task: "b"}})
	tracker := ghctx.Repo{Owner: "owner", Name: "app"}
	for _, tc := range []struct {
		name, base, url string
		tracker         ghctx.Repo
		want            string
	}{
		{"another tracker", "main", "git@github.com:owner/app.git", ghctx.Repo{Owner: "owner", Name: "tracker"}, "owner/tracker#5"},
		{"the base repository", "main", "https://github.com/Owner/App", tracker, "#5"},
		{"a URL emu cannot read", "main", "/srv/app.git", tracker, "owner/app#5"},
		{"the same name on another host", "main", "git@ghe.example.com:owner/app.git", tracker, "owner/app#5"},
		{"no base", "", "git@github.com:owner/app.git", tracker, "owner/app#5"},
		{"no issues_repo", "main", "git@github.com:owner/app.git", ghctx.Repo{}, "#5"},
	} {
		tg := prTarget{remote: "origin", base: tc.base, baseRemote: "origin"}.withTracker(tc.tracker, "github.com",
			func(string, bool) string { return tc.url })
		d := buildPRDraft(p, sets, prTree{}, tg, "/d.md")
		if md := prMarkdown(d); !strings.Contains(md, "\nCloses "+tc.want+"\n\n") || d.Title != "Land "+tc.want+", b" {
			t.Errorf("%s: title %q, body:\n%s\nwant %s", tc.name, d.Title, md, tc.want)
		}
	}
}
