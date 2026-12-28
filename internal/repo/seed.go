package repo

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// BranchName is a --branch value: a branch name git accepts under refs/heads/, so it can be spliced into a ref
// without being read as an option, a revision expression or a refspec.
type BranchName struct{ Name string }

func (b BranchName) String() string { return b.Name }

var (
	// Rejected whole names, and rejected prefixes, suffixes and substrings of the whole name.
	badNames      = []string{"", "@", "HEAD"}
	badPrefixes   = []string{"-", "/"}
	badSuffixes   = []string{"/", "."}
	badSubstrings = []string{"..", "//", "@{"}
	// Rejected per path component.
	badPartPrefixes = []string{"."}
	badPartSuffixes = []string{".lock"}
)

func anyOf(s string, set []string, match func(s, x string) bool) bool {
	for _, x := range set {
		if match(s, x) {
			return true
		}
	}
	return false
}

func badRune(r rune) bool { return r < 0x20 || r == 0x7f || strings.ContainsRune(" ~^:?*[\\", r) }

func badBranchPart(part string) bool {
	return anyOf(part, badPartPrefixes, strings.HasPrefix) || anyOf(part, badPartSuffixes, strings.HasSuffix)
}

func validBranch(raw string) bool {
	switch {
	case anyOf(raw, badNames, func(s, x string) bool { return s == x }),
		anyOf(raw, badPrefixes, strings.HasPrefix),
		anyOf(raw, badSuffixes, strings.HasSuffix),
		anyOf(raw, badSubstrings, strings.Contains),
		strings.IndexFunc(raw, badRune) >= 0:
		return false
	}
	return !slices.ContainsFunc(strings.Split(raw, "/"), badBranchPart)
}

// ParseBranchName applies git-check-ref-format(1) to a branch name, and also refuses HEAD and a leading '-'.
func ParseBranchName(raw string) (BranchName, error) {
	if !validBranch(raw) {
		return BranchName{}, sys.Errorf("invalid branch name: %q", raw)
	}
	return BranchName{raw}, nil
}

// RemoteName is a git remote's name as host policy gives it (push_remote): spliced into git arguments and config keys,
// so it never starts with "-" and holds no "/", "." component, space or control character.
type RemoteName struct{ Name string }

func (r RemoteName) String() string { return r.Name }

// ParseRemoteName accepts a remote name of letters, digits, ".", "_" and "-", starting with a letter or digit, at most
// 100 characters, with no ".." and no ".lock" ending.
func ParseRemoteName(raw string) (RemoteName, error) {
	if len(raw) == 0 || len(raw) > 100 || !remoteName.MatchString(raw) || strings.Contains(raw, "..") || strings.HasSuffix(raw, ".lock") {
		return RemoteName{}, sys.Errorf("invalid git remote name: %q", raw)
	}
	return RemoteName{raw}, nil
}

var remoteName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// SeedSource is the ref a workspace is seeded from and synced with, and the optional base: the host's trunk
// (policy key base), bundled alongside it and written in the clone as BaseRef only. The zero value is a detached HEAD
// with no base.
type SeedSource struct {
	branch, base string
	work         *workCommit // the temporary commit of the host's uncommitted changes; nil seeds commits only
	depth        int         // how many commits of history each tip gets (WithDepth); 0 is all of it
	since        string      // with depth: the host commit the clone was last seeded or synced at; "" for a new clone
}

// chooseSeedSource picks the requested branch, else the branch HEAD is on; current is "" when HEAD is detached.
func chooseSeedSource(requested *BranchName, current string) SeedSource {
	if requested != nil {
		return SeedSource{branch: requested.Name}
	}
	return SeedSource{branch: current}
}

// Branch is the branch to check out in the clone; empty when the source is a detached HEAD.
func (s SeedSource) Branch() string { return s.branch }

// String is what is seeded, for a message.
func (s SeedSource) String() string {
	if s.work != nil {
		return s.BundleRef() + " with uncommitted changes"
	}
	return s.BundleRef() + ", commits only"
}

// BundleRef is the ref to bundle on the host.
func (s SeedSource) BundleRef() string {
	if s.branch == "" {
		return "HEAD"
	}
	return "refs/heads/" + s.branch
}

