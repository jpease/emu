package vm

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// store is the host-side home of the VM workspaces between sessions (docs/design/vm-driver.md 4.4, model A):
// <StateDir>/vm/ws/<slug>/ for the macOS VM route, <StateDir>/vm/linux-ws/<slug>/ for the Linux VM route (sub). It is
// outside vm_dir, which is not backed up. Nothing in it is extracted or run on the host: export.bundle goes through emu
// import's checks, the tars are opened only in the next guest, and home.tar is read on the host only as tar data
// (Clean, and emu outbox's drafts).
type store struct{ dir string }

func newStore(stateDir, sub string) store { return store{dir: filepath.Join(stateDir, "vm", sub)} }

func (s store) ws(slug repo.Slug) wsDir { return wsDir(filepath.Join(s.dir, slug.String())) }

// slugs lists the workspaces the store holds; others are its entries that name none.
func (s store) slugs() (slugs []repo.Slug, others []string, err error) {
	ents, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, e := range ents {
		slug, err := repo.ParseSlug(e.Name())
		if err != nil || !e.IsDir() {
			others = append(others, filepath.Join(s.dir, e.Name()))
			continue
		}
		slugs = append(slugs, slug)
	}
	return slugs, others, nil
}

// wsDir is one workspace in the store.
type wsDir string

// The files of a workspace.
const (
	repoTar      = "repo.tar"      // the guest's ~/work/repo, work tree and .git, minus build output
	homeTar      = "home.tar"      // the agent's home minus ~/Library, the workspace and emu's own files
	exportBundle = "export.bundle" // the branches as emu import takes them
	statusFile   = "status"        // the status probe's output and exit status, with the host's haves at export
	metaFile     = "meta.json"
	pendingDir   = "pending" // what the next session applies at its start
	appliedDir   = "applied" // what the started clone holds, taken out of pending/ and dropped once it is exported
	seedBundle   = "seed.bundle"
	seedFile     = "seed.json"
	lfsTar       = "lfs.tar" // pending: the host's Git LFS objects of the seeded trees (repo.StageLFS)
	includeTar   = "include.tar"
	contextTar   = "context.tar"     // pending: the policy's context paths, copied at the session's start
	contextList  = "context"         // pending: those paths, one per line; present when a refresh is due
	contextDone  = "context.applied" // the context paths in the stored clone (the host's record, see refreshRecords)
)

// refreshRecords are the host's records of what the refreshes put into the guest, from which a later one takes the
// paths it deletes. In the workspace each describes the stored clone and HOME. In applied/ it describes the started
// clone, and commitExport moves it into the workspace with that clone's export.
var refreshRecords = []string{contextDone, homeSeedDone}

func (w wsDir) path(name string) string    { return filepath.Join(string(w), name) }
func (w wsDir) pending(name string) string { return filepath.Join(string(w), pendingDir, name) }
func (w wsDir) applied(name string) string { return filepath.Join(string(w), appliedDir, name) }
func (w wsDir) has(p string) bool          { return exists(p) }

// record is the path of the refresh record name as the next session's clone will have it: the started clone's, whose
// export goes into the store before that session starts, else the stored one's. The caller has settled the queue.
func (w wsDir) record(name string) string {
	if p := w.applied(name); w.has(p) {
		return p
	}
	return w.path(name)
}

// meta is what the store knows about a workspace besides its files.
type meta struct {
	Repo     string `json:"repo"`               // the repo it was seeded from
	Roots    string `json:"roots,omitempty"`    // repo.RootCommits of that repo; "" for a store seeded before identities
	Exported string `json:"exported,omitempty"` // the clone whose export the files hold; reap deletes it once stopped
	Started  string `json:"started,omitempty"`  // the clone whose workspace is in and whose tool may have run (#371); a stopped clone with no record holds nothing the store lacks
}

func (w wsDir) readMeta() (meta, error) {
	var m meta
	b, err := os.ReadFile(w.path(metaFile))
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return meta{}, fmt.Errorf("%s: %w", w.path(metaFile), err)
	}
	return m, nil
}

func (w wsDir) writeMeta(m meta) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return config.WriteAtomic(w.path(metaFile), append(b, '\n'), 0o600)
}

// begin clears the records of the earlier sessions' clones: before a session makes its own, which may take the same
// name (a pid comes round again), and once --fresh dropped what they held. It writes nothing when there is none.
func (w wsDir) begin() error {
	m, err := w.readMeta()
	if err != nil || (m.Started == "" && m.Exported == "") {
		return err
	}
	m.Started, m.Exported = "", ""
	return w.writeMeta(m)
}

