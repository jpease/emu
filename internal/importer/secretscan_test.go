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
	"github.com/jpease/emu/internal/sys"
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

// noScanner and noScan stand for a host without gitleaks in the tests that run in parallel: they pass it in the
// Acceptance, as useScanner's package variable is shared by the whole binary.
var (
	noScanner = &fakeScanner{missing: true}
	noScan    = Acceptance{scanner: noScanner}
)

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
	t.Parallel()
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
		t.Error("the scan did not run with emu's config")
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
	opts := strings.Fields(args[slices.Index(args, "--log-opts")+1])
	for _, want := range []string{"--no-color", "--no-renames", "--no-show-signature", "--no-decorate", "--no-abbrev-commit",
		"--date=default", "--format=medium", "--submodule=short", "--inter-hunk-context=0", "--src-prefix=a/", "--dst-prefix=b/",
		"--diff-merges=first-parent"} {
		if !slices.Contains(opts, want) {
			t.Errorf("log opts %q lack %q", opts, want)
		}
	}
	for _, want := range []string{"GIT_CONFIG_COUNT=4", "GIT_CONFIG_KEY_2=log.showRoot", "GIT_CONFIG_VALUE_2=true",
		"GIT_CONFIG_KEY_3=core.quotePath", "GIT_CONFIG_VALUE_3=true"} {
		if !slices.Contains(f.env, want) {
			t.Errorf("git env %q lacks %q", f.env, want)
		}
	}
	gitDir := gitT(t, r, "rev-parse", "--absolute-git-dir")
	if !slices.Contains(f.env, "GIT_DIR="+gitDir) || !slices.Contains(f.env, "GIT_CONFIG_VALUE_0=/dev/null") {
		t.Errorf("git env %q does not point at %s with hooks off", f.env, gitDir)
	}
}

func TestScanSecretsStates(t *testing.T) {
	t.Parallel()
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
// import until --accept-secrets; a clean scan and a missing gitleaks are stated.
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
				err = ImportBundle(host, repo.Slug{S: "s"}, bundle, Acceptance{Accept: Overrides{Secrets: tc.accept}}, Verification{})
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
			text, err := reviewText(host, heads[0], Acceptance{}) // emu review --branch
			if err != nil {
				t.Fatal(err)
			}
			if report, _, _ := strings.Cut(text, "\n== commits\n"); !strings.Contains(report, tc.want) || strings.Contains(report, plantedSecret) {
				t.Errorf("review --branch report lacks %q or shows the secret:\n%s", tc.want, report)
			}
		})
	}
}

// Each override lets through its own kind alone: a branch with a blocked path and a secret, or a failed scan, takes both
// flags, and the refusal names the ones it takes. The terminal check is asked about what the branch needs, no more.
func TestImportOverridesByKind(t *testing.T) {
	risky, secrets, both := Overrides{Risky: true}, Overrides{Secrets: true}, Overrides{Risky: true, Secrets: true}
	leak := func(sha string) *fakeScanner { return &fakeScanner{out: leakReport(sha)} }
	failed := func(string) *fakeScanner { return &fakeScanner{err: "boom"} }
	clean := func(string) *fakeScanner { return &fakeScanner{out: "[]"} }
	for _, tc := range []struct {
		name    string
		hook    bool // the branch also changes a git hook
		scanner func(sha string) *fakeScanner
		needs   Overrides
	}{
		{"hook and secret", true, leak, both},
		{"hook and failed scan", true, failed, both},
		{"hook", true, clean, risky},
		{"secret", false, leak, secrets},
		{"failed scan", false, failed, secrets},
	} {
		for _, accept := range []Overrides{{}, risky, secrets, both} {
			t.Run(tc.name+" with "+accept.Flags(), func(t *testing.T) {
				host, agent := agentClone(t)
				if tc.hook {
					commitFile(t, agent, ".githooks/pre-commit", "#!/bin/sh\n")
				}
				commitFile(t, agent, "config/prod.env", "key = "+plantedSecret+"\n")
				bundle := filepath.Join(t.TempDir(), "export.bundle")
				gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
				var asked []Overrides
				a := Acceptance{Accept: accept, scanner: tc.scanner(gitT(t, agent, "rev-parse", "HEAD")),
					Override: func(need Overrides, _ string) error { asked = append(asked, need); return nil }}
				var err error
				out := captureStdout(t, func() { err = ImportBundle(host, repo.Slug{S: "s"}, bundle, a, Verification{}) })

				imported := accept == both || accept == tc.needs
				if (err == nil) != imported {
					t.Fatalf("import err = %v, want imported=%v\n%s", err, imported, out)
				}
				if refs := gitT(t, host, "for-each-ref", "refs/agent/"); (refs != "") != imported {
					t.Errorf("refs/agent/* = %q, want imported=%v", refs, imported)
				}
				if imported {
					if !slices.Equal(asked, []Overrides{tc.needs}) {
						t.Errorf("the terminal check was asked about %+v, want %+v once", asked, tc.needs)
					}
					return
				}
				var r sys.Refusal
				if !errors.As(err, &r) || len(asked) != 0 {
					t.Fatalf("err = %v, asked %+v; want a refusal before the terminal check", err, asked)
				}
				if strings.Contains(r.What, "--accept-risky") != tc.needs.Risky || strings.Contains(r.What, "--accept-secrets") != tc.needs.Secrets {
					t.Errorf("refusal %q, want it to name %s only", r.What, tc.needs.Flags())
				}
			})
		}
	}
}

