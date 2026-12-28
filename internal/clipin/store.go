package clipin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// stateFormat is the store's format; a file of another format is refused, never guessed at.
const stateFormat = 1

// ResetCommand removes every override; ResetCommand + " TOOL" one tool's.
const ResetCommand = "emu pins reset"

// Override is one tool's matched version and the version the embedded image/clis pinned when it was written: the
// override is dropped once an emu pins the tool at or past it, and only when that pin is another than Pin, so a
// deliberate downgrade survives until emu's own pin moves.
type Override struct {
	Version string `json:"version"`
	Pin     string `json:"pin"`
}

// Overlay is the image/clis an override builds from: the package.json with the matched versions, the lock the build
// environment generated for it (stored, never generated again, so its digest is stable), and the digest of the
// embedded files it was made from (Files.Digest).
type Overlay struct {
	Package  string `json:"package_json"`
	Lock     string `json:"package_lock"`
	Embedded string `json:"embedded"`
}

// Files is the overlay's package.json and lock.
func (o Overlay) Files() Files { return Files{Package: []byte(o.Package), Lock: []byte(o.Lock)} }

// State is the store: the overrides, the host versions the owner said to stop asking about, by tool, the overlay, and
// whether a reset of another override removed it. Overrides without an overlay, or with one made from other embedded
// files, are suspended: recorded, not built.
type State struct {
	Format    int                    `json:"format"`
	Overrides map[tool.Tool]Override `json:"overrides,omitempty"`
	Quiet     map[tool.Tool][]string `json:"quiet,omitempty"`
	Overlay   *Overlay               `json:"overlay,omitempty"`
	Reset     bool                   `json:"reset,omitempty"`
}

// Store is the override file in the host's shared state, EMU_HOST_STATE/clipin/state.json, shared by the instances
// (the macOS goldens and the image cache are), with a lock file beside it that every write holds.
type Store struct{ dir string }

// Open is the store under hostState (Config.HostStateDir).
func Open(hostState string) Store { return Store{dir: filepath.Join(hostState, "clipin")} }

// Path is the store's file.
func (s Store) Path() string { return filepath.Join(s.dir, "state.json") }

// Read is the store's state, the zero State when there is none. A file that fails check is an error naming the reset.
func (s Store) Read() (State, error) {
	b, err := os.ReadFile(s.Path())
	if errors.Is(err, fs.ErrNotExist) {
		return State{Format: stateFormat}, nil
	}
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return State{}, s.bad(err)
	}
	if err := st.check(); err != nil {
		return State{}, s.bad(err)
	}
	return st, nil
}

func (s Store) bad(err error) error {
	return badStore{path: s.Path(), why: err}
}

// badStore is Read's error for a file that does not parse or fails check: what DiscardUnreadable removes.
type badStore struct {
	path string
	why  error
}

func (e badStore) Error() string {
	return fmt.Sprintf("%s: %v\n  this removes the overrides:\n%s", e.path, e.why, sys.TryLine(ResetCommand))
}

// DiscardUnreadable removes the store's file, under its lock, when it does not parse or fails check, and returns why
// it could not be read; nil when it reads (or is absent) and nothing was removed. An error reading it at all (its
// permissions) removes nothing. It is how `emu pins reset` with no tool named gets past a corrupt or hand-edited file
// that would otherwise refuse every build and session.
func (s Store) DiscardUnreadable() (why, err error) {
	release, err := s.Lock()
	if err != nil {
		return nil, err
	}
	defer release()
	_, rerr := s.Read()
	var bad badStore
	if !errors.As(rerr, &bad) {
		return nil, rerr
	}
	if err := os.Remove(s.Path()); err != nil {
		return nil, err
	}
	return bad.why, nil
}

// Update reads the state under the store's lock, applies f and writes the result atomically, mode 0600. f's error
// writes nothing.
func (s Store) Update(f func(*State) error) error {
	release, err := s.Lock()
	if err != nil {
		return err
	}
	defer release()
	st, err := s.Read()
	if err != nil {
		return err
	}
	if err := f(&st); err != nil {
		return err
	}
	return s.write(st)
}

