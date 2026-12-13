package repo

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// Git LFS on the host without git-lfs (#20, DECISIONS D-185). emu reads pointers out of git's own objects and copies
// the objects they name between .git/lfs/objects stores, checking each against its pointer: a seed, --fresh and sync
// copy the host's objects into the workspace, a verify run gets them the same way, and import copies the workspace's
// new ones back.

// LFSPointerMax is the largest blob read as a pointer, as git-lfs reads them.
const LFSPointerMax = 1024

// lfsVersion is the first line of every pointer (the spec's v1).
const lfsVersion = "version https://git-lfs.github.com/spec/v1"

// LFSSeedWarn is the size of the LFS objects one seed, --fresh or sync copies above which it warns: each of them
// copies every object of the seeded trees again.
const LFSSeedWarn = sys.GiB

// LFSPointer is what a Git LFS pointer names: its object's sha256, in lowercase hex, and size in bytes.
type LFSPointer struct {
	OID  string
	Size int64
}

var lfsOID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ParseLFSPointer reads b as a Git LFS pointer: at most LFSPointerMax bytes of "key value" lines, each ending in a
// newline, lfsVersion first and the other keys after it in ascending order, once each, with "oid sha256:<64 hex>" and
// "size <decimal>" among them. Anything else, an oid of another hash algorithm included, is not a pointer.
func ParseLFSPointer(b []byte) (LFSPointer, bool) {
	if len(b) > LFSPointerMax || !bytes.HasSuffix(b, []byte("\n")) {
		return LFSPointer{}, false
	}
	lines := strings.Split(string(b[:len(b)-1]), "\n")
	if lines[0] != lfsVersion {
		return LFSPointer{}, false
	}
	p := LFSPointer{Size: -1} // -1: no size line yet
	prev := ""
	for _, l := range lines[1:] {
		k, v, ok := strings.Cut(l, " ")
		if !ok || k <= prev || !setLFSKey(&p, k, v) { // k <= prev: an empty, repeated or out-of-order key
			return LFSPointer{}, false
		}
		prev = k
	}
	return p, p.OID != "" && p.Size >= 0
}

// setLFSKey reads one pointer line's value into p, and reports whether it is valid: the oid must be "sha256:" and 64
// lowercase hex digits, the size a plain non-negative decimal; any other key is taken as it is.
func setLFSKey(p *LFSPointer, k, v string) bool {
	switch k {
	case "oid":
		oid, ok := strings.CutPrefix(v, "sha256:")
		if !ok || !lfsOID.MatchString(oid) {
			return false
		}
		p.OID = oid
	case "size":
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 || strconv.FormatInt(n, 10) != v {
			return false
		}
		p.Size = n
	}
	return true
}

// LFSObjectRel is oid's place in an LFS object store, slash-separated, as git-lfs lays .git/lfs/objects out:
// the first two hex digits, the next two, then the oid. oid is 64 lowercase hex digits.
func LFSObjectRel(oid string) string { return oid[:2] + "/" + oid[2:4] + "/" + oid }

// LFSObjectsDir is repo's LFS object store, <git common dir>/lfs/objects, where git-lfs keeps it by default. A
// lfs.storage setting is not followed.
func LFSObjectsDir(ctx context.Context, repo string) (string, error) {
	out, err := Git(ctx, repo, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", sys.Errorf("cannot find the git directory of %s", repo)
	}
	d := strings.TrimSpace(out)
	if !filepath.IsAbs(d) {
		d = filepath.Join(repo, d)
	}
	return filepath.Join(d, "lfs", "objects"), nil
}

// ErrLFSMismatch is the refusal of an object whose size or sha256 is not its pointer's.
var ErrLFSMismatch = errors.New("the content is not the object its Git LFS pointer names")

