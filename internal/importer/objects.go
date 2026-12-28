package importer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// largeBlobBytes is the inflated size above which a new blob is listed under LARGE FILES. A variable so tests can
// use a small one.
var largeBlobBytes int64 = 50 << 20

// maxLargeShown is how many large files a text report names (the rest are counted); maxLargeDoc is the same for JSON.
const (
	maxLargeShown = 20
	maxLargeDoc   = 100
)

// largeFile is a new blob over largeBlobBytes.
type largeFile struct {
	path string
	size int64
}

// newObjects is what a set of new objects weighs, read from the object headers without inflating anything.
type newObjects struct {
	blobBytes int64 // inflated size of every blob
	large     []largeFile
}

// sizeObjects lists the objects of `git rev-list --objects revArgs` and sums their inflated sizes. `git cat-file
// --batch-check` reads each size from the object's header (the delta header for a deltified one), so a blob that
// inflates to gigabytes costs nothing here. Both commands run under repo.GitTimeout.
func sizeObjects(repo string, revArgs ...string) (newObjects, error) {
	ctx, cancel := repoContext()
	defer cancel()
	list := exec.CommandContext(ctx, "git", reviewArgv(repo, append([]string{"rev-list", "--objects"}, revArgs...)...)...)
	check := exec.CommandContext(ctx, "git", reviewArgv(repo, "cat-file", "--batch-check=%(objectsize) %(objecttype) %(rest)")...)
	list.WaitDelay, check.WaitDelay = waitDelay, waitDelay
	pipe, err := list.StdoutPipe()
	if err != nil {
		return newObjects{}, err
	}
	check.Stdin = pipe
	out, err := check.StdoutPipe()
	if err != nil {
		return newObjects{}, err
	}
	if err := list.Start(); err != nil {
		return newObjects{}, repopkg.Bounded(ctx, err, "git rev-list --objects")
	}
	if err := check.Start(); err != nil {
		cancel()
		_ = list.Wait()
		return newObjects{}, repopkg.Bounded(ctx, err, "git rev-list --objects")
	}
	n, scanErr := readObjectSizes(out)
	if scanErr != nil {
		cancel() // the outcome is decided: stop both commands rather than read the rest of the output
	}
	checkErr := check.Wait()
	if checkErr != nil {
		cancel() // rev-list may be blocked writing to a cat-file that is gone
	}
	listErr := list.Wait()
	for _, e := range []error{scanErr, checkErr, listErr} {
		if e != nil {
			return newObjects{}, repopkg.Bounded(ctx, e, "git rev-list --objects")
		}
	}
	return n, nil
}

// maxObjectLine is how much of one cat-file line is read: the path after the size and type is cut there, and the rest of
// a longer line dropped, so a tree holding a path of gigabytes cannot make the host hold it.
const maxObjectLine = 64 << 10

// errTooManyLarge is readObjectSizes's refusal of more than maxLargeFiles blobs over largeBlobBytes.
var errTooManyLarge = errors.New("too many large new files")

