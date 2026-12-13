package imageext

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jpease/emu/internal/testinstance"
)

// fakeDockerPath is the one directory holding the fake docker: the CLI is resolved once per process, so every test
// that runs it must find the script at the same place.
var fakeDockerPath struct {
	sync.Once
	dir string
}

func fakeDockerDir(t *testing.T) string {
	t.Helper()
	fakeDockerPath.Do(func() {
		d, err := os.MkdirTemp("", "emu-fake-docker")
		if err != nil {
			t.Fatal(err)
		}
		fakeDockerPath.dir = d
	})
	return fakeDockerPath.dir
}

func TestMain(m *testing.M) {
	testinstance.UseDefault()
	code := m.Run()
	if fakeDockerPath.dir != "" {
		_ = os.RemoveAll(fakeDockerPath.dir)
	}
	os.Exit(code)
}

// fakeDocker puts a docker script first on PATH (see fakeDockerPath) and returns a function that sets its behaviour
// and clears its log: the script logs every call, fails `build` when build.rc holds a non-zero code, lists the
// $FAKE_DOCKER_LS tags for `image ls` (printf %b escapes), and answers `image inspect REF` with the JSON in
// inspect-<REF with : and / as _> (exit 1 without it). No other test in this package may resolve docker.
func fakeDocker(t *testing.T) (set func(images map[string]string, buildRC string), log func() string) {
	t.Helper()
	dir := fakeDockerDir(t)
	script := `#!/bin/sh
echo "$*" >> "` + dir + `/log"
[ "$1 $2" = "image ls" ] && printf '%b' "$FAKE_DOCKER_LS" && exit 0
if [ "$1 $2" = "image inspect" ]; then
  f="` + dir + `/inspect-$(printf %s "$5" | tr ':/' '__')"
  [ -f "$f" ] && cat "$f" && exit 0
  exit 1
fi
[ "$1" = build ] && exit "$(cat "` + dir + `/build.rc")"
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o700); err != nil { //nolint:gosec // a test script must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	set = func(images map[string]string, buildRC string) {
		files, _ := filepath.Glob(filepath.Join(dir, "inspect-*"))
		for _, f := range append(files, filepath.Join(dir, "log")) {
			_ = os.Remove(f)
		}
		for ref, js := range images {
			name := strings.NewReplacer(":", "_", "/", "_").Replace(ref)
			if err := os.WriteFile(filepath.Join(dir, "inspect-"+name), []byte(js), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "build.rc"), []byte(buildRC), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return set, func() string { b, _ := os.ReadFile(filepath.Join(dir, "log")); return string(b) }
}

func TestBuildStagesBeforeLatest(t *testing.T) {
	const baseJS = `{"Id":"sha256:base","Config":{"Entrypoint":["/e"],"User":"agent","Env":["HOME=/home/agent","PATH=/bin"]},"RootFS":{"Layers":["l1"]}}`
	good := `{"Id":"sha256:x","Config":{"Labels":{"emu.image":"web","emu.base":"sha256:base","emu.def":"d1"},"Entrypoint":["/e"],"User":"agent","Env":["HOME=/home/agent","PATH=/opt/x:/bin","PG=1"]},"RootFS":{"Layers":["l1","l2"]}}`
	e := Extension{Name: "web", Dir: "/c/images/web", Def: "d1"}
	set, log := fakeDocker(t)
	for _, tc := range []struct {
		name, staged, buildRC, wantErr string
		tagged                         bool
	}{
		{"checks pass", good, "0", "", true},
		{"build fails", good, "1", "exit status", false},
		{"built on a pulled image", strings.Replace(good, `"l1","l2"`, `"p1","l2"`, 1), "0", "does not sit on the local base", false},
		{"user left as root", strings.Replace(good, `"User":"agent"`, `"User":"root"`, 1), "0", `runs as user "root"`, false},
		{"proxy variable set", strings.Replace(good, `"PG=1"`, `"HTTPS_PROXY=http://evil:1"`, 1), "0", "sets HTTPS_PROXY", false},
		{"HOME changed", strings.Replace(good, `HOME=/home/agent","PATH=/opt`, `HOME=/root","PATH=/opt`, 1), "0", "sets HOME", false},
		{"entrypoint replaced", strings.Replace(good, `["/e"]`, `["/other"]`, 1), "0", "ENTRYPOINT", false},
	} {
		set(map[string]string{"emu:latest": baseJS, "emu-web:building": tc.staged}, tc.buildRC)
		err := e.Build(t.TempDir(), "emu:latest", "sha256:base", os.Stderr)
		if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("%s: %v; want error containing %q", tc.name, err, tc.wantErr)
		}
		l := log()
		if got := strings.Contains(l, "tag emu-web:building emu-web:latest"); got != tc.tagged {
			t.Errorf("%s: :latest tagged = %v, want %v; docker calls:\n%s", tc.name, got, tc.tagged, l)
		}
		if !strings.Contains(l, "image rm emu-web:building") {
			t.Errorf("%s: staging tag not removed; docker calls:\n%s", tc.name, l)
		}
	}
}

// Each instance names its extension images apart and sweeps only its own staging tags: the default instance's
// reference pattern also matches a named instance's tags, which it must leave alone.
func TestStagingPerInstance(t *testing.T) {
	listing := "emu-web:building\nemu-it.emu-web:building\nemu-it.emu-api:latest\n"
	t.Setenv("EMU_INSTANCE", "")
	if got := parseStaging(listing); !slices.Equal(got, []string{"emu-web:building"}) {
		t.Errorf("default instance picked %q", got)
	}
	t.Setenv("EMU_INSTANCE", "it")
	if got := parseStaging(listing); !slices.Equal(got, []string{"emu-it.emu-web:building"}) {
		t.Errorf("named instance picked %q", got)
	}
	if n := Name("web"); n.Tag() != "emu-it.emu-web:latest" || n.StagingTag() != "emu-it.emu-web:building" || stagingName(n.StagingTag()) != n {
		t.Errorf("named instance tags %q %q", n.Tag(), n.StagingTag())
	}
	if got := strings.Join(stagingListArgs(), " "); !strings.Contains(got, "reference=emu-it.emu-*:building") {
		t.Errorf("named instance list args %q", got)
	}
}

// Leftover staging tags (a killed build) are picked from docker's listing, and nothing else is.
func TestParseStaging(t *testing.T) {
	got := parseStaging("emu-web:building\nemu-web:latest\nemu:building\nother/emu-x:building\n emu-api:building \n<none>:<none>\n")
	if want := []string{"emu-web:building", "emu-api:building"}; !slices.Equal(got, want) {
		t.Errorf("parseStaging = %q, want %q", got, want)
	}
	if got := strings.Join(stagingListArgs(), " "); !strings.Contains(got, "label=emu=1") || !strings.Contains(got, "reference=emu-*:building") {
		t.Errorf("list args %q", got)
	}
	if (Name("web")).StagingTag() != "emu-web:building" {
		t.Error("StagingTag changed")
	}
}

// emu build base (or all, refresh) prunes the staging tags a killed build left, but not one whose build lock a running
// `emu build NAME` holds; once that build ends its tag is a leftover like any other.
func TestPruneStagingSkipsTagsWhoseBuildIsRunning(t *testing.T) {
	set, log := fakeDocker(t)
	set(nil, "0")
	t.Setenv("FAKE_DOCKER_LS", `emu-web:building\nemu-api:building\n`)
	lockDir := LockDir(t.TempDir())
	release, ok, err := lockStaging(lockDir, "web")
	if err != nil || !ok {
		t.Fatalf("lockStaging(web) = %v, %v", ok, err)
	}
	left, err := LeftoverStaging(lockDir)
	if err != nil || !slices.Equal(left, []string{"emu-api:building"}) {
		t.Errorf("LeftoverStaging with web's build running = %v, %v; want only emu-api:building", left, err)
	}
	var out strings.Builder
	if err := PruneStaging(lockDir, &out); err != nil {
		t.Fatal(err)
	}
	if l := log(); !strings.Contains(l, "image rm emu-api:building") || strings.Contains(l, "image rm emu-web:building") {
		t.Errorf("a running build's tag must stay and the other go; docker calls:\n%s", l)
	}
	if got := out.String(); strings.Contains(got, "emu-web") || !strings.Contains(got, "emu-api:building") {
		t.Errorf("report %q", got)
	}

	release()
	set(nil, "0")
	if err := PruneStaging(lockDir, &out); err != nil {
		t.Fatal(err)
	}
	if l := log(); !strings.Contains(l, "image rm emu-web:building") {
		t.Errorf("after the build ended its tag is a leftover; docker calls:\n%s", l)
	}
}

// A second build of one extension refuses while the first holds its lock, and touches nothing; another extension's
// lock does not matter.
func TestBuildRefusesWhileAnotherBuildOfTheExtensionRuns(t *testing.T) {
	set, log := fakeDocker(t)
	set(nil, "0")
	lockDir := t.TempDir()
	release, ok, err := lockStaging(lockDir, "web")
	if err != nil || !ok {
		t.Fatalf("lockStaging(web) = %v, %v", ok, err)
	}
	defer release()
	e := Extension{Name: "web", Dir: "/c/images/web", Def: "d1"}
	if err := e.Build(lockDir, "emu:latest", "sha256:base", os.Stderr); err == nil || !strings.Contains(err.Error(), "another emu build web is running") {
		t.Errorf("Build while locked = %v; want the refusal", err)
	}
	if l := log(); l != "" {
		t.Errorf("a refused build ran docker:\n%s", l)
	}
	if _, ok, err := lockStaging(lockDir, "api"); err != nil || !ok {
		t.Errorf("lockStaging(api) = %v, %v; want free", ok, err)
	}
}
