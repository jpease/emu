package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/ghctx"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// emu land --push (#43, D-194; docs/design/pr-landing.md section 6): one confirmed commit, pushed by object name to a
// branch emu names on the remote host policy names, with the owner's git credentials, hooks off and no force. Every
// name that reaches git is the host's or emu's: the remote and repository from policy, the effective URLs from the
// host repo's .git/config, the base from the checked-out branch's upstream, the commit as a full object name, and the
// remote branch emu/<task>/<sha12>. The session's branch name reaches no argument, ref or URL.

// PushPolicy is what host policy says about emu land --push for a repo: the repo-only push_remote, push_repo and
// push_allow_ci_changes, and the global gh_host. The repo's ci_paths come with its Acceptance (CIPaths).
type PushPolicy struct {
	Remote  string     // push_remote; "" when unset
	Repo    ghctx.Repo // push_repo; zero when unset
	Host    string     // gh_host; "" is ghctx.DefaultHost
	AllowCI bool       // push_allow_ci_changes
	File    string     // the policy file, for the refusal when a key is unset
}

// Enabled reports whether both push_remote and push_repo are set: --push is off unless they are.
func (pp PushPolicy) Enabled() bool { return pp.Remote != "" && !pp.Repo.IsZero() }

func (pp PushPolicy) host() string {
	if pp.Host == "" {
		return ghctx.DefaultHost
	}
	return pp.Host
}

// CheckEnabled refuses --push unless the repo's table sets both keys, naming the policy file as --issue does
// without issues_repo.
func (pp PushPolicy) CheckEnabled(repo string) error {
	if pp.Enabled() {
		return nil
	}
	return sys.RefuseNoTry(fmt.Sprintf("emu land --push needs push_remote = \"REMOTE\" and push_repo = \"owner/name\" in the [repo] table of %s for %s "+
		"(emu never derives them from the repo); nothing pushed", pp.File, repo))
}

// PushPlan is a push worked out and not yet done: what the confirmation shows, and what PushTo checks again under the
// lock once the owner has confirmed.
type PushPlan struct {
	Target       LandTarget
	Commit       string   // the commit to push
	Tree         string   // its tree
	Ref          string   // the checked-out branch, refs/heads/<name>, whose upstream is the base
	BaseCommit   string   // refs/remotes/<remote>/<base> after the fetch
	Range        []string // every commit the push adds to the base, newest first: the list the window shows
	Publish      ConfirmPublish
	Confirmation Confirmation
}

// PushHead is the branch emu pushes commit to for task: emu/<task>/<sha12>, or emu/land/<sha12> for the repo's own
// workspace (task "").
func PushHead(task, commit string) string {
	if task == "" {
		task = "land"
	}
	return "emu/" + task + "/" + short12(commit)
}

// CompareURL is the URL on host that opens a pull request of head into base of repo, each part percent-encoded.
func CompareURL(host string, repo ghctx.Repo, base, head string) string {
	path := func(s string) string {
		parts := strings.Split(s, "/")
		for i, p := range parts {
			parts[i] = url.PathEscape(p)
		}
		return strings.Join(parts, "/")
	}
	return "https://" + host + "/" + url.PathEscape(repo.Owner) + "/" + url.PathEscape(repo.Name) + "/compare/" + path(base) + "..." + path(head) + "?expand=1"
}