// HostRef is where a sync stores the bundled ref in the workspace, apart from the branches the agent works on.
func (s SeedSource) HostRef() string {
	if s.branch == "" {
		return "refs/host/HEAD"
	}
	return "refs/host/" + s.branch
}

// Refspec is the forced fetch of BundleRef into HostRef.
func (s SeedSource) Refspec() string { return "+" + s.BundleRef() + ":" + s.HostRef() }

// Base is the trunk branch bundled with the source; "" when the repo's policy sets no base.
func (s SeedSource) Base() string { return s.base }

// BaseRef is where the base lands in the clone: a remote-tracking ref with no remote configured, which export
// (`git bundle --branches`) never carries and the status probe (`--branches HEAD`) never counts.
func (s SeedSource) BaseRef() string { return BaseRefOf(s.base) }

// BaseRefspec is the forced fetch of the host's base branch into BaseRef; "" without a base.
func (s SeedSource) BaseRefspec() string { return BaseRefspecOf(s.base) }

// BaseRefOf is where the policy base branch lands in a session's clone, and in a verify run's; "" for no base.
func BaseRefOf(base string) string {
	if base == "" {
		return ""
	}
	return "refs/remotes/origin/" + base
}

// BaseRefspecOf is the forced fetch of the host's base branch into BaseRefOf(base); "" for no base.
func BaseRefspecOf(base string) string {
	if base == "" {
		return ""
	}
	return "+refs/heads/" + base + ":" + BaseRefOf(base)
}

// What named a seed's base branch, as the refusal of a base the host lacks says: the policy's base key, or for a task
// whose repo sets none, the remote's default branch (D-330).
const (
	BaseFromPolicy     = "policy base"
	BaseFromOriginHead = "origin/HEAD"
)

// WithBase adds base (the policy's base key) to s; nil leaves s without one. The branch must exist on the host.
func (s SeedSource) WithBase(ctx context.Context, repo string, base *BranchName) (SeedSource, error) {
	return s.WithBaseFrom(ctx, repo, base, BaseFromPolicy)
}

// WithBaseFrom is WithBase for a base that from (BaseFromPolicy, the default for "", or BaseFromOriginHead) named.
func (s SeedSource) WithBaseFrom(ctx context.Context, repo string, base *BranchName, from string) (SeedSource, error) {
	if base == nil {
		return s, nil
	}
	if from == "" {
		from = BaseFromPolicy
	}
	if _, err := Git(ctx, repo, "rev-parse", "--verify", "-q", "refs/heads/"+base.Name+"^{commit}"); err != nil {
		return SeedSource{}, sys.Errorf("%s: %s has no branch %q", from, repo, base.Name)
	}
	s.base = base.Name
	return s, nil
}

// DefaultTrunk is the trunk of the repo at root when its policy names no base (D-330): the branch the remote's default
// branch names (refs/remotes/origin/HEAD), when root has a local branch of that name; nil otherwise. The branch root
// has checked out never stands in for it: that may be the owner's own work, which no session is to see.
func DefaultTrunk(ctx context.Context, root string) *BranchName {
	out, err := Git(ctx, root, "symbolic-ref", "-q", "refs/remotes/origin/HEAD")
	name, ok := strings.CutPrefix(strings.TrimSpace(out), "refs/remotes/origin/")
	if err != nil || !ok {
		return nil
	}
	b, err := ParseBranchName(name)
	if err != nil {
		return nil
	}
	if _, err := Git(ctx, root, "rev-parse", "--verify", "-q", "refs/heads/"+name+"^{commit}"); err != nil {
		return nil
	}
	return &b
}

// CurrentBranch is the branch HEAD of repo is on, without refs/heads/; "" when HEAD is detached or cannot be read. It
// reads the full ref: git's short form is "heads/NAME" while a tag NAME exists.
func CurrentBranch(ctx context.Context, repo string) string {
	out, err := Git(ctx, repo, "symbolic-ref", "-q", "HEAD")
	name, ok := strings.CutPrefix(strings.TrimSpace(out), "refs/heads/")
	if err != nil || !ok {
		return ""
	}
	return name
}

