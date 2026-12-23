package importer

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

// plantedSecret is an AWS access key id in the shape gitleaks' default rules flag. It is not a real key.
const plantedSecret = "AKIAQWERTYUIOPASDFGH"

// fakeScanner stands in for gitleaks: it records its arguments and returns a canned report.
type fakeScanner struct {
	missing  bool
	ident    string // identity() of the scanner; "" keeps no analysis cache
	out, err string
	exitErr  error
	args     [][]string
	env      []string
	config   string // the --config file's content while the scan ran
}

func (f *fakeScanner) installed() bool { return !f.missing }

func (f *fakeScanner) identity() string {
	if f.missing {
		return ""
	}
	return f.ident
}

func (f *fakeScanner) run(args, env []string) ([]byte, []byte, error) {
	f.args, f.env = append(f.args, args), env
	if i := slices.Index(args, "--config"); i >= 0 && i+1 < len(args) {
		b, _ := os.ReadFile(args[i+1])
		f.config = string(b)
	}
	return []byte(f.out), []byte(f.err), f.exitErr
}

func useScanner(t *testing.T, s scanRunner) {
	t.Helper()
	old := secretScanner
	secretScanner = s
	t.Cleanup(func() { secretScanner = old })
}

// leakReport is a gitleaks JSON report whose Secret and Match fields carry the value, as an unredacted report would.
func leakReport(commit string) string {
	return `[{"RuleID":"aws-access-token","Description":"AWS","StartLine":1,"Match":"key = ` + plantedSecret +
		`","Secret":"` + plantedSecret + `","File":"config/prod.env","Commit":"` + commit + `","Fingerprint":"x"}]`
}

// initRepo makes an empty git repository and returns its path.
func initRepo(t *testing.T) string {
	t.Helper()
	r := t.TempDir()
	gitT(t, r, "init", "-q")
	return r
}

func TestGitleaksArgsIgnoreRepoControls(t *testing.T) {
	r := initRepo(t)
	f := &fakeScanner{out: "[]"}
	if s := scanSecrets(f, r, "abc..def"); s.state != scanDone || len(s.findings) != 0 {
		t.Fatalf("scan = %+v", s)
	}
	args := f.args[0]
	cfg := args[slices.Index(args, "--config")+1]
	ignore := args[slices.Index(args, "--gitleaks-ignore-path")+1]
	if filepath.Dir(cfg) != ignore || args[len(args)-1] != ignore {
		t.Errorf("config %q, ignore path %q and scanned directory %q are not emu's own directory", cfg, ignore, args[len(args)-1])
	}
	if f.config != gitleaksConfig {
		t.Errorf("config content = %q, want %q", f.config, gitleaksConfig)
	}
	if _, err := os.Stat(ignore); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("config dir %s left behind: %v", ignore, err)
	}
	for _, want := range []string{"git", "--ignore-gitleaks-allow", "--redact"} {
		if !slices.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	if opts := args[slices.Index(args, "--log-opts")+1]; !strings.HasSuffix(opts, " abc..def") ||
		!strings.Contains(opts, "--text") || !strings.Contains(opts, "--no-textconv") || !strings.Contains(opts, "--no-ext-diff") {
		t.Errorf("log opts = %q", opts)
	}
	gitDir := gitT(t, r, "rev-parse", "--absolute-git-dir")
	if !slices.Contains(f.env, "GIT_DIR="+gitDir) || !slices.Contains(f.env, "GIT_CONFIG_VALUE_0=/dev/null") {
		t.Errorf("git env %q does not point at %s with hooks off", f.env, gitDir)
	}
}

func TestScanSecretsStates(t *testing.T) {
	r := initRepo(t)
	for _, tc := range []struct {
		name   string
		f      *fakeScanner
		want   string
		blocks bool
	}{
		{"missing", &fakeScanner{missing: true}, "   secret scan skipped: gitleaks not installed\n", false},
		{"clean", &fakeScanner{out: "[]\n"}, "   secret scan: clean (gitleaks)\n", false},
		{"found", &fakeScanner{out: leakReport("0123456789abcdef0123")},
			"   SECRETS (gitleaks; values not shown; a pushed secret stays in the history):\n" +
				"     config/prod.env:1  aws-access-token  commit 0123456789ab\n", true},
		{"git failed", &fakeScanner{out: "[]", err: "ERR [git] fatal: bad revision\nERR error=\"stderr is not empty\"\n"},
			"   SECRET SCAN FAILED (gitleaks): ERR [git] fatal: bad revision\n", true},
		{"exit status", &fakeScanner{exitErr: errors.New("exit status 2")}, "   SECRET SCAN FAILED (gitleaks): exit status 2\n", true},
		{"bad report", &fakeScanner{out: "nope"}, "", true},
	} {
		s := scanSecrets(tc.f, r, "abc")
		got := s.String()
		if tc.want != "" && got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if s.blocks() != tc.blocks {
			t.Errorf("%s: blocks = %v, want %v", tc.name, s.blocks(), tc.blocks)
		}
		if strings.Contains(got, plantedSecret) {
			t.Errorf("%s: the secret value was printed: %q", tc.name, got)
		}
	}
	if (secretScan{}).String() != "" {
		t.Error("a scan that did not run prints something")
	}
	if s := scanSecrets(&fakeScanner{out: "[]"}, t.TempDir(), "abc"); !s.blocks() {
		t.Errorf("scan outside a repository = %+v, want a failure", s)
	}
}