// PreparePush works out the push of t's tip to the remote pp names, and the confirmation that shows it. It reads the
// base (the checked-out branch's upstream, which must be on pp.Remote), checks the remote's effective URLs, fetches
// the base, and refuses a tip already in the base, a push that would add a commit some host ref outside refs/agent/
// holds, a change to CI configuration unless pp.AllowCI, and a Git LFS pointer. It writes the fetched base's
// remote-tracking ref and nothing else; the host tree is neither read nor written.
func PreparePush(t LandTarget, pp PushPolicy, a Acceptance, v Verification) (PushPlan, error) {
	repo := t.Root
	ref, base, err := pushBase(repo, pp.Remote)
	if err != nil {
		return PushPlan{}, err
	}
	pushURL, err := checkRemoteURLs(repo, pp)
	if err != nil {
		return PushPlan{}, err
	}
	baseCommit, err := fetchBase(repo, pp.Remote, base, "nothing pushed")
	if err != nil {
		return PushPlan{}, err
	}
	h, reviewed, err := landHead(t, v)
	if err != nil {
		return PushPlan{}, err
	}
	track := trackingRef(pp.Remote, base)
	r, err := pushRange(t, pp.Remote, h.sha, track)
	if err != nil {
		return PushPlan{}, err
	}
	mb, err := reviewOutput(repo, "merge-base", track, h.sha)
	if err != nil {
		return PushPlan{}, sys.RefuseNoTry(fmt.Sprintf("%s (%s) has no common history with %s/%s; nothing pushed", sys.SanitizeLine(t.Branch), short12(h.sha), pp.Remote, base))
	}
	from := strings.TrimSpace(string(mb))
	ci, err := pushCIChanges(t, h.sha, from, track, a.CIPaths, pp.AllowCI)
	if err != nil {
		return PushPlan{}, err
	}
	if err := refuseLFS(t, h.sha, track); err != nil {
		return PushPlan{}, err
	}
	tree := treeOf(repo, h.sha)
	report, err := readBranchFrom(repo, baseCommit, h, base, a)
	if err != nil {
		return PushPlan{}, err
	}
	text, err := confirmationText(repo, h, report, baseCommit, from, tree, ci)
	if err != nil {
		return PushPlan{}, err
	}
	pub := ConfirmPublish{Remote: pp.Remote, PushURL: pushURL, Repo: pp.Repo.String(), Host: pp.host(), Base: base, Head: PushHead(t.Task, h.sha)}
	return PushPlan{Target: t, Commit: h.sha, Tree: tree, Ref: ref, BaseCommit: baseCommit, Range: r, Publish: pub,
		Confirmation: Confirmation{Format: ConfirmationFormat, Repo: repo, Target: TargetPush, Into: base, Head: baseCommit, Tree: tree,
			Mode: workspace.LandPush, Publish: &pub, Untrusted: ConfirmSeries{DiffStat: text.DiffStat},
			Landings: []ConfirmLanding{{Commit: h.sha, Tree: tree, Task: t.Task, Reviewed: reviewed, Untrusted: text}}}}, nil
}

// trackingRef is the remote-tracking ref emu fetches base into.
func trackingRef(remote, base string) string { return "refs/remotes/" + remote + "/" + base }

// pushBase is the checked-out branch of repo and its upstream's branch on remote: the base the push is measured
// against, the branch a local landing would land into. HEAD off a branch, or a branch whose upstream is not on
// remote, refuses.
func pushBase(repo, remote string) (ref, base string, err error) {
	out, err := reviewOutput(repo, "symbolic-ref", "-q", "HEAD")
	ref = strings.TrimSpace(string(out))
	name, ok := strings.CutPrefix(ref, "refs/heads/")
	if err != nil || !ok {
		return "", "", sys.Refuse(fmt.Sprintf("HEAD of %s is not on a branch; emu land --push measures the push against the checked-out branch's upstream", repo),
			"git -C "+sys.ShellQuote(repo)+" switch BRANCH")
	}
	up, _ := reviewOutput(repo, "config", "--get", "branch."+name+".remote")
	merge, _ := reviewOutput(repo, "config", "--get", "branch."+name+".merge")
	b, ok := strings.CutPrefix(strings.TrimSpace(string(merge)), "refs/heads/")
	if strings.TrimSpace(string(up)) != remote || !ok {
		return "", "", sys.Refuse(fmt.Sprintf("the checked-out branch %s of %s has no upstream on %s, the policy's push_remote; emu land --push measures the push against it",
			sys.SanitizeLine(name), repo, remote), "git -C "+sys.ShellQuote(repo)+" branch --set-upstream-to="+remote+"/BRANCH")
	}
	if _, err := repopkg.ParseBranchName(b); err != nil {
		return "", "", sys.RefuseNoTry(fmt.Sprintf("the upstream of %s in %s is %s, not a branch emu can push against; nothing pushed",
			sys.SanitizeLine(name), repo, sys.SanitizeLine(b)))
	}
	return ref, b, nil
}

