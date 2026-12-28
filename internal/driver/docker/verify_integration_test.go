//go:build integration

package docker

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/testinstance"
)

// A verify run's HOME is an anonymous volume, removed with the container (#476): the agent user owns it, the entrypoint
// seeds rustup in it, and 1.25 GiB fit in it with 1 GiB of memory. The command prints the volume's directory on the
// engine's disk, which names it.
func TestContainerVerifyHomeIsAThrowawayVolume(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	// No single quote: the command goes into a TOML literal string.
	check := `set -e; test -O "$HOME"; cargo --version >/dev/null; test -d "$RUSTUP_HOME/toolchains"; ` +
		`head -c 1342177280 /dev/zero > "$HOME/fill"; echo "filled=$(stat -c %s "$HOME/fill")"; ` +
		`grep " /home/agent " /proc/self/mountinfo`
	cfg := t.TempDir()
	policy := fmt.Sprintf("[repo.%q]\nmem = \"1g\"\nverify = '%s'\n", repo, check)
	if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_CONFIG", cfg)

	r := run(t, repo, "verify", "--json") // the text report leaves out a passing run's output
	if r.rc != 0 || !strings.Contains(r.out, "filled=1342177280") {
		t.Fatalf("a verify run that writes 1.25 GiB into HOME did not pass (%d)\n%s", r.rc, r.out)
	}
	m := regexp.MustCompile(`/volumes/([0-9a-f]{64})/_data /home/agent `).FindStringSubmatch(r.out)
	if m == nil {
		t.Fatalf("HOME is not an anonymous volume\n%s", r.out)
	}
	left, err := exec.Command("docker", "volume", "ls", "--quiet", "--filter", "name="+m[1]).Output()
	if err != nil || strings.TrimSpace(string(left)) != "" {
		t.Errorf("the run's HOME volume is still there: %q, %v", left, err)
	}
}

// verifyNetworks are the names of the verify runs' networks the tests' instance has.
func verifyNetworks() (string, error) {
	out, err := exec.Command("docker", "network", "ls", "--filter", "name=emu-verify-", "--filter",
		"label=emu.instance.name="+testinstance.Name, "--format", "{{.Name}}").Output()
	return strings.TrimSpace(string(out)), err
}

// The policy's verify command runs against the imported branch's checkout in a container whose only network reaches
// emu's registry proxy (D-181): the proxy answers, with the registry settings a dev session gets plus Hex's and
// rustup's mirrors, while a direct connection, the egress proxy, GitHub, the proxy's GitHub route and a DNS lookup of an
// outside name all fail.
// Its non-zero exit flags the branch in the import summary and in emu review (text and --json), the import still
// writes the ref, and the run's network is gone afterwards.
func TestContainerVerifyReachesOnlyTheRegistryProxy(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c",
		`echo agent > from-agent.txt && git add -A && git commit -qm "from agent"`)
	if r.rc != 0 {
		t.Fatalf("session failed (%d)\n%s", r.rc, r.out)
	}
	// No single quote: the command goes into a TOML literal string.
	check := `test -f from-agent.txt && echo tree=ok; echo "branch=$(git rev-parse --abbrev-ref HEAD) uid=$(id -u)"; ` +
		`echo "mirrors=$HEX_MIRROR $RUSTUP_DIST_SERVER"; ` +
		`echo "registry=$(curl -sS -m 10 -o /dev/null -w "%{http_code}" "${GOPROXY%,direct}/sumdb/sum.golang.org/supported" 2>/dev/null)"; ` +
		`if curl -sS -m 5 -o /dev/null https://1.1.1.1 2>/dev/null; then echo net=open; else echo net=none; fi; ` +
		`if curl -sS -m 5 -o /dev/null http://emu-proxy:3129 2>/dev/null; then echo squid=open; else echo squid=none; fi; ` +
		`if curl -sS -m 5 -o /dev/null https://github.com 2>/dev/null; then echo github=open; else echo github=none; fi; ` +
		`echo "route=$(curl -sS -m 10 -o /dev/null -w "%{http_code}" "${GOPROXY%,direct}/github/octocat/Hello-World/raw/master/README" 2>/dev/null)"; ` +
		`if getent hosts example.com >/dev/null 2>&1; then echo dns=open; else echo dns=none; fi; exit 3`
	cfg := t.TempDir()
	policy := fmt.Sprintf("[repo.%q]\nverify = '%s'\n", repo, check)
	if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_CONFIG", cfg) // the import and review only; newRepo's cleanup runs after it is restored

	imp := run(t, repo, "import")
	if imp.rc != 0 {
		t.Fatalf("a failing verify command blocked the import (%d)\n%s", imp.rc, imp.out)
	}
	slug, err := slugString(repo)
	if err != nil {
		t.Fatal(err)
	}
	sha := gitIn(t, repo, "rev-parse", "refs/agent/"+slug+"/main")
	for _, want := range []string{"VERIFY FAILED", "exit 3", "| tree=ok", "| branch=main uid=1000",
		"| mirrors=http://emu-goproxy:3150/hex http://emu-goproxy:3150/rustup", "| registry=200",
		"| net=none", "| squid=none", "| github=none", "| route=403", "| dns=none"} {
		if !strings.Contains(imp.out, want) {
			t.Errorf("import summary lacks %q\n%s", want, imp.out)
		}
	}
	for _, reached := range []string{"| net=open", "| squid=open", "| github=open", "| dns=open"} { // the summary also quotes the command, which holds every word
		if strings.Contains(imp.out, reached) {
			t.Errorf("the verify command reached more than the registry proxy (%s)\n%s", reached, imp.out)
		}
	}
	if strings.Contains(imp.out, "dependency fetch failed") {
		t.Errorf("a run with no failed fetch names one\n%s", imp.out)
	}
	if left, err := verifyNetworks(); err != nil || left != "" {
		t.Errorf("verify networks left behind: %q, %v", left, err)
	}

	rev := run(t, repo, "review")
	if rev.rc != 0 || !strings.Contains(rev.out, "VERIFY FAILED") || !strings.Contains(rev.out, "| net=none") {
		t.Errorf("emu review does not flag the branch (%d)\n%s", rev.rc, rev.out)
	}
	js := run(t, repo, "review", "--json")
	var doc importer.ReviewDoc
	if err := json.Unmarshal([]byte(js.out), &doc); err != nil || len(doc.Branches) != 1 {
		t.Fatalf("review --json: %v\n%s", err, js.out)
	}
	v := doc.Branches[0].Verify
	if v.State != "failed" || v.Exit == nil || *v.Exit != 3 || v.Commit != sha || !strings.Contains(v.Output, "net=none") {
		t.Errorf("review --json verify = %+v", v)
	}
}