// captureStdout returns what fn writes to os.Stdout.
func captureStdout(t *testing.T, fn func()) string { return capture(t, &os.Stdout, fn) }

// captureStderr returns what fn writes to os.Stderr.
func captureStderr(t *testing.T, fn func()) string { return capture(t, &os.Stderr, fn) }

// capture returns what fn writes to *f.
func capture(t *testing.T, f **os.File, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := *f
	*f = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { *f = old }()
	fn()
	_ = w.Close()
	return <-done
}

// A secret in an imported commit is reported by import and by emu review, never with its value, and blocks the
// import like a hook change until --accept-risky; a clean scan and a missing gitleaks are stated.
func TestImportBundleReportsSecrets(t *testing.T) {
	for _, tc := range []struct {
		name     string
		f        *fakeScanner
		accept   bool
		imported bool
		want     string
	}{
		{"secret blocks", &fakeScanner{}, false, false, "config/prod.env:1  aws-access-token  commit "},
		{"secret accepted", &fakeScanner{}, true, true, "config/prod.env:1  aws-access-token  commit "},
		{"clean", &fakeScanner{out: "[]"}, false, true, "secret scan: clean (gitleaks)"},
		{"missing", &fakeScanner{missing: true}, false, true, "secret scan skipped: gitleaks not installed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, agent := agentClone(t)
			base := gitT(t, host, "rev-parse", "HEAD")
			commitFile(t, agent, "config/prod.env", "key = "+plantedSecret+"\n")
			sha := gitT(t, agent, "rev-parse", "HEAD")
			if tc.f.out == "" && !tc.f.missing {
				tc.f.out = leakReport(sha)
			}
			useScanner(t, tc.f)
			bundle := filepath.Join(t.TempDir(), "export.bundle")
			gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")

			var err error
			out := captureStdout(t, func() {
				err = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{All: tc.accept}, Verification{})
			})
			if (err == nil) != tc.imported {
				t.Fatalf("import err = %v, want imported=%v\n%s", err, tc.imported, out)
			}
			if !strings.Contains(out, tc.want) || strings.Contains(out, plantedSecret) {
				t.Errorf("import report lacks %q or shows the secret:\n%s", tc.want, out)
			}
			if !tc.f.missing {
				if opts := tc.f.args[0][slices.Index(tc.f.args[0], "--log-opts")+1]; !strings.HasSuffix(opts, " "+base+".."+sha) {
					t.Errorf("scanned %q, want the imported range %s..%s", opts, base, sha)
				}
			}
			if !tc.imported {
				return
			}
			heads, err := importedHeads(host, "refs/agent/s")
			if err != nil || len(heads) != 1 {
				t.Fatalf("importedHeads = %+v, %v", heads, err)
			}
			r, err := readBranch(host, heads[0], "main", Acceptance{}) // what emu review lists
			if err != nil {
				t.Fatal(err)
			}
			if got := r.String(); !strings.Contains(got, tc.want) || strings.Contains(got, plantedSecret) {
				t.Errorf("review report lacks %q or shows the secret:\n%s", tc.want, got)
			}
			text, err := reviewText(host, heads[0]) // emu review --branch
			if err != nil {
				t.Fatal(err)
			}
			if report, _, _ := strings.Cut(text, "\n== commits\n"); !strings.Contains(report, tc.want) || strings.Contains(report, plantedSecret) {
				t.Errorf("review --branch report lacks %q or shows the secret:\n%s", tc.want, report)
			}
		})
	}
}

// A finding in a file a merge takes unchanged from the host's history is the owner's; under another commit or path it
// is the session's.
func TestSecretFindingInAFileTakenFromTheHostIsDropped(t *testing.T) {
	host, agent := agentClone(t)
	commitFile(t, agent, "a.go", "package a\n")
	own := gitT(t, agent, "rev-parse", "HEAD")
	commitFile(t, host, "testdata/key.txt", "the owner's key\n")
	gitT(t, agent, "fetch", "-q", "origin")
	gitT(t, agent, "merge", "-q", "--no-edit", "origin/main")
	merge := gitT(t, agent, "rev-parse", "HEAD")
	gitT(t, host, "fetch", "-q", agent, "HEAD:refs/agent/s/feat")
	heads, err := importedHeads(host, "refs/agent/s")
	if err != nil || len(heads) != 1 {
		t.Fatalf("importedHeads = %+v, %v", heads, err)
	}
	finding := func(file, commit string) string {
		return `{"RuleID":"aws-access-token","StartLine":1,"File":"` + file + `","Commit":"` + commit + `"}`
	}
	useScanner(t, &fakeScanner{out: "[" + finding("testdata/key.txt", merge) + "," + finding("testdata/key.txt", own) + "," +
		finding("a.go", merge) + "]"})
	r, err := readBranch(host, heads[0], "main", Acceptance{})
	if err != nil {
		t.Fatal(err)
	}
	want := []secretFinding{
		{rule: "aws-access-token", file: "testdata/key.txt", commit: own, line: 1},
		{rule: "aws-access-token", file: "a.go", commit: merge, line: 1},
	}
	if !slices.Equal(r.secrets.findings, want) {
		t.Errorf("findings = %+v, want %+v", r.secrets.findings, want)
	}
}