// checkRemoteURLs is the effective push URL of pp.Remote in repo, once its effective fetch and push URLs (insteadOf
// and pushInsteadOf applied, every pushurl listed) are known to be one each and to name pp.Repo on pp's host: the
// fetch must reach the repository the push does, since the owner-commit check reads the fetched base.
func checkRemoteURLs(repo string, pp PushPolicy) (string, error) {
	var pushURL string
	for _, push := range []bool{false, true} {
		args, what := []string{"remote", "get-url", "--all", pp.Remote}, "fetch"
		if push {
			args, what = []string{"remote", "get-url", "--push", "--all", pp.Remote}, "push"
		}
		out, err := reviewOutput(repo, args...)
		if err != nil {
			return "", sys.Refuse(fmt.Sprintf("%s has no remote %s, the policy's push_remote; nothing pushed", repo, pp.Remote), "git -C "+sys.ShellQuote(repo)+" remote -v")
		}
		urls := strings.Fields(string(out))
		if len(urls) != 1 {
			shown := make([]string, len(urls))
			for i, u := range urls {
				shown[i] = ghctx.ShowURL(u)
			}
			return "", sys.Refuse(fmt.Sprintf("remote %s of %s has %d effective %s URLs (%s); emu land --push needs exactly one, naming %s; nothing pushed",
				pp.Remote, repo, len(urls), what, strings.Join(shown, ", "), pp.Repo), "git -C "+sys.ShellQuote(repo)+" remote -v")
		}
		host, r, err := ghctx.ParseRepoURL(urls[0])
		if err != nil || host != pp.host() || !r.Same(pp.Repo) {
			return "", sys.Refuse(fmt.Sprintf("the effective %s URL of remote %s of %s is %s, which does not name %s on %s (push_repo, gh_host); nothing pushed",
				what, pp.Remote, repo, ghctx.ShowURL(urls[0]), pp.Repo, pp.host()), "git -C "+sys.ShellQuote(repo)+" remote -v")
		}
		pushURL = urls[0]
	}
	return pushURL, nil
}

// fetchBase fetches base alone from remote into its remote-tracking ref, with hooks off and no tags, and returns the
// commit it holds; then ends a failure's message ("nothing pushed").
func fetchBase(repo, remote, base, then string) (string, error) {
	track := trackingRef(remote, base)
	cmd, ctx, cancel := repopkg.GitBounded(repo, "fetch", "-q", "--no-tags", "--no-recurse-submodules", remote, "+refs/heads/"+base+":"+track)
	defer cancel()
	if err := repopkg.Bounded(ctx, cmd.Run(), "git fetch"); err != nil {
		return "", sys.Errorf("cannot fetch %s from %s: %v; %s", base, remote, err, then)
	}
	c := resolve(repo, track)
	if c == "" {
		return "", sys.Errorf("%s holds no commit after the fetch; %s", track, then)
	}
	return c, nil
}

// revList is the commits `git rev-list args` lists in repo, newest first.
func revList(repo string, args ...string) ([]string, error) {
	out, err := reviewOutput(repo, append([]string{"rev-list"}, args...)...)
	if err != nil {
		return nil, sys.Errorf("git rev-list: %v", err)
	}
	return strings.Fields(string(out)), nil
}

