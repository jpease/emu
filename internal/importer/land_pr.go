package importer

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/sys"
)

// PRDraftDoc is the pull request body emu land drafts once a series of two or more commits landed whole (#219,
// D-540), as `emu land --json` carries it in pr_draft: Path the draft file, Title, Head the branch the series landed
// into, Base the upstream branch of the branch it started from ("" for none, D-541), Remote the remote Push sends Head
// to, and the two commands, which emu prints and never runs. PRCreate is nil when Head is its own upstream branch.
// Note is "" unless emu could not tell whether Remote is a fork of the base's repository (D-541).
// ClosesRepo is the repo's issues_repo that the title and the Closes lines name Closes in, "" when a bare #N names
// them: the base repository is that tracker, or the repo has none.
// Closes and the commands are emu's own; every path, subject and changeset line is the sessions' text, sanitized and,
// in the draft, quoted as code (D-542): the document is marked untrusted.
type PRDraftDoc struct {
	Path        string          `json:"path"`
	Title       string          `json:"title"`
	Head        string          `json:"head"`
	Base        string          `json:"base"`
	Remote      string          `json:"remote"`
	Push        sys.Action      `json:"push"`
	PRCreate    *sys.Action     `json:"pr_create"`
	Note        string          `json:"note"`
	Closes      []int           `json:"closes"`
	ClosesRepo  string          `json:"closes_repo"`
	SharedFiles []SharedFileDoc `json:"shared_files"`
	Commits     []PRCommitDoc   `json:"commits"`
	// Changesets says the tree the series leaves has a .changeset directory: only then are changesets read and a
	// package change without one named (D-543).
	Changesets     bool   `json:"changesets"`
	CombinedVerify string `json:"combined_verify"` // passed, flagged or not_run, as the window showed it
	CombinedBase   string `json:"combined_verify_base"`
	Untrusted      bool   `json:"untrusted"`
}

// SharedFileDoc is a path that two or more of the landed commits change, with each of those commits in landing order.
type SharedFileDoc struct {
	Path    string   `json:"path"`
	Commits []string `json:"commits"`
}

// PRCommitDoc is one landed commit of the draft: the step's commit and task (or the repo's own workspace's Branch),
// the issues its task's record holds, the subject of every commit it brings (oldest first), its verify result and the
// base's beside a flag as the window showed them, the changesets it adds, and the packages it changes with none.
// Breaking is BreakingSubject (a conventional "type(scope)!:" subject) or a changeset starting **Breaking:**.
type PRCommitDoc struct {
	Commit                   string         `json:"commit"`
	Task                     string         `json:"task"`
	WorkspaceName            string         `json:"workspace_name"`
	Branch                   string         `json:"branch"`
	Issues                   []int          `json:"issues"`
	Subjects                 []string       `json:"subjects"`
	Breaking                 bool           `json:"breaking"`
	BreakingSubject          bool           `json:"breaking_subject"`
	Changesets               []ChangesetDoc `json:"changesets"`
	PackagesWithoutChangeset []string       `json:"packages_without_changeset"`
	Verify                   string         `json:"verify"`
	VerifyBase               string         `json:"verify_base"`
}

// ChangesetDoc is a .changeset/*.md file a commit adds: each package bump of its front matter, whether its text starts
// with **Breaking:**, and its first line of text.
type ChangesetDoc struct {
	Path     string    `json:"path"`
	Bumps    []BumpDoc `json:"bumps"`
	Breaking bool      `json:"breaking"`
	Summary  string    `json:"summary"`
}

// BumpDoc is one package line of a changeset's front matter: the package and major, minor or patch.
type BumpDoc struct {
	Package string `json:"package"`
	Bump    string `json:"bump"`
}

// maxChangeset is the largest changeset file the draft reads, in bytes; a larger one is listed with no bump read.
const maxChangeset = 64 << 10