// apply takes the queue out of pending/ into applied/, empty when nothing was queued.
func (w wsDir) apply() error {
	if err := w.ensure(); err != nil {
		return err
	}
	return os.Rename(w.pending(""), w.applied(""))
}

// started records that clone's workspace is in, with the queue it applied and refreshed, the refreshRecords of the
// refreshes that ran. The queue moves before the record is written: an interruption between them leaves applied/ with no
// record, which settle queues again. The other order would leave a started clone beside a full pending/, which cannot
// be told from newly queued work.
func (w wsDir) started(clone string, refreshed map[string][]string) error {
	if err := w.apply(); err != nil {
		return err
	}
	for name, paths := range refreshed { // an empty record is written too: it replaces the store's
		if err := config.WriteAtomic(w.applied(name), []byte(strings.Join(append(slices.Clone(paths), ""), "\n")), 0o600); err != nil {
			return err
		}
	}
	return w.setStarted(clone)
}

// restore queues again what applied/ holds; a newer entry of the same name in pending/ wins. The refreshRecords there
// go with the clone they describe. It can be repeated after an interruption.
func (w wsDir) restore() error {
	if err := w.ensure(); err != nil {
		return err
	}
	ents, err := os.ReadDir(w.applied(""))
	if err != nil {
		return err
	}
	for _, e := range ents {
		if w.has(w.pending(e.Name())) || slices.Contains(refreshRecords, e.Name()) {
			continue
		}
		if err := os.Rename(w.applied(e.Name()), w.pending(e.Name())); err != nil {
			return err
		}
	}
	return os.RemoveAll(w.applied(""))
}

// appliedStep is what settle does with applied/.
type appliedStep int

const (
	appliedKeep    appliedStep = iota // leave the store as it is
	appliedAdopt                      // count pending/ as applied
	appliedDrop                       // its export is committed
	appliedRestore                    // no clone holds it: queue it again
)

// appliedStepFor says what to do with applied/: has it exists, clone the bundle m.Started names exists, vmDir is there.
// A missing vmDir (an unmounted volume) restores nothing a record names: the clone may come back.
func appliedStepFor(m meta, has, clone, vmDir bool) appliedStep {
	switch {
	case !has && clone && m.Started != "" && m.Started != m.Exported:
		return appliedAdopt // a leftover of an emu without applied/: its queue counts as applied
	case !has:
		return appliedKeep
	case m.Started != "" && m.Started == m.Exported:
		return appliedDrop
	case m.Started != "" && (clone || !vmDir):
		return appliedKeep
	}
	return appliedRestore
}

// settle brings slug's queue in line with what became of the started clone. It runs before anything reads or writes
// the queue, under the workspace lock with no live session.
func (d *Driver) settle(slug repo.Slug) error {
	w := d.ws(slug)
	m, err := w.readMeta()
	if err != nil {
		return err
	}
	clone, vmDir, err := d.startedThere(m)
	if err != nil {
		return err
	}
	switch appliedStepFor(m, w.has(w.applied("")), clone, vmDir) {
	case appliedAdopt:
		return w.apply()
	case appliedDrop:
		return os.RemoveAll(w.applied(""))
	case appliedRestore:
		return w.restore()
	}
	return nil
}

// startedThere says whether the clone m records as started and vm_dir exist. A path that cannot be looked at is an
// error, never a missing one: restoring on it could apply a queued reset twice.
func (d *Driver) startedThere(m meta) (clone, vmDirThere bool, err error) {
	vmDir, err := d.vmDir()
	if err != nil || vmDir == "" {
		return false, false, err
	}
	there := func(p string) (bool, error) {
		_, err := os.Stat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	}
	if vmDirThere, err = there(vmDir); err != nil || m.Started == "" {
		return false, vmDirThere, err
	}
	clone, err = there(filepath.Join(d.clones(vmDir).dir, m.Started))
	return clone, vmDirThere, err
}

// setStarted records clone, a bundle's base name, as the one whose workspace is in. It writes nothing when the record
// is already so.
func (w wsDir) setStarted(clone string) error {
	m, err := w.readMeta()
	if err != nil || m.Started == clone {
		return err
	}
	m.Started = clone
	return w.writeMeta(m)
}

func (w wsDir) ensure() error { return os.MkdirAll(w.pending(""), 0o700) }

// seeded reports whether the store holds a clone to start a session from: an exported one, or a seed queued or held by
// the started clone.
func (w wsDir) seeded() bool {
	return w.has(w.path(repoTar)) || w.has(w.pending(seedBundle)) || w.has(w.applied(seedBundle))
}

