package importer

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// scanRunner runs the secret scanner binary. execRunner is the real one; tests substitute a fake.
type scanRunner interface {
	installed() bool
	// run runs the scanner with args, env added to the host environment, and returns its stdout and stderr.
	run(args, env []string) (stdout, stderr []byte, err error)
	// identity names the scanner binary and its version, so that a result kept for one is not used for another; "" when
	// it cannot be named (not installed included), and then no result is kept.
	identity() string
}

type execRunner struct{ name string }

func (r execRunner) installed() bool {
	_, err := exec.LookPath(r.name)
	return err == nil
}

// scannerVersions is `<name> version` by the stamp of the binary that printed it, so it runs once per process and binary.
var (
	scannerVersions   = map[string]string{}
	scannerVersionsMu sync.Mutex
)

func (r execRunner) identity() string {
	path, err := exec.LookPath(r.name)
	if err != nil {
		return ""
	}
	stamp := fileStamp(path)
	if stamp == "" {
		return ""
	}
	scannerVersionsMu.Lock()
	defer scannerVersionsMu.Unlock()
	v, ok := scannerVersions[stamp]
	if !ok {
		out, _, err := r.run([]string{"version"}, nil)
		if v = strings.TrimSpace(string(out)); err != nil || v == "" {
			return ""
		}
		scannerVersions[stamp] = v
	}
	return stamp + "|" + v
}

func (r execRunner) run(args, env []string) ([]byte, []byte, error) {
	ctx, cancel := repoContext()
	defer cancel()
	cmd := exec.CommandContext(ctx, r.name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = waitDelay
	var out, errb cappedBuffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = sys.Errorf("%s timed out after %s", r.name, repopkg.GitTimeout)
	} else if err == nil && (out.over || errb.over) {
		err = sys.Errorf("%s wrote more than %s", r.name, sys.Size(maxScanOutput))
	}
	return out.b.Bytes(), errb.b.Bytes(), err
}

// maxScanOutput bounds what the scanner may write to each of stdout and stderr.
const maxScanOutput = 64 << 20

