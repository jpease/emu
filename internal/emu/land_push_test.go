package emu

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// pushRepo is a landRepo whose main tracks origin/main, and origin is git@github.com:owner/app.git served from a local
// bare repository through a fake ssh (GIT_SSH_COMMAND), so the effective-URL checks run as they would against
// GitHub and nothing reaches a network. The fake ssh logs the command each connection asks for (sshLog). The repo's
// policy sets push_remote and push_repo. A gh first on PATH and a pre-push hook in the host repo each leave a marker
// if they run; the test fails if either does.
type pushRepo struct {
	*landRepo
	bare    string
	slug    repopkg.Slug
	markers string
}

const fakeSSH = `#!/bin/sh
for a; do last=$a; done
echo "$last" >> "$EMU_TEST_SSH_LOG"
case "$last" in
git-upload-pack*) exec git-upload-pack "$EMU_TEST_REMOTE" ;;
git-receive-pack*) exec git-receive-pack "$EMU_TEST_REMOTE" ;;
esac
echo "fake ssh: unexpected command: $*" >&2
exit 1
`

func newPushRepo(t *testing.T, extraPolicy string) *pushRepo {
	t.Helper()
	r := newLandRepo(t)
	p := &pushRepo{landRepo: r, bare: filepath.Join(t.TempDir(), "app.git"), markers: t.TempDir()}
	gitT(t, r.host, "init", "-q", "--bare", p.bare)
	gitT(t, r.host, "push", "-q", p.bare, "main")
	bin := t.TempDir()
	for name, body := range map[string]string{
		"fake-ssh": fakeSSH,
		"gh":       "#!/bin/sh\necho \"$@\" > " + sys.ShellQuote(filepath.Join(p.markers, "gh-ran")) + "\nexit 1\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_SSH_COMMAND", filepath.Join(bin, "fake-ssh"))
	t.Setenv("GIT_SSH_VARIANT", "simple")
	t.Setenv("EMU_TEST_REMOTE", p.bare)
	t.Setenv("EMU_TEST_SSH_LOG", filepath.Join(p.markers, "ssh.log"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	gitT(t, r.host, "remote", "add", "origin", "git@github.com:owner/app.git")
	gitT(t, r.host, "fetch", "-q", "origin")
	gitT(t, r.host, "branch", "-q", "--set-upstream-to=origin/main", "main")
	hook := filepath.Join(r.host, ".git", "hooks", "pre-push")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+sys.ShellQuote(filepath.Join(p.markers, "pre-push-ran"))+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p.policy(t, "push_remote = \"origin\"\npush_repo = \"owner/app\"\n"+extraPolicy)
	var err error
	if p.slug, err = repopkg.SlugOf(repopkg.Path{Root: r.host}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range []string{"gh-ran", "pre-push-ran"} {
			if _, err := os.Stat(filepath.Join(p.markers, m)); err == nil {
				t.Errorf("%s: the push ran what it must not", m)
			}
		}
	})
	return p
}

// policy writes the repo's [repo] table with keys.
func (p *pushRepo) policy(t *testing.T, keys string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(p.c.ConfigDir, policy.PolicyFile), []byte(fmt.Sprintf("[repo.%q]\n%s", p.host, keys)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// remoteRefs is every ref of the bare repository with its commit.
func (p *pushRepo) remoteRefs(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, l := range strings.Split(gitT(t, p.bare, "for-each-ref", "--format=%(refname) %(objectname)"), "\n") {
		if ref, sha, ok := strings.Cut(l, " "); ok {
			out[ref] = sha
		}
	}
	return out
}

// session replaces the imported branch feat with a commit on top of the host's HEAD that writes files, and returns it.
func (p *pushRepo) session(t *testing.T, branch string, files map[string]string) string {
	t.Helper()
	agent := filepath.Join(t.TempDir(), "agent")
	gitT(t, p.host, "clone", "-q", p.host, agent)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		path := filepath.Join(agent, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(files[name]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitT(t, agent, "add", "-A")
	gitT(t, agent, "commit", "-qm", "session work")
	gitT(t, p.host, "fetch", "-q", agent, "+HEAD:refs/agent/"+p.slug.String()+"/"+branch)
	return gitT(t, agent, "rev-parse", "HEAD")
}

// push runs emu land --push --branch branch on the repo, with args, and returns its standard output.
func (p *pushRepo) push(t *testing.T, branch string, args ...string) (string, error) {
	t.Helper()
	o, err := importer.ParseLand(append([]string{"--push", "--branch", branch, p.host}, args...))
	if err != nil {
		t.Fatal(err)
	}
	var lerr error
	out := stdoutOf(t, func() { lerr = Land(p.c, o, nil) })
	return out, lerr
}

// confirmed is the answer of a confirmation of a push of commit.
func confirmed(commit string) importer.Confirmed {
	return importer.Confirmed{Commits: []string{commit}, Method: workspace.ConfirmedTouchID, Target: importer.TargetPush}
}

// notAsked is a confirmer that fails the test when it is asked.
type notAsked struct{ t *testing.T }

func (n notAsked) ConfirmLanding(importer.Confirmation) (importer.Confirmed, error) {
	n.t.Error("the confirmation was asked")
	return importer.Confirmed{}, errors.New("not asked")
}

// pushes is each land line of the session record.
func (p *pushRepo) pushes(t *testing.T) []workspace.SessionEvent {
	t.Helper()
	es, err := workspace.ReadSessions(p.c, repopkg.Slug{})
	if err != nil {
		t.Fatal(err)
	}
	var out []workspace.SessionEvent
	for _, e := range es {
		if e.Event == workspace.EventTask && e.Action == workspace.ActionLand {
			out = append(out, e)
		}
	}
	return out
}

// hostUnchanged fails unless HEAD is still the base and the session's file is not in the host tree.
func (p *pushRepo) hostUnchanged(t *testing.T) {
	t.Helper()
	if head := gitT(t, p.host, "rev-parse", "HEAD"); head != p.head {
		t.Errorf("HEAD = %s; want %s", head, p.head)
	}
	if _, err := os.Lstat(filepath.Join(p.host, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the session's file is in the host tree: %v", err)
	}
}

// A confirmed push puts exactly emu/land/<sha12> at the commit on the remote, prints the compare URL, records a push
// line and the published state, runs no gh and no pre-push hook, and leaves the host tree alone. The window showed
// where the commit goes. Asked again for the same tip, emu prints the push again without a window.
func TestLandPushPublishesTheConfirmedCommit(t *testing.T) {
	p := newPushRepo(t, "")
	before := p.remoteRefs(t)
	f := &fakeConfirmer{ok: confirmed(p.tip)}
	useConfirmer(t, f)
	out, err := p.push(t, "feat")
	if err != nil {
		t.Fatal(err)
	}
	head := "emu/land/" + p.tip[:12]
	if len(f.shown) != 1 {
		t.Fatalf("shown %d times", len(f.shown))
	}
	c := f.shown[0]
	want := importer.ConfirmPublish{Remote: "origin", PushURL: "git@github.com:owner/app.git", Repo: "owner/app", Host: "github.com", Base: "main", Head: head}
	if c.Format != importer.ConfirmationFormat || c.Target != importer.TargetPush || c.Mode != workspace.LandPush || c.Publish == nil || *c.Publish != want ||
		c.Into != "main" || c.Head != p.head || len(c.Landings) != 1 || c.Landings[0].Commit != p.tip || !c.Landings[0].Reviewed ||
		len(c.Landings[0].Untrusted.Commits) != 1 || len(c.Landings[0].Untrusted.Lists) != 7 {
		t.Errorf("confirmation = %+v", c)
	}
	after := p.remoteRefs(t)
	if after["refs/heads/"+head] != p.tip || after["refs/heads/main"] != before["refs/heads/main"] || len(after) != len(before)+1 {
		t.Errorf("remote refs %v; want %v and %s at %s", after, before, head, p.tip)
	}
	if url := "https://github.com/owner/app/compare/main..." + head + "?expand=1"; !strings.Contains(out, url) ||
		!strings.Contains(out, "--match-head-commit "+p.tip) {
		t.Errorf("output lacks the compare URL %s or the head check:\n%s", url, out)
	}
	ls := p.pushes(t)
	if len(ls) != 1 || ls[0].Mode != workspace.LandPush || ls[0].Commit != p.tip || ls[0].PushRepo != "owner/app" ||
		ls[0].RemoteRef != "refs/heads/"+head || ls[0].Confirmed != workspace.ConfirmedTouchID {
		t.Errorf("record = %+v", ls)
	}
	p.hostUnchanged(t)
	st, err := importer.BranchStateOf(p.host, p.slug, nil, "feat", verificationOf(p.c, &policy.Policy{}, p.host, p.slug))
	if err != nil || st.State != importer.StatePublished || len(st.AllowedActions) == 0 || st.AllowedActions[len(st.AllowedActions)-1].Action != "land" {
		t.Errorf("state = %+v, %v; want published, offering land", st, err)
	}

	useConfirmer(t, notAsked{t})
	again, err := p.push(t, "feat")
	if err != nil || !strings.Contains(again, "Already pushed") || !strings.Contains(again, "/compare/main..."+head) || len(p.pushes(t)) != 1 {
		t.Errorf("again: err %v, records %d, output:\n%s", err, len(p.pushes(t)), again)
	}
	if _, err := os.Lstat(importer.LandJournalPath(p.c.StateDir, p.host)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("journal left: %v", err)
	}
}

// With --json the push is the document's pushed object.
func TestLandPushJSON(t *testing.T) {
	p := newPushRepo(t, "")
	useConfirmer(t, &fakeConfirmer{ok: confirmed(p.tip)})
	out, err := p.push(t, "feat", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc importer.LandDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out)
	}
	head := "emu/land/" + p.tip[:12]
	if doc.Pushed == nil || doc.Pushed.Commit != p.tip || doc.Pushed.Branch != head || doc.Pushed.Repo != "owner/app" || doc.Pushed.Base != "main" ||
		doc.Pushed.CompareURL != "https://github.com/owner/app/compare/main..."+head+"?expand=1" || len(doc.Landed) != 0 {
		t.Errorf("doc = %+v", doc)
	}
}

// A declined confirmation, a helper that fails or an answer for a local landing pushes nothing.
func TestLandPushNotConfirmedPushesNothing(t *testing.T) {
	p := newPushRepo(t, "")
	before := p.remoteRefs(t)
	local := confirmed(p.tip)
	local.Target = importer.TargetLocal
	for _, f := range []*fakeConfirmer{
		{err: sys.RefuseNoTry("the landing was not confirmed; nothing landed")},
		{err: errors.New("emu-confirm beside emu: no such file")},
		{ok: local},
		{ok: confirmed(p.head)},
	} {
		useConfirmer(t, f)
		if _, err := p.push(t, "feat"); err == nil || len(f.shown) != 1 {
			t.Errorf("%+v: err %v, shown %d", f.ok, err, len(f.shown))
		}
		if after := p.remoteRefs(t); !maps.Equal(after, before) {
			t.Errorf("remote refs %v; want %v", after, before)
		}
	}
	if len(p.pushes(t)) != 0 {
		t.Error("a push is recorded")
	}
	p.hostUnchanged(t)
}

// What the push would publish or where it would go is checked before the window opens: each case below refuses with
// nothing pushed and no confirmation asked.
func TestLandPushRefusesBeforeTheWindow(t *testing.T) {
	lfs := "version https://git-lfs.github.com/spec/v1\noid sha256:" + strings.Repeat("a", 64) + "\nsize 12\n"
	for _, tc := range []struct {
		name, want string
		set        func(t *testing.T, p *pushRepo)
	}{
		{"an owner commit under the session's", "would also publish 1 commit(s) of yours", func(t *testing.T, p *pushRepo) {
			gitT(t, p.host, "commit", "-q", "--allow-empty", "-m", "owner's own, not pushed")
			p.session(t, "feat", map[string]string{"new.txt": "x\n"})
		}},
		{"a pushInsteadOf to another repository", "does not name owner/app", func(t *testing.T, p *pushRepo) {
			gitT(t, p.host, "config", "url.git@github.com:evil/app.git.pushInsteadOf", "git@github.com:owner/app.git")
		}},
		{"two pushurls", "2 effective push URLs", func(t *testing.T, p *pushRepo) {
			gitT(t, p.host, "config", "--add", "remote.origin.pushurl", "git@github.com:owner/app.git")
			gitT(t, p.host, "config", "--add", "remote.origin.pushurl", "git@github.com:owner/app.git")
		}},
		{"a fetch URL naming another repository", "the fetch URL of remote", func(t *testing.T, p *pushRepo) {
			gitT(t, p.host, "config", "remote.origin.pushurl", "git@github.com:owner/app.git")
			gitT(t, p.host, "config", "remote.origin.url", "git@github.com:other/app.git")
		}},
		{"a workflow change", "changes CI configuration", func(t *testing.T, p *pushRepo) {
			p.session(t, "feat", map[string]string{".github/workflows/ci.yml": "on: push\n"})
		}},
		{"a ci_paths change", "changes CI configuration", func(t *testing.T, p *pushRepo) {
			p.policy(t, "push_remote = \"origin\"\npush_repo = \"owner/app\"\nci_paths = [\"ci\"]\n")
			p.session(t, "feat", map[string]string{"ci/jobs.yml": "x\n"})
		}},
		{"an LFS pointer", "Git LFS pointer", func(t *testing.T, p *pushRepo) {
			p.session(t, "feat", map[string]string{"big.bin": lfs, ".gitattributes": "*.bin filter=lfs diff=lfs merge=lfs -text\n"})
		}},
		{"no upstream on push_remote", "has no upstream on origin", func(t *testing.T, p *pushRepo) {
			gitT(t, p.host, "branch", "-q", "--unset-upstream")
		}},
		{"push_repo unset", "needs push_remote", func(t *testing.T, p *pushRepo) {
			p.policy(t, "push_remote = \"origin\"\n")
		}},
		{"a quarantined repo", "quarantined", func(t *testing.T, p *pushRepo) {
			if _, err := workspace.SetQuarantine(p.c, p.slug, repopkg.Path{Root: p.host}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPushRepo(t, "")
			tc.set(t, p)
			before := p.remoteRefs(t)
			f := &fakeConfirmer{ok: confirmed(p.tip)}
			useConfirmer(t, f)
			if _, err := p.push(t, "feat"); err == nil || !strings.Contains(err.Error(), tc.want) || len(f.shown) != 0 {
				t.Errorf("err = %v, shown %d; want a refusal with %q before the window", err, len(f.shown), tc.want)
			}
			if after := p.remoteRefs(t); !maps.Equal(after, before) {
				t.Errorf("remote refs %v; want %v", after, before)
			}
		})
	}
}

// push_allow_ci_changes lets a workflow change through, and the window lists it.
func TestLandPushAllowsCIChangesByPolicy(t *testing.T) {
	p := newPushRepo(t, "push_allow_ci_changes = true\n")
	tip := p.session(t, "feat", map[string]string{".github/workflows/ci.yml": "on: push\n"})
	f := &fakeConfirmer{ok: confirmed(tip)}
	useConfirmer(t, f)
	if _, err := p.push(t, "feat"); err != nil {
		t.Fatal(err)
	}
	lists := f.shown[0].Landings[0].Untrusted.Lists
	if i := slices.IndexFunc(lists, func(l importer.ConfirmList) bool { return l.ID == importer.ListCIConfig }); i < 0 ||
		!slices.Equal(lists[i].Entries, []string{".github/workflows/ci.yml  (CI configuration)"}) {
		t.Errorf("lists = %+v", lists)
	}
	if p.remoteRefs(t)["refs/heads/emu/land/"+tip[:12]] != tip {
		t.Error("not pushed")
	}
}

// A session branch named like the base, main, is still pushed only as emu's branch: the remote's main is untouched.
func TestLandPushNeverUsesTheSessionsBranchName(t *testing.T) {
	p := newPushRepo(t, "")
	tip := p.session(t, "main", map[string]string{"new.txt": "x\n"})
	useConfirmer(t, &fakeConfirmer{ok: confirmed(tip)})
	before := p.remoteRefs(t)
	if _, err := p.push(t, "main"); err != nil {
		t.Fatal(err)
	}
	after := p.remoteRefs(t)
	if after["refs/heads/main"] != before["refs/heads/main"] || after["refs/heads/emu/land/"+tip[:12]] != tip || len(after) != len(before)+1 {
		t.Errorf("remote refs %v", after)
	}
}

// What changes while the window is open is checked again under the lock: a base that came to hold the commit, a tip
// that moved and a quarantine each push nothing.
func TestLandPushChecksAgainAfterTheWindow(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		during     func(t *testing.T, p *pushRepo)
	}{
		{"the base advanced", "nothing to push", func(t *testing.T, p *pushRepo) {
			p.setRemote(t, p.tip+":refs/heads/main")
		}},
		{"the tip moved", "moved to", func(t *testing.T, p *pushRepo) {
			p.session(t, "feat", map[string]string{"other.txt": "x\n"})
		}},
		{"quarantined", "quarantined", func(t *testing.T, p *pushRepo) {
			if _, err := workspace.SetQuarantine(p.c, p.slug, repopkg.Path{Root: p.host}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPushRepo(t, "")
			f := &fakeConfirmer{ok: confirmed(p.tip), during: func() { tc.during(t, p) }}
			useConfirmer(t, f)
			if _, err := p.push(t, "feat"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v; want %q", err, tc.want)
			}
			for ref := range p.remoteRefs(t) {
				if strings.HasPrefix(ref, "refs/heads/emu/") {
					t.Errorf("pushed %s", ref)
				}
			}
			if len(p.pushes(t)) != 0 {
				t.Error("a push is recorded")
			}
		})
	}
}

// setRemote sets the bare repository's ref to commit, as another pusher would, past the host repo's pre-push hook.
func (p *pushRepo) setRemote(t *testing.T, refspec string) {
	t.Helper()
	gitT(t, p.host, "push", "-q", "--no-verify", p.bare, refspec)
}

// journal writes the journal a push of the tip leaves when it is killed after the journal, at step started.
func (p *pushRepo) journal(t *testing.T) importer.LandJournal {
	t.Helper()
	j := importer.LandJournal{ID: "killed-push", Root: p.host, Parent: p.slug.String(), Slug: p.slug.String(), Branch: "feat",
		Ref: "refs/heads/main", Head: p.head, Commit: p.tip, Tree: gitT(t, p.host, "rev-parse", p.tip+"^{tree}"), Mode: workspace.LandPush,
		Method: workspace.ConfirmedPassword, Step: "started", Started: time.Now().UTC().Truncate(time.Second),
		Publish: &importer.ConfirmPublish{Remote: "origin", PushURL: "git@github.com:owner/app.git", Repo: "owner/app", Host: "github.com",
			Base: "main", Head: "emu/land/" + p.tip[:12]}}
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	path := importer.LandJournalPath(p.c.StateDir, p.host)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return j
}

// A rerun after a killed push asks the remote: a branch holding the commit records the push without a window; no
// branch drops the journal and asks a new confirmation; another commit there refuses, naming --abort; --abort drops
// the journal and leaves the remote as it is.
func TestLandPushRerunAfterAKill(t *testing.T) {
	journalGone := func(p *pushRepo) bool {
		_, err := os.Lstat(importer.LandJournalPath(p.c.StateDir, p.host))
		return errors.Is(err, os.ErrNotExist)
	}
	t.Run("pushed", func(t *testing.T) {
		p := newPushRepo(t, "")
		j := p.journal(t)
		p.setRemote(t, p.tip+":refs/heads/"+j.Publish.Head)
		useConfirmer(t, notAsked{t})
		out, err := p.push(t, "feat")
		ls := p.pushes(t)
		if err != nil || !journalGone(p) || len(ls) != 1 || ls[0].LandID != j.ID || ls[0].Mode != workspace.LandPush || !strings.Contains(out, "/compare/main...") {
			t.Errorf("err %v, journal gone %v, records %+v, output:\n%s", err, journalGone(p), ls, out)
		}
	})
	t.Run("not pushed", func(t *testing.T) {
		p := newPushRepo(t, "")
		p.journal(t)
		f := &fakeConfirmer{ok: confirmed(p.tip)}
		useConfirmer(t, f)
		out, err := p.push(t, "feat")
		if err != nil || len(f.shown) != 1 || !journalGone(p) || p.remoteRefs(t)["refs/heads/emu/land/"+p.tip[:12]] != p.tip ||
			!strings.Contains(out, "did not happen") {
			t.Errorf("err %v, shown %d, output:\n%s", err, len(f.shown), out)
		}
	})
	t.Run("another commit there", func(t *testing.T) {
		p := newPushRepo(t, "")
		j := p.journal(t)
		p.setRemote(t, p.head+":refs/heads/"+j.Publish.Head)
		useConfirmer(t, notAsked{t})
		var r sys.Refusal
		if _, err := p.push(t, "feat"); !errors.As(err, &r) || !strings.Contains(r.Try, "emu land --abort") || journalGone(p) {
			t.Errorf("err %v, journal gone %v", err, journalGone(p))
		}
		before := p.remoteRefs(t)
		o, err := importer.ParseLand([]string{"--abort", p.host})
		if err != nil {
			t.Fatal(err)
		}
		var lerr error
		out := stdoutOf(t, func() { lerr = Land(p.c, o, nil) })
		if lerr != nil || !journalGone(p) || !maps.Equal(p.remoteRefs(t), before) || !strings.Contains(out, "git push origin --delete "+j.Publish.Head) ||
			len(p.pushes(t)) != 0 {
			t.Errorf("abort: err %v, journal gone %v, output:\n%s", lerr, journalGone(p), out)
		}
	})
}

// sshLog is every command the fake ssh was asked for, one per line.
func (p *pushRepo) sshLog(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(p.markers, "ssh.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

// rewrite points every use of origin's URL at another repository, as an insteadOf someone added after the push would.
func (p *pushRepo) rewrite(t *testing.T) {
	t.Helper()
	gitT(t, p.host, "config", "url.git@github.com:evil/app.git.insteadOf", "git@github.com:owner/app.git")
}

// Once the owner deletes the pushed branch on the remote, the tracking ref git push left behind does not count as a
// ref of the owner's: pushing the same tip again opens a new confirmation and pushes it.
func TestLandPushAgainAfterTheRemoteBranchIsDeleted(t *testing.T) {
	p := newPushRepo(t, "")
	head := "emu/land/" + p.tip[:12]
	useConfirmer(t, &fakeConfirmer{ok: confirmed(p.tip)})
	if _, err := p.push(t, "feat"); err != nil {
		t.Fatal(err)
	}
	gitT(t, p.bare, "update-ref", "-d", "refs/heads/"+head)
	if got := gitT(t, p.host, "rev-parse", "refs/remotes/origin/"+head); got != p.tip {
		t.Fatalf("the push left no tracking ref of %s (%s); the case is not set up", head, got)
	}
	f := &fakeConfirmer{ok: confirmed(p.tip)}
	useConfirmer(t, f)
	out, err := p.push(t, "feat")
	if err != nil || len(f.shown) != 1 || strings.Contains(out, "Already pushed") {
		t.Fatalf("again: err %v, shown %d, output:\n%s", err, len(f.shown), out)
	}
	if p.remoteRefs(t)["refs/heads/"+head] != p.tip || len(p.pushes(t)) != 2 {
		t.Errorf("remote refs %v, records %d; want %s at %s and two push records", p.remoteRefs(t), len(p.pushes(t)), head, p.tip)
	}
}

// A published tip is not printed again through a remote whose URL was rewritten since the push: emu refuses on the
// effective URL before asking the remote, so no connection goes to the other repository.
func TestLandPushRepublishChecksTheRemoteURLs(t *testing.T) {
	p := newPushRepo(t, "")
	useConfirmer(t, &fakeConfirmer{ok: confirmed(p.tip)})
	if _, err := p.push(t, "feat"); err != nil {
		t.Fatal(err)
	}
	p.rewrite(t)
	useConfirmer(t, notAsked{t})
	if out, err := p.push(t, "feat"); err == nil || !strings.Contains(err.Error(), "does not name owner/app") || strings.Contains(out, "Already pushed") {
		t.Errorf("err = %v, output:\n%s", err, out)
	}
	if log := p.sshLog(t); strings.Contains(log, "evil/") {
		t.Errorf("the rewritten remote was asked:\n%s", log)
	}
}

// A rerun after a killed push does not ask a remote whose URL was rewritten since: it refuses and keeps the journal,
// records nothing, and --abort drops the journal without asking it either.
func TestLandPushRerunChecksTheRemoteURLs(t *testing.T) {
	p := newPushRepo(t, "")
	j := p.journal(t)
	p.setRemote(t, p.tip+":refs/heads/"+j.Publish.Head)
	p.rewrite(t)
	journal := importer.LandJournalPath(p.c.StateDir, p.host)
	useConfirmer(t, notAsked{t})
	var r sys.Refusal
	if _, err := p.push(t, "feat"); !errors.As(err, &r) || !strings.Contains(r.What, "no longer reaches where the interrupted push") || !strings.Contains(r.Try, "emu land --abort") {
		t.Errorf("err = %v; want a refusal naming --abort", err)
	}
	if _, err := os.Lstat(journal); err != nil || len(p.pushes(t)) != 0 {
		t.Errorf("journal: %v; records %d; want the journal kept and nothing recorded", err, len(p.pushes(t)))
	}
	o, err := importer.ParseLand([]string{"--abort", p.host})
	if err != nil {
		t.Fatal(err)
	}
	var lerr error
	out := stdoutOf(t, func() { lerr = Land(p.c, o, nil) })
	if _, err := os.Lstat(journal); lerr != nil || !errors.Is(err, os.ErrNotExist) || !strings.Contains(out, "origin was not asked") {
		t.Errorf("abort: err %v, journal %v, output:\n%s", lerr, err, out)
	}
	if log := p.sshLog(t); strings.Contains(log, "evil/") {
		t.Errorf("the rewritten remote was asked:\n%s", log)
	}
}
