package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/hostprofile"
)

func TestPrepareOMPNativesColdCacheAndUpgrade(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, "natives")
	t.Setenv("PI_NATIVES_DIR", filepath.Join(root, "owner-natives"))
	t.Setenv("ANTHROPIC_API_KEY", "must-not-reach-probe")
	for _, release := range []string{"19.8.2", "19.8.6"} {
		bin := filepath.Join(root, "omp-"+release)
		script := `#!/bin/sh
set -eu
[ -z "${ANTHROPIC_API_KEY:-}" ]
[ "$1" = grep ]
[ -f "$HOME/$3" ]
mkdir -p "$PI_NATIVES_DIR/` + release + `"
cp "$3" "$PI_NATIVES_DIR/` + release + `/addon"
cat "$3"
`
		if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := prepareOMPNatives(bin, cache); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(cache, release, "addon")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(os.Getenv("PI_NATIVES_DIR")); !os.IsNotExist(err) {
		t.Fatalf("shared cache was touched: %v", err)
	}
}

func TestPrepareOMPNativesReportsProbeFailure(t *testing.T) {
	root := t.TempDir()
	bin, cache := filepath.Join(root, "omp"), filepath.Join(root, "natives")
	for _, tc := range []struct{ script, want string }{
		{"echo 'cannot load addon' >&2; exit 7", "cannot load addon"},
		{"echo 'version 19.8.6'", "did not find its probe text"},
	} {
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+tc.script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		err := prepareOMPNatives(bin, cache)
		if err == nil || !strings.Contains(err.Error(), bin) || !strings.Contains(err.Error(), cache) || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("want binary, cache, and %q; got %v", tc.want, err)
		}
	}
}

// Set EMU_TEST_OMP to an absolute installed binary path to test the real loader
// and srt without using the owner's cache or credentials.
func TestPrepareOMPNativesUnderSRT(t *testing.T) {
	bin := os.Getenv("EMU_TEST_OMP")
	if bin == "" {
		t.Skip("set EMU_TEST_OMP to run with an installed omp and srt")
	}
	srt, err := exec.LookPath("srt")
	if err != nil {
		t.Fatal(err)
	}
	scratch, err := os.MkdirTemp("/tmp", "omp-emu-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(scratch) })
	root, err := filepath.EvalSymlinks(scratch)
	if err != nil {
		t.Fatal(err)
	}
	realBin, err := filepath.EvalSymlinks(bin)
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "state")
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "probe.txt"), []byte("confined-addon-ready\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := hostprofile.Generate(hostprofile.OMP, hostprofile.Env{
		Home: root, Repo: repo, Slug: "probe", StateDir: state, TmpDir: filepath.Join(root, "run"),
		ToolBin: bin, ToolReal: realBin, SRT: srt, Front: "/usr/bin/true", Socket: filepath.Join(state, "test.sock"),
	}, hostprofile.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hostprofile.Write(p); err != nil {
		t.Fatal(err)
	}
	cache := p.Env["PI_NATIVES_DIR"]
	if err := prepareOMPNatives(bin, cache); err != nil {
		t.Fatal(err)
	}
	run := func(argv ...string) (string, error) {
		cmd := exec.Command(srt, append([]string{"--settings", p.SRTPath(), "--"}, argv...)...)
		cmd.Dir = repo
		cmd.Env = p.Environ([]string{"HOME=" + root, "PATH=" + os.Getenv("PATH")})
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(bin, "grep", "^confined-.*-ready$", "probe.txt", "--no-gitignore"); err != nil || !strings.Contains(out, "confined-addon-ready") {
		t.Fatalf("confined native load failed: %v\n%s", err, out)
	}
	if out, err := run("/usr/bin/touch", filepath.Join(cache, "write-probe")); err == nil || !strings.Contains(out, "Operation not permitted") {
		t.Fatalf("expected srt to deny cache writes: %v\n%s", err, out)
	}
}