// cappedBuffer keeps the first maxScanOutput bytes written and drops the rest, remembering that it did.
type cappedBuffer struct {
	b    bytes.Buffer
	over bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := maxScanOutput - c.b.Len(); len(p) > room {
		c.over = true
		c.b.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return c.b.Write(p)
}

// secretScanner scans every imported branch, in emu import and emu review.
var secretScanner scanRunner = execRunner{name: "gitleaks"}

// gitleaksRules are gitleaks' default rules without their path exemptions (ci/secrets/rules.sh, DECISIONS D-840).
//
//go:embed gitleaks.toml
var gitleaksRules string

// gitleaksConfig is the only rule set the scan uses: gitleaksRules plus one rule of emu's own. It does not extend the
// defaults in the host's gitleaks, whose path exemptions no config can remove. Passing it with --config keeps a
// .gitleaks.toml in the repo from allowlisting anything. The extra rule
// finds the URL of a dev session's registry proxy (driver.RegistryEnv, #243) or of a credential at its key forwarder
// (driver.CredentialEnv) in any file: a lockfile or config the
// session wrote with it breaks outside the session, as uv.lock would without the session's clean filter.
var gitleaksConfig = gitleaksRules + "\n[[rules]]\nid = \"emu-registry-proxy-url\"\n" +
	"description = \"a URL of a session's registry proxy or key forwarder, which works only inside the session\"\n" +
	"regex = '''(?:emu-goproxy:3150|127\\.0\\.0\\.1:3131)/(?:npm|pypi|crates|maven|rubygems|nuget)/|(?:-keys:8080|127\\.0\\.0\\.1:3129)/cred/'''\n"

// gitleaksGitEnv is added to the environment of the git that gitleaks runs: the repository is gitDir, with no hook
// and no fsmonitor. The host's config can neither leave out a root commit's diff nor write names unquoted.
func gitleaksGitEnv(gitDir string) []string {
	return []string{
		"GIT_DIR=" + gitDir,
		"GIT_CONFIG_COUNT=4",
		"GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/dev/null",
		"GIT_CONFIG_KEY_1=core.fsmonitor", "GIT_CONFIG_VALUE_1=false",
		"GIT_CONFIG_KEY_2=log.showRoot", "GIT_CONFIG_VALUE_2=true",
		"GIT_CONFIG_KEY_3=core.quotePath", "GIT_CONFIG_VALUE_3=true",
	}
}

// gitleaksArgs scans the commits of revs (a `git log` range of SHAs) for secrets. The agent controls the commits,
// and a merged one can put files in the work tree, so nothing in the repo may weaken the scan: gitleaks runs in
// emu's own directory cfgDir (it reads .gitleaks.toml and .gitleaksignore from the directory it scans, and the
// repository comes from GIT_DIR), with emu's config, `gitleaks:allow` comments ignored, and the diff without
// textconv or external drivers. Merge commits are diffed against their first parent so that content added in a
// merge is seen. Renames are off, so a file is scanned under every name it has. gitleaks parses git's patch and
// passes over what it cannot read, so each option the host's color.*, log.*, diff.* and format.pretty settings could
// change the patch or its commit headers by is set here: the output format, the prefixes, the full commit name, the
// date and submodules.
// Findings exit 0, so any non-zero exit is a failure; secrets are redacted in the report.
func gitleaksArgs(revs, cfgDir string) []string {
	return []string{"git", "--no-banner", "--no-color", "--log-level", "error",
		"--config", filepath.Join(cfgDir, "gitleaks.toml"), "--gitleaks-ignore-path", cfgDir, "--ignore-gitleaks-allow",
		"--redact", "--exit-code", "0", "--report-format", "json", "--report-path", "-",
		"--log-opts", "--text --no-textconv --no-ext-diff --no-color --no-renames --no-show-signature --no-decorate " +
			"--no-abbrev-commit --date=default --format=medium --submodule=short --inter-hunk-context=0 " +
			"--src-prefix=a/ --dst-prefix=b/ --diff-merges=first-parent " + revs, cfgDir}
}

type scanState int

const (
	scanNotRun scanState = iota
	scanDone
	scanSkipped // the scanner is not installed
	scanFailed
)

// secretScan is the result of scanning one branch's imported commits.
type secretScan struct {
	state        scanState
	failure      string // scanFailed: why
	findings     []SecretFinding
	acknowledged []SecretFinding // those of a finished scan the host policy's acknowledged_secrets lists
}

// blocks reports whether the scan stops the import without --accept-secrets: a finding the host policy does not
// acknowledge, or a scan that failed.
// An agent can make a scan fail as easily as it can hide a secret, so a failure is treated like a finding.
func (s secretScan) blocks() bool {
	return s.state == scanFailed || len(s.findings) > 0
}

// listable reports whether acknowledged_secrets can hold every finding of s, so that s would no longer block.
func (s secretScan) listable() bool {
	return s.state == scanDone && !slices.ContainsFunc(s.findings, func(f SecretFinding) bool { return f.fingerprint() == "" })
}

func (s secretScan) String() string {
	switch s.state {
	case scanSkipped:
		return "   secret scan skipped: gitleaks not installed\n"
	case scanFailed:
		return "   SECRET SCAN FAILED (gitleaks): " + sys.SanitizeLine(s.failure) + "\n" + s.findingLines()
	case scanDone:
		if len(s.findings)+len(s.acknowledged) == 0 {
			return "   secret scan: clean (gitleaks)\n"
		}
		text := s.findingLines()
		if text == "" {
			text = "   secret scan: no open finding (gitleaks)\n"
		}
		if n := len(s.acknowledged); n > 0 {
			text += fmt.Sprintf("   secret findings acknowledged by host policy (acknowledged_secrets): %d\n", n)
		}
		return text + AcknowledgeText(s.findings)
	}
	return ""
}

// findingLines is the report's list of the findings, "" when there are none.
func (s secretScan) findingLines() string {
	if len(s.findings) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("   SECRETS (gitleaks; values not shown; a pushed secret stays in the history):\n")
	for _, f := range s.findings {
		b.WriteString("     " + f.String() + "\n")
	}
	return b.String()
}

// endsInBackslash reports a name gitleaks cannot read: git quotes it, and gitleaks' parser takes the closing quote for
// an escaped one and passes over the file without an error.
func endsInBackslash(path string) bool { return strings.HasSuffix(path, `\`) }

// unscannedPath is the first path log adds or changes that gitleaks cannot read, or "".
func unscannedPath(log []commitChange) string {
	for _, c := range log {
		if c.newMode != 0 && endsInBackslash(c.path) {
			return c.path
		}
	}
	return ""
}

// scanBranch scans the commits of revs for secrets. hist and taken are branchHistory's: findings in what a merge took
// from the host are dropped, and a change gitleaks cannot read fails the scan. A file header it cannot read, a deleted
// file's included, also costs it the commit header before it, so a later finding can name another commit: with such a
// name in the range no finding is dropped, and none can be acknowledged.
func scanBranch(scanner scanRunner, repo, revs string, hist []commitChange, taken map[commitPath]bool) secretScan {
	s := scanSecrets(scanner, repo, revs)
	misnamed := slices.ContainsFunc(hist, func(c commitChange) bool { return endsInBackslash(c.path) })
	for p := range taken {
		misnamed = misnamed || endsInBackslash(p.path)
	}
	if !misnamed {
		s = s.without(taken)
	}
	for i := range s.findings {
		s.findings[i].NoAck = misnamed
	}
	if p := unscannedPath(hist); p != "" && s.state == scanDone {
		s.state, s.failure = scanFailed, "gitleaks cannot read a file whose name ends in a backslash: "+p
	}
	return s
}

// scanSecrets runs r over the commits of revs in repo.
func scanSecrets(r scanRunner, repo, revs string) secretScan {
	if !r.installed() {
		return secretScan{state: scanSkipped}
	}
	out, failure := gitleaksReport(r, repo, revs)
	if failure != "" {
		return secretScan{state: scanFailed, failure: failure}
	}
	return parseGitleaksReport(out)
}

// gitleaksReport is the JSON report of r over the commits of revs in repo, or why the scan failed. env is added to the
// environment of the git it runs.
func gitleaksReport(r scanRunner, repo, revs string, env ...string) (out []byte, failure string) {
	gitDir, err := repopkg.Git(context.Background(), repo, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return nil, "cannot find the git directory of " + repo
	}
	cfgDir, err := os.MkdirTemp("", "emu-gitleaks-")
	if err != nil {
		return nil, err.Error()
	}
	defer func() { _ = os.RemoveAll(cfgDir) }()
	if err := os.WriteFile(filepath.Join(cfgDir, "gitleaks.toml"), []byte(gitleaksConfig), 0o600); err != nil {
		return nil, err.Error()
	}
	out, errOut, err := r.run(gitleaksArgs(revs, cfgDir), append(gitleaksGitEnv(strings.TrimSpace(gitDir)), env...))
	// gitleaks exits 0 with an empty report when git fails, logging the error: stderr output is a failure too.
	if msg := strings.TrimSpace(string(errOut)); err != nil || msg != "" {
		if msg == "" {
			msg = err.Error()
		}
		first, _, _ := strings.Cut(msg, "\n")
		return nil, first
	}
	return out, ""
}

// leak is what emu reads of one finding in a gitleaks JSON report: never the value.
type leak struct {
	RuleID, File, Commit string
	StartLine, EndLine   int
}

func (l leak) finding() SecretFinding {
	return SecretFinding{Rule: l.RuleID, File: l.File, Commit: l.Commit, Line: l.StartLine}
}

func parseLeaks(out []byte) ([]leak, error) {
	var ls []leak
	if err := json.Unmarshal(out, &ls); err != nil {
		return nil, fmt.Errorf("unreadable report: %w", err)
	}
	return ls, nil
}

// parseGitleaksReport reads a gitleaks JSON report. Only the rule, file, line and commit are kept.
func parseGitleaksReport(out []byte) secretScan {
	ls, err := parseLeaks(out)
	if err != nil {
		return secretScan{state: scanFailed, failure: err.Error()}
	}
	s := secretScan{state: scanDone}
	for _, l := range ls {
		s.findings = append(s.findings, l.finding())
	}
	return s
}

// TextFinding is one secret gitleaks found in a text: the rule and the line, never the value.
type TextFinding struct {
	Rule string
	Line int
}

// TextScan is the result of scanning one text. Skipped: gitleaks is not installed. Failure: the scan could not run
// or its report could not be read; the caller treats that like a finding.
type TextScan struct {
	Skipped  bool
	Failure  string
	Findings []TextFinding
}

// ScanText scans text (a draft's title and body) with the same config and flags as imported commits: emu's own rule
// set, `gitleaks:allow` ignored, secrets redacted. The text goes to a file in a fresh 0700 temp directory of emu's
// that holds nothing else, so no ignore file can weaken the scan.
func ScanText(text string) TextScan { return scanText(secretScanner, text) }

func scanText(r scanRunner, text string) TextScan {
	if !r.installed() {
		return TextScan{Skipped: true}
	}
	dir, err := os.MkdirTemp("", "emu-gitleaks-")
	if err != nil {
		return TextScan{Failure: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	_, s := scanDir(r, dir, func(src string) error {
		return os.WriteFile(filepath.Join(src, "draft.txt"), []byte(text), 0o600)
	})
	if s.state == scanFailed {
		return TextScan{Failure: s.failure}
	}
	res := TextScan{}
	for _, f := range s.findings {
		res.Findings = append(res.Findings, TextFinding{Rule: f.Rule, Line: f.Line})
	}
	return res
}

// scanDir runs r over the files fill writes below src, which scanDir makes in the empty private directory dir. The
// findings name files below src.
func scanDir(r scanRunner, dir string, fill func(src string) error) (src string, s secretScan) {
	failed := func(why string) (string, secretScan) { return src, secretScan{state: scanFailed, failure: why} }
	cfgDir := filepath.Join(dir, "cfg")
	src = filepath.Join(dir, "src")
	for _, d := range []string{cfgDir, src} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return failed(err.Error())
		}
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "gitleaks.toml"), []byte(gitleaksConfig), 0o600); err != nil {
		return failed(err.Error())
	}
	if err := fill(src); err != nil {
		return failed(err.Error())
	}
	out, errOut, err := r.run(gitleaksDirArgs(src, cfgDir), nil)
	if msg := strings.TrimSpace(string(errOut)); err != nil || msg != "" {
		if msg == "" {
			msg = err.Error()
		}
		first, _, _ := strings.Cut(msg, "\n")
		return failed(first)
	}
	return src, parseGitleaksReport(out)
}

// gitleaksDirArgs scans the files below src with emu's config in cfgDir and the flags gitleaksArgs sets.
func gitleaksDirArgs(src, cfgDir string) []string {
	return []string{"dir", "--no-banner", "--no-color", "--log-level", "error",
		"--config", filepath.Join(cfgDir, "gitleaks.toml"), "--gitleaks-ignore-path", cfgDir, "--ignore-gitleaks-allow",
		"--redact", "--exit-code", "0", "--report-format", "json", "--report-path", "-", src}
}
