package importer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// historyBatch is how many commits one run of the scanner gets: their names fit in one argument, each run has a time
// limit of its own, and what a finished run found is kept when a later one fails.
const historyBatch = 1000

// historyVersion is part of the cache's key. It changes when the code below reads a commit differently.
const historyVersion = "1"

// HistoryScan is the result of ScanHistory. Skipped: gitleaks is not installed. Failure: a part of the history could
// not be scanned; the caller treats that like a finding.
type HistoryScan struct {
	Skipped    bool
	Failure    string
	Findings   []SecretFinding
	Submodules map[string]string // the submodule's path, by the commit of a finding in one
}

// ScanHistory scans every commit of h for secrets, with the rules and flags of an import's scan. A commit scanned
// before, by the same gitleaks with the same rules, is answered from the cache of the repo slug in $EMU_STATE.
//
// Of a commit h is cut at the seed holds the whole tree, so all of it is scanned. A finding there is reported at the
// commit that wrote the line, where the host's history says which: the cut moves with every new commit, and an
// acknowledged finding would come back each time.
func ScanHistory(ctx context.Context, c *config.Config, slug repopkg.Slug, h repopkg.SeedHistory) HistoryScan {
	return scanHistory(ctx, secretScanner, c, slug, h)
}

func scanHistory(ctx context.Context, r scanRunner, c *config.Config, slug repopkg.Slug, h repopkg.SeedHistory) HistoryScan {
	if !r.installed() {
		return HistoryScan{Skipped: true}
	}
	cache := loadScannedHistory(c, slug, r)
	s := historyScanner{ctx: ctx, r: r, h: h, batch: historyBatch, done: cache.Commits, submodule: map[string]string{}}
	var todo []string
	seen := map[string]bool{}
	for _, p := range h.Parts {
		for _, commit := range p.Commits {
			if seen[commit] {
				continue
			}
			seen[commit] = true
			if p.Submodule != "" {
				s.submodule[commit] = p.Submodule
			}
			if _, ok := s.done[s.key(commit)]; !ok {
				todo = append(todo, commit)
			}
		}
	}
	if len(todo) > historyBatch {
		sys.Info("scanning %d commits for secrets", len(todo))
	}
	failure := s.scan(todo)
	res := HistoryScan{Failure: failure}
	if failure == "" {
		res.Findings, res.Submodules = s.findings()
	}
	// The next seed makes another commit of the uncommitted changes.
	delete(s.done, s.key(h.WorkCommit))
	cache.save(slices.ContainsFunc(todo, func(c string) bool { return c != h.WorkCommit }), time.Now())
	return res
}

// historyScanner scans the commits of h that done lacks. done holds the findings of each commit by key.
type historyScanner struct {
	ctx       context.Context
	r         scanRunner
	h         repopkg.SeedHistory
	batch     int // the most commits one run gets
	done      map[string][]SecretFinding
	submodule map[string]string // the path of the submodule a commit is of
}

// key names commit in the cache. A cut commit is another entry than the same commit with its parents: the one is
// scanned as a whole tree, the other as a change.
func (s historyScanner) key(commit string) string {
	if s.h.Cut[commit] {
		return "cut:" + commit
	}
	return commit
}

// findings is what done holds for the commits of h, each once.
func (s historyScanner) findings() (found []SecretFinding, submodules map[string]string) {
	submodules = map[string]string{}
	seen := map[SecretFinding]bool{}
	for _, p := range s.h.Parts {
		for _, commit := range p.Commits {
			for _, f := range s.done[s.key(commit)] {
				if f.Commit == s.h.WorkCommit {
					f.NoAck = true
				}
				if seen[f] {
					continue
				}
				seen[f] = true
				found = append(found, f)
				if sub := s.submodule[commit]; sub != "" {
					submodules[f.Commit] = sub
				}
			}
		}
	}
	return found, submodules
}

// scan adds the findings of todo to done, and returns why it could not finish. Only a commit whose run finished is
// added.
func (s historyScanner) scan(todo []string) (failure string) {
	for batch := range slices.Chunk(todo, s.batch) {
		if s.ctx.Err() != nil {
			return "interrupted"
		}
		if failure := unreadableName(s.ctx, s.h.GitDir, batch); failure != "" {
			return failure
		}
		if failure := s.scanBatch(batch); failure != "" {
			return failure
		}
	}
	return ""
}