// pushRange is R, every commit the push of commit to remote adds to track (git rev-list commit ^track), once it is
// known to be S too: no commit of it is reached by any host ref outside refs/agent/ (branches, tags, other
// remote-tracking refs, the stash) other than remote's emu/ tracking refs. A commit in R and not in S is one the owner
// holds and the remote base lacks; the push refuses rather than publish it. remote's emu/ tracking refs are left out
// because git push leaves one behind for each push: it holds only commits an earlier confirmed push published, and it
// stays after the owner deletes the remote branch, which would otherwise refuse a new push of the same tip.
func pushRange(t LandTarget, remote, commit, track string) ([]string, error) {
	repo := t.Root
	r, err := revList(repo, commit, "^"+track)
	if err != nil {
		return nil, err
	}
	if len(r) == 0 {
		return nil, sys.RefuseNoTry(fmt.Sprintf("%s (%s) is already in %s; nothing to push", sys.SanitizeLine(t.Branch), short12(commit), strings.TrimPrefix(track, "refs/remotes/")))
	}
	s, err := revList(repo, commit, "--not", track, "--exclude=refs/agent/*", "--exclude="+trackingRef(remote, "emu/*"), "--all")
	if err != nil {
		return nil, err
	}
	var owner []string
	for _, c := range r {
		if !slices.Contains(s, c) {
			owner = append(owner, c)
		}
	}
	if len(owner) > 0 {
		return nil, sys.Refuse(fmt.Sprintf("pushing %s (%s) would also publish %d commit(s) that a ref of yours outside refs/agent/ holds and %s lacks: %s; "+
			"push the base first, or land the commit locally; nothing pushed", sys.SanitizeLine(t.Branch), short12(commit), len(owner),
			strings.TrimPrefix(track, "refs/remotes/"), shortList(owner)), "emu land "+t.landArgs()+repoSuffix(t.RepoArg))
	}
	return r, nil
}

// pushCIChanges is the ListCIConfig entries of the push: every path that is CI configuration (isCIConfig with extra)
// and that the push's net diff from its merge base from, or one of the push's own commits that is not a merge,
// changes. Unless allow, any refuses: an on: push workflow comes from the pushed commit.
func pushCIChanges(t LandTarget, commit, from, track string, extra []string, allow bool) ([]string, error) {
	repo := t.Root
	paths, _, _, err := landedPaths(repo, from, commit)
	if err != nil {
		return nil, err
	}
	out, err := reviewOutput(repo, "log", "--root", "--no-merges", "--format=", "--name-only", "-z", "--no-renames", allSubmodules, commit, "^"+track)
	if err != nil {
		return nil, sys.Errorf("git log %s: %v", short12(commit), err)
	}
	for _, p := range strings.Split(string(out), "\x00") {
		if p = strings.TrimLeft(p, "\n"); p != "" {
			paths = append(paths, p)
		}
	}
	ci := ciEntries(paths, extra)
	if len(ci) == 0 || allow {
		return ci, nil
	}
	return nil, sys.Refuse(fmt.Sprintf("%s (%s) changes CI configuration (%s), which an on: push workflow would run with the repository's secrets "+
		"when pushed; push_allow_ci_changes = true in the repo's [repo] table lets it through. Land it locally to read the change first; nothing pushed",
		sys.SanitizeLine(t.Branch), short12(commit), strings.Join(ci[:min(5, len(ci))], ", ")), "emu land "+t.landArgs()+repoSuffix(t.RepoArg))
}

// refuseLFS refuses a push whose commits add a Git LFS pointer: git-lfs uploads the objects from its pre-push hook,
// which does not run on emu's push, so the remote would hold pointers to objects it lacks.
func refuseLFS(t LandTarget, commit, track string) error {
	ps, err := repopkg.LFSPointersIn(context.Background(), t.Root, commit, "--not", track)
	if err != nil {
		return sys.Errorf("cannot look for Git LFS pointers in %s: %v; nothing pushed", short12(commit), err)
	}
	if len(ps) == 0 {
		return nil
	}
	return sys.Refuse(fmt.Sprintf("%s (%s) adds %d Git LFS pointer(s); git-lfs's pre-push hook, which uploads their objects, does not run on emu's push. "+
		"Land it locally and push it yourself; nothing pushed", sys.SanitizeLine(t.Branch), short12(commit), len(ps)), "emu land "+t.landArgs()+repoSuffix(t.RepoArg))
}