// The real gitleaks, when installed: a planted key is found in the imported commit and in a merge that adds it,
// although the agent allowlisted it every way the repo can (.gitleaks.toml, .gitleaksignore, gitleaks:allow);
// the range before it is clean.
func TestGitleaksFindsPlantedSecret(t *testing.T) {
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks not installed")
	}
	host, agent := agentClone(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	commitFile(t, agent, ".gitleaks.toml", "[allowlist]\npaths = ['''.*''']\n")
	commitFile(t, agent, "leak.txt", "aws = \""+plantedSecret+"\" # gitleaks:allow\n")
	sha := gitT(t, agent, "rev-parse", "HEAD")
	gitT(t, host, "config", "diff.noprefix", "true") // the findings still name whole paths
	commitFile(t, agent, ".gitleaksignore", sha+":leak.txt:aws-access-token:1\n")
	gitT(t, agent, "checkout", "-q", "-b", "side", base)
	commitFile(t, agent, "side.txt", "side\n")
	gitT(t, agent, "checkout", "-q", "main")
	gitT(t, agent, "merge", "-q", "--no-commit", "side")
	commitFile(t, agent, "merged.txt", "aws = \"AKIAZXCVBNMASDFGHJKL\"\n")
	merge := gitT(t, agent, "rev-parse", "HEAD")
	gitT(t, host, "fetch", "-q", agent, "main:refs/agent/s/main")
	// The host's work tree carries the agent's allowlists too.
	for _, f := range []string{".gitleaks.toml", ".gitleaksignore"} {
		b, err := os.ReadFile(filepath.Join(agent, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(host, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	s := scanSecrets(execRunner{name: "gitleaks"}, host, base+".."+merge)
	if s.state != scanDone {
		t.Fatalf("scan = %+v", s)
	}
	var files []string
	for _, f := range s.findings {
		files = append(files, f.file+"@"+f.commit)
	}
	for _, want := range []string{"leak.txt@" + sha, "merged.txt@" + merge} {
		if !slices.Contains(files, want) {
			t.Errorf("findings %q lack %s", files, want)
		}
	}
	if got := s.String(); strings.Contains(got, plantedSecret) || strings.Contains(got, "AKIAZXCVBNMASDFGHJKL") {
		t.Errorf("the secret value was printed:\n%s", got)
	}
	if s := scanSecrets(execRunner{name: "gitleaks"}, host, base); s.state != scanDone || len(s.findings) != 0 {
		t.Errorf("clean range: %+v", s)
	}
}

// The real gitleaks, when installed: a registry proxy URL a session wrote into a lockfile is a finding, on either
// route's address, so the import stops before a lock that works only in a session reaches the host (#243).
func TestGitleaksFindsRegistryProxyURL(t *testing.T) {
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks not installed")
	}
	host, agent := agentClone(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	commitFile(t, agent, "uv.lock", "source = { registry = \"http://emu-goproxy:3150/pypi/simple/\" }\n")
	commitFile(t, agent, ".npmrc", "registry=http://127.0.0.1:3131/npm/\n")
	commitFile(t, agent, "ok.txt", "https://pypi.org/simple http://127.0.0.1:3131/elsewhere\n")
	head := gitT(t, agent, "rev-parse", "HEAD")
	gitT(t, host, "fetch", "-q", agent, "main:refs/agent/s/main")
	s := scanSecrets(execRunner{name: "gitleaks"}, host, base+".."+head)
	var files []string
	for _, f := range s.findings {
		if f.rule == "emu-registry-proxy-url" {
			files = append(files, f.file)
		}
	}
	slices.Sort(files)
	if s.state != scanDone || !slices.Equal(files, []string{".npmrc", "uv.lock"}) {
		t.Errorf("scan %+v: proxy URL findings in %q, want .npmrc and uv.lock", s, files)
	}
}

func TestScanTextUsesEmuConfigAndReportsRuleAndLine(t *testing.T) {
	f := &fakeScanner{out: `[{"RuleID":"github-pat","File":"x","StartLine":3,"Commit":""}]`}
	res := scanText(f, "title\n\nbody ghp_xxx")
	if res.Skipped || res.Failure != "" || len(res.Findings) != 1 || res.Findings[0] != (TextFinding{"github-pat", 3}) {
		t.Fatalf("scan %+v", res)
	}
	args := strings.Join(f.args[0], " ")
	for _, want := range []string{"dir", "--ignore-gitleaks-allow", "--redact", "gitleaks.toml"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	if got := scanText(&fakeScanner{missing: true}, "x"); !got.Skipped {
		t.Errorf("missing scanner: %+v", got)
	}
}
