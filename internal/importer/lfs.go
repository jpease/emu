package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// LFSSource writes to w a tar of the workspace's Git LFS objects named by oids, each named aa/bb/<oid>
// (driver.Driver.ExportLFS), and stops when ctx ends. What it sends is the session's: importLFS checks every entry.
type LFSSource func(ctx context.Context, oids []string, w io.Writer) error

// lfsImport is what an import did with the Git LFS objects its new commits name (#20, DECISIONS D-185).
type lfsImport struct {
	pointers int                 // new pointers among the imported commits' blobs
	present  int                 // their objects the host's store already held
	asked    int                 // the others, asked of the workspace
	got      repopkg.LFSReceived // what came back: copied, and entries refused
	over     sys.Size            // the asked objects' total when it was over limit, so none was asked; 0 otherwise
	limit    sys.Size            // the ceiling over is measured against
	err      error               // why finding, reading or copying them failed
}

// lfsDrainMax is how much of a source's output past the tar's end is read before the pipe is closed: GNU tar pads
// its archive to a 10 KiB record.
const lfsDrainMax = 1 << 20

// importLFS copies into repo's LFS store, from src, the objects that the LFS pointers among heads' commits name and
// the store lacks: each is checked against its pointer (repo.ReceiveLFSTar), and nothing is asked when they come to
// more than limit bytes (0: no ceiling). The pointers are those of the blobs no ref of repo outside ns reaches
// (repo.LFSPointersIn); ns is the workspace's own refs/agent/<slug>, left out so that an import after a failed or
// skipped copy asks again. It never stops the import: what it did, or why it could not, goes in the report (text).
func importLFS(ctx context.Context, repo, ns string, heads []head, src LFSSource, limit sys.Size) lfsImport {
	args := make([]string, 0, len(heads)+3)
	for _, h := range heads {
		args = append(args, h.sha)
	}
	ps, err := repopkg.LFSPointersIn(context.Background(), repo, append(args, "--not", "--exclude="+ns+"/*", "--all")...)
	if err != nil {
		return lfsImport{err: err}
	}
	r := lfsImport{pointers: len(ps)}
	if len(ps) == 0 {
		return r
	}
	store, err := repopkg.LFSObjectsDir(context.Background(), repo)
	if err != nil {
		r.err = err
		return r
	}
	want := make(map[string]repopkg.LFSPointer, len(ps))
	var oids []string
	var total sys.Size
	for _, p := range ps {
		if _, err := os.Stat(filepath.Join(store, filepath.FromSlash(repopkg.LFSObjectRel(p.OID)))); err == nil {
			r.present++
			continue
		}
		want[p.OID] = p
		oids = append(oids, p.OID)
		total += sys.Size(p.Size)
	}
	r.asked = len(oids)
	if len(oids) == 0 {
		return r
	}
	if limit > 0 && total > limit {
		r.over, r.limit = total, limit
		return r
	}
	r.got, r.err = receiveLFS(ctx, src, oids, store, want)
	return r
}

// copyLFS is importLFS from a.LFS, for an import that goes ahead, and its report lines ("" without a.LFS or anything
// to say). With a.Doc, which replaces the text report, the lines also go to stderr.
func (a Acceptance) copyLFS(ctx context.Context, repo, ns string, name repopkg.WorkspaceName, heads []head) string {
	if a.LFS == nil {
		return ""
	}
	lfs := importLFS(ctx, repo, ns, heads, a.LFS, a.MaxNewBytes).text(name)
	if a.Doc != nil && lfs != "" {
		sys.Info("%s", strings.TrimSuffix(lfs, "\n"))
	}
	return lfs
}

// errLFSInterrupted is why a copy ctx cut short failed.
var errLFSInterrupted = errors.New("the import was interrupted")

// receiveLFS streams src's tar of oids into store through repo.ReceiveLFSTar, and stops when ctx ends, whether or not
// src itself watches ctx.
func receiveLFS(ctx context.Context, src LFSSource, oids []string, store string, want map[string]repopkg.LFSPointer) (repopkg.LFSReceived, error) {
	pr, pw := io.Pipe()
	defer context.AfterFunc(ctx, func() { _ = pw.CloseWithError(errLFSInterrupted) })()
	done := make(chan error, 1)
	go func() {
		err := src(ctx, oids, pw)
		_ = pw.CloseWithError(err)
		done <- err
	}()
	got, err := repopkg.ReceiveLFSTar(pr, store, want)
	if err == nil {
		_, _ = io.CopyN(io.Discard, pr, lfsDrainMax)
	}
	_ = pr.CloseWithError(errors.New("emu import stopped reading the Git LFS objects"))
	srcErr := <-done
	if err != nil {
		return got, err
	}
	return got, srcErr
}

// lfsImportAgain is the next step the report on the workspace name gives for objects that were not copied.
func lfsImportAgain(name repopkg.WorkspaceName) string {
	return "  copy them before you land the branch or remove the workspace\n" + sys.TryLine("emu import"+name.Flag())
}

// text is the report's Git LFS lines for the workspace name; "" when the imported commits name no new LFS object and nothing failed.
func (r lfsImport) text(name repopkg.WorkspaceName) string {
	if r.pointers == 0 && r.err == nil {
		return ""
	}
	var b strings.Builder
	switch {
	case r.over > 0:
		fmt.Fprintf(&b, "Git LFS: no object was copied: %s is over the %s the free disk space allows\n"+
			"  %d of %d new objects are missing; their files are pointers without content here\n%s\n",
			r.over.Short(), r.limit, r.asked, r.pointers, lfsImportAgain(name))
	case r.pointers > 0:
		fmt.Fprintf(&b, "Git LFS: %d new objects: %d copied into .git/lfs/objects (%s), %d already there, %d not copied\n",
			r.pointers, r.got.Copied, sys.Size(r.got.Bytes).Short(), r.present, r.asked-r.got.Copied)
		if r.asked > r.got.Copied {
			b.WriteString("  files not copied are pointers without content here\n")
		}
	}
	if r.got.Refused > 0 {
		fmt.Fprintf(&b, "WARNING: refused %d Git LFS entries that do not match their pointers\n  nothing of them was written\n", r.got.Refused)
	}
	if r.err != nil {
		fmt.Fprintf(&b, "WARNING: copying Git LFS objects from the workspace failed: %s\n"+
			"  files not copied are pointers without content here\n%s\n",
			sys.SanitizeLine(r.err.Error()), lfsImportAgain(name))
	}
	return b.String()
}