// remoteHead is the commit remote's branch head holds now (git ls-remote), "" when it has no such branch.
func remoteHead(repo, remote, head string) (string, error) {
	ref := "refs/heads/" + head
	out, err := reviewOutput(repo, "ls-remote", remote, ref)
	if err != nil {
		return "", sys.Errorf("git ls-remote %s %s: %v", remote, ref, err)
	}
	for _, l := range strings.Split(string(out), "\n") {
		if sha, name, ok := strings.Cut(l, "\t"); ok && name == ref && repopkg.ObjectID.MatchString(sha) {
			return sha, nil
		}
	}
	return "", nil
}

// gitPush pushes commit by object name to remote's branch head: hooks and fsmonitor off, no verify, no force, no
// submodules, no tags. It uses the owner's credential helper or ssh agent, from the environment emu runs in.
func gitPush(repo, remote, commit, head string) error {
	cmd, ctx, cancel := repopkg.GitBounded(repo, "push", "--no-verify", "--porcelain", "--recurse-submodules=no", "--no-follow-tags",
		remote, commit+":refs/heads/"+head)
	defer cancel()
	out, err := cmd.Output()
	if err := repopkg.Bounded(ctx, err, "git push"); err != nil {
		return sys.Errorf("git push %s %s: %v (%s)", remote, head, err, sys.SanitizeLine(strings.TrimSpace(string(out))))
	}
	return nil
}

// checkPushCovered refuses p unless ok confirmed exactly p's commit, as a push, by a known method.
func checkPushCovered(p PushPlan, ok Confirmed) error {
	if !slices.Equal(ok.Commits, []string{p.Commit}) || ok.Target != TargetPush {
		return sys.RefuseNoTry(fmt.Sprintf("the confirmation covered %s (target %q), not a push of commit %s; nothing pushed",
			shortList(ok.Commits), sys.SanitizeLine(ok.Target), short12(p.Commit)))
	}
	if ok.Method != workspace.ConfirmedTouchID && ok.Method != workspace.ConfirmedPassword {
		return sys.Errorf("the confirmation reported an unknown method %q; nothing pushed", sys.SanitizeLine(ok.Method))
	}
	return nil
}

// PushTo does p once the owner confirmed it, which ok says, writing what it did to w as text, under the git
// directory's lock, held until the push ends. check refuses what it must (a quarantine) immediately before the push.
// PushTo checks again that what goes is what the confirmation showed: the imported tip is still p's commit, the
// remote's URLs and the base are unchanged, and after a fresh fetch the commits the push adds are exactly the ones
// shown, none of them a host ref's. It journals the push at journal, pushes, passes the finished push to record and
// removes the journal. A push that fails leaves the journal only when the remote cannot say whether it happened.
func PushTo(w io.Writer, p PushPlan, ok Confirmed, journal string, pp PushPolicy, check func(LandTarget) error, record func(LandJournal)) (LandDoc, error) {
	t, repo := p.Target, p.Target.Root
	doc := newLandDoc(repo, "")
	if err := checkPushCovered(p, ok); err != nil {
		return doc, err
	}
	if tip := resolve(repo, t.ref()); tip != p.Commit {
		return doc, sys.Refuse(fmt.Sprintf("%s moved to %s after the confirmation, which showed %s; nothing pushed",
			sys.SanitizeLine(t.Branch), short12(tip), short12(p.Commit)), t.reviewTry())
	}
	if exists(journal) {
		return doc, sys.Refuse("an interrupted landing into "+repo+" is not finished", "emu land --abort"+repoSuffix(t.RepoArg))
	}
	if err := recheckPush(p, pp); err != nil {
		return doc, err
	}
	if err := check(t); err != nil {
		return doc, err
	}
	id, err := landID()
	if err != nil {
		return doc, sys.Errorf("cannot make the push's id: %v", err)
	}
	pub := p.Publish
	j := LandJournal{ID: id, Root: repo, Parent: t.Parent.String(), Slug: t.Slug.String(), Task: t.Task, Branch: t.Branch, Ref: p.Ref,
		Head: p.BaseCommit, Commit: p.Commit, Tree: p.Tree, Mode: workspace.LandPush, Method: ok.Method, Step: landStarted, Publish: &pub,
		Started: time.Now().UTC().Truncate(time.Second)}
	if err := writeJSONFile(journal, j); err != nil {
		return doc, sys.Errorf("cannot write the push's journal: %v", err)
	}
	if err := gitPush(repo, pub.Remote, p.Commit, pub.Head); err != nil {
		held, rerr := remoteHead(repo, pub.Remote, pub.Head)
		switch {
		case rerr != nil:
			return doc, errors.Join(err, sys.Errorf("whether the push reached %s is unknown (%v); this asks again and records it if it did\n%s", pub.Remote, rerr,
				sys.TryLine("emu land"+repoSuffix(t.RepoArg))))
		case held != p.Commit:
			return doc, errors.Join(err, removeJournal(journal))
		}
	}
	j.Step = landPushed
	if err := writeJSONFile(journal, j); err != nil {
		return doc, sys.Errorf("cannot write the push's journal: %v", err)
	}
	record(j)
	if err := removeJournal(journal); err != nil {
		return doc, err
	}
	_, _ = fmt.Fprint(w, pushedText(j))
	doc.Pushed = pushedDoc(j)
	return doc, nil
}

