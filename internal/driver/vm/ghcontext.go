package vm

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// The layout's context is where a session sees the GitHub context emu run staged (#84), named by EMU_CONTEXT: outside
// the agent's home, so neither home.tar nor repo.tar holds it and export, status and import never see it, under the
// layout's varDir, which the agent cannot write, and itself root-owned and read-only. The host's copy is the staged
// directory, which the guest never reaches; it gets a tar of it.

// installScript runs as root, through the guest admin's sudo: it extracts the tar on stdin into a new directory the
// agent can enter only once it is root-owned and read-only. a=rX drops every write and set-id bit the archive carried.
func (l layout) installScript() string {
	return `set -euo pipefail
d=$1
/bin/rm -rf "$d" "$d.new"
/bin/mkdir -m 700 "$d.new"
/usr/bin/tar -xf - -C "$d.new"
` + l.chown + ` -R root:` + l.rootGroup + ` "$d.new"
/bin/chmod -R a=rX "$d.new"
/bin/mv "$d.new" "$d"`
}

// ghContextCommand installs the tar on stdin at the layout's context. It runs as the guest admin, the only account
// with sudo: the agent cannot make a root-owned directory.
func (l layout) ghContextCommand() string { return l.rootInstall(l.context) }

// ghContextTar is the staged directory as a tar of its files, each read-only, and executable only when the staged
// file is (emu-verify, #249): ghctx.WriteFiles writes regular files only, one level, and anything else there is
// refused rather than sent.
func ghContextTar(dir string) ([]byte, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, e := range ents {
		if !e.Type().IsRegular() {
			return nil, fmt.Errorf("%s: %s is not a regular file", dir, e.Name())
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		h := &tar.Header{Name: e.Name(), Typeflag: tar.TypeReg, Mode: 0o444, Size: int64(len(data))}
		if info, err := e.Info(); err == nil {
			h.ModTime = info.ModTime()
			if info.Mode()&0o111 != 0 {
				h.Mode = 0o555
			}
		}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// githubContextIn installs the session's staged GitHub context at the layout's context as root, in the session's fresh
// clone.
func (s *session) githubContextIn(ctx context.Context) error {
	if s.p.ghContext == "" {
		return nil
	}
	b, err := ghContextTar(s.p.ghContext)
	if err != nil {
		return err
	}
	if err := s.push.ssh(ctx, s.p.admin, s.lay().ghContextCommand(), cmdIO{stdin: bytes.NewReader(b)}); err != nil {
		return fmt.Errorf("copy the GitHub context into the guest: %w", err)
	}
	return nil
}

// ReadOutbox returns slug's outbox drafts as a tar and how many *.md entries it left out, as the container routes'
// ReadOutbox does, from the store of the VM route of kind k. It reads the store's home.tar, never a guest: a VM
// session writes home.tar when it stops (design 4.4, model A), so while one runs this is the outbox of the last
// finished session, and a session that ended without its export is refused until emu import (or the next emu run)
// recovers it into the store. No home.tar is an empty outbox.
func ReadOutbox(_ context.Context, c *config.Config, k workspace.Kind, slug repo.Slug) ([]byte, int, error) {
	return ofKind(c, k).readOutbox(slug)
}

// ofKind is the VM driver of kind k: the Linux VM route's for KindLinuxVM, else the macOS VM route's.
func ofKind(c *config.Config, k workspace.Kind) *Driver {
	if k == workspace.KindLinuxVM {
		return NewLinux(c)
	}
	return New(c)
}

func (d *Driver) readOutbox(slug repo.Slug) ([]byte, int, error) {
	p, err := d.storedHome(slug, "outbox", "these are the drafts")
	if err != nil {
		return nil, 0, err
	}
	return outboxFromHomeTar(p)
}

// ReadHandoff returns the first ghctx.MaxHandoffBytes+1 bytes of slug's handoff note, or nothing when the agent wrote
// none, from the store's home.tar as ReadOutbox reads the outbox: while a session runs it is the note of the last
// finished one.
func ReadHandoff(_ context.Context, c *config.Config, k workspace.Kind, slug repo.Slug) ([]byte, error) {
	return ofKind(c, k).readHandoff(slug)
}

func (d *Driver) readHandoff(slug repo.Slug) ([]byte, error) {
	p, err := d.storedHome(slug, "handoff note", "this is the note")
	if err != nil {
		return nil, err
	}
	return handoffFromHomeTar(p)
}

// storedHome is the path of slug's home.tar in the store, which holds what the agent left in HOME (what is the
// outbox or the note). A session that ended without its export left that in its clone, so it is refused until emu
// import (or the next emu run) recovers it; a session that runs is noted, as home.tar is its last finished one's.
func (d *Driver) storedHome(slug repo.Slug, what, these string) (string, error) {
	sc, err := d.clonesFor(slug)
	if err != nil {
		return "", err
	}
	if err := sc.refuseAway(slug); err != nil {
		return "", err
	}
	if len(sc.leftover) > 0 {
		return "", sys.Refuse(fmt.Sprintf("the %[2]s of %[1]s is still in clone %[3]s: its session was not exported",
			slug, what, filepath.Base(sc.leftover[0])), "emu import"+workspace.NameOf(d.c, slug).Flag())
	}
	if len(sc.live) > 0 {
		sys.Note("a session of %[1]s is running; %[2]s of the last finished one", slug, these)
	}
	return d.ws(slug).path(homeTar), nil
}

// handoffFromHomeTar reads the handoff note out of the home.tar at p without extracting anything: the regular file
// emu-handoff.md directly in HOME, at most ghctx.MaxHandoffBytes+1 bytes of it. As extraction would, the last entry
// of that name decides; one that is not a regular file (a symlink, a hard link) leaves no note. No home.tar is no note.
func handoffFromHomeTar(p string) ([]byte, error) {
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var note []byte
	r := tar.NewReader(f)
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return note, nil
		}
		if err != nil {
			return nil, sys.Errorf("%s: %v", p, err)
		}
		if path.Clean("/"+h.Name) != "/"+ghctx.HandoffName {
			continue
		}
		note = nil
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if note, err = io.ReadAll(io.LimitReader(r, ghctx.MaxHandoffBytes+1)); err != nil {
			return nil, sys.Errorf("%s: %v", p, err)
		}
	}
}

// HomeHolds reports whether slug's HOME in the store of the VM route of kind k holds a regular file at the
// HOME-relative path rel. It reads no content.
func HomeHolds(c *config.Config, k workspace.Kind, slug repo.Slug, rel string) (bool, error) {
	return ofKind(c, k).homeHolds(slug, rel)
}

// homeHolds looks rel up in the names of home.tar, in any case on the macOS route, whose volume folds it. As extraction
// would, the last entry of the name decides, and a link there is no file. No home.tar holds nothing.
func (d *Driver) homeHolds(slug repo.Slug, rel string) (bool, error) {
	p := d.ws(slug).path(homeTar)
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	held := false
	r := tar.NewReader(f)
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return held, nil
		}
		if err != nil {
			return false, sys.Errorf("%s: %v", p, err)
		}
		if n := path.Clean("/" + h.Name); n == "/"+rel || !d.plat.linux && strings.EqualFold(n, "/"+rel) {
			held = h.Typeflag == tar.TypeReg
		}
	}
}