// WriteLFSObject writes p's object from r into the store dir, through a temporary file beside its place, and keeps it
// only when r holds exactly p.Size bytes whose sha256 is p.OID; otherwise it keeps nothing and returns ErrLFSMismatch.
// It reads at most p.Size+1 bytes of r. The object is readable by everyone, as git-lfs leaves its objects.
func WriteLFSObject(dir string, p LFSPointer, r io.Reader) error {
	dst := filepath.Join(dir, filepath.FromSlash(LFSObjectRel(p.OID)))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".emu-"+p.OID[:12]+"-*")
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, p.Size+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && (n != p.Size || hex.EncodeToString(h.Sum(nil)) != p.OID) {
		err = ErrLFSMismatch
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// LFSStaged is what staging the objects of a set of pointers did: the objects copied and their bytes, and those
// the store lacks or holds damaged (another size or sha256), which stay pointers.
type LFSStaged struct {
	Copied           int
	Bytes            int64
	Missing, Damaged int
}

// WriteLFSTar writes to w a tar of the objects ps name, read from the store dir, each named LFSObjectRel(oid) with
// mode 0644. An object the store lacks, or whose size or sha256 is not its pointer's, is left out and counted.
func WriteLFSTar(w io.Writer, dir string, ps []LFSPointer) (LFSStaged, error) {
	tw := tar.NewWriter(w)
	var s LFSStaged
	for _, p := range ps {
		ok, err := tarLFSObject(tw, dir, p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			s.Missing++
		case errors.Is(err, ErrLFSMismatch):
			s.Damaged++
		case err != nil:
			return s, err
		case ok:
			s.Copied++
			s.Bytes += p.Size
		}
	}
	return s, tw.Close()
}

// tarLFSObject adds p's object from the store dir to tw once its size and sha256 are checked; the content is hashed
// again as it is copied, and an object that changed in between fails the tar.
func tarLFSObject(tw *tar.Writer, dir string, p LFSPointer) (bool, error) {
	f, err := os.Open(filepath.Join(dir, filepath.FromSlash(LFSObjectRel(p.OID))))
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() || st.Size() != p.Size {
		return false, ErrLFSMismatch
	}
	sum := func(w io.Writer) (string, error) {
		h := sha256.New()
		if _, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(f, p.Size)); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	if got, err := sum(io.Discard); err != nil || got != p.OID {
		return false, errors.Join(err, ErrLFSMismatch)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	if err := tw.WriteHeader(&tar.Header{Name: LFSObjectRel(p.OID), Mode: 0o644, Size: p.Size, Typeflag: tar.TypeReg}); err != nil {
		return false, err
	}
	if got, err := sum(tw); err != nil || got != p.OID {
		return false, errors.Join(err, fmt.Errorf("%s changed while it was copied", LFSObjectRel(p.OID)))
	}
	return true, nil
}

// LFSReceived is what ReceiveLFSTar kept and refused.
type LFSReceived struct {
	Copied  int
	Bytes   int64
	Refused int
}

// ReceiveLFSTar copies into the store dir the objects of want (by oid) that r, a tar the workspace sent, holds. An
// entry is kept only when it is a regular file named LFSObjectRel(oid) of a wanted oid not yet received, its size is
// its pointer's and its content's sha256 is the oid (WriteLFSObject). Any other entry is refused: counted, never
// written. It stops at the tar's end.
func ReceiveLFSTar(r io.Reader, dir string, want map[string]LFSPointer) (LFSReceived, error) {
	var res LFSReceived
	got := make(map[string]bool, len(want))
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return res, nil
		}
		if errors.Is(err, tar.ErrInsecurePath) {
			res.Refused++ // the header is still valid; its name is no object's
			continue
		}
		if err != nil {
			return res, err
		}
		oid := path.Base(h.Name)
		p, ok := want[oid]
		if !ok || got[oid] || h.Name != LFSObjectRel(oid) || h.Typeflag != tar.TypeReg || h.Size != p.Size {
			res.Refused++
			continue
		}
		switch err := WriteLFSObject(dir, p, tr); {
		case errors.Is(err, ErrLFSMismatch):
			res.Refused++
		case err != nil:
			return res, err
		default:
			got[oid] = true
			res.Copied++
			res.Bytes += p.Size
		}
	}
}