// recheckPush checks again, under the lock after the confirmation, what PreparePush worked out: the remote's URLs,
// the base, and after a fresh fetch the commits the push adds.
func recheckPush(p PushPlan, pp PushPolicy) error {
	t, repo := p.Target, p.Target.Root
	pushURL, err := checkRemoteURLs(repo, pp)
	if err != nil {
		return err
	}
	ref, base, err := pushBase(repo, pp.Remote)
	if err != nil {
		return err
	}
	if pushURL != p.Publish.PushURL || ref != p.Ref || base != p.Publish.Base {
		return sys.Refuse(fmt.Sprintf("the remote, its URL or the base changed after the confirmation (%s at %s, %s); nothing pushed",
			pp.Remote, ghctx.ShowURL(pushURL), sys.SanitizeLine(base)), "emu land --push "+t.landArgs()+repoSuffix(t.RepoArg))
	}
	if _, err := fetchBase(repo, pp.Remote, base, "nothing pushed"); err != nil {
		return err
	}
	r, err := pushRange(t, pp.Remote, p.Commit, trackingRef(pp.Remote, base))
	if err != nil {
		return err
	}
	if !slices.Equal(r, p.Range) {
		return sys.Refuse(fmt.Sprintf("after a fresh fetch of %s/%s the push would add %d commit(s), not the %d the confirmation showed; nothing pushed",
			pp.Remote, base, len(r), len(p.Range)), "emu land --push "+t.landArgs()+repoSuffix(t.RepoArg))
	}
	return nil
}

// PushedDoc is a push in `emu land --json`: where the commit went and the URL that opens its pull request.
type PushedDoc struct {
	Remote     string `json:"remote"`
	Repo       string `json:"repo"`
	Host       string `json:"host"`
	Branch     string `json:"branch"` // emu/<task>/<sha12>
	Base       string `json:"base"`
	Commit     string `json:"commit"`
	CompareURL string `json:"compare_url"`
}

func pushedDoc(j LandJournal) *PushedDoc {
	p := j.Publish
	return &PushedDoc{Remote: p.Remote, Repo: p.Repo, Host: p.Host, Branch: p.Head, Base: p.Base, Commit: j.Commit, CompareURL: compareURLOf(*p)}
}

// compareURLOf is p's CompareURL; p's repo was checked when it was written.
func compareURLOf(p ConfirmPublish) string {
	r, _ := ghctx.ParseRepo(p.Repo)
	return CompareURL(p.Host, r, p.Base, p.Head)
}

