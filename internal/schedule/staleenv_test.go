package schedule

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

// fakeEndpoint stands for Docker's config: the current context reaches current, colima reaches colima.sock, and
// nothing else exists. A host answers for itself.
func fakeEndpoint(current string) func(host, dockerContext string) (string, error) {
	return func(host, dockerContext string) (string, error) {
		switch {
		case host != "":
			return host, nil
		case dockerContext == "":
			return current, nil
		case dockerContext == "colima":
			return "unix:///colima.sock", nil
		}
		return "", errors.New("context " + dockerContext + " not found")
	}
}

// capturedWith is the environment launchd reads back from a job plist that captured env.
func capturedWith(t *testing.T, env ...string) map[string]string {
	t.Helper()
	j := Job{Label: Label("n"), Argv: []string{"/bin/emu"}, When: When{Every: sys.Timeout(3600e9)}, Path: "/bin", Env: env, Log: "/l"}
	captured, err := plistEnv([]byte(j.plist()))
	if err != nil {
		t.Fatal(err)
	}
	return captured
}

// The effective docker endpoint and EMU_* values decide, not the text of the shell's variables.
func TestStaleEnvComparesEffectiveValues(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, "s")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	defState := filepath.Join(home, ".local", "state", "emu")
	if err := os.MkdirAll(defState, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		plist   []string
		current string
		environ []string
		want    []string
	}{
		"same endpoint, plist host":             {[]string{"DOCKER_HOST=unix:///a.sock"}, "unix:///a.sock", nil, nil},
		"same endpoint, plist context":          {[]string{"DOCKER_CONTEXT=colima"}, "unix:///colima.sock", nil, nil},
		"shell variables do not matter":         {[]string{"DOCKER_CONTEXT=colima"}, "unix:///colima.sock", []string{"DOCKER_HOST=unix:///z.sock", "DOCKER_CONTEXT=other"}, nil},
		"other endpoint, plist host":            {[]string{"DOCKER_HOST=unix:///a.sock"}, "unix:///b.sock", nil, []string{"DOCKER_HOST"}},
		"other endpoint, plist context":         {[]string{"DOCKER_CONTEXT=colima"}, "unix:///a.sock", nil, []string{"DOCKER_CONTEXT"}},
		"context gone":                          {[]string{"DOCKER_CONTEXT=old"}, "unix:///a.sock", nil, []string{"DOCKER_CONTEXT"}},
		"no docker variable follows the config": {nil, "unix:///a.sock", []string{"DOCKER_HOST=unix:///z.sock"}, nil},
		"emu path same":                         {[]string{"EMU_STATE=" + state}, "", []string{"EMU_STATE=" + state}, nil},
		"emu path is the default":               {[]string{"EMU_STATE=" + defState}, "", nil, nil},
		"emu path moved":                        {[]string{"EMU_STATE=" + state}, "", []string{"EMU_STATE=" + defState}, []string{"EMU_STATE"}},
		"emu path unset in plist, set now":      {nil, "", []string{"EMU_CONFIG=/c"}, []string{"EMU_CONFIG"}},
		"emu path missing":                      {[]string{"EMU_TMP=" + filepath.Join(home, "gone")}, "", []string{"EMU_TMP=" + filepath.Join(home, "gone")}, []string{"EMU_TMP"}},
		"all moved":                             {[]string{"DOCKER_HOST=unix:///a.sock", "EMU_STATE=" + state}, "unix:///b.sock", []string{"EMU_STATE=" + defState}, []string{"DOCKER_HOST", "EMU_STATE"}},
	} {
		cur := Effective{Home: home, Environ: tc.environ, Endpoint: fakeEndpoint(tc.current)}
		if got := StaleEnv(capturedWith(t, tc.plist...), cur); !slices.Equal(got, tc.want) {
			t.Errorf("%s: StaleEnv = %v; want %v", name, got, tc.want)
		}
	}
}

func TestStaleEnvEdges(t *testing.T) {
	captured, err := plistEnv([]byte(`<plist><dict><key>Label</key><string>x</string></dict></plist>`))
	if err != nil || len(captured) != 0 {
		t.Errorf("plist without an environment: %v, %v", captured, err)
	}
	cur := Effective{Home: t.TempDir(), Endpoint: fakeEndpoint("unix:///a.sock")}
	if got := StaleEnv(captured, cur); len(got) != 0 {
		t.Errorf("no environment: %v", got)
	}
	if _, err := plistEnv([]byte("<plist><dict><key>EnvironmentVariables</key><dict><key>A</key>")); err == nil {
		t.Error("truncated plist accepted")
	}
	failing := Effective{Home: cur.Home, Endpoint: func(string, string) (string, error) { return "", errors.New("no docker") }}
	if got := StaleEnv(capturedWith(t, "DOCKER_HOST=unix:///a.sock"), failing); len(got) != 0 {
		t.Errorf("unreadable current context is no verdict: %v", got)
	}
}

func TestListNamesStaleEnvironment(t *testing.T) {
	h, _, out := testHost(t)
	h.Endpoint = fakeEndpoint("unix:///a.sock")
	h.Environ = []string{"DOCKER_HOST=unix:///a.sock"}
	if err := Add(h, mustParseAdd(t, "nightly", "--every", "6h", "--yes", "--", "claude")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := List(h, false); err != nil || strings.Contains(out.String(), "stale") {
		t.Fatalf("fresh plist: %v\n%s", err, out)
	}
	h.Environ = []string{"DOCKER_HOST=unix:///other.sock"} // the shell differs, the effective endpoint does not
	out.Reset()
	if err := List(h, false); err != nil || strings.Contains(out.String(), "stale") {
		t.Fatalf("another shell, same effective endpoint: %v\n%s", err, out)
	}
	h.Endpoint = fakeEndpoint("unix:///b.sock") // docker's current context moved
	out.Reset()
	if err := List(h, false); err != nil {
		t.Fatal(err)
	}
	if want := "stale environment: DOCKER_HOST no longer match what emu uses now; to capture them, remove the schedule and 'emu schedule add' it again\n    try: emu schedule rm nightly"; !strings.Contains(out.String(), want) {
		t.Errorf("ls lacks %q:\n%s", want, out)
	}
	out.Reset()
	if err := List(h, true); err != nil || !strings.Contains(out.String(), `"stale_env": [`) {
		t.Errorf("ls --json lacks stale_env: %v\n%s", err, out)
	}
}

func TestPlistProgramIsTheFirstProgramArgument(t *testing.T) {
	j := Job{Label: "com.emu.reap", Argv: []string{"/home/u/.local/bin/emu", "reap"}, When: When{Every: sys.Timeout(10e9)}, Path: "/bin", Env: []string{"EMU_STATE=/s"}, Log: "/l"}
	got, err := PlistProgram([]byte(j.plist()))
	if err != nil || got != "/home/u/.local/bin/emu" {
		t.Fatalf("PlistProgram = %q, %v; want /home/u/.local/bin/emu", got, err)
	}
	if _, err := PlistProgram([]byte(`<plist><dict><key>Label</key><string>x</string></dict></plist>`)); err == nil {
		t.Error("a plist with no ProgramArguments gave no error")
	}
}