// LFSTreePointers lists, once each, the LFS pointers in the trees of revs at paths whose filter attribute is lfs, as
// the .gitattributes files of that tree (and the repo's info/attributes) set it, without git-lfs: the blobs of at most
// LFSPointerMax bytes that ParseLFSPointer reads as pointers. A rev whose tree has no .gitattributes naming
// filter=lfs is skipped at the cost of one git grep. The attributes are read from a temporary index of the rev's
// tree (git check-attr --cached), made in the git directory as git makes its own and removed again.
func LFSTreePointers(ctx context.Context, repo string, revs ...string) ([]LFSPointer, error) {
	seen := map[string]bool{}
	var out []LFSPointer
	for _, rev := range revs {
		// A failed grep means no match (exit 1) as often as an error; either way there is no LFS attribute to follow.
		hits, err := Git(ctx, repo, "grep", "-l", "-E", `filter=lfs`, rev, "--", ":(glob)**/.gitattributes")
		if err != nil || strings.TrimSpace(hits) == "" {
			continue
		}
		blobs, err := lfsTreeBlobs(ctx, repo, rev)
		if err != nil {
			return nil, err
		}
		ps, err := readLFSPointers(ctx, repo, blobs)
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			if !seen[p.OID] {
				seen[p.OID] = true
				out = append(out, p)
			}
		}
	}
	return out, nil
}

// lfsTreeBlobs is the blob ids, once each, of rev's regular files of at most LFSPointerMax bytes whose filter
// attribute is lfs.
func lfsTreeBlobs(ctx context.Context, repo, rev string) ([]string, error) {
	tree, err := Git(ctx, repo, "ls-tree", "-r", "-z", "-l", "--full-tree", rev)
	if err != nil {
		return nil, sys.Errorf("cannot list the tree of %s in %s", rev, repo)
	}
	blobOf, paths := smallTreeBlobs(tree)
	if len(blobOf) == 0 {
		return nil, nil
	}
	attrs, err := checkAttrAt(ctx, repo, rev, paths)
	if err != nil {
		return nil, err
	}
	return lfsFilterBlobs(attrs, blobOf), nil
}