// pushedText says where j's commit went, the URL that opens its pull request, and the check before merging it.
func pushedText(j LandJournal) string {
	p := j.Publish
	return fmt.Sprintf("Pushed %s to %s as branch %s (remote %s, %s), hooks off, no force.\n"+
		"Open the pull request: %s\n"+
		"Before you merge it, check that its head is still %s; this merges only if it is:\n%s\n"+
		"Nothing landed in %s; its tree is unchanged.\n",
		j.Commit, p.Repo, p.Head, p.Remote, ghctx.ShowURL(p.PushURL), compareURLOf(*p), j.Commit,
		sys.TryLine("gh pr merge NUMBER --match-head-commit "+j.Commit), j.Root)
}

// Republish prints the push of t's tip again when emu's published record shows that tip pushed to the remote pp
// names and git ls-remote finds the remote branch still holding it: nothing more is published, so no confirmation is
// asked. It reports false, printing nothing, when the record has no such push or the remote branch no longer holds
// the tip: that is a new push behind a new confirmation. The remote's effective URLs are checked first, as for a
// push: ls-remote runs with the owner's credentials, which must not go to a URL rewritten since.
func Republish(w io.Writer, t LandTarget, pp PushPolicy, v Verification) (*PushedDoc, bool, error) {
	e, ok := loadPublished(v.Published).entry(t.Branch)
	r, rerr := ghctx.ParseRepo(e.Publish.Repo)
	if !ok || e.SHA != resolve(t.Root, t.ref()) || e.Publish.Remote != pp.Remote || rerr != nil || !r.Same(pp.Repo) || e.Publish.Host != pp.host() ||
		e.Publish.Head != PushHead(t.Task, e.SHA) {
		return nil, false, nil
	}
	if _, err := checkRemoteURLs(t.Root, pp); err != nil {
		return nil, false, err
	}
	held, err := remoteHead(t.Root, pp.Remote, e.Publish.Head)
	if err != nil {
		return nil, false, sys.RefuseNoTry(fmt.Sprintf("%s was pushed as %s; whether %s still holds it cannot be checked (%v); nothing pushed",
			short12(e.SHA), e.Publish.Head, pp.Remote, err))
	}
	if held != e.SHA {
		return nil, false, nil
	}
	j := LandJournal{Root: t.Root, Commit: e.SHA, Publish: &e.Publish}
	_, _ = fmt.Fprint(w, "Already pushed, and the remote branch still holds it:\n"+pushedText(j))
	return pushedDoc(j), true, nil
}