// DraftPR writes the pull request draft of p, a series that landed whole, to $EMU_STATE/land/pr-<head>.md (PRDraftPath)
// and prints where it is and the git push and gh pr create that push the branch and open the pull request (D-540).
// from is the branch the series started from: p's own branch, or with --new-branch the one it was made from. It
// reads git objects and config alone, and pushes nothing. tracker is the repo's issues_repo, on the GitHub host
// trackerHost ("" for github.com), which holds the issues of the landed tasks. An error means no draft was written and
// nothing printed; the series stays landed (emu land warns).
func DraftPR(w io.Writer, stateDir string, p LandPlan, from string, tracker ghctx.Repo, trackerHost string) (*PRDraftDoc, error) {
	repo, head := p.Steps[0].Target.Root, strings.TrimPrefix(p.Ref, "refs/heads/")
	files, err := reviewOutput(repo, "ls-tree", "-r", "-z", "--name-only", "--full-tree", p.Confirmation.Tree)
	if err != nil {
		return nil, sys.Errorf("git ls-tree %s: %v", short12(p.Confirmation.Tree), err)
	}
	tree := treeFacts(strings.Split(strings.TrimSuffix(string(files), "\x00"), "\x00"))
	sets := make([][]ChangesetDoc, len(p.Steps))
	if tree.changesets {
		prev := p.Head
		for i, s := range p.Steps {
			if sets[i], err = addedChangesets(repo, prev, s.Tree); err != nil {
				return nil, err
			}
			prev = s.Tree
		}
	}
	url := remoteURLGetter(repo)
	t := prTargetOf(gitConfigGetter(repo), head, from).withFork(url).withTracker(tracker, cmp.Or(trackerHost, ghctx.DefaultHost), url)
	d := buildPRDraft(p, sets, tree, t, PRDraftPath(stateDir, head))
	if err := os.MkdirAll(filepath.Dir(d.Path), 0o700); err != nil {
		return nil, err
	}
	if err := config.WriteAtomic(d.Path, []byte(prMarkdown(d)), 0o600); err != nil {
		return nil, err
	}
	_, _ = fmt.Fprint(w, prDraftText(d))
	return &d, nil
}

// PRDraftPath is the draft of a series landed into branch: $EMU_STATE/land/pr-<branch>.md, the branch made a file
// name (D-540): each "/" becomes "-", every byte but an ASCII letter, digit, ".", "_" or "-" becomes "_", and the
// name is cut to 200 bytes. A name the sanitising or the cut changed ends in "-" and the first 12 hex digits of the
// SHA-256 of the raw branch name, so branches that sanitise alike (land/x and land-x) keep apart (#233).
func PRDraftPath(stateDir, branch string) string {
	const maxName = 200
	b := []byte(branch)
	for i, c := range b {
		switch {
		case c == '/':
			b[i] = '-'
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			b[i] = '_'
		}
	}
	name := string(b)
	if name != branch || len(name) > maxName {
		sum := sha256.Sum256([]byte(branch))
		suffix := "-" + hex.EncodeToString(sum[:6])
		name = name[:min(len(name), maxName-len(suffix))] + suffix
	}
	return filepath.Join(stateDir, "land", "pr-"+name+".md")
}

// prTree is what the draft reads from the tree a series leaves: whether it has a .changeset directory, and every
// directory below the top that holds a package.json, which D-543 counts as a package.
type prTree struct {
	changesets bool
	packages   map[string]bool
}

// treeFacts is the prTree of files, every path of the tree.
func treeFacts(files []string) prTree {
	t := prTree{packages: map[string]bool{}}
	for _, f := range files {
		if strings.HasPrefix(f, ".changeset/") {
			t.changesets = true
		}
		if dir, ok := strings.CutSuffix(f, "/package.json"); ok {
			t.packages[dir] = true
		}
	}
	return t
}

// packageOf is the package p is a file of: the nearest directory above it in packages; "" for none.
func packageOf(p string, packages map[string]bool) string {
	for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
		if packages[d] {
			return d
		}
	}
	return ""
}

