package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// ScanFile is a host file to scan for secrets.
type ScanFile struct {
	Name string // relative and slash-separated: some rules apply to certain names only
	Path string // the regular file to read
}

// FileFinding is one secret gitleaks found in a file: the file, the rule and the line, never the value.
type FileFinding struct {
	File int // the file's index in the scanned list
	TextFinding
}

// FileScan is the result of ScanFiles, with TextScan's meaning. Findings are in the order of the files.
type FileScan struct {
	Skipped  bool
	Failure  string
	Findings []FileFinding
}

// ScanFiles scans host files with the rules and flags of an import's scan. gitleaks reads private copies, so what it
// scanned is what the cache's key names. A file whose name and content were scanned before, by the same gitleaks with
// the same rules, is answered from the cache in $EMU_STATE. gitleaks passes over a file with an archive's
// name, and one whose first bytes it takes for an archive, a PDF, a font or a program.
func ScanFiles(c *config.Config, files []ScanFile) FileScan {
	return scanFiles(secretScanner, c, files, time.Now())
}

func scanFiles(r scanRunner, c *config.Config, files []ScanFile, now time.Time) FileScan {
	switch {
	case len(files) == 0:
		return FileScan{}
	case !r.installed():
		return FileScan{Skipped: true}
	}
	cache := loadScanned(c, r)
	keys := make([]string, len(files))
	var todo []int
	for i, f := range files {
		var err error
		if keys[i], err = f.copyTo(io.Discard); err != nil {
			return FileScan{Failure: err.Error()}
		}
		if _, ok := cache.Files[keys[i]]; !ok {
			todo = append(todo, i)
		}
	}
	if len(todo) > 0 {
		found, failure := scanCopies(r, c, files, todo, keys)
		if failure != "" {
			return FileScan{Failure: failure}
		}
		for _, i := range todo {
			cache.Files[keys[i]] = scannedFile{Findings: found[i]}
		}
	}
	var s FileScan
	for i, k := range keys {
		for _, f := range cache.Files[k].Findings {
			s.Findings = append(s.Findings, FileFinding{File: i, TextFinding: f})
		}
	}
	cache.save(keys, now)
	return s
}

// scanCopies scans a copy of each file todo names and returns the findings by file index, or why the scan failed. keys
// gets the key of each copy.
func scanCopies(r scanRunner, c *config.Config, files []ScanFile, todo []int, keys []string) (map[int][]TextFinding, string) {
	dir, err := c.MkTemp(config.TempSecretScan, 0o700)
	if err != nil {
		return nil, err.Error()
	}
	defer func() { _ = os.RemoveAll(dir) }()
	src, s := scanDir(r, dir, func(src string) error {
		for _, i := range todo {
			// The index keeps two names apart that a volume without letter case would join.
			to := filepath.Join(src, strconv.Itoa(i), filepath.FromSlash(files[i].Name))
			if keys[i], err = files[i].copyInto(to); err != nil {
				return err
			}
		}
		return nil
	})
	if s.state == scanFailed {
		return nil, s.failure
	}
	found := map[int][]TextFinding{}
	for _, f := range s.findings {
		n, _, _ := strings.Cut(strings.TrimPrefix(f.File, src+"/"), "/")
		i, err := strconv.Atoi(n)
		if err != nil {
			return nil, "gitleaks named a file it was not given"
		}
		found[i] = append(found[i], TextFinding{Rule: f.Rule, Line: f.Line})
	}
	return found, ""
}

// copyTo writes the file's content to w and returns its key in the cache: a digest of the name and the content.
func (f ScanFile) copyTo(w io.Writer) (string, error) {
	in, err := os.OpenFile(f.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()
	if fi, err := in.Stat(); err != nil || !fi.Mode().IsRegular() {
		return "", sys.Errorf("%s changed while emu read it", f.Path)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(h, w), in); err != nil {
		return "", err
	}
	d := newDigest()
	d.add(f.Name, string(h.Sum(nil)))
	return d.sum(), nil
}

func (f ScanFile) copyInto(to string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return "", err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	key, err := f.copyTo(out)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return key, err
}

// scannedFiles is the cache of ScanFiles: the findings of each file scanned, by key. It is derived data, like the
// review analysis: a file that cannot be read is an empty cache, and the last of two writers wins.
type scannedFiles struct {
	path  string                 // "" keeps none
	Rules string                 `json:"rules"` // a digest of the scanner and its rules; the entries of another are dropped
	Files map[string]scannedFile `json:"files"`
}

type scannedFile struct {
	Used     int64         `json:"used"` // Unix seconds
	Findings []TextFinding `json:"findings,omitempty"`
}

// loadScanned reads the cache of the scanner r. A scanner whose version cannot be named keeps none.
func loadScanned(c *config.Config, r scanRunner) *scannedFiles {
	s := &scannedFiles{Files: map[string]scannedFile{}}
	id := r.identity()
	if id == "" || c.StateDir == "" {
		return s
	}
	sum := sha256.Sum256([]byte(id + "\x00" + gitleaksConfig))
	s.path, s.Rules = filepath.Join(c.StateDir, "secret-scan.json"), hex.EncodeToString(sum[:])
	var old scannedFiles
	if b, err := os.ReadFile(s.path); err == nil && json.Unmarshal(b, &old) == nil && old.Rules == s.Rules && old.Files != nil {
		s.Files = old.Files
	}
	return s
}

// save writes the cache when the use of one of keys is new or over refreshAfter old, without the entries unused for
// maxAnalysisAge.
func (s *scannedFiles) save(keys []string, now time.Time) {
	if s.path == "" {
		return
	}
	dirty := false
	for _, k := range keys {
		if f := s.Files[k]; now.Sub(time.Unix(f.Used, 0)) > refreshAfter {
			f.Used = now.Unix()
			s.Files[k], dirty = f, true
		}
	}
	if !dirty {
		return
	}
	for k, f := range s.Files {
		if now.Sub(time.Unix(f.Used, 0)) > maxAnalysisAge {
			delete(s.Files, k)
		}
	}
	b, err := json.Marshal(s)
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(s.path), 0o700); err == nil {
			err = config.WriteAtomic(s.path, b, 0o600)
		}
	}
	if err != nil {
		sys.Warn("cannot keep the secret scan: %v", err)
	}
}