// resumePush deals with the interrupted push j, whose journal is at path, for ResumeLandTo: it asks the remote whether
// the push happened, once the remote's effective URLs are known to be the ones the push went to (journalRemote). With
// abort it forgets the push and says whether the remote branch exists; the remote and the host repo are left as they
// are. Otherwise a remote branch holding the commit means the push completed: it is passed to record and the journal
// goes, with no new confirmation. No such branch means it did not happen: the journal goes, and a push needs a new
// confirmation. Another commit there, a remote whose URLs changed, or a remote that cannot be asked, refuses and keeps
// the journal.
func resumePush(path, repo string, j LandJournal, abort bool, record func(LandJournal), say func(string, *LandJournal, string)) (bool, error) {
	p := j.Publish
	held, err := "", journalRemote(repo, *p)
	moved := err != nil
	if !moved {
		held, err = remoteHead(repo, p.Remote, p.Head)
	}
	if abort {
		if rerr := removeJournal(path); rerr != nil {
			return true, rerr
		}
		msg := fmt.Sprintf("Forgot the interrupted push of %s to %s as branch %s; nothing on the remote or in %s was changed. ", short12(j.Commit), p.Repo, p.Head, repo)
		switch {
		case moved:
			msg += fmt.Sprintf("%s was not asked whether it has that branch: %v.\n", p.Remote, err)
		case err != nil:
			msg += fmt.Sprintf("Whether %s has that branch could not be checked: %v.\n", p.Remote, err)
		case held != "":
			msg += fmt.Sprintf("The remote branch exists, at %s; removing it is yours: git push %s --delete %s\n", short12(held), p.Remote, p.Head)
		default:
			msg += "The remote has no such branch.\n"
		}
		say("dropped", &j, msg)
		return true, nil
	}
	switch {
	case moved:
		return true, sys.Refuse(fmt.Sprintf("an interrupted push of %s to %s is journaled, and remote %s no longer reaches where it went (%v); emu does not ask it, "+
			"and the journal stays. Once the remote is restored, land again:\n%s\nor drop the journal:", short12(j.Commit), p.Repo, p.Remote, err,
			sys.TryLine("emu land"+repoSuffix(repo))), "emu land --abort"+repoSuffix(repo))
	case err != nil:
		return true, sys.Refuse(fmt.Sprintf("an interrupted push of %s to %s is journaled, and %s cannot be asked whether it happened (%v); the journal stays. "+
			"Once the remote answers, land again:\n%s\nor drop the journal:", short12(j.Commit), p.Repo, p.Remote, err,
			sys.TryLine("emu land"+repoSuffix(repo))), "emu land --abort"+repoSuffix(repo))
	case held == j.Commit:
		j.Step = landPushed
		record(j)
		if err := removeJournal(path); err != nil {
			return true, err
		}
		say("recorded", &j, "An interrupted push had completed; it is now recorded.\n"+pushedText(j))
		return true, nil
	case held == "":
		if err := removeJournal(path); err != nil {
			return true, err
		}
		say("undone", &j, fmt.Sprintf("The interrupted push of %s to %s did not happen: %s has no branch %s, and nothing was published.\n",
			short12(j.Commit), p.Repo, p.Remote, p.Head))
		return false, nil
	}
	return true, sys.Refuse(fmt.Sprintf("the remote branch %s of %s holds %s, not %s, which the interrupted push confirmed; emu never overwrites it",
		p.Head, p.Remote, short12(held), short12(j.Commit)), "emu land --abort"+repoSuffix(repo))
}

// journalRemote checks that remote p.Remote of repo still reaches where the journaled push p went: its effective fetch
// and push URLs one each and naming p.Repo on p.Host (checkRemoteURLs), the push URL the journaled one. A rerun asks
// that remote with the owner's credentials, so a remote rewritten since the push is not asked.
func journalRemote(repo string, p ConfirmPublish) error {
	r, err := ghctx.ParseRepo(p.Repo)
	if err != nil {
		return err
	}
	u, err := checkRemoteURLs(repo, PushPolicy{Remote: p.Remote, Repo: r, Host: p.Host})
	var refusal sys.Refusal
	switch {
	case errors.As(err, &refusal):
		return errors.New(strings.TrimSuffix(refusal.What, "; nothing pushed"))
	case err != nil:
		return err
	case u != p.PushURL:
		return fmt.Errorf("its effective push URL is now %s, not %s, where the push went", ghctx.ShowURL(u), ghctx.ShowURL(p.PushURL))
	}
	return nil
}

// check refuses a publish block no push of commit from task writes: it is read back from the journal, which anything
// running as the owner can write, and its fields reach git as arguments.
func (p ConfirmPublish) check(task, commit string) error {
	if _, err := repopkg.ParseRemoteName(p.Remote); err != nil {
		return err
	}
	r, err := ghctx.ParseRepo(p.Repo)
	if err != nil {
		return err
	}
	if _, err := ghctx.ParseHost(p.Host); err != nil {
		return err
	}
	if host, u, err := ghctx.ParseRepoURL(p.PushURL); err != nil || host != p.Host || !u.Same(r) {
		return fmt.Errorf("its push URL %q does not name %s on %s", p.PushURL, p.Repo, p.Host)
	}
	if _, err := repopkg.ParseBranchName(p.Base); err != nil {
		return err
	}
	if p.Head != PushHead(task, commit) {
		return fmt.Errorf("its remote branch %q is not %s", p.Head, PushHead(task, commit))
	}
	return nil
}