// smallTreeBlobs reads `git ls-tree -r -z -l` output: the blob of each regular file of at most LFSPointerMax bytes, by
// path, and those paths NUL-terminated, as git check-attr -z --stdin reads them.
func smallTreeBlobs(tree string) (blobOf map[string]string, paths string) {
	blobOf = map[string]string{}
	var b strings.Builder
	for _, e := range strings.Split(tree, "\x00") {
		meta, p, ok := strings.Cut(e, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 4 || f[1] != "blob" || (f[0] != "100644" && f[0] != "100755") {
			continue
		}
		if n, err := strconv.ParseInt(f[3], 10, 64); err != nil || n > LFSPointerMax {
			continue
		}
		blobOf[p] = f[2]
		b.WriteString(p + "\x00")
	}
	return blobOf, b.String()
}

// lfsFilterBlobs is the blobs of blobOf, once each, whose path attrs (`git check-attr -z filter` output) gives the
// filter lfs.
func lfsFilterBlobs(attrs string, blobOf map[string]string) []string {
	seen := map[string]bool{}
	var blobs []string
	f := strings.Split(attrs, "\x00")
	for i := 0; i+2 < len(f); i += 3 {
		if b := blobOf[f[i]]; f[i+1] == "filter" && f[i+2] == "lfs" && b != "" && !seen[b] {
			seen[b] = true
			blobs = append(blobs, b)
		}
	}
	return blobs
}

// checkAttrAt is `git check-attr -z filter` of paths (NUL-terminated) as rev's tree sets it, through a temporary index
// of that tree in the git directory: git check-attr --source needs git 2.40, newer than the git macOS ships.
func checkAttrAt(ctx context.Context, repo, rev, paths string) (string, error) {
	gitDir, err := Git(ctx, repo, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", sys.Errorf("cannot find the git directory of %s", repo)
	}
	f, err := os.CreateTemp(strings.TrimSpace(gitDir), "emu-lfs-index-*")
	if err != nil {
		return "", err
	}
	index := f.Name()
	_ = f.Close()
	_ = os.Remove(index) // git read-tree refuses an empty file as an index; the name is enough
	defer func() { _ = os.Remove(index) }()
	env := append(os.Environ(), "GIT_INDEX_FILE="+index)
	if _, err := gitWith(ctx, repo, env, nil, "read-tree", rev); err != nil {
		return "", sys.Errorf("cannot read the tree of %s in %s: %v", rev, repo, err)
	}
	out, err := gitWith(ctx, repo, env, strings.NewReader(paths), "check-attr", "--cached", "-z", "--stdin", "filter")
	if err != nil {
		return "", sys.Errorf("cannot read the attributes of %s in %s: %v", rev, repo, err)
	}
	return string(out), nil
}

// gitWith runs git on repo with env (nil: emu's own) and stdin (nil: none), bounded by GitTimeout as Git is, and
// returns its stdout.
func gitWith(ctx context.Context, repo string, env []string, stdin io.Reader, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), GitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	cmd.Env, cmd.Stdin = env, stdin
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.Output()
	return out, Bounded(ctx, err, "git "+args[0])
}

// LFSPointersIn lists, once each, the LFS pointers among the blobs `git rev-list --objects revArgs` lists: those of
// at most LFSPointerMax bytes that ParseLFSPointer reads as pointers, wherever they sit. The sizes are read from the
// object headers (git cat-file --batch-check), so only the small blobs are read.
func LFSPointersIn(ctx context.Context, repo string, revArgs ...string) ([]LFSPointer, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), GitTimeout)
	defer cancel()
	list := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "rev-list", "--objects", "--no-object-names"}, revArgs...)...)
	check := exec.CommandContext(ctx, "git", "-C", repo, "cat-file", "--batch-check=%(objecttype) %(objectsize) %(objectname)")
	list.WaitDelay, check.WaitDelay = 5*time.Second, 5*time.Second
	pipe, err := list.StdoutPipe()
	if err != nil {
		return nil, err
	}
	check.Stdin = pipe
	out, err := check.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := list.Start(); err != nil {
		return nil, err
	}
	if err := check.Start(); err != nil {
		cancel()
		_ = list.Wait()
		return nil, err
	}
	var blobs []string
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 3 || f[0] != "blob" {
			continue
		}
		if n, err := strconv.ParseInt(f[1], 10, 64); err == nil && n <= LFSPointerMax {
			blobs = append(blobs, f[2])
		}
	}
	scanErr := sc.Err()
	if scanErr != nil {
		cancel()
	}
	checkErr := check.Wait()
	if checkErr != nil {
		cancel() // rev-list may be blocked writing to a cat-file that is gone
	}
	listErr := list.Wait()
	for _, e := range []error{scanErr, checkErr, listErr} {
		if e != nil {
			return nil, Bounded(ctx, e, "git rev-list --objects")
		}
	}
	return readLFSPointers(ctx, repo, blobs)
}

// readLFSPointers reads blobs (ids of blobs of at most LFSPointerMax bytes) with git cat-file --batch, one object at a
// time, and returns the pointers among them, once each.
func readLFSPointers(ctx context.Context, repo string, blobs []string) ([]LFSPointer, error) {
	if len(blobs) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), GitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(strings.Join(blobs, "\n") + "\n")
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ps, readErr := scanLFSBatch(bufio.NewReader(out))
	if readErr != nil {
		cancel()
	}
	if err := errors.Join(readErr, cmd.Wait()); err != nil {
		return nil, sys.Errorf("cannot read blobs of %s: %v", repo, Bounded(ctx, err, "git cat-file"))
	}
	return ps, nil
}