// isChangeset reports whether p is a changeset file: a .md directly under .changeset, other than its README.md.
func isChangeset(p string) bool {
	name, ok := strings.CutPrefix(p, ".changeset/")
	return ok && !strings.Contains(name, "/") && strings.HasSuffix(name, ".md") && name != "README.md"
}

// addedChangesets is each changeset file the tree to adds to from (a commit or a tree), in path order.
func addedChangesets(repo, from, to string) ([]ChangesetDoc, error) {
	_, added, _, err := landedPaths(repo, from, to)
	if err != nil {
		return nil, err
	}
	out := []ChangesetDoc{}
	for _, p := range added {
		if !isChangeset(p) {
			continue
		}
		size, err := reviewOutput(repo, "cat-file", "-s", to+":"+p)
		if err != nil {
			return nil, sys.Errorf("git cat-file %s: %v", sys.SanitizeLine(p), err)
		}
		if n, err := strconv.Atoi(strings.TrimSpace(string(size))); err != nil || n > maxChangeset {
			out = append(out, ChangesetDoc{Path: sys.SanitizeLine(p), Bumps: []BumpDoc{}})
			continue
		}
		b, err := reviewOutput(repo, "cat-file", "blob", to+":"+p)
		if err != nil {
			return nil, sys.Errorf("git cat-file %s: %v", sys.SanitizeLine(p), err)
		}
		out = append(out, parseChangeset(p, string(b)))
	}
	return out, nil
}

// bumpLine is one package line of a changeset's front matter: the package, quoted or not, and its bump.
var bumpLine = regexp.MustCompile(`^\s*(?:'([^']+)'|"([^"]+)"|([^\s'"][^:]*?))\s*:\s*(major|minor|patch)\s*$`)

// parseChangeset reads the changeset file at p with content s: each package bump of the front matter between its
// first two "---" lines, and from the text after it whether it starts with **Breaking:** and its first line. A file
// with no front matter has no bump, and all of it is its text.
func parseChangeset(p, s string) ChangesetDoc {
	d := ChangesetDoc{Path: sys.SanitizeLine(p), Bumps: []BumpDoc{}}
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	body := lines
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		if end := slices.IndexFunc(lines[1:], func(l string) bool { return strings.TrimSpace(l) == "---" }); end >= 0 {
			for _, l := range lines[1 : end+1] {
				if m := bumpLine.FindStringSubmatch(l); m != nil {
					d.Bumps = append(d.Bumps, BumpDoc{Package: sys.SanitizeLine(m[1] + m[2] + m[3]), Bump: m[4]})
				}
			}
			body = lines[end+2:]
		}
	}
	text := strings.TrimSpace(strings.Join(body, "\n"))
	d.Breaking = strings.HasPrefix(text, "**Breaking:**")
	first, _, _ := strings.Cut(text, "\n")
	d.Summary = sys.SanitizeLine(strings.TrimSpace(first))
	return d
}

// breakingSubject is a conventional commit subject marked breaking: "type!:" or "type(scope)!:".
var breakingSubject = regexp.MustCompile(`^[A-Za-z]+(\([^()]*\))?!:`)

// prTarget is where the draft's commands send the branch: the remote git push sends it to, and the upstream branch the
// pull request is opened against ("" for none). Own is set when that upstream is the branch itself on that remote,
// where no pull request can be opened. baseRemote is the remote that upstream is on. fork is the repository remote
// pushes to when it is not the one the base is in (head: "me/app" of a fork of "org/app"), and baseRepo the base's, as
// gh names it (OWNER/NAME, with HOST/ before them off github.com); note says why emu could not tell. tracker is
// PRDraftDoc.ClosesRepo.
type prTarget struct {
	remote, base, baseRemote string
	own                      bool
	fork                     ghctx.Repo
	baseRepo, note           string
	tracker                  string
}