func (s historyScanner) scanBatch(commits []string) (failure string) {
	out, failure := gitleaksReport(s.r, s.h.GitDir, "--no-walk "+strings.Join(commits, " "), "GIT_NO_REPLACE_OBJECTS=1")
	if failure != "" {
		return failure
	}
	leaks, err := parseLeaks(out)
	if err != nil {
		return err.Error()
	}
	by := make(map[string][]leak, len(commits))
	for _, c := range commits {
		by[c] = nil
	}
	for _, l := range leaks {
		if _, ok := by[l.Commit]; !ok {
			return "gitleaks named a commit it was not given"
		}
		by[l.Commit] = append(by[l.Commit], l)
	}
	for c, ls := range by {
		var found []SecretFinding
		if s.h.Cut[c] && s.submodule[c] == "" {
			found = writtenAt(s.ctx, s.h.Host, c, ls)
		} else {
			for _, l := range ls {
				found = append(found, l.finding())
			}
		}
		s.done[s.key(c)] = found
	}
	return ""
}

// unreadableName is why the scanner cannot read all of commits: one changes a file whose name ends in a backslash
// (endsInBackslash). A deleted one counts too. The seed holds the commit or the tree that had it, so the scan fails
// there anyway, and gitleaks could give a finding the name of another commit.
func unreadableName(ctx context.Context, gitDir string, commits []string) (failure string) {
	args := []string{"-c", "log.follow=false", "--no-replace-objects", "log", "--no-walk", "--no-ext-diff", "--no-textconv", "--no-show-signature",
		logRawFormat, "--raw", "-z", "--no-renames", "--diff-merges=first-parent", "--root"}
	out, err := repopkg.Git(ctx, gitDir, append(append(args, commits...), "--", `*\\`)...)
	if err != nil {
		return "cannot read the commits of " + gitDir
	}
	log, err := parseLogRaw(out)
	if err != nil {
		return err.Error()
	}
	if len(log) == 0 {
		return ""
	}
	return "gitleaks cannot read a file whose name ends in a backslash: " + log[0].path + " in commit " + short(log[0].commit)
}

// lineOrigin is where a line was written: the commit, and the file and line there.
type lineOrigin struct {
	commit, file string
	line         int
}

// writtenAt is the findings ls of the whole tree of commit, each at the commit that wrote its lines. One whose lines
// come from several commits, or that git cannot place, stays at commit: an entry of acknowledged_secrets then still
// names a content the owner can read there.
func writtenAt(ctx context.Context, host, commit string, ls []leak) []SecretFinding {
	byFile := map[string][]leak{}
	for _, l := range ls {
		byFile[l.File] = append(byFile[l.File], l)
	}
	origins := map[string]map[int]lineOrigin{}
	for file, in := range byFile {
		origins[file] = blame(ctx, host, commit, file, in)
	}
	var found []SecretFinding
	for _, l := range ls {
		f := l.finding()
		if o, ok := oneOrigin(origins[l.File], l.StartLine, l.EndLine); ok {
			f.Commit, f.File, f.Line = o.commit, o.file, o.line
		}
		found = append(found, f)
	}
	return found
}

// oneOrigin is the origin of the lines from start to end when they were written as one piece.
func oneOrigin(lines map[int]lineOrigin, start, end int) (lineOrigin, bool) {
	first, ok := lines[start]
	if !ok || end < start {
		return lineOrigin{}, false
	}
	for n := start + 1; n <= end; n++ {
		if lines[n] != (lineOrigin{first.commit, first.file, first.line + n - start}) {
			return lineOrigin{}, false
		}
	}
	return first, true
}

// blame is the origin of the lines of ls in file at commit, by line; nothing when git cannot tell.
func blame(ctx context.Context, host, commit, file string, ls []leak) map[int]lineOrigin {
	args := []string{"-c", "blame.ignoreRevsFile=", "-c", "core.quotePath=false", "--no-replace-objects", "blame", "--line-porcelain", "--no-textconv"}
	for _, l := range ls {
		if l.StartLine < 1 || l.EndLine < l.StartLine {
			return nil
		}
		args = append(args, "-L", strconv.Itoa(l.StartLine)+","+strconv.Itoa(l.EndLine))
	}
	out, err := repopkg.Git(ctx, host, append(args, commit, "--", file)...)
	if err != nil {
		return nil
	}
	return parseBlame(out)
}

