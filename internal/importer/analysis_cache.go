package importer

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// The review analysis of a branch (readBranchFrom, D-171) costs about ten git processes and a gitleaks run over everything
// the branch adds, and `emu review` and every import repeat it for each branch, moved or not. analysisCache keeps the
// result in a file under $EMU_STATE, keyed by everything the result depends on, so a branch whose key is unchanged is
// not analysed again. The analysis feeds the import gate, so a hit must never be stale: the key is the digest of
//
//   - the branch: its tip, and the merge base it is assessed from (or the empty tree when it has no common history);
//   - the policy that shapes the verdict: Acceptance's Paths, Block and Context (All, Override, MaxNewBytes, Record and
//     Doc decide what is done with a verdict, not what it is);
//   - emu: analysisVersion, the rule list (patterns, risks and reasons) with executablePaths, the ceilings maxRawLen,
//     maxRawEntries, maxLargeFiles, largeBlobBytes and hiddenScanMaxBytes, and the emu binary (path, size, modification time), which carries the code
//     the version cannot see, such as the set of hidden characters;
//   - the scanner: its own rule set (gitleaksConfig) and the gitleaks binary (path, size, modification time and
//     `gitleaks version`);
//   - git: the git binary (path, size, modification time), the whole `git config --list` of the repo in every scope
//     (diff.*, core.quotePath, filters, attributes files and the rest change what git prints), and the environment
//     variables that change git's output (analysisEnv).
//
// A result is kept only when every part of it was read: a failed or skipped secret scan, or a failed count or stat, is
// never stored, and a run that cannot name a part of the key (gitleaks missing, a binary that cannot be stat'ed) uses
// no cache at all. What the key does not cover, and why that is safe: the host's own work-tree attributes, which can
// change only the binary/text classification in the diff stat text (it never feeds the verdict, secrets or any list);
// refs/replace, grafts and shallow files, which only the owner writes (a session's bundle writes refs/agent/* only).
//
// The file is derived data: a missing, unreadable, oversize or other-version file is an empty cache, and one that
// cannot be written costs only time and a warning. It is bounded: an entry over maxAnalysisEntry is not kept, the file
// holds at most maxAnalysisFile bytes of entries (this run's first, then the most recently used), and an entry unused
// for maxAnalysisAge is dropped. Two emu processes that write it at once leave one's entries or the other's, never a
// torn file (config.WriteAtomic).
const analysisVersion = 5

const (
	maxAnalysisEntry = 1 << 20  // bytes of one encoded entry
	maxAnalysisFile  = 16 << 20 // bytes of entries in the file
	maxAnalysisAge   = 30 * 24 * time.Hour
	refreshAfter     = 24 * time.Hour // a hit this old is written back, so the file's recency follows use
)

// analysisEnv are the environment variables, besides the git config, that change what git prints for the commands of
// the analysis. The ones git is given for an import's quarantine (GIT_OBJECT_DIRECTORY) change per run and not the
// result, so they are not here.
var analysisEnv = []string{"GIT_DIFF_OPTS", "GIT_ATTR_SOURCE", "GIT_ATTR_NOSYSTEM", "GIT_NO_REPLACE_OBJECTS", "GIT_REPLACE_REF_BASE",
	"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM", "LANG", "LANGUAGE", "LC_ALL", "LC_CTYPE", "LC_MESSAGES"}

// digest hashes length-prefixed parts, so no two lists of parts share a digest.
type digest struct{ h hash.Hash }

func newDigest() digest { return digest{sha256.New()} }

func (d digest) add(parts ...string) {
	var n [8]byte
	for _, p := range parts {
		binary.BigEndian.PutUint64(n[:], uint64(len(p)))
		d.h.Write(n[:])
		d.h.Write([]byte(p))
	}
}

func (d digest) addList(name string, l []string) {
	d.add(name, strconv.Itoa(len(l)))
	d.add(l...)
}

func (d digest) sum() string { return hex.EncodeToString(d.h.Sum(nil)) }

// rulesDigest identifies the risk rules: their order, patterns, risks and reasons, and executablePaths.
func rulesDigest() string {
	d := newDigest()
	for _, r := range rules {
		d.add("rule", strconv.Itoa(int(r.risk)), r.why, r.pattern)
	}
	for _, p := range executablePaths {
		d.add("executable", strings.Join(p, "/"))
	}
	return d.sum()
}

// policyDigest identifies the part of a's policy that shapes a verdict.
func policyDigest(a Acceptance) string {
	d := newDigest()
	d.addList("paths", a.Paths)
	d.addList("block", a.Block)
	d.addList("context", a.Context)
	return d.sum()
}

// fileStamp identifies the file at path by its path, size and modification time; "" when it cannot be stat'ed.
func fileStamp(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
}

