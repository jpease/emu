package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/schedule"
	"github.com/jpease/emu/internal/sys"
)

// recordingAgents records what emu install asks of the scheduler.
type recordingAgents struct {
	calls []string
	job   schedule.Job
}

func (r *recordingAgents) Install(j schedule.Job) error {
	r.calls = append(r.calls, "install")
	r.job = j
	return nil
}
func (r *recordingAgents) Uninstall(l string) error {
	r.calls = append(r.calls, "uninstall "+l)
	return nil
}
func (r *recordingAgents) Loaded(string) bool { return false }
func (r *recordingAgents) Env(string) (map[string]string, error) {
	return nil, os.ErrNotExist
}
func (r *recordingAgents) Definition(l string) string { return "/LaunchAgents/" + l + ".plist" }

// runInstall is emu install on a macOS host whose scheduler is a and whose log directory is /logs.
func runInstall(w io.Writer, a schedule.Agents, srcDir, dstDir, path string, environ []string, dry bool) error {
	return installer{w: w, goos: "darwin", agents: a, srcDir: srcDir, dstDir: dstDir, logDir: "/logs", path: path, environ: environ}.run(dry)
}

// binDir makes a directory holding every file a macOS install copies, each with its own name as content.
func binDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range installFiles("darwin") {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("binary "+f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestInstallCopiesTheBinariesAndLoadsTheReaperAfterUnloadingTheOldOne(t *testing.T) {
	src, dst := binDir(t), filepath.Join(t.TempDir(), ".local", "bin")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "emu"), []byte("old emu"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &recordingAgents{}
	var out bytes.Buffer
	env := []string{"DOCKER_HOST=unix:///d.sock", "EMU_STATE=/s", "EMU_TRACE=1", "HOME=/h", "EMU_PPROF=/p"}
	if err := runInstall(&out, a, src, dst, dst+":/usr/bin", env, false); err != nil {
		t.Fatalf("runInstall: %v", err)
	}
	for _, f := range installFiles("darwin") {
		got, err := os.ReadFile(filepath.Join(dst, f))
		if err != nil || string(got) != "binary "+f {
			t.Errorf("%s = %q, %v", f, got, err)
		}
		if st, _ := os.Stat(filepath.Join(dst, f)); st.Mode().Perm() != 0o755 {
			t.Errorf("%s has mode %v, want 0755 as in the source", f, st.Mode().Perm())
		}
	}
	if want := []string{"uninstall com.emu.reap", "install"}; !slices.Equal(a.calls, want) {
		t.Errorf("scheduler calls = %v, want %v (bootstrap refuses a label that is loaded)", a.calls, want)
	}
	j := a.job
	if !slices.Equal(j.Argv, []string{filepath.Join(dst, "emu"), "reap"}) || j.Label != "com.emu.reap" || !j.RunAtLoad || !j.Interactive {
		t.Errorf("job = %+v", j)
	}
	if want := []string{"EMU_STATE=/s"}; !slices.Equal(j.Env, want) {
		t.Errorf("job env = %v, want %v (the diagnostics switches and the rest of the environment stay out)", j.Env, want)
	}
	if j.Log != "/logs/emu-reap.log" {
		t.Errorf("log = %q", j.Log)
	}
	if strings.Contains(out.String(), "Add ") {
		t.Errorf("PATH holds the directory, yet the output tells to add it:\n%s", out.String())
	}
}

// A key forwarder or MCP gateway binary an earlier emu installed is named for removal and left in place: emu install
// deletes nothing it did not copy (D-511).
func TestInstallNamesRetiredBinaries(t *testing.T) {
	src, dst := binDir(t), t.TempDir()
	old := filepath.Join(dst, "emu-keyproxy")
	if err := os.WriteFile(old, []byte("old forwarder"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runInstall(&out, &recordingAgents{}, src, dst, dst, nil, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "rm "+old) || strings.Contains(out.String(), "emu-mcpgw") {
		t.Errorf("output does not name %s alone for removal:\n%s", old, out.String())
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("emu install removed %s: %v", old, err)
	}
}

func TestInstallFromTheInstalledDirectoryCopiesNothingButReloadsTheReaper(t *testing.T) {
	dir := binDir(t)
	a := &recordingAgents{}
	var out bytes.Buffer
	if err := runInstall(&out, a, dir, dir, "/usr/bin", nil, false); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != len(installFiles("darwin")) {
		t.Errorf("the directory holds %d entries, want %d: no temporary file left behind", len(entries), len(installFiles("darwin")))
	}
	if len(a.calls) != 2 || !strings.Contains(out.String(), "add "+dir+" to PATH") {
		t.Errorf("calls %v, output:\n%s", a.calls, out.String())
	}
}

// The next command after an install depends on whether an emu was there before it.
func TestInstallNamesTheNextCommand(t *testing.T) {
	src, dst := binDir(t), filepath.Join(t.TempDir(), "bin")
	for _, want := range []string{"emu setup", "emu upgrade"} {
		var out bytes.Buffer
		if err := runInstall(&out, &recordingAgents{}, src, dst, dst, nil, false); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(out.String(), "try: "+want+"\n") {
			t.Errorf("the output does not end by naming %s:\n%s", want, out.String())
		}
	}
}

func TestInstallDryRunChangesNothingAndShowsTheAgent(t *testing.T) {
	src, dst := binDir(t), filepath.Join(t.TempDir(), "bin")
	a := &recordingAgents{}
	var out bytes.Buffer
	if err := runInstall(&out, a, src, dst, "/usr/bin", []string{"EMU_STATE=/s"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); err == nil {
		t.Error("a dry run created the destination")
	}
	if len(a.calls) != 0 {
		t.Errorf("a dry run called the scheduler: %v", a.calls)
	}
	for _, want := range []string{"Would copy 7 files", "<string>reap</string>", "<key>RunAtLoad</key>\n\t<true/>", "<key>EMU_STATE</key>", "/LaunchAgents/com.emu.reap.plist"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("dry-run output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "ProcessType") {
		t.Error("the reaper's plist marks it a Background process, which launchd throttles")
	}
}

func TestInstallRefusesBeforeChangingAnythingWhenABinaryIsMissing(t *testing.T) {
	src, dst := binDir(t), filepath.Join(t.TempDir(), "bin")
	if err := os.Remove(filepath.Join(src, "emu-taskctl")); err != nil {
		t.Fatal(err)
	}
	a := &recordingAgents{}
	err := runInstall(&bytes.Buffer{}, a, src, dst, "/usr/bin", nil, false)
	if err == nil || !strings.Contains(err.Error(), "emu-taskctl is missing") {
		t.Fatalf("error = %v, want it to name emu-taskctl", err)
	}
	if _, statErr := os.Stat(dst); statErr == nil || len(a.calls) != 0 {
		t.Errorf("a refused install changed something: dst %v, calls %v", statErr, a.calls)
	}
}

// The reaper's LaunchAgent serves the default instance only: a named instance is refused, naming how to install it.
func TestInstallServesTheDefaultInstanceOnly(t *testing.T) {
	if err := defaultInstanceOnly("emu install", ""); err != nil {
		t.Errorf("default instance: %v", err)
	}
	var r sys.Refusal
	if err := defaultInstanceOnly("emu install", "it"); !errors.As(err, &r) || !strings.Contains(r.What, "EMU_INSTANCE=it") || r.Try != "EMU_INSTANCE= emu install" {
		t.Errorf("named instance: %v, want a refusal naming EMU_INSTANCE and emu install", err)
	}
}

func TestInstallRefusesAnEnvironmentAPropertyListCannotCarry(t *testing.T) {
	src := binDir(t)
	a := &recordingAgents{}
	err := runInstall(&bytes.Buffer{}, a, src, t.TempDir(), "/usr/bin", []string{"EMU_STATE=a\x01b"}, false)
	if err == nil || len(a.calls) != 0 {
		t.Errorf("error %v, calls %v: want a refusal before anything is loaded", err, a.calls)
	}
}

func TestParseInstall(t *testing.T) {
	cmd, err := ParseCommand([]string{"install", "--dry-run"})
	if c, ok := cmd.(installCommand); err != nil || !ok || !c.dryRun {
		t.Errorf("install --dry-run = %#v, %v", cmd, err)
	}
	if cmd, err = ParseCommand([]string{"install"}); err != nil || cmd.(installCommand).dryRun {
		t.Errorf("install = %#v, %v", cmd, err)
	}
	if _, err = ParseCommand([]string{"install", "extra"}); err == nil {
		t.Error("install accepted an operand")
	}
}

// just uninstall removes the files emu install copies and the retired ones an earlier emu did; the lists must not drift
// apart.
func TestInstallFilesAreTheFilesJustUninstallRemoves(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "justfile"))
	if err != nil {
		t.Skipf("no justfile beside the sources: %v", err)
	}
	m := regexp.MustCompile(`(?m)^    for f in (emu[^;]*); do$`).FindAllStringSubmatch(string(data), -1)
	if len(m) == 0 {
		t.Fatal("no `for f in emu ...` loop in the justfile")
	}
	for _, loop := range m {
		if got, want := strings.Fields(loop[1]), slices.Concat(installFiles("darwin"), retiredFiles); !slices.Equal(got, want) {
			t.Errorf("justfile loop lists %v, want installFiles then retiredFiles %v", got, want)
		}
	}
}

// A Linux host gets the binaries a container session needs and no scheduler: emu names the line that schedules emu reap
// and leaves it to the owner. A host that schedules it already is told nothing.
func TestInstallOnLinuxCopiesAndSaysHowToScheduleTheReaper(t *testing.T) {
	src := t.TempDir()
	want := []string{"emu", "emu-taskctl", "emu-precheck-linux-arm64", "emu-precheck-linux-amd64"}
	for _, f := range want {
		if err := os.WriteFile(filepath.Join(src, f), []byte("binary "+f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, scheduled := range []bool{false, true} {
		dst := filepath.Join(t.TempDir(), ".local", "bin")
		var out bytes.Buffer
		i := installer{w: &out, goos: "linux", srcDir: src, dstDir: dst, path: dst,
			reapScheduled: func(context.Context) bool { return scheduled }}
		if err := i.run(true); err != nil || !strings.Contains(out.String(), "Would copy 4 files") {
			t.Errorf("dry run: %v\n%s", err, out.String())
		}
		if _, err := os.Stat(dst); err == nil {
			t.Error("a dry run created the destination")
		}
		out.Reset()
		if err := i.run(false); err != nil {
			t.Fatal(err)
		}
		entries, _ := os.ReadDir(dst)
		var got []string
		for _, e := range entries {
			got = append(got, e.Name())
		}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("installed %v, want %v", got, want)
		}
		if named := strings.Contains(out.String(), reapCronLine); named == scheduled {
			t.Errorf("reaper scheduled %v, yet the output names the crontab line: %v\n%s", scheduled, named, out.String())
		}
	}
}
