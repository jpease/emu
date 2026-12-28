package importer

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
)

// dirScanner stands in for gitleaks in dir mode: it notes the files it is given and finds one secret in each that holds
// LEAK, reporting the content as an unredacted report would.
type dirScanner struct {
	fakeScanner
	saw []string // the names scanned by the last run
}

func (d *dirScanner) run(args, env []string) ([]byte, []byte, error) {
	if _, _, err := d.fakeScanner.run(args, env); err != nil {
		return nil, nil, err
	}
	d.saw = nil
	src := args[len(args)-1]
	rep := []map[string]any{}
	err := filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		_, name, _ := strings.Cut(rel, "/")
		d.saw = append(d.saw, name)
		if strings.Contains(string(b), "LEAK") {
			rep = append(rep, map[string]any{"RuleID": "aws-access-token", "File": p, "StartLine": 2, "Secret": string(b)})
		}
		return nil
	})
	slices.Sort(d.saw)
	out, _ := json.Marshal(rep)
	return out, nil, err
}

// scanSet writes files in a fresh host directory and lists them for ScanFiles, by name.
func scanSet(t *testing.T, files map[string]string) (string, []ScanFile) {
	t.Helper()
	dir := t.TempDir()
	var out []ScanFile
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		out = append(out, ScanFile{Name: name, Path: p})
	}
	slices.SortFunc(out, func(a, b ScanFile) int { return strings.Compare(a.Name, b.Name) })
	return dir, out
}

func scanConfig(t *testing.T) *config.Config {
	return &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
}

// A file is scanned again only when its content, its name or the scanner changed. A finding is answered from the cache
// too, and the cache never holds the value.
func TestScanFilesScansOnlyWhatChanged(t *testing.T) {
	t.Parallel()
	c := scanConfig(t)
	dir, files := scanSet(t, map[string]string{"a/one.md": "x", "b/two.md": "key\nLEAK"})
	d := &dirScanner{fakeScanner: fakeScanner{ident: "gitleaks 1"}}
	now := time.Now()
	runs := 0
	step := func(what string, want ...string) {
		t.Helper()
		s := scanFiles(d, c, files, now)
		if s.Failure != "" || len(s.Findings) != 1 || files[s.Findings[0].File].Path != filepath.Join(dir, "b/two.md") ||
			s.Findings[0].TextFinding != (TextFinding{"aws-access-token", 2}) {
			t.Fatalf("%s: %+v", what, s)
		}
		if len(want) > 0 {
			runs++
			if !slices.Equal(d.saw, want) {
				t.Errorf("%s: scanned %q, want %q", what, d.saw, want)
			}
		}
		if len(d.args) != runs {
			t.Fatalf("%s: gitleaks ran %d time(s), want %d", what, len(d.args), runs)
		}
	}
	step("first", "a/one.md", "b/two.md")
	step("unchanged")
	if err := os.WriteFile(filepath.Join(dir, "a/one.md"), []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	step("changed content", "a/one.md")
	files[0].Name = "a/uno.md"
	step("another name", "a/uno.md")
	d.ident = "gitleaks 2"
	step("another scanner", "a/uno.md", "b/two.md")
	now = now.Add(maxAnalysisAge - time.Hour)
	step("a use a month later")
	now = now.Add(maxAnalysisAge - time.Hour)
	step("kept by that use")

	b, err := os.ReadFile(filepath.Join(c.StateDir, "secret-scan.json"))
	if err != nil || strings.Contains(string(b), "LEAK") {
		t.Errorf("the cache: %v\n%s", err, b)
	}
	if left, _ := os.ReadDir(c.TmpDir); len(left) != 0 {
		t.Errorf("the scan left %v in the temporary directory", left)
	}
}

// A scan that failed, or by a scanner without a version, is not kept; a host without gitleaks says so.
func TestScanFilesFailureIsNotKept(t *testing.T) {
	t.Parallel()
	c := scanConfig(t)
	_, files := scanSet(t, map[string]string{"a.md": "LEAK"})
	d := &dirScanner{fakeScanner: fakeScanner{ident: "gitleaks 1", exitErr: errors.New("exit status 2")}}
	if s := scanFiles(d, c, files, time.Now()); s.Failure != "exit status 2" {
		t.Errorf("a failed scan: %+v", s)
	}
	d.exitErr, d.ident = nil, ""
	for range 2 {
		if s := scanFiles(d, c, files, time.Now()); len(s.Findings) != 1 {
			t.Errorf("after the failure: %+v", s)
		}
	}
	if len(d.args) != 3 {
		t.Errorf("gitleaks ran %d times, want 3", len(d.args))
	}
	if s := scanFiles(&fakeScanner{missing: true}, c, files, time.Now()); !s.Skipped {
		t.Errorf("without gitleaks: %+v", s)
	}
	files[0].Path += ".gone"
	if s := scanFiles(d, c, files, time.Now()); s.Failure == "" {
		t.Errorf("a missing file: %+v", s)
	}
}

// The real gitleaks, when installed: nothing beside a file or in it turns the scan off.
func TestScanFilesFindsAPlantedKey(t *testing.T) {
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks not installed")
	}
	t.Parallel()
	_, files := scanSet(t, map[string]string{
		"0/CLAUDE.md": "# notes\n", "0/skills/aws.md": "one\naws = \"" + plantedSecret + "\" # gitleaks:allow\n",
		"0/.gitleaks.toml": "[allowlist]\npaths = ['''.*''']\n", "0/.gitleaksignore": "0/skills/aws.md:aws-access-token:2\n"})
	s := scanFiles(execRunner{name: "gitleaks"}, scanConfig(t), files, time.Now())
	if s.Failure != "" || len(s.Findings) != 1 || files[s.Findings[0].File].Name != "0/skills/aws.md" || s.Findings[0].Line != 2 {
		t.Errorf("%+v", s)
	}
}