// seedInfo is how the pending seed is cloned in the guest.
type seedInfo struct {
	Branch string `json:"branch"` // "" for a detached HEAD
	Name   string `json:"name"`
	Email  string `json:"email"`
	Base   string `json:"base,omitempty"` // the policy's base, bundled and written as refs/remotes/origin/<base>
}

func (w wsDir) readSeed() (seedInfo, error) {
	var s seedInfo
	b, err := os.ReadFile(w.pending(seedFile))
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

// pendingSync is one emu sync waiting for the next session: its refspec and, with a policy base, the base's, its tar
// of Git LFS objects ("" for none) and the commit the clone's checked-out branch is reset to after the fetch ("" for
// none: emu task send --base, D-300).
type pendingSync struct{ bundle, refspec, baseRefspec, lfs, reset string }

const syncPrefix, syncSuffix = "sync-", ".bundle"

// syncLFS is the tar of Git LFS objects queued beside the sync bundle bundle.
func syncLFS(bundle string) string { return strings.TrimSuffix(bundle, syncSuffix) + ".lfs.tar" }

// syncReset is the file naming the commit a queued sync resets the checked-out branch to, beside the bundle bundle.
func syncReset(bundle string) string { return strings.TrimSuffix(bundle, syncSuffix) + ".reset" }

// syncName names a queued sync so that name order is queue order.
func syncName(t time.Time) string {
	return fmt.Sprintf("%s%020d%s", syncPrefix, t.UnixNano(), syncSuffix)
}

func (w wsDir) syncs() ([]pendingSync, error) {
	ents, err := os.ReadDir(w.pending(""))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []pendingSync
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, syncPrefix) || !strings.HasSuffix(n, syncSuffix) {
			continue
		}
		spec, err := os.ReadFile(w.pending(strings.TrimSuffix(n, syncSuffix) + ".refspec"))
		if err != nil {
			return nil, err
		}
		lines := strings.Fields(string(spec))
		if len(lines) == 0 || len(lines) > 2 {
			return nil, sys.Errorf("%s: want a refspec and at most a base refspec", n)
		}
		ps := pendingSync{bundle: w.pending(n), refspec: lines[0]}
		if len(lines) == 2 {
			ps.baseRefspec = lines[1]
		}
		if l := syncLFS(ps.bundle); w.has(l) {
			ps.lfs = l
		}
		if r := syncReset(ps.bundle); w.has(r) {
			b, err := os.ReadFile(r)
			if err != nil {
				return nil, err
			}
			if ps.reset = strings.TrimSpace(string(b)); !repo.ObjectID.MatchString(ps.reset) {
				return nil, sys.Errorf("%s: want the commit to reset to", filepath.Base(r))
			}
		}
		out = append(out, ps)
	}
	slices.SortFunc(out, func(a, b pendingSync) int { return strings.Compare(a.bundle, b.bundle) })
	return out, nil
}

// staging is a fresh directory for one export, renamed into place file by file by commitExport.
func (w wsDir) staging() (string, error) {
	if err := w.ensure(); err != nil {
		return "", err
	}
	return os.MkdirTemp(string(w), ".export-")
}

// exportFiles are what one export writes, in the order commitExport moves them into place.
var exportFiles = []string{statusFile, exportBundle, repoTar, homeTar}