// binaryStamp is fileStamp of the program name resolves to.
func binaryStamp(name string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return fileStamp(path)
}

// storedAnalysis is one entry of the file: when it was last used, and the encoded analysisRecord.
type storedAnalysis struct {
	Used int64 // Unix seconds
	Data []byte
}

// analysisFile is the file's content; a file of another Version is dropped whole.
type analysisFile struct {
	Version int
	Entries map[string]storedAnalysis
}

// analysisCache is the cache of one repo's analyses; nil keeps none and every method then does nothing.
type analysisCache struct {
	path    string
	entries map[string]storedAnalysis // the file's, then this run's
	used    map[string]bool           // the keys this run hit or stored
	dirty   bool                      // the file differs from entries
	now     func() time.Time

	hostRepo, hostKey string // memo of hostDigest for hostRepo; "" when it cannot be made
	hostDone          bool
}

// loadAnalyses reads the cache at path; "" keeps none (nil).
func loadAnalyses(path string) *analysisCache {
	if path == "" {
		return nil
	}
	c := &analysisCache{path: path, entries: map[string]storedAnalysis{}, used: map[string]bool{}, now: time.Now}
	st, err := os.Stat(path)
	if err != nil || st.Size() > maxAnalysisFile+maxAnalysisFile/16 {
		return c
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	var f analysisFile
	if gob.NewDecoder(bytes.NewReader(b)).Decode(&f) == nil && f.Version == analysisVersion && f.Entries != nil {
		c.entries = f.Entries
	}
	return c
}

// hostDigest is the part of the key that is the same for every branch of one run: everything but the branch and the
// policy. ok is false when a part cannot be named.
func (c *analysisCache) hostDigest(repo string, s scanRunner) (string, bool) {
	if c.hostDone && c.hostRepo == repo {
		return c.hostKey, c.hostKey != ""
	}
	c.hostRepo, c.hostKey, c.hostDone = repo, "", true
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	scanner, git, emu := s.identity(), binaryStamp("git"), fileStamp(exe)
	cfg, err := reviewOutput(repo, "config", "--list", "-z")
	if scanner == "" || git == "" || emu == "" || err != nil {
		return "", false
	}
	d := newDigest()
	d.add("analysis", strconv.Itoa(analysisVersion), rulesDigest(), emu)
	d.add("caps", strconv.Itoa(maxRawLen), strconv.Itoa(maxRawEntries), strconv.Itoa(maxLargeFiles), strconv.FormatInt(largeBlobBytes, 10), strconv.FormatInt(hiddenScanMaxBytes, 10))
	d.add("scanner", scanner, gitleaksConfig)
	d.add("git", git, string(cfg))
	for _, name := range analysisEnv {
		v, set := os.LookupEnv(name)
		d.add(name, strconv.FormatBool(set), v)
	}
	c.hostKey = d.sum()
	return c.hostKey, true
}

// branchKey is the key of the analysis of the branch at sha, assessed from base (its merge bases joined by spaces, the
// range's first; the empty tree when commit is false), under a's policy; "" when the run keeps no cache.
func (c *analysisCache) branchKey(repo string, a Acceptance, sha, base string, commit bool) string {
	if c == nil {
		return ""
	}
	host, ok := c.hostDigest(repo, a.secrets())
	if !ok {
		return ""
	}
	d := newDigest()
	d.add("branch", host, policyDigest(a), sha, base, strconv.FormatBool(commit))
	return d.sum()
}

// get is the analysis kept under key; ok is false for a miss, an unreadable entry or the key "".
func (c *analysisCache) get(key string) (r branchReport, ok bool) {
	if c == nil || key == "" {
		return branchReport{}, false
	}
	e, found := c.entries[key]
	if !found {
		return branchReport{}, false
	}
	rec, err := decodeAnalysis(e.Data)
	if err != nil {
		return branchReport{}, false
	}
	c.used[key] = true
	if age := c.now().Sub(time.Unix(e.Used, 0)); age > refreshAfter {
		c.dirty = true
	}
	return rec.report(), true
}

// put keeps r under key. A report is kept only when all of it was read (see analysisCache).
func (c *analysisCache) put(key string, r branchReport) {
	if c == nil || key == "" || r.secrets.state != scanDone || r.count == "?" || !r.hasStat {
		return
	}
	data, err := encodeAnalysis(r)
	if err != nil || len(data) > maxAnalysisEntry {
		return
	}
	c.entries[key] = storedAnalysis{Used: c.now().Unix(), Data: data}
	c.used[key], c.dirty = true, true
}

// save writes the file when a run stored an analysis or a hit's use is old, keeping this run's entries first, then
// the others by last use, up to maxAnalysisFile bytes, and none unused for maxAnalysisAge.
func (c *analysisCache) save() {
	if c == nil || !c.dirty {
		return
	}
	now := c.now()
	keys := c.keptKeys(now)
	f := analysisFile{Version: analysisVersion, Entries: map[string]storedAnalysis{}}
	size := 0
	for _, k := range keys {
		e := c.entries[k]
		if size+len(e.Data) > maxAnalysisFile {
			continue
		}
		size += len(e.Data)
		if c.used[k] {
			e.Used = now.Unix()
		}
		f.Entries[k] = e
	}
	var b bytes.Buffer
	err := gob.NewEncoder(&b).Encode(f)
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(c.path), 0o700); err == nil {
			err = config.WriteAtomic(c.path, b.Bytes(), 0o600)
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		sys.Warn("cannot keep the review analysis: %v", err)
	}
}