// verify_report: the verify command writes a JUnit file in the container, the file reaches the host, and its comparison
// with the base's report (the same command run on the branch's base) decides the flag. The command copies a tracked
// results file to the report path and always exits 1, so the exit status alone would flag every branch.
func TestContainerVerifyReportDecidesFlag(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	junit := func(failing ...string) string {
		var b strings.Builder
		b.WriteString(`<testsuite name="s"><testcase classname="c" name="ok"/>`)
		for _, n := range failing {
			fmt.Fprintf(&b, `<testcase classname="c" name=%q><failure message="boom"/></testcase>`, n)
		}
		b.WriteString(`</testsuite>`)
		return b.String()
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("results.xml", junit("A")) // the base fails test A
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-qm", "base results")

	cfg := t.TempDir()
	policy := fmt.Sprintf("[repo.%q]\nverify = 'mkdir -p build && cp results.xml build/junit.xml; exit 1'\nverify_report = 'junit:build/junit.xml'\n", repo)
	if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_CONFIG", cfg)

	review := func() importer.VerifyDoc {
		t.Helper()
		js := run(t, repo, "review", "--json")
		var doc importer.ReviewDoc
		if err := json.Unmarshal([]byte(js.out), &doc); err != nil || len(doc.Branches) != 1 {
			t.Fatalf("review --json: %v\n%s", err, js.out)
		}
		return doc.Branches[0].Verify
	}
	session := func(results string) {
		t.Helper()
		script := fmt.Sprintf("printf %%s '%s' > results.xml && echo n >> note.txt && git add -A && git commit -qm change", results)
		if r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c", script); r.rc != 0 {
			t.Fatalf("session failed (%d)\n%s", r.rc, r.out)
		}
		if imp := run(t, repo, "import"); imp.rc != 0 {
			t.Fatalf("import failed (%d)\n%s", imp.rc, imp.out)
		}
	}

	// The branch still fails A only: the report comparison removes the failing exit's flag.
	session(junit("A"))
	imp := review()
	b := imp.Baseline
	if b == nil || !b.Compared || b.Regressed || len(b.New) != 0 || len(b.Unchanged) != 1 || !strings.Contains(b.Unchanged[0], "A") || b.BranchTests != 2 || b.BaseTests != 2 {
		t.Errorf("same failure as the base: baseline = %+v", b)
	}
	if out := run(t, repo, "review").out; strings.Contains(out, "VERIFY FAILED") {
		t.Errorf("a branch failing only the base's test is flagged\n%s", out)
	}

	// The branch adds failing B: flagged.
	session(junit("A", "B"))
	imp = review()
	b = imp.Baseline
	if b == nil || !b.Compared || !b.Regressed || len(b.New) != 1 || !strings.Contains(b.New[0], "B") {
		t.Errorf("new failure B: baseline = %+v", b)
	}
	if out := run(t, repo, "review").out; !strings.Contains(out, "VERIFY FAILED") {
		t.Errorf("a branch with a new failing test is not flagged\n%s", out)
	}
}