// ResolveSeedSource decides the source from the repo's HEAD and confirms that its commit exists.
func ResolveSeedSource(ctx context.Context, repo string, requested *BranchName) (SeedSource, error) {
	src := chooseSeedSource(requested, CurrentBranch(ctx, repo))
	if _, err := Git(ctx, repo, "rev-parse", "--verify", "-q", src.BundleRef()+"^{commit}"); err != nil {
		if src.branch == "" {
			return SeedSource{}, sys.Errorf("%s has no commits to seed from", repo)
		}
		return SeedSource{}, sys.Errorf("%s has no branch %q", repo, src.branch)
	}
	return src, nil
}

// Tips are the refs a seed or sync of src carries: BundleRef, and the base branch when src has one.
func (s SeedSource) Tips() []string {
	refs := []string{s.BundleRef()}
	if b := "refs/heads/" + s.base; s.base != "" && b != refs[0] {
		refs = append(refs, b)
	}
	return refs
}

// Tag is a tag of the host repo: its full ref name, and the object it names (an annotated tag's own object).
type Tag struct{ Object, Ref string }

// TagsMergedInto are the tags `git tag --merged` reports for tips: those naming a commit in the tips' history. They add
// no commit to a bundle of tips. A tag on another branch is not among them (#470, DECISIONS D-008).
func TagsMergedInto(ctx context.Context, repo string, tips []string) ([]Tag, error) {
	args := []string{"for-each-ref", "--format=%(objectname) %(refname)"}
	for _, t := range tips {
		args = append(args, "--merged="+t)
	}
	out, err := Git(ctx, repo, append(args, "refs/tags")...)
	if err != nil {
		return nil, sys.Errorf("cannot list the tags of %s: %v", repo, err)
	}
	var tags []Tag
	for l := range strings.Lines(out) {
		obj, ref, _ := strings.Cut(strings.TrimSuffix(l, "\n"), " ")
		tags = append(tags, Tag{obj, ref})
	}
	return tags, nil
}

// MakeBundle writes src's history from repo to path: its Tips, the tags merged into them, and the submodules the host
// has at the commit those tips record (SubmoduleRefs). With a depth, or when repo is a shallow clone, the history is cut
// (cutHistory).
func MakeBundle(ctx context.Context, repo string, src SeedSource, path string) error {
	from, tips := src.gitDir(repo), src.Tips()
	subs, err := readSubmodules(ctx, repo, from, tips)
	if err != nil {
		return err
	}
	own, err := CutsOf(ctx, from, tips)
	if err != nil {
		return err
	}
	if src.depth == 0 && len(own) == 0 && len(subs.held) == 0 {
		refs, err := TagsMergedInto(ctx, from, tips)
		if err != nil {
			return err
		}
		for _, t := range tips {
			refs = append(refs, Tag{Ref: t})
		}
		return bundleRefs(ctx, from, refs, path)
	}
	store, err := borrowingStore(ctx, from)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(store) }()
	refs, err := src.storeRefs(ctx, from, store, own)
	if err != nil {
		return err
	}
	commits, shallow, err := subs.lend(ctx, store)
	if err != nil {
		return err
	}
	var more []Tag
	for _, c := range commits {
		more = append(more, Tag{c, SubmoduleRefs + c})
	}
	for _, c := range shallow {
		more = append(more, Tag{c, ShallowRefs + c})
	}
	if err := writeRefs(ctx, store, more); err != nil {
		return err
	}
	return bundleRefs(ctx, store, append(refs, more...), path)
}

// storeRefs gives the bare repository store, which borrows the objects of from, s's Tips and the tags merged into them,
// and returns them. With a depth, or cuts of from's own, it cuts store's history first and adds the cuts (CutRefs), and a
// tag outside what is left stays out.
func (s SeedSource) storeRefs(ctx context.Context, from, store string, own []string) ([]Tag, error) {
	var tips []Tag
	for _, t := range s.Tips() {
		c, err := commitOf(ctx, from, t)
		if err != nil {
			return nil, err
		}
		tips = append(tips, Tag{c, t})
	}
	tags, err := TagsMergedInto(ctx, from, s.Tips())
	if err != nil {
		return nil, err
	}
	if s.depth > 0 || len(own) > 0 {
		cuts, err := s.cutHistory(ctx, from, store, tips, own)
		if err != nil {
			return nil, err
		}
		if err := writeRefs(ctx, store, append(slices.Concat(tips, tags), cuts...)); err != nil {
			return nil, err
		}
		if tags, err = TagsMergedInto(ctx, store, s.Tips()); err != nil {
			return nil, err
		}
		return slices.Concat(tags, tips, cuts), nil
	}
	refs := append(tags, tips...)
	return refs, writeRefs(ctx, store, refs)
}