var blameHeader = regexp.MustCompile(`^([0-9a-f]{40,64}) ([0-9]+) ([0-9]+)( [0-9]+)?$`)

// parseBlame reads `git blame --line-porcelain`: per line a header with the commit and the line's number there and
// here, fields, one of them the file's name there, and the line after a tab. A name git quotes is left out.
func parseBlame(out string) map[int]lineOrigin {
	lines := map[int]lineOrigin{}
	var o lineOrigin
	here := 0
	for l := range strings.Lines(out) {
		l = strings.TrimSuffix(l, "\n")
		if strings.HasPrefix(l, "\t") {
			if here > 0 && o.file != "" {
				lines[here] = o
			}
			o, here = lineOrigin{}, 0
			continue
		}
		if here == 0 {
			if m := blameHeader.FindStringSubmatch(l); m != nil {
				o.commit = m[1]
				o.line, _ = strconv.Atoi(m[2])
				here, _ = strconv.Atoi(m[3])
			}
			continue
		}
		if name, ok := strings.CutPrefix(l, "filename "); ok && !strings.HasPrefix(name, `"`) {
			o.file = name
		}
	}
	return lines
}

// scannedHistory is the cache of ScanHistory for one repo: the findings of each commit scanned, by key, none for a
// clean one. A commit's name fixes its content, so an entry never goes stale, and one of a commit that a rewrite
// removed is only never asked for. It is derived data: a file that cannot be read is an empty cache. Of two writers at
// once the last one wins, and the next start scans again what the other had added.
type scannedHistory struct {
	path    string                     // "" keeps none
	Rules   string                     `json:"rules"` // a digest of the scanner and how it is run; the entries of another are dropped
	Commits map[string][]SecretFinding `json:"commits"`
}

// loadScannedHistory reads the cache of the repo slug by the scanner r. A scanner whose version cannot be named keeps
// none.
func loadScannedHistory(c *config.Config, slug repopkg.Slug, r scanRunner) *scannedHistory {
	s := &scannedHistory{Commits: map[string][]SecretFinding{}}
	id := r.identity()
	if id == "" || c.StateDir == "" {
		return s
	}
	d := newDigest()
	d.add("history", historyVersion, id, gitleaksConfig)
	d.addList("args", gitleaksArgs("", ""))
	s.path, s.Rules = filepath.Join(c.StateDir, "history-scan", slug.String()+".json"), d.sum()
	if kept := s.read(); kept != nil {
		s.Commits = kept
	}
	return s
}

// read is the file's entries, nil for none of the same rules.
func (s *scannedHistory) read() map[string][]SecretFinding {
	var old scannedHistory
	if b, err := os.ReadFile(s.path); err != nil || json.Unmarshal(b, &old) != nil || old.Rules != s.Rules {
		return nil
	}
	return old.Commits
}

// save writes the cache when it changed, with what another start added meanwhile. A file unused for maxAnalysisAge, of
// any repo, is deleted.
func (s *scannedHistory) save(changed bool, now time.Time) {
	if s.path == "" {
		return
	}
	if !changed {
		if st, err := os.Stat(s.path); err == nil && now.Sub(st.ModTime()) > refreshAfter {
			_ = os.Chtimes(s.path, now, now)
		}
		return
	}
	for k, f := range s.read() {
		if _, ok := s.Commits[k]; !ok {
			s.Commits[k] = f
		}
	}
	dir := filepath.Dir(s.path)
	b, err := json.Marshal(s)
	if err == nil {
		if err = os.MkdirAll(dir, 0o700); err == nil {
			err = config.WriteAtomic(s.path, b, 0o600)
		}
	}
	if err != nil {
		sys.Warn("cannot keep the secret scan of the history: %v", err)
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if st, err := e.Info(); err == nil && now.Sub(st.ModTime()) > maxAnalysisAge {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