// Lock takes the store's lock, waiting for it: Update holds it, and so does a match from its build's check to its
// retag, so two runs never interleave a write and a tag.
func (s Store) Lock() (release func(), err error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, "state.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// write writes st, which the caller holds the lock for; an empty state removes the file.
func (s Store) write(st State) error {
	st.Format = stateFormat
	if err := st.check(); err != nil {
		return err
	}
	if len(st.Overrides) == 0 && len(st.Quiet) == 0 && st.Overlay == nil {
		if err := os.Remove(s.Path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	return config.WriteAtomic(s.Path(), append(b, '\n'), 0o600)
}

// check refuses a state that names a tool emu does not pin or a version that is not exact, or whose overlay does not
// pin the overridden versions.
func (st State) check() error {
	if st.Format != stateFormat {
		return fmt.Errorf("format %d, this emu reads %d", st.Format, stateFormat)
	}
	for t, o := range st.Overrides {
		if _, ok := packages[t]; !ok {
			return fmt.Errorf("an override for %q, a tool whose CLI emu does not pin", t)
		}
		if !ValidVersion(o.Version) || !ValidVersion(o.Pin) {
			return fmt.Errorf("the %s override %q (pinned %q) is not an exact version", t, o.Version, o.Pin)
		}
	}
	for t, vs := range st.Quiet {
		if _, ok := packages[t]; !ok {
			return fmt.Errorf("a quiet entry for %q, a tool whose CLI emu does not pin", t)
		}
		for _, v := range vs {
			if !ValidVersion(v) {
				return fmt.Errorf("the %s quiet entry %q is not an exact version", t, v)
			}
		}
	}
	if st.Overlay == nil {
		return nil
	}
	m, err := checkFiles(st.Overlay.Files())
	if err != nil {
		return fmt.Errorf("overlay: %w", err)
	}
	if len(st.Overrides) == 0 {
		return errors.New("an overlay with no override")
	}
	for t, o := range st.Overrides {
		if got := m.Version(t); got != o.Version {
			return fmt.Errorf("the overlay pins %s %s, the override %s", t, got, o.Version)
		}
	}
	return nil
}

// checkFiles checks an overlay's files: a valid package.json (ParseManifest) and a lockfileVersion 3 lock whose root
// pins the same.
func checkFiles(f Files) (Manifest, error) {
	m, err := ParseManifest(f.Package)
	if err != nil {
		return m, err
	}
	l, err := parseLock(f.Lock)
	if err != nil {
		return m, err
	}
	root := l.Packages[""]
	if !maps.Equal(root.Dependencies, m.Dependencies) || !maps.Equal(root.OptionalDependencies, m.OptionalDependencies) {
		return m, errors.New("package-lock.json's root does not pin what package.json does")
	}
	return m, nil
}

// Quieted reports whether the owner said to stop asking about the host's t at version v.
func (st State) Quieted(t tool.Tool, v string) bool { return slices.Contains(st.Quiet[t], v) }

// Active is the image/clis the build and the checks use: the embedded files, or a current overlay's. Overrides are
// the tools it overrides and at which version (none for the embedded files); Embedded is the embedded files.
type Active struct {
	Files
	Embedded  Files
	Overrides map[tool.Tool]string
	// From is, for a match's Pending, the active files the match started from: Commit refuses when the store no longer
	// makes them (another match or a reset landed meanwhile).
	From Files
}

// Overridden reports whether a is an overlay's.
func (a Active) Overridden() bool { return len(a.Overrides) > 0 }

// Manifest is a's package.json, parsed (Resolve checked it).
func (a Active) Manifest() Manifest {
	m, _ := ParseManifest(a.Package)
	return m
}

// Summary names a's overrides, "claude 2.1.352, omp 19.8.6"; "" for none.
func (a Active) Summary() string { return summary(a.Overrides) }

func summary(versions map[tool.Tool]string) string {
	s := ""
	for _, t := range slices.Sorted(maps.Keys(versions)) {
		if s != "" {
			s += ", "
		}
		s += string(t) + " " + versions[t]
	}
	return s
}

// Resolve is what st makes of the embedded files emb: its overlay when st has one made from emb, else emb. notes say
// what st holds that does not apply: an override emu's own pin has caught up with (dropped by Prune), and an overlay
// made from other embedded files (suspended by Prune; the next emu run of that tool offers the match again).
func Resolve(st State, emb Files) (a Active, notes []string) {
	a = Active{Files: emb, Embedded: emb}
	pins, err := ParseManifest(emb.Package)
	if err != nil {
		return a, []string{"the embedded image/clis/package.json: " + err.Error()}
	}
	dropped := droppable(st, pins)
	for _, t := range slices.Sorted(maps.Keys(dropped)) {
		notes = append(notes, droppedNote(t, pins.Version(t), dropped[t]))
	}
	if st.Overlay == nil || st.Overlay.Embedded != emb.Digest() {
		if len(st.Overrides) > len(dropped) {
			why := pinsChanged
			if st.Overlay == nil && st.Reset {
				why = wasReset
			}
			notes = append(notes, suspendedNote(suspended(st, dropped), why))
		}
		return a, notes
	}
	a.Files = st.Overlay.Files()
	a.Overrides = map[tool.Tool]string{}
	for t, o := range st.Overrides {
		a.Overrides[t] = o.Version
	}
	return a, notes
}

func droppedNote(t tool.Tool, pin, matched string) string {
	return fmt.Sprintf("emu now pins %s %s, so your %s override no longer applies", t, pin, matched)
}

// Why an override is suspended, for suspendedNote.
const (
	pinsChanged = "emu's pins changed"
	wasReset    = "emu pins reset removed an override it was built with"
)

func suspendedNote(versions map[tool.Tool]string, why string) string {
	return "the CLI override (" + summary(versions) + ") is suspended: " + why + "\n" +
		"  the next emu run of the tool offers the match again\n  this removes the override:\n" + sys.TryLine(ResetCommand)
}

// droppable are st's overrides emu's own pins (pins) have caught up with: pinned at a version other than the override
// recorded, at or past the override.
func droppable(st State, pins Manifest) map[tool.Tool]string {
	out := map[tool.Tool]string{}
	for t, o := range st.Overrides {
		if pin := pins.Version(t); pin != o.Pin && Compare(pin, o.Version) >= 0 {
			out[t] = o.Version
		}
	}
	return out
}

func suspended(st State, dropped map[tool.Tool]string) map[tool.Tool]string {
	out := map[tool.Tool]string{}
	for t, o := range st.Overrides {
		if _, ok := dropped[t]; !ok {
			out[t] = o.Version
		}
	}
	return out
}

// Load is the active image/clis for the host state directory hostState (Resolve of its store and the binary's
// embedded files), with Resolve's notes.
func Load(hostState string) (Active, []string, error) {
	emb, err := Embedded()
	if err != nil {
		return Active{}, nil, err
	}
	st, err := Open(hostState).Read()
	if err != nil {
		return Active{Files: emb, Embedded: emb}, nil, err
	}
	a, notes := Resolve(st, emb)
	return a, notes, nil
}

// Prune writes what Resolve's notes say: the overrides emu's pins caught up with are removed, and an overlay made from
// other embedded files is removed (its overrides stay, suspended, until matched again or reset). It returns the notes
// of what it changed, so each is said once.
func (s Store) Prune(emb Files) ([]string, error) {
	pins, err := ParseManifest(emb.Package)
	if err != nil {
		return nil, err
	}
	// Read first, so the every-run case (nothing to prune) takes no lock and writes nothing.
	if st, err := s.Read(); err != nil || len(droppable(st, pins)) == 0 && (st.Overlay == nil || st.Overlay.Embedded == emb.Digest()) {
		return nil, err
	}
	var notes []string
	err = s.Update(func(st *State) error {
		notes = nil
		dropped := droppable(*st, pins)
		for _, t := range slices.Sorted(maps.Keys(dropped)) {
			notes = append(notes, droppedNote(t, pins.Version(t), dropped[t]))
			delete(st.Overrides, t)
		}
		if st.Overlay != nil && st.Overlay.Embedded != emb.Digest() && len(st.Overrides) > 0 {
			notes = append(notes, suspendedNote(suspended(*st, nil), pinsChanged))
		}
		if st.Overlay != nil && (st.Overlay.Embedded != emb.Digest() || len(st.Overrides) == 0) {
			st.Overlay = nil
		}
		return nil
	})
	return notes, err
}

// Pending is the image/clis a match builds from before anything is written: f (the package.json with the matched
// versions and the lock the build environment generated for it) over the embedded files emb, overriding each tool
// whose version f pins other than emb does; from is the active files the match started from. It refuses f unless
// checkFiles passes.
func Pending(emb, from, f Files) (Active, error) {
	m, err := checkFiles(f)
	if err != nil {
		return Active{}, err
	}
	pins, err := ParseManifest(emb.Package)
	if err != nil {
		return Active{}, err
	}
	a := Active{Files: f, Embedded: emb, Overrides: map[tool.Tool]string{}, From: from}
	for t := range packages {
		if v := m.Version(t); v != pins.Version(t) {
			a.Overrides[t] = v
		}
	}
	return a, nil
}

// Commit writes a, a match's Pending once its artifact is built and checked: its overrides, each with the version
// the embedded files pin, and its files as the overlay. A suspended override a does not carry is dropped: the overlay
// pins the embedded version for it. The caller holds Lock across the build's check and its retag; Commit takes no
// lock of its own, so call it with that lock held. When the store no longer makes a.From the active files (another
// emu run's match, or emu pins reset, landed while this one built: the store is host-wide, a match's lock is not),
// it writes nothing and returns a MatchError, so neither is silently undone.
func (s Store) Commit(a Active) error {
	st, err := s.Read()
	if err != nil {
		return err
	}
	if now, _ := Resolve(st, a.Embedded); now.Digest() != a.From.Digest() {
		return MatchError{Why: "the agent CLI pins changed during this match, so it wrote nothing\n  the next emu run matches on top of them"}
	}
	pins, err := ParseManifest(a.Embedded.Package)
	if err != nil {
		return err
	}
	st.Overrides = map[tool.Tool]Override{}
	for t, v := range a.Overrides {
		st.Overrides[t] = Override{Version: v, Pin: pins.Version(t)}
	}
	st.Overlay = nil
	st.Reset = false
	if a.Overridden() {
		st.Overlay = &Overlay{Package: string(a.Package), Lock: string(a.Lock), Embedded: a.Embedded.Digest()}
	}
	return s.write(st)
}

// Quiet records that the owner said to stop asking about the host's t at version v.
func (s Store) Quiet(t tool.Tool, v string) error {
	return s.Update(func(st *State) error {
		if !st.Quieted(t, v) {
			if st.Quiet == nil {
				st.Quiet = map[tool.Tool][]string{}
			}
			st.Quiet[t] = append(st.Quiet[t], v)
		}
		return nil
	})
}

// Reset removes the overrides of tools (every tool when none is named) and, with them, the overlay, and their "stop
// asking" answers, so emu run asks again; it returns the overrides it removed. Remaining overrides stay suspended:
// their overlay pinned the removed ones too.
func (s Store) Reset(tools []tool.Tool) (map[tool.Tool]Override, error) {
	removed := map[tool.Tool]Override{}
	err := s.Update(func(st *State) error {
		for t, o := range st.Overrides {
			if len(tools) == 0 || slices.Contains(tools, t) {
				removed[t] = o
				delete(st.Overrides, t)
			}
		}
		for t := range st.Quiet {
			if len(tools) == 0 || slices.Contains(tools, t) {
				delete(st.Quiet, t)
			}
		}
		if len(removed) > 0 {
			st.Reset = len(st.Overrides) > 0 && (st.Reset || st.Overlay != nil)
			st.Overlay = nil
		}
		return nil
	})
	return removed, err
}