// A finding in a file a merge takes unchanged from the host's history is the owner's; under another commit or path it
// is the session's.
func TestSecretFindingInAFileTakenFromTheHostIsDropped(t *testing.T) {
	t.Parallel()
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
	scanner := &fakeScanner{out: "[" + finding("testdata/key.txt", merge) + "," + finding("testdata/key.txt", own) + "," +
		finding("a.go", merge) + "]"}
	r, err := readBranch(host, heads[0], "main", Acceptance{scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	want := []SecretFinding{
		{Rule: "aws-access-token", File: "testdata/key.txt", Commit: own, Line: 1},
		{Rule: "aws-access-token", File: "a.go", Commit: merge, Line: 1},
	}
	if !slices.Equal(r.secrets.findings, want) {
		t.Errorf("findings = %+v, want %+v", r.secrets.findings, want)
	}
}

// The real gitleaks, when installed: a planted key is found in the imported commit and in a merge that adds it,
// although the agent allowlisted it every way the repo can (.gitleaks.toml, .gitleaksignore, gitleaks:allow);
// the range before it is clean.
func TestGitleaksFindsPlantedSecret(t *testing.T) {
	t.Parallel()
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
		files = append(files, f.File+"@"+f.Commit)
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

// The real gitleaks, when installed: a registry proxy or credential URL a session wrote into a lockfile is a finding, on
// either route's address, so the import stops before a lock that works only in a session reaches the host (#243).
func TestGitleaksFindsRegistryProxyURL(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks not installed")
	}
	host, agent := agentClone(t)
	base := gitT(t, host, "rev-parse", "HEAD")
	commitFile(t, agent, "uv.lock", "source = { registry = \"http://emu-goproxy:3150/pypi/simple/\" }\n")
	commitFile(t, agent, ".npmrc", "registry=http://127.0.0.1:3131/npm/\n")
	commitFile(t, agent, "maven-wrapper.properties", "distributionUrl=http://emu-goproxy:3150/maven/central/org/apache/maven/x.zip\n")
	commitFile(t, agent, "pylock.toml", "url = \"http://emu-app-1a2b3c-7-keys:8080/cred/wheels/files/x.whl\"\n")
	commitFile(t, agent, "requirements.txt", "--extra-index-url http://127.0.0.1:3129/cred/wheels/simple/\n")
	for _, lock := range []string{"package-lock.json", "pnpm-lock.yaml", "yarn.lock"} {
		commitFile(t, agent, lock, "resolved \"http://127.0.0.1:3131/npm/x/-/x-1.0.0.tgz\"\n")
	}
	commitFile(t, agent, "ok.txt", "https://pypi.org/simple http://127.0.0.1:3131/elsewhere\n")
	head := gitT(t, agent, "rev-parse", "HEAD")
	gitT(t, host, "fetch", "-q", agent, "main:refs/agent/s/main")
	s := scanSecrets(execRunner{name: "gitleaks"}, host, base+".."+head)
	var files []string
	for _, f := range s.findings {
		if f.Rule == "emu-registry-proxy-url" {
			files = append(files, f.File)
		}
	}
	slices.Sort(files)
	if s.state != scanDone || !slices.Equal(files, []string{".npmrc", "maven-wrapper.properties", "package-lock.json",
		"pnpm-lock.yaml", "pylock.toml", "requirements.txt", "uv.lock", "yarn.lock"}) {
		t.Errorf("scan %+v: proxy URL findings in %q, want the eight files with one", s, files)
	}
}

func TestScanTextUsesEmuConfigAndReportsRuleAndLine(t *testing.T) {
	t.Parallel()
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

// With the real gitleaks: a secret is found under every name it has, whatever the host's git config, and the finding
// names the whole path and the commit.
func TestScanCannotBeSidestepped(t *testing.T) {
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks is not installed")
	}
	secret := "token = \"ghp_" + "x7Kq2LmN9pRsT4vWyZ1aB3cD5eF6gH8jK0Lm\"\n"
	plain := func(file string, config ...string) func(t *testing.T, host, agent string) {
		return func(t *testing.T, host, agent string) {
			for _, kv := range config {
				k, v, _ := strings.Cut(kv, "=")
				gitT(t, host, "config", k, v)
			}
			commitFile(t, agent, file, secret)
		}
	}
	for name, tc := range map[string]struct {
		setup func(t *testing.T, host, agent string)
		file  string // named in the report with the commit that added it; "" when only the block is checked
	}{
		"renamed": {setup: func(t *testing.T, _, agent string) {
			commitFile(t, agent, "logo.svg", secret)
			gitT(t, agent, "mv", "logo.svg", "conf.py")
			gitT(t, agent, "commit", "-qm", "rename")
		}},
		"backslash":     {setup: plain(`conf\`)},
		"color.ui":      {setup: plain("conf.py", "color.ui=always"), file: "conf.py"},
		"color.diff":    {setup: plain("conf.py", "color.diff=always"), file: "conf.py"},
		"format.pretty": {setup: plain("src/conf.py", "format.pretty=oneline"), file: "src/conf.py"},
		"diff.noprefix": {setup: plain("src/conf.py", "diff.noprefix=true"), file: "src/conf.py"},
		"log.date":      {setup: plain("conf.py", "log.date=relative"), file: "conf.py"},
		"log.abbrev":    {setup: plain("conf.py", "log.abbrevCommit=true"), file: "conf.py"},
		"root commit": {setup: func(t *testing.T, host, agent string) {
			gitT(t, host, "config", "log.showRoot", "false")
			gitT(t, agent, "checkout", "-q", "--orphan", "fresh")
			gitT(t, agent, "rm", "-rqf", ".")
			commitFile(t, agent, "conf.py", secret)
		}, file: "conf.py"},
	} {
		t.Run(name, func(t *testing.T) {
			host, agent := agentClone(t)
			useScanner(t, execRunner{name: "gitleaks"})
			tc.setup(t, host, agent)
			sha := gitT(t, agent, "rev-parse", "HEAD")
			bundle := filepath.Join(t.TempDir(), "export.bundle")
			gitT(t, agent, "bundle", "create", "-q", bundle, "--branches")
			out, err := importInto(t, host, bundle, Acceptance{})
			if err == nil {
				t.Fatalf("imported:\n%s", out)
			}
			if tc.file != "" && (!strings.Contains(out, " "+tc.file+":1  ") || !strings.Contains(out, "commit "+sha[:12])) {
				t.Errorf("report does not name %s and commit %s:\n%s", tc.file, sha[:12], out)
			}
		})
	}
}

// A deleted file named with a trailing backslash makes gitleaks give a later finding another commit's name. A merge
// that took the file from the host must not take such a finding with it.
func TestMisnamedFindingIsNotDroppedAsTaken(t *testing.T) {
	t.Parallel()
	report := `[{"RuleID":"r","StartLine":1,"File":"z","Commit":"c1"}]`
	scanner := &fakeScanner{out: report}
	r := initRepo(t)
	taken := map[commitPath]bool{{"c1", "z"}: true}
	if s := scanBranch(scanner, r, "a..b", nil, taken); len(s.findings) != 0 {
		t.Errorf("taken finding kept: %+v", s)
	}
	deleted := []commitChange{{"c2", change{path: `x\`, oldMode: 0o100644}}}
	if s := scanBranch(scanner, r, "a..b", deleted, taken); len(s.findings) != 1 || s.state != scanDone {
		t.Errorf("scan = %+v, want the finding kept", s)
	}
	added := []commitChange{{"c2", change{path: `y\`, newMode: 0o100644}}}
	s := scanBranch(scanner, r, "a..b", added, taken)
	if s.state != scanFailed || len(s.findings) != 1 || !strings.Contains(s.String(), `ends in a backslash: y\`) ||
		!strings.Contains(s.String(), "z:1  r  commit c1") {
		t.Errorf("scan = %+v\n%s", s, s)
	}
}

func TestUnscannedPath(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		c    change
		want string
	}{
		{"added", change{path: `a/conf\`, newMode: 0o100644}, `a/conf\`},
		{"changed", change{path: `conf\`, oldMode: 0o100644, newMode: 0o100755}, `conf\`},
		{"deleted", change{path: `conf\`, oldMode: 0o100644}, ""},
		{"inside the name", change{path: `co\nf`, newMode: 0o100644}, ""},
	} {
		if got := unscannedPath([]commitChange{{"c", tc.c}}); got != tc.want {
			t.Errorf("%s: unscannedPath = %q, want %q", tc.name, got, tc.want)
		}
	}
}