// outboxFromHomeTar reads the outbox's drafts out of the home.tar at p with the limits of wsscript.OutboxScript,
// without extracting anything: the regular *.md entries directly in the outbox directory, at most ghctx.MaxDraftBytes
// each and ghctx.MaxDrafts in all, rewritten as plain entries. Symlinks, hard links and every other entry type are
// left out and counted, as are drafts over the limits; an outbox that is not a directory reads as empty. The entries
// are agent-written; ghctx.ReadDrafts checks their names and contents.
func outboxFromHomeTar(p string) ([]byte, int, error) {
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = f.Close() }()
	dir := strings.TrimPrefix(ghctx.OutboxDir, "/home/agent/")
	var out bytes.Buffer
	o := outboxCopy{tw: tar.NewWriter(&out)}
	r := tar.NewReader(f)
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, sys.Errorf("%s: %v", p, err)
		}
		if err := o.add(r, h, dir); err != nil {
			return nil, 0, sys.Errorf("%s: %v", p, err)
		}
	}
	if o.notDir {
		return nil, 0, nil
	}
	if err := o.tw.Close(); err != nil {
		return nil, 0, err
	}
	return out.Bytes(), o.all - o.kept, nil
}

// outboxEntry is what one home.tar entry is to the outbox.
type outboxEntry int

const (
	entryOther  outboxEntry = iota // not a draft name directly in the outbox
	entryNotDir                    // the outbox itself, as something other than a directory
	entryDraft                     // a *.md name directly in the outbox, of any type
)

// classifyOutboxEntry says what h is to the outbox directory dir (HOME-relative) and, for a draft, its file name.
func classifyOutboxEntry(h *tar.Header, dir string) (outboxEntry, string) {
	name := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
	if name == dir && h.Typeflag != tar.TypeDir {
		return entryNotDir, ""
	}
	base, ok := strings.CutPrefix(name, dir+"/")
	if !ok || strings.Contains(base, "/") || !strings.HasSuffix(base, ".md") {
		return entryOther, ""
	}
	return entryDraft, base
}

// outboxCopy is the drafts outboxFromHomeTar keeps, rewritten as plain entries into tw, and its counts: all the
// draft names seen, kept those copied.
type outboxCopy struct {
	tw        *tar.Writer
	kept, all int
	notDir    bool
}

// add copies the entry h, whose content r is at, when it is a regular draft within the limits; any other draft name
// is only counted.
func (o *outboxCopy) add(r io.Reader, h *tar.Header, dir string) error {
	kind, base := classifyOutboxEntry(h, dir)
	if kind == entryNotDir {
		o.notDir = true
	}
	if kind != entryDraft {
		return nil
	}
	o.all++
	if h.Typeflag != tar.TypeReg || h.Size > ghctx.MaxDraftBytes || o.kept >= ghctx.MaxDrafts {
		return nil
	}
	if err := o.tw.WriteHeader(&tar.Header{Name: base, Typeflag: tar.TypeReg, Mode: 0o600, Size: h.Size, ModTime: h.ModTime}); err != nil {
		return err
	}
	if _, err := io.CopyN(o.tw, r, h.Size); err != nil {
		return err
	}
	o.kept++
	return nil
}