// verify_allow (D-191): the run reaches the hosts the policy lists through emu's proxy, on the dev listener, beside the
// registry proxy, and nothing else: an unlisted host (GitHub) is refused by the proxy, a direct connection fails, and
// the report names the hosts. The run's network and its entry of per-session hosts are gone afterwards.
func TestContainerVerifyReachesItsAllowedHosts(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	r := run(t, repo, "run", "--timeout", "5m", "shell", "--", "bash", "-c",
		`echo agent > from-agent.txt && git add -A && git commit -qm "from agent"`)
	if r.rc != 0 {
		t.Fatalf("session failed (%d)\n%s", r.rc, r.out)
	}
	check := `echo "allowed=$(curl -sS -m 20 -o /dev/null -w "%{http_code}" https://example.com 2>/dev/null)"; ` +
		`if curl -sS -m 10 -o /dev/null https://github.com 2>/dev/null; then echo github=open; else echo github=none; fi; ` +
		`if curl -sS -m 5 --noproxy "*" -o /dev/null https://1.1.1.1 2>/dev/null; then echo net=open; else echo net=none; fi; ` +
		`echo "registry=$(curl -sS -m 10 -o /dev/null -w "%{http_code}" "${GOPROXY%,direct}/sumdb/sum.golang.org/supported" 2>/dev/null)"; exit 3` // a failed run prints its output
	cfg := t.TempDir()
	policy := fmt.Sprintf("[repo.%q]\nverify = '%s'\nverify_allow = [\"example.com\"]\n", repo, check)
	if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_CONFIG", cfg)

	imp := run(t, repo, "import")
	if imp.rc != 0 {
		t.Fatalf("import failed (%d)\n%s", imp.rc, imp.out)
	}
	for _, want := range []string{"VERIFY FAILED", "exit 3", "also reaching example.com", "| allowed=200", "| github=none", "| net=none", "| registry=200"} {
		if !strings.Contains(imp.out, want) {
			t.Errorf("import summary lacks %q\n%s", want, imp.out)
		}
	}
	if strings.Contains(imp.out, "| github=open") || strings.Contains(imp.out, "| net=open") {
		t.Errorf("the verify command reached more than its allowed hosts and the registry proxy\n%s", imp.out)
	}
	if left, err := verifyNetworks(); err != nil || left != "" {
		t.Errorf("verify networks left behind: %q, %v", left, err)
	}
	js := run(t, repo, "review", "--json")
	if !strings.Contains(js.out, `"hosts"`) || !strings.Contains(js.out, "example.com") {
		t.Errorf("review --json does not name the run's hosts\n%s", js.out)
	}
}

// A verify run that takes Docker's disk below the repo's min_free is killed and reported as not run (#483). The floor
// is 1 GiB under the free space, and the command writes 8 GiB into /work in steps a second apart (see checkDiskFloor).
func TestContainerVerifyStopsAtTheDiskFloor(t *testing.T) {
	needContainerRoute(t)
	repo := newRepo(t, "go.mod")
	testinstance.QuietDisk(t)
	free, err := dockerDisk(config.EnvOr("EMU_IMAGE", "emu:latest")).Free()
	if err != nil {
		t.Fatal(err)
	}
	if free < 16*sys.GiB {
		t.Fatalf("only %s free on Docker's disk; the test may write 8 GiB and needs 16 GiB free", free)
	}
	// No single quote: the command goes into a TOML literal string.
	check := `for i in $(seq 32); do dd if=/dev/zero of=/work/fill bs=1048576 count=256 oflag=append conv=notrunc 2>/dev/null; sleep 1; done`
	cfg := t.TempDir()
	policy := fmt.Sprintf("[repo.%q]\nmin_free = %q\nverify = '%s'\n", repo, (free - sys.GiB).String(), check)
	if err := os.WriteFile(filepath.Join(cfg, "policy.toml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMU_CONFIG", cfg)

	if r := run(t, repo, "verify", "--json"); !strings.Contains(r.out, "below the min_free floor") {
		t.Errorf("the run was not reported as stopped at the floor (%d)\n%s", r.rc, r.out)
	}
}