func commitOf(ctx context.Context, repo, ref string) (string, error) {
	out, err := Git(ctx, repo, "rev-parse", "--verify", "-q", ref+"^{commit}")
	if err != nil {
		return "", sys.Errorf("%s names no commit in %s", ref, repo)
	}
	return strings.TrimSpace(out), nil
}

// writeRefs creates refs in the bare repository dir. HEAD is detached.
func writeRefs(ctx context.Context, dir string, refs []Tag) error {
	var in strings.Builder
	for _, r := range refs {
		in.WriteString("option no-deref\nupdate " + r.Ref + " " + r.Object + "\n")
	}
	if _, err := gitWith(ctx, dir, nil, strings.NewReader(in.String()), "update-ref", "--stdin"); err != nil {
		return sys.Errorf("cannot write the refs of the seed: %v", err)
	}
	return nil
}

// bundleRefs writes refs of repo and their history to path. git reads the names from stdin, since a repo can have more
// tags than an argument list holds.
func bundleRefs(ctx context.Context, repo string, refs []Tag, path string) error {
	var in strings.Builder
	for _, r := range refs {
		in.WriteString(r.Ref + "\n")
	}
	mk := sys.CmdContext(ctx, "git", "-C", repo, "bundle", "create", path, "--stdin")
	mk.Stdin = strings.NewReader(in.String())
	mk.Stderr = os.Stderr
	if sys.RunCmd(ctx, mk) != nil {
		return sys.Errorf("git bundle failed")
	}
	return nil
}

// ParseSync parses [--branch NAME] [repo], flags in any position.
func ParseSync(args []string) (SyncOptions, error) {
	o := SyncOptions{RepoArg: "."}
	var pos []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--branch":
			if i+1 >= len(args) {
				return SyncOptions{}, sys.UsageError{Msg: "--branch needs a value"}
			}
			i++
			b, err := ParseBranchName(args[i])
			if err != nil {
				return SyncOptions{}, err
			}
			o.Branch = &b
		case a == "-h" || a == "--help":
			return SyncOptions{}, sys.UsageError{Help: true}
		case strings.HasPrefix(a, "-"):
			return SyncOptions{}, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) > 1 {
		return SyncOptions{}, sys.UsageError{}
	}
	if len(pos) == 1 {
		o.RepoArg = pos[0]
	}
	return o, nil
}

// SyncOptions is the parsed emu sync command line.
type SyncOptions struct {
	RepoArg string
	Branch  *BranchName // nil: the branch the host repo has checked out

	Workspace WorkspaceName // --workspace; ParseSync leaves it to its caller
}

// NoteSubmodules says what a seed or, with sync, an emu sync of src does with the submodules its trees record: held
// ones are read-only copies, which only a seed says, and those the host lacks at the recorded commit, or that sit in
// another submodule, stay out.
func NoteSubmodules(ctx context.Context, repo string, src SeedSource, sync bool) {
	set, err := readSubmodules(ctx, repo, src.gitDir(repo), src.Tips())
	if err != nil {
		sys.Warn("cannot read the submodules of %s: %v", repo, err)
		return
	}
	if held := set.paths(); len(held) > 0 && !sync {
		sys.Note("submodules are read-only in the session: %s\n  emu import does not bring back commits made in them", someOf(held))
	}
	if len(set.missing) > 0 {
		sys.Note("submodules are not seeded: %s\n  this repo has no copy at the recorded commit; the session has empty directories\n%s", someOf(set.missing),
			sys.TryLine("git -C "+sys.ShellQuote(repo)+" submodule update --init"))
	}
	if nested := set.nested(ctx); len(nested) > 0 {
		sys.Note("nested submodules are not seeded: %s", someOf(nested))
	}
}

// someOf is the first three of paths, and how many more there are.
func someOf(paths []string) string {
	const most = 3
	shown := make([]string, min(len(paths), most))
	for i := range shown {
		shown[i] = sys.SanitizeLine(paths[i])
	}
	out := strings.Join(shown, ", ")
	if n := len(paths) - most; n > 0 {
		out += fmt.Sprintf(" and %d more", n)
	}
	return out
}