// commitExport moves a finished export from staging into the workspace with the clone's refreshRecords, records which
// clone it came from, and drops what the session applied (applied/). Until the record is written the clone counts as
// unexported and is recovered again, so an interruption anywhere loses nothing.
func (w wsDir) commitExport(staging, clone string) error {
	for _, f := range exportFiles {
		if err := os.Rename(filepath.Join(staging, f), w.path(f)); err != nil {
			return err
		}
	}
	for _, f := range refreshRecords {
		if err := os.Rename(w.applied(f), w.path(f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	m, err := w.readMeta()
	if err != nil {
		return err
	}
	m.Exported = clone
	if err := w.writeMeta(m); err != nil {
		return err
	}
	if err := os.RemoveAll(w.applied("")); err != nil {
		return err
	}
	return os.RemoveAll(staging)
}

// probeRun is the stored status file.
type probeRun struct {
	Out string `json:"out"`
	RC  int    `json:"rc"`
}

func (w wsDir) readStatus() (workspace.ProbeRun, bool, error) {
	b, err := os.ReadFile(w.path(statusFile))
	if errors.Is(err, fs.ErrNotExist) {
		return workspace.ProbeRun{}, false, nil
	}
	if err != nil {
		return workspace.ProbeRun{}, false, err
	}
	var p probeRun
	if err := json.Unmarshal(b, &p); err != nil {
		return workspace.ProbeRun{}, false, fmt.Errorf("%s: %w", w.path(statusFile), err)
	}
	return workspace.ProbeRun{Out: p.Out, RC: p.RC}, true, nil
}

// dropClone is --fresh in the store: the clone's files, everything queued or applied and the records of the clones go;
// home.tar and the repo's identity stay.
func (w wsDir) dropClone() error {
	for _, f := range []string{repoTar, exportBundle, statusFile} {
		if err := os.Remove(w.path(f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := os.RemoveAll(w.applied("")); err != nil {
		return err
	}
	if err := os.RemoveAll(w.pending("")); err != nil {
		return err
	}
	return w.begin()
}

// dropHome is clean --home in the store: home.tar, the record of what home_seed placed in it and a staged home_seed
// refresh go; the clone's files and meta stay.
func (w wsDir) dropHome() error {
	for _, f := range []string{homeTar, homeSeedDone} {
		if err := os.Remove(w.path(f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return os.RemoveAll(w.pending(homeSeedDir))
}

// size is the space the workspace's files take.
func (w wsDir) size() (sys.Size, time.Time, error) {
	var n sys.Size
	var newest time.Time
	err := filepath.WalkDir(string(w), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
		if fi.Mode().IsRegular() {
			n += sys.Size(fi.Size())
		}
		return nil
	})
	return n, newest, err
}

// underDirs reports whether a tar entry of home.tar ("./.cargo/registry/x") is, or lies inside, one of the
// HOME-relative dirs.
func underDirs(name string, dirs []string) bool {
	n := strings.TrimPrefix(path.Clean("/"+name), "/")
	return slices.ContainsFunc(dirs, func(d string) bool {
		d = strings.Trim(path.Clean("/"+d), "/")
		return n == d || strings.HasPrefix(n, d+"/")
	})
}

// checkEntry refuses a home.tar entry the guest wrote to outgrow the file: a sparse entry (the tar reader hands back
// its holes as zeros) or one that declares more bytes than the whole tar holds. total is the tar file's size.
func checkEntry(h *tar.Header, total int64) error {
	if h.Typeflag == tar.TypeGNUSparse {
		return fmt.Errorf("sparse entry %q refused", h.Name)
	}
	for k := range h.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") {
			return fmt.Errorf("sparse entry %q refused", h.Name)
		}
	}
	if h.Size > total {
		return fmt.Errorf("entry %q declares %d bytes, more than the %d-byte tar", h.Name, h.Size, total)
	}
	return nil
}

// cacheSize is what the entries of the tar at p under dirs hold: what stripTar would free. A missing tar holds none.
func cacheSize(p string, dirs []string) (sys.Size, error) {
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return 0, err
	}
	var n sys.Size
	r := tar.NewReader(f)
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return n, nil
		}
		if err != nil {
			return 0, fmt.Errorf("%s: %w", p, err)
		}
		if err := checkEntry(h, fi.Size()); err != nil {
			return 0, fmt.Errorf("%s: %w", p, err)
		}
		if underDirs(h.Name, dirs) {
			n += sys.Size(h.Size)
		}
	}
}

// stripTar rewrites the tar at p without the entries under dirs. Entries are copied as they are, never extracted.
func stripTar(p string, dirs []string) error {
	in, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(out.Name()) }() // a no-op once renamed
	fi, err := in.Stat()
	if err != nil {
		_ = out.Close()
		return err
	}
	total := fi.Size()
	if err := copyTarWithout(p, tar.NewReader(in), tar.NewWriter(out), out, total, dirs); err != nil {
		return err
	}
	return os.Rename(out.Name(), p)
}

// copyTarWithout copies the entries of r to tw, which writes to out, except those under dirs, and closes tw and out.
// An entry checkEntry refuses, or a rewrite that outgrows the input of total bytes, stops it with out closed.
func copyTarWithout(p string, r *tar.Reader, tw *tar.Writer, out *os.File, total int64, dirs []string) error {
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			_ = out.Close()
			return fmt.Errorf("%s: %w", p, err)
		}
		if err := checkEntry(h, total); err != nil {
			_ = out.Close()
			return fmt.Errorf("%s: %w", p, err)
		}
		if underDirs(h.Name, dirs) {
			continue
		}
		if err := tw.WriteHeader(h); err != nil {
			_ = out.Close()
			return err
		}
		if _, err := io.Copy(tw, r); err != nil {
			_ = out.Close()
			return err
		}
		if off, err := out.Seek(0, io.SeekCurrent); err != nil || off > total {
			_ = out.Close()
			return fmt.Errorf("%s: rewrite outgrew the %d-byte input", p, total)
		}
	}
	return errors.Join(tw.Close(), out.Chmod(0o600), out.Close())
}