// readObjectSizes reads `cat-file --batch-check='%(objectsize) %(objecttype) %(rest)'` lines, a line at a time and each
// cut at maxObjectLine. A line that is not "<size> <type> ..." (a path holding a newline makes one) is skipped. It
// refuses, wrapping errTooManyLarge, a range with more than maxLargeFiles large blobs.
func readObjectSizes(r io.Reader) (newObjects, error) {
	var n newObjects
	br := bufio.NewReaderSize(r, maxObjectLine)
	for {
		line, err := br.ReadSlice('\n')
		text := strings.TrimRight(string(line), "\n")
		for errors.Is(err, bufio.ErrBufferFull) {
			_, err = br.ReadSlice('\n') // the rest of the line
		}
		if size, rest, ok := strings.Cut(text, " "); ok {
			if typ, path, _ := strings.Cut(rest, " "); typ == "blob" {
				if z, perr := strconv.ParseInt(size, 10, 64); perr == nil {
					n.blobBytes += z
					if z > largeBlobBytes {
						if len(n.large) == maxLargeFiles {
							return n, fmt.Errorf("more than %d new files over %s: %w", maxLargeFiles, sys.Size(largeBlobBytes), errTooManyLarge)
						}
						n.large = append(n.large, largeFile{path: path, size: z})
					}
				}
			}
		}
		if err == io.EOF {
			sort.SliceStable(n.large, func(i, j int) bool { return n.large[i].size > n.large[j].size })
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

// largeLines is the review-level block for fs; "" when there are none.
func largeLines(fs []largeFile) string {
	if len(fs) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "   LARGE FILES (over %s inflated; they fill the disk when checked out):\n", sys.Size(largeBlobBytes))
	for i, f := range fs {
		if i == maxLargeShown {
			fmt.Fprintf(&b, "     ... and %d more\n", len(fs)-i)
			break
		}
		fmt.Fprintf(&b, "     %s  (%s)\n", sys.SanitizeLine(f.path), sys.Size(f.size))
	}
	return b.String()
}

// checkNewObjects refuses the import when the blobs of heads that the repository does not already hold inflate to
// more than limit (0: no ceiling), before anything is kept.
func checkNewObjects(repo string, heads []head, limit sys.Size) error {
	if limit <= 0 {
		return nil
	}
	args := make([]string, 0, len(heads)+2)
	for _, h := range heads {
		args = append(args, h.sha)
	}
	n, err := sizeObjects(repo, append(args, "--not", "--all")...)
	if err != nil {
		return sys.Errorf("cannot size the bundle's objects: %v", err)
	}
	if sys.Size(n.blobBytes) > limit {
		return sys.RefuseNoTry(fmt.Sprintf("the bundle's new files inflate to %s, over the %s the free disk space allows; nothing was kept",
			sys.Size(n.blobBytes), limit))
	}
	return nil
}

// quarantine is a temporary object directory inside the repository's own, on the same volume. Objects fetched
// while it is active land there and are visible to every git command through the alternate that points at the real
// directory; promote moves them in only when the import goes ahead, so a blocked one leaves nothing behind.
type quarantine struct {
	dir, real string
	saved     string
	had       bool
	keep      bool // a blocked import: leave the objects for the review command the refusal names
}

// staleQuarantine is the age after which another import's quarantine directory is taken for a dead one's. A fresh
// one may belong to a linked worktree importing into the same object directory.
const staleQuarantine = 24 * time.Hour

func newQuarantine(repo string) (*quarantine, error) {
	out, err := repopkg.Git(context.Background(), repo, "rev-parse", "--git-path", "objects")
	if err != nil {
		return nil, sys.Errorf("cannot find the object directory of %s", repo)
	}
	real := strings.TrimSpace(out)
	if !filepath.IsAbs(real) {
		real = filepath.Join(repo, real)
	}
	sweepQuarantines(real, time.Now().Add(-staleQuarantine))
	dir, err := os.MkdirTemp(real, "emu-quarantine-")
	if err != nil {
		return nil, err
	}
	for _, d := range []string{"pack", "info"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "info", "alternates"), []byte(real+"\n"), 0o644); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &quarantine{dir: dir, real: real}, nil
}

// activate points this process's git commands (and so the gitleaks' git) at the quarantine; the returned function
// restores the environment and is safe to call twice.
func (q *quarantine) activate() (restore func()) {
	q.saved, q.had = os.LookupEnv("GIT_OBJECT_DIRECTORY")
	_ = os.Setenv("GIT_OBJECT_DIRECTORY", q.dir)
	done := false
	return func() {
		if done {
			return
		}
		done = true
		if q.had {
			_ = os.Setenv("GIT_OBJECT_DIRECTORY", q.saved)
		} else {
			_ = os.Unsetenv("GIT_OBJECT_DIRECTORY")
		}
	}
}

// promote moves the quarantined packs (index last, so a pack is never half visible) and any loose objects into the
// repository. Directories are listed, never globbed: the repo's path may hold pattern characters.
func (q *quarantine) promote() error {
	packs, err := os.ReadDir(filepath.Join(q.dir, "pack"))
	if err != nil {
		return sys.Errorf("cannot keep the fetched objects: %w", err)
	}
	sort.SliceStable(packs, func(i, j int) bool {
		return strings.HasSuffix(packs[j].Name(), ".idx") && !strings.HasSuffix(packs[i].Name(), ".idx")
	})
	if err := moveEntries(filepath.Join(q.dir, "pack"), filepath.Join(q.real, "pack"), packs); err != nil {
		return err
	}
	dirs, err := os.ReadDir(q.dir)
	if err != nil {
		return sys.Errorf("cannot keep the fetched objects: %w", err)
	}
	for _, d := range dirs {
		if loose, _ := filepath.Match("[0-9a-f][0-9a-f]", d.Name()); !loose {
			continue
		}
		src := filepath.Join(q.dir, d.Name())
		objs, err := os.ReadDir(src)
		if err != nil {
			return sys.Errorf("cannot keep the fetched objects: %w", err)
		}
		if err := moveEntries(src, filepath.Join(q.real, d.Name()), objs); err != nil {
			return err
		}
	}
	return nil
}

// moveEntries moves entries of the directory src into dst, in order, creating dst.
func moveEntries(src, dst string, entries []os.DirEntry) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.Rename(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return sys.Errorf("cannot keep the fetched objects: %w", err)
		}
	}
	return nil
}

// sweepQuarantines removes the quarantine directories of objects modified before cutoff: what blocked imports kept
// and killed ones left. It is best effort: what cannot be read stays for a later import.
func sweepQuarantines(objects string, cutoff time.Time) {
	entries, _ := os.ReadDir(objects)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "emu-quarantine-") {
			continue
		}
		if st, err := e.Info(); err == nil && st.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(objects, e.Name()))
		}
	}
}

// close removes the quarantine unless a blocked import keeps it.
func (q *quarantine) close() {
	if !q.keep {
		_ = os.RemoveAll(q.dir)
	}
}

// reviewEnv prefixes a git command line so it reads the objects in the quarantine.
func (q *quarantine) reviewEnv() string {
	return "env GIT_OBJECT_DIRECTORY=" + sys.ShellQuote(q.dir) + " GIT_ALTERNATE_OBJECT_DIRECTORIES=" + sys.ShellQuote(q.real) + " "
}

// largeFiles lists the blobs the commits of revs add that inflate to more than largeBlobBytes, largest first.
func largeFiles(repo, revs string) ([]largeFile, error) {
	n, err := sizeObjects(repo, revs)
	return n.large, err
}

// cleanOnSignal makes SIGINT, SIGTERM and SIGHUP remove the quarantine (unless a blocked import keeps it) before the
// process exits with 128 plus the signal's number; the returned function stops watching. Once it has returned, a
// signal no longer exits, and it may be called again.
func (q *quarantine) cleanOnSignal(restore func()) (stop func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	var mu sync.Mutex
	stopped := false
	go func() {
		select {
		case s := <-ch:
			mu.Lock()
			if !stopped {
				restore()
				q.close()
				os.Exit(128 + int(s.(syscall.Signal)))
			}
			mu.Unlock()
		case <-done:
		}
	}()
	return func() {
		mu.Lock()
		defer mu.Unlock()
		if !stopped {
			stopped = true
			signal.Stop(ch)
			close(done)
		}
	}
}