// scanLFSBatch reads `git cat-file --batch` output of small blobs and returns the pointers among them, once each.
func scanLFSBatch(r *bufio.Reader) ([]LFSPointer, error) {
	seen := map[string]bool{}
	var ps []LFSPointer
	buf := make([]byte, LFSPointerMax+1)
	for {
		head, err := r.ReadString('\n')
		if errors.Is(err, io.EOF) && head == "" {
			return ps, nil
		}
		if err != nil {
			return nil, err
		}
		f := strings.Fields(head)
		if len(f) != 3 {
			continue // "<id> missing"
		}
		n, err := strconv.Atoi(f[2])
		if err != nil || n < 0 || n > LFSPointerMax {
			return nil, sys.Errorf("unexpected git cat-file --batch header %q", strings.TrimSpace(head))
		}
		if _, err := io.ReadFull(r, buf[:n+1]); err != nil {
			return nil, err
		}
		if p, ok := ParseLFSPointer(buf[:n]); ok && f[1] == "blob" && !seen[p.OID] {
			seen[p.OID] = true
			ps = append(ps, p)
		}
	}
}

// warn prints one "warning: " line on standard error.
func warn(format string, a ...any) { fmt.Fprintf(os.Stderr, "warning: "+format+"\n", a...) }

// StageLFS writes file, a tar of the host repo's LFS objects that the pointers in the trees of revs name
// (WriteLFSTar), for into, the workspace or run that gets it, and says what it copied: a note naming how many
// objects the host's store lacks or holds damaged (those files stay pointers), and a warning above LFSSeedWarn. It
// reports whether it wrote file, which it leaves absent (an earlier one removed) when those trees hold no pointer.
// Any failure is a warning: the files then stay pointers, and nothing else of the seed changes.
func StageLFS(ctx context.Context, repo string, revs []string, file, into string) bool {
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		warn("cannot remove %s: %v; Git LFS files stay pointer text in %s", file, err, into)
		return false
	}
	ps, err := LFSTreePointers(ctx, repo, revs...)
	if err == nil && len(ps) == 0 {
		return false
	}
	if err == nil {
		err = StageLFSObjects(ctx, repo, ps, file, into)
	}
	if err != nil {
		warn("cannot copy the Git LFS objects of %s: %v; its LFS files stay pointer text in %s", repo, err, into)
		return false
	}
	return true
}

// StageLFSObjects writes file, the tar of the objects ps name from repo's store, readable by everyone (a container's
// user reads it), and says what it copied into into, as StageLFS does. On failure file is removed.
func StageLFSObjects(ctx context.Context, repo string, ps []LFSPointer, file, into string) (err error) {
	store, err := LFSObjectsDir(ctx, repo)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(file)
		}
	}()
	s, err := WriteLFSTar(f, store, ps)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(file, 0o644); err != nil {
		return err
	}
	sys.Info("copying %d Git LFS objects (%s) from %s into %s", s.Copied, sys.Size(s.Bytes).Short(), store, into)
	if n := s.Missing + s.Damaged; n > 0 {
		sys.Info("note: %d of the %d Git LFS objects the seeded files name are missing from %s or do not match their pointers; those files stay pointer text in %s (git lfs fetch on the host gets them)",
			n, len(ps), store, into)
	}
	if sys.Size(s.Bytes) > LFSSeedWarn {
		warn("the Git LFS objects copied into %s take %s, above %s; every seed, --fresh and sync copies them again", into, sys.Size(s.Bytes).Short(), LFSSeedWarn)
	}
	return nil
}
