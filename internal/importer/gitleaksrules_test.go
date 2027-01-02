package importer

import (
	"crypto/sha256"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// exemptByDefault are names, one of each kind, that gitleaks' own default rules leave out of every scan.
var exemptByDefault = []string{"s.png", "logo.svg", "f.woff2", "doc.pdf", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "poetry.lock",
	"go.mod", "go.sum", "gitleaks.toml", "node_modules/x/index.js", "vendor/github.com/x/y.go", "venv/lib/x.py"}

// goSumLine is a go.sum line that the rule generic-api-key takes for a token.
func goSumLine() string {
	sum := sha256.Sum256([]byte("a")) // not every hash: some hold a word the rule passes
	return "example.com/auth/token v1.2.3 h1:" + base64.StdEncoding.EncodeToString(sum[:])
}

// With the real gitleaks: each of the three scans (import, history, copied files) finds a key in a file whatever its
// name, and passes a go.sum hash, but no other use of the same value.
func TestNoPathIsExempt(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks not installed")
	}
	const sums = "sums/go.sum"
	hash := goSumLine()
	_, value, _ := strings.Cut(hash, "h1:")
	files := map[string]string{
		sums:            "example.com/a v0.1.0 h1:x\n" + hash + "\n" + hash + "\nexample.com/b v0.1.0 h1:x\n",
		"more/go.sum":   hash + " # more\n",
		"assign/go.sum": "token = " + value + "\n",
	}
	want := []string{"assign/go.sum generic-api-key", "more/go.sum generic-api-key"}
	for _, name := range exemptByDefault {
		files[name] = "aws = \"" + plantedSecret + "\"\n"
		want = append(want, name+" aws-access-token")
	}
	slices.Sort(want)
	check := func(scan string, got []string) {
		t.Helper()
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s found\n%q, want\n%q", scan, got, want)
		}
	}
	scanner := execRunner{name: "gitleaks"}

	_, set := scanSet(t, files)
	copied := scanFiles(scanner, scanConfig(t), set, time.Now())
	var got []string
	for _, f := range copied.Findings {
		got = append(got, set[f.File].Name+" "+f.Rule)
	}
	check("the scan of copied files ("+copied.Failure+")", got)

	host := initRepo(t)
	base := commitAs(t, host, "a.txt", "a\n")
	for name, body := range files {
		p := filepath.Join(host, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitT(t, host, "add", "-Af")
	gitT(t, host, "commit", "-qm", "files")
	named := func(fs []SecretFinding) (got []string) {
		for _, f := range fs {
			got = append(got, f.File+" "+f.Rule)
		}
		return got
	}
	imported := scanSecrets(scanner, host, base+"..HEAD")
	check("the import's scan ("+imported.failure+")", named(imported.findings))
	history := scanSeed(t, scanner, scanConfig(t), host, headSeed(t, host))
	check("the history scan ("+history.Failure+")", named(history.Findings))
}

// .gitleaks.toml, CI's config, extends the rules with every exemption in them: neither they nor a go.sum hash is a
// finding there, and a key is.
func TestCIConfigKeepsTheRules(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks not installed")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{"gitleaks.toml": gitleaksRules, "go.sum": goSumLine() + "\n",
		"s.png": "aws = \"AKIA" + "POIUYTREWQLKJHGF\"\n"} { // plantedSecret is exempt there, and this one must not be whole here
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("gitleaks", "dir", "--no-banner", "--log-level", "error", "--config", ".gitleaks.toml", "--exit-code", "0",
		"--report-format", "json", "--report-path", "-", dir)
	cmd.Dir = "../.." // where .gitleaks.toml finds the rules
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if s := parseGitleaksReport(out); len(s.findings) != 1 || filepath.Base(s.findings[0].File) != "s.png" {
		t.Errorf("findings = %+v, want the key in s.png alone", s.findings)
	}
}

// The rules are a copy of one gitleaks version's defaults: the version CI and the image pin. ci/secrets/rules.sh --check
// compares the content with upstream's. None of them may exempt a path.
func TestVendoredRulesMatchThePinnedGitleaks(t *testing.T) {
	t.Parallel()
	versions := map[string]string{}
	for file, re := range map[string]string{
		"internal/importer/gitleaks.toml": `(?m)^# The default rules of gitleaks ([0-9.]+)\b`,
		"ci/secrets/scan.sh":              `(?m)^version=([0-9.]+)`,
		".github/workflows/secrets.yml":   `(?m)^ +GITLEAKS_VERSION: ([0-9.]+)$`,
		"image/Dockerfile":                `(?m)^ARG GITLEAKS_VERSION=([0-9.]+)$`,
	} {
		b, err := os.ReadFile(filepath.Join("../..", file))
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(re).FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s names no gitleaks version", file)
		}
		versions[string(m[1])] += " " + file
	}
	if len(versions) != 1 {
		t.Errorf("different gitleaks versions: %v; after a bump run ci/secrets/rules.sh", versions)
	}
	if regexp.MustCompile(`(?m)^\s*(paths|useDefault|commits)\s*=`).MatchString(gitleaksConfig) {
		t.Error("the rules exempt a path or a commit, or extend gitleaks' defaults")
	}
	if n := strings.Count(gitleaksConfig, "\n[[rules]]\n"); n < 200 {
		t.Error("only " + strconv.Itoa(n) + " rules")
	}
}