// prTargetOf is the prTarget of the series landed into head, which started from branch from (head itself, or with
// --new-branch the branch it was made from); get reads a git config key, "" when unset (D-541). The remote is head's
// branch.<head>.pushRemote, then for a new branch from's, then remote.pushDefault, then branch.<head>.remote, then
// from's, then origin; a remote of "." (the repo itself) or one that starts with "-" counts as unset. The base is
// from's upstream branch (branch.<from>.merge) on a remote.
func prTargetOf(get func(key string) string, head, from string) prTarget {
	keys := []string{"branch." + head + ".pushRemote", "branch." + from + ".pushRemote", "remote.pushDefault", "branch." + head + ".remote", "branch." + from + ".remote"}
	t := prTarget{remote: "origin"}
	for _, k := range keys {
		if r := get(k); r != "" && r != "." && !strings.HasPrefix(r, "-") {
			t.remote = r
			break
		}
	}
	up := get("branch." + from + ".remote")
	if base, ok := strings.CutPrefix(get("branch."+from+".merge"), "refs/heads/"); ok && up != "" && up != "." {
		t.base, t.baseRemote = base, up
		t.own = base == head && up == t.remote
	}
	return t
}

// withFork is t with fork, baseRepo and note set from the URLs of the push remote and of the base's remote, which url
// reads (the push URL when push is set, with insteadOf rewrites applied; "" when unreadable). The two are the same
// repository when both parse as GitHub repository URLs, on one host, to one owner and name. A series with no base has
// nothing to compare. A pair that is not a pair of such URLs, or is on two hosts, keeps the command as it was and sets a
// note: emu cannot tell a fork from the base's own repository.
func (t prTarget) withFork(url func(remote string, push bool) string) prTarget {
	if t.base == "" || t.own {
		return t
	}
	pushURL, baseURL := url(t.remote, true), url(t.baseRemote, false)
	if pushURL != "" && pushURL == baseURL {
		return t
	}
	pushHost, pushRepo, perr := ghctx.ParseRepoURL(pushURL)
	baseHost, baseRepo, berr := ghctx.ParseRepoURL(baseURL)
	switch {
	case perr != nil || berr != nil || pushHost != baseHost:
		t.note = fmt.Sprintf("emu cannot tell whether remote %s is a fork of the repository of remote %s: its URLs do not both name one GitHub host "+
			"(https://HOST/OWNER/NAME, ssh://git@HOST/OWNER/NAME or git@HOST:OWNER/NAME). If it is a fork, gh pr create needs --repo OWNER/NAME and --head OWNER:BRANCH.",
			sys.SanitizeLine(t.remote), sys.SanitizeLine(t.baseRemote))
	case !pushRepo.Same(baseRepo):
		t.fork = pushRepo
		t.baseRepo = baseRepo.String()
		if baseHost != ghctx.DefaultHost {
			t.baseRepo = baseHost + "/" + t.baseRepo
		}
	}
	return t
}

// withTracker is t with tracker set to repo, the issues_repo on host, unless it is the zero Repo or the URL of the
// base's remote, which url reads, names that repository. With no base, or a URL that names none, emu cannot tell
// which repository a bare #N would close an issue of, so it is set.
func (t prTarget) withTracker(repo ghctx.Repo, host string, url func(remote string, push bool) string) prTarget {
	if repo.IsZero() {
		return t
	}
	if t.base != "" {
		baseHost, base, err := ghctx.ParseRepoURL(url(t.baseRemote, false))
		if err == nil && strings.EqualFold(baseHost, host) && base.Same(repo) {
			return t
		}
	}
	t.tracker = repo.String()
	return t
}