// keptKeys is the keys save keeps at now, before the size limit: this run's entries first, then the others by last
// use, leaving out any unused for maxAnalysisAge.
func (c *analysisCache) keptKeys(now time.Time) []string {
	keys := make([]string, 0, len(c.entries))
	for k, e := range c.entries {
		if c.used[k] || now.Sub(time.Unix(e.Used, 0)) <= maxAnalysisAge {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		if c.used[a] != c.used[b] {
			if c.used[a] {
				return -1
			}
			return 1
		}
		if ua, ub := c.entries[a].Used, c.entries[b].Used; ua != ub {
			if ua > ub {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	return keys
}

// analysisRecord is what the cache keeps of a branchReport: the fields readBranchFrom reads from git and the scanner.
// It mirrors them with exported fields for gob, which keeps a path's bytes as they are (JSON would replace a byte
// that is not UTF-8). The report's other fields (branch, cur, sha, verify, status) come from the caller on a hit.
type analysisRecord struct {
	Count, Stat             string
	HasStat                 bool
	Block, Accepted, Review []flagRecord
	Touched                 []touchedRecord
	Hidden                  []hiddenRecord
	Large                   []largeRecord
	Findings                []findingRecord
}

type flagRecord struct {
	Path, Why string
	Context   bool
}

type touchedRecord struct {
	Path    string
	Commits []string
	InFinal bool
}

type hiddenRecord struct {
	Path  string
	Count int
}

type largeRecord struct {
	Path string
	Size int64
}

type findingRecord struct {
	Rule, File, Commit string
	Line               int
}

func encodeAnalysis(r branchReport) ([]byte, error) {
	rec := analysisRecord{Count: r.count, Stat: r.stat, HasStat: r.hasStat,
		Block: flagRecords(r.v.block), Accepted: flagRecords(r.v.accepted), Review: flagRecords(r.v.review)}
	for _, t := range r.touched {
		rec.Touched = append(rec.Touched, touchedRecord{t.path, t.commits, t.inFinal})
	}
	for _, h := range r.hidden {
		rec.Hidden = append(rec.Hidden, hiddenRecord{h.path, h.count})
	}
	for _, l := range r.large {
		rec.Large = append(rec.Large, largeRecord{l.path, l.size})
	}
	for _, f := range r.secrets.findings {
		rec.Findings = append(rec.Findings, findingRecord{f.rule, f.file, f.commit, f.line})
	}
	var b bytes.Buffer
	err := gob.NewEncoder(&b).Encode(rec)
	return b.Bytes(), err
}

func decodeAnalysis(data []byte) (analysisRecord, error) {
	var rec analysisRecord
	err := gob.NewDecoder(bytes.NewReader(data)).Decode(&rec)
	return rec, err
}

// report is the branchReport the record was made from, without the caller's fields.
func (rec analysisRecord) report() branchReport {
	r := branchReport{count: rec.Count, stat: rec.Stat, hasStat: rec.HasStat,
		v:       verdict{block: flags(rec.Block), accepted: flags(rec.Accepted), review: flags(rec.Review)},
		secrets: secretScan{state: scanDone}}
	for _, t := range rec.Touched {
		r.touched = append(r.touched, touched{t.Path, t.Commits, t.InFinal})
	}
	for _, h := range rec.Hidden {
		r.hidden = append(r.hidden, hiddenFile{h.Path, h.Count})
	}
	for _, l := range rec.Large {
		r.large = append(r.large, largeFile{l.Path, l.Size})
	}
	for _, f := range rec.Findings {
		r.secrets.findings = append(r.secrets.findings, secretFinding{rule: f.Rule, file: f.File, commit: f.Commit, line: f.Line})
	}
	return r
}

func flagRecords(fs []flag) []flagRecord {
	var out []flagRecord
	for _, f := range fs {
		out = append(out, flagRecord{f.path, f.why, f.context})
	}
	return out
}

func flags(rs []flagRecord) []flag {
	var out []flag
	for _, r := range rs {
		out = append(out, flag{path: r.Path, why: r.Why, context: r.Context})
	}
	return out
}