// remoteURLGetter reads the URL of a remote of repo through git, so insteadOf and pushInsteadOf apply; "" when git
// cannot say.
func remoteURLGetter(repo string) func(remote string, push bool) string {
	return func(remote string, push bool) string {
		args := []string{"remote", "get-url"}
		if push {
			args = append(args, "--push")
		}
		out, err := reviewOutput(repo, append(args, "--", remote)...)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
}

// gitConfigGetter reads git config keys of repo; "" for a key that is unset or cannot be read.
func gitConfigGetter(repo string) func(string) string {
	return func(key string) string {
		out, err := reviewOutput(repo, "config", "--get", key)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
}

// buildPRDraft is the draft of p, a series that landed whole: sets the changesets each step adds, tree what the tree it
// leaves holds, t where its commands send it, and file the draft's path.
func buildPRDraft(p LandPlan, sets [][]ChangesetDoc, tree prTree, t prTarget, file string) PRDraftDoc {
	head := strings.TrimPrefix(p.Ref, "refs/heads/")
	d := PRDraftDoc{Path: file, Head: head, Base: t.base, Remote: t.remote, Note: t.note, Closes: []int{}, ClosesRepo: t.tracker, SharedFiles: []SharedFileDoc{}, Commits: []PRCommitDoc{},
		Changesets: tree.changesets, CombinedVerify: verifyClass(p.CombinedVerify), CombinedBase: flagBase(p.CombinedVerify), Untrusted: true}
	var names []string
	for i, s := range p.Steps {
		d.Commits = append(d.Commits, prCommit(s, p.Confirmation.Landings[i], sets[i], tree))
		d.Closes = append(d.Closes, s.Target.Issues...)
		if s.Target.Task != "" && len(s.Target.Issues) == 0 {
			names = append(names, s.Target.Task)
		}
	}
	slices.Sort(d.Closes)
	d.Closes = slices.Compact(d.Closes)
	d.SharedFiles = sharedFiles(p.Steps)
	slices.Sort(names)
	d.Title = prTitle(d.ClosesRepo, d.Closes, slices.Compact(names), len(p.Steps))
	d.Push = sys.NewOwnerAction("push", "git", "push", "-u", t.remote, head)
	if !t.own {
		words, ref := []string{"gh", "pr", "create"}, head
		if !t.fork.IsZero() {
			words, ref = append(words, "--repo", t.baseRepo), t.fork.Owner+":"+head
		}
		if t.base != "" {
			words = append(words, "--base", t.base)
		}
		a := sys.NewOwnerAction("pr_create", append(words, "--head", ref, "--title", d.Title, "--body-file", file)...)
		d.PRCreate = &a
	}
	return d
}

// prCommit is step s of a landed series as the draft lists it, with l what the window showed of it, sets the
// changesets it adds and tree what the tree the series leaves holds.
func prCommit(s LandStep, l ConfirmLanding, sets []ChangesetDoc, tree prTree) PRCommitDoc {
	c := PRCommitDoc{Commit: s.Commit, Task: s.Target.Task, WorkspaceName: s.Target.name().String(), Branch: sys.SanitizeLine(s.Target.Branch), Issues: []int{}, Subjects: []string{},
		Changesets: []ChangesetDoc{}, PackagesWithoutChangeset: []string{}, Verify: l.Untrusted.Verify.Result, VerifyBase: l.Untrusted.Verify.Base}
	c.Issues = append(c.Issues, s.Target.Issues...)
	c.Changesets = append(c.Changesets, sets...)
	// The window's list is "<full name> <subject>", newest first.
	for _, line := range slices.Backward(l.Untrusted.Commits) {
		_, subject, _ := strings.Cut(line, " ")
		c.Subjects = append(c.Subjects, subject)
		c.BreakingSubject = c.BreakingSubject || breakingSubject.MatchString(subject)
	}
	c.Breaking = c.BreakingSubject || slices.ContainsFunc(c.Changesets, func(cs ChangesetDoc) bool { return cs.Breaking })
	if !tree.changesets || len(c.Changesets) > 0 {
		return c
	}
	for _, f := range s.Paths {
		if pkg := packageOf(f, tree.packages); pkg != "" && !slices.Contains(c.PackagesWithoutChangeset, pkg) {
			c.PackagesWithoutChangeset = append(c.PackagesWithoutChangeset, pkg)
		}
	}
	slices.Sort(c.PackagesWithoutChangeset)
	for k, pkg := range c.PackagesWithoutChangeset {
		c.PackagesWithoutChangeset[k] = sys.SanitizeLine(pkg)
	}
	return c
}

// sharedFiles is each path two or more of steps change, in path order, with those steps' commits in order.
func sharedFiles(steps []LandStep) []SharedFileDoc {
	touched := map[string][]string{}
	for _, s := range steps {
		for _, f := range s.Paths {
			touched[f] = append(touched[f], s.Commit)
		}
	}
	out := []SharedFileDoc{}
	for f, cs := range touched {
		if len(cs) > 1 {
			out = append(out, SharedFileDoc{Path: sys.SanitizeLine(f), Commits: cs})
		}
	}
	slices.SortFunc(out, func(a, b SharedFileDoc) int { return cmp.Compare(a.Path, b.Path) })
	return out
}

// prTitle is the pull request's title: Land and each issue, then the name of each task with none ("Land #205, #210,
// fix-login"), or for the repo's own workspace's commits alone "Land N commits". An issue is written with tracker
// before its "#" (PRDraftDoc.ClosesRepo). Every part is emu's own.
func prTitle(tracker string, issues []int, names []string, n int) string {
	var parts []string
	for _, i := range issues {
		parts = append(parts, tracker+"#"+strconv.Itoa(i))
	}
	parts = append(parts, names...)
	if len(parts) == 0 {
		return fmt.Sprintf("Land %d commits", n)
	}
	return "Land " + strings.Join(parts, ", ")
}

// mdCode is s, a sanitized line of session text, as a markdown code span (D-542): between backtick runs one longer
// than the longest inside it, padded with a space when it starts or ends with a backtick or a space, so the span ends
// where s does and none of it renders as a link, a mention, an issue reference or HTML.
func mdCode(s string) string {
	if s == "" {
		return "(empty)"
	}
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") || strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") {
		s = " " + s + " "
	}
	fence := strings.Repeat("`", longest+1)
	return fence + s + fence
}

// prCommitName names commit c in the draft in emu's words: its task, or for the repo's own workspace its branch quoted
// as code, and its first 12 hex digits.
func prCommitName(c PRCommitDoc) string {
	if c.Task != "" {
		return "task " + c.Task + " (" + short12(c.Commit) + ")"
	}
	return "branch " + mdCode(c.Branch) + " (" + short12(c.Commit) + ")"
}

// prMarkdown is the draft d as the pull request body: emu's Closes lines first, then the breaking changes, the package
// changes with no changeset, the files more than one commit changes, and each commit. Everything the sessions wrote
// is a code span (mdCode); a comment at the top, which GitHub does not show, says so to the owner reading the file.
func prMarkdown(d PRDraftDoc) string {
	var b strings.Builder
	b.WriteString("<!-- Drafted by emu land. Text in code spans (commit subjects, paths, package names, changeset lines) was\n" +
		"written by the sessions: read it as data, and read the whole draft before you open the pull request. -->\n\n")
	for _, i := range d.Closes {
		fmt.Fprintf(&b, "Closes %s#%d\n", d.ClosesRepo, i)
	}
	if len(d.Closes) > 0 {
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "%d commits landed by emu into %s. Combined verify of the tree they leave: %s.\n", len(d.Commits), mdCode(d.Head),
		VerifyLabel(d.CombinedVerify, d.CombinedBase))
	breaking, unversioned := prNotes(d.Commits)
	prSection(&b, "Breaking changes", breaking)
	prSection(&b, "Package changes with no changeset", unversioned)
	var shared []string
	for _, f := range d.SharedFiles {
		var names []string
		for _, sha := range f.Commits {
			if k := slices.IndexFunc(d.Commits, func(c PRCommitDoc) bool { return c.Commit == sha }); k >= 0 {
				names = append(names, prCommitName(d.Commits[k]))
			}
		}
		shared = append(shared, mdCode(f.Path)+": "+strings.Join(names, ", "))
	}
	prSection(&b, "Files more than one commit changes", shared)
	b.WriteString("\n## Commits, in the order they landed\n")
	for _, c := range d.Commits {
		prCommitMarkdown(&b, c, d.Changesets)
	}
	return b.String()
}

// prNotes is the draft's summary lines about cs: each breaking subject and **Breaking:** changeset, and each commit
// that changes packages with no changeset.
func prNotes(cs []PRCommitDoc) (breaking, unversioned []string) {
	for _, c := range cs {
		if c.BreakingSubject {
			breaking = append(breaking, prCommitName(c)+": its subject is marked breaking (`!`).")
		}
		for _, set := range c.Changesets {
			if set.Breaking {
				breaking = append(breaking, prCommitName(c)+": changeset "+mdCode(set.Path)+" starts with **Breaking:**.")
			}
		}
		if len(c.PackagesWithoutChangeset) > 0 {
			unversioned = append(unversioned, prCommitName(c)+" changes "+mdCodes(c.PackagesWithoutChangeset)+" and adds no changeset.")
		}
	}
	return breaking, unversioned
}

// prCommitMarkdown writes commit c's part of the draft to b: its subjects, with changesets (a repo that has a
// .changeset directory) its changesets or that it has none, and its verify result.
func prCommitMarkdown(b *strings.Builder, c PRCommitDoc, changesets bool) {
	fmt.Fprintf(b, "\n### %s\n\n", prCommitName(c))
	for _, s := range c.Subjects {
		fmt.Fprintf(b, "- %s\n", mdCode(s))
	}
	if c.BreakingSubject {
		b.WriteString("- Breaking: a subject is marked `!`.\n")
	}
	if changesets {
		for _, cs := range c.Changesets {
			fmt.Fprintf(b, "- Changeset %s:%s", mdCode(cs.Path), prBumps(cs.Bumps))
			if cs.Breaking {
				b.WriteString(", breaking")
			}
			if cs.Summary != "" {
				b.WriteString(": " + mdCode(cs.Summary))
			}
			b.WriteString(".\n")
		}
		if len(c.Changesets) == 0 {
			b.WriteString("- No changeset")
			if len(c.PackagesWithoutChangeset) > 0 {
				b.WriteString(", though it changes " + mdCodes(c.PackagesWithoutChangeset))
			}
			b.WriteString(".\n")
		}
	}
	fmt.Fprintf(b, "- Verify: %s.\n", VerifyLabel(c.Verify, c.VerifyBase))
}

// prSection writes a "## title" list of items to b; nothing for none.
func prSection(b *strings.Builder, title string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, "\n## %s\n\n", title)
	for _, it := range items {
		fmt.Fprintf(b, "- %s\n", it)
	}
}

// mdCodes is each of ss as a code span, joined by ", ".
func mdCodes(ss []string) string {
	q := make([]string, len(ss))
	for i, s := range ss {
		q[i] = mdCode(s)
	}
	return strings.Join(q, ", ")
}

// prBumps is a changeset's bumps in the draft's words, with a leading space: " `pkg` minor, `other` patch", or " no
// package bump read".
func prBumps(bs []BumpDoc) string {
	if len(bs) == 0 {
		return " no package bump read"
	}
	parts := make([]string, len(bs))
	for i, bp := range bs {
		parts[i] = mdCode(bp.Package) + " " + bp.Bump
	}
	return " " + strings.Join(parts, ", ")
}

// prDraftText is what emu land prints about the draft d: where it is, that the sessions wrote part of it, and the
// commands that push the branch and open the pull request, which are the owner's to run.
func prDraftText(d PRDraftDoc) string {
	s := "Pull request body drafted in " + d.Path + "\n  read it first: parts of it are the sessions' text\n" +
		"Push the branch (your pre-push hooks run) and open the pull request:\n  " + d.Push.Command + "\n"
	if d.PRCreate != nil {
		s += "  " + d.PRCreate.Command + "\n"
		if d.Note != "" {
			var b strings.Builder
			sys.Say(&b, sys.NoteLine, "%s", d.Note)
			s += b.String()
		}
		return s
	}
	return s + "No pull request: " + d.Head + " pushes to its own upstream branch.\n  emu land --new-branch lands a series into a branch of its own\n"
}
