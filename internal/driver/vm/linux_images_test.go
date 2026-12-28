package vm

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/sys"
)

// testImageID is an image ID of the shape docker prints, made of one hex digit.
func testImageID(d string) string { return "sha256:" + strings.Repeat(d, 64) }

// goldenWithImages is a golden directory in a fresh vm_dir whose record holds gi.
func goldenWithImages(t *testing.T, gi goldenImages) string {
	t.Helper()
	g := filepath.Join(t.TempDir(), linuxGoldenPrefix+"abcdef012345.bundle")
	if err := os.Mkdir(g, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeGoldenImages(g, gi); err != nil {
		t.Fatal(err)
	}
	return g
}

// A Linux golden is refused for a session (D-412) when it records no session image or one built from other image
// sources than this emu's, naming the command that remakes it; one built from this emu's passes.
func TestCheckGoldenImages(t *testing.T) {
	want, err := dockerdriver.ImageAssets()
	if err != nil {
		t.Fatal(err)
	}
	none := filepath.Join(t.TempDir(), linuxGoldenPrefix+"abcdef012345.bundle")
	if err := checkGoldenImagesFor(none, want); err == nil || !strings.Contains(err.Error(), "holds no session image") || !strings.Contains(err.Error(), "emu vm golden linux") {
		t.Errorf("a golden without a record: %v", err)
	}
	stale := goldenWithImages(t, goldenImages{Base: goldenImage{Ref: "emu:latest", Host: testImageID("1"), Guest: testImageID("2"), Assets: "fedcba9876543210"}})
	err = checkGoldenImagesFor(stale, want)
	if err == nil || !strings.Contains(err.Error(), "assets: image fedcba9876543210, this emu "+want) ||
		sys.RefusalOf(err.Error()).Try != "emu build refresh && emu vm golden linux" {
		t.Errorf("a golden with a stale session image: %v", err)
	}
	good := goldenWithImages(t, goldenImages{Base: goldenImage{Ref: "emu:latest", Host: testImageID("1"), Guest: testImageID("2"), Assets: want}})
	if err := checkGoldenImagesFor(good, want); err != nil {
		t.Errorf("a golden with this emu's session image: %v", err)
	}
	if err := os.WriteFile(linuxGoldenImages(good), []byte(`{"base":{"ref":"emu:latest","guest_id":"latest"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkGoldenImagesFor(good, want); err == nil || !strings.Contains(err.Error(), "without a guest image ID") {
		t.Errorf("a record without a guest image ID: %v", err)
	}
}

// A session's image (D-412): the base's guest ID without an extension; an extension the golden lacks, or one the host
// cannot report, is refused with the build and golden commands; a golden copy that is not the host's image now is
// refused; one built from an earlier definition runs with the container route's note.
func TestSessionImageExtension(t *testing.T) {
	const assets = "0123456789abcdef"
	gi := goldenImages{
		Base:       goldenImage{Ref: "emu:latest", Host: testImageID("1"), Guest: testImageID("2"), Assets: assets},
		Extensions: []goldenImage{{Ref: "emu-web-test:latest", Host: testImageID("3"), Guest: testImageID("4"), Ext: "web-test", Def: "sha256:def"}},
	}
	if id, note, err := sessionImage(gi, "", "", "", ""); id != testImageID("2") || note != "" || err != nil {
		t.Errorf("base: %q %q %v", id, note, err)
	}
	if id, note, err := sessionImage(gi, "web-test", testImageID("3"), assets, "sha256:def"); id != testImageID("4") || note != "" || err != nil {
		t.Errorf("extension: %q %q %v", id, note, err)
	}
	_, _, err := sessionImage(gi, "web-test", "", "", "sha256:def")
	if err == nil || !strings.Contains(err.Error(), "cannot check the golden's emu-web-test:latest") ||
		sys.RefusalOf(err.Error()).Try != "emu build web-test && emu vm golden linux" {
		t.Errorf("extension the host cannot report: %v", err)
	}
	if _, note, err := sessionImage(gi, "web-test", testImageID("3"), assets, "sha256:edited"); err != nil || !strings.Contains(note, "without your edits") {
		t.Errorf("edited extension: %q %v", note, err)
	}
	_, _, err = sessionImage(gi, "web-test", testImageID("5"), assets, "sha256:def")
	if err == nil || sys.RefusalOf(err.Error()).Try != "emu vm golden linux" {
		t.Errorf("extension rebuilt on the host since: %v", err)
	}
	_, _, err = sessionImage(gi, "web-test", testImageID("3"), "fedcba9876543210", "sha256:def")
	if err == nil || sys.RefusalOf(err.Error()).Try != "emu build refresh && emu vm golden linux" {
		t.Errorf("extension built on other image sources: %v", err)
	}
	_, _, err = sessionImage(gi, imageext.Name("audio-rust"), "", "", "")
	if err == nil || sys.RefusalOf(err.Error()).Try != "emu build refresh && emu build audio-rust && emu vm golden linux" {
		t.Errorf("extension not in the golden: %v", err)
	}
	apt := imageext.Apt([]string{"cowsay"}).Name
	_, _, err = sessionImage(gi, apt, "", "", "")
	if err == nil || sys.RefusalOf(err.Error()).Try != "emu build "+string(apt) {
		t.Errorf("an apt list's image not in the golden: %v", err)
	}
}

// printRunner answers every command with its text on stdout.
type printRunner string

func (p printRunner) run(_ context.Context, _ string, _ []string, c cmdIO) error {
	_, err := io.WriteString(c.stdout, string(p))
	return err
}

// The load boot records the guest's ID of every image it loaded, base and extensions, in order, once each image's
// labels are the ones the record names; a count, an ID or a label that is not the record's fails it, so the golden is
// never published holding another image than its record says.
func TestRecordGuestIDs(t *testing.T) {
	record := func() goldenImages {
		return goldenImages{Base: goldenImage{Ref: "emu:latest", Assets: "0123456789abcdef"},
			Extensions: []goldenImage{{Ref: "emu-web-test:latest", Ext: "web-test", Def: "sha256:def", BaseID: testImageID("1")}}}
	}
	base := testImageID("2") + ` {"emu.assets":"0123456789abcdef","org.opencontainers.image.title":"emu session"}` + "\n"
	ext := testImageID("4") + ` {"emu.assets":"0123456789abcdef","emu.image":"web-test","emu.def":"sha256:def","emu.base":"` + testImageID("1") + `"}` + "\n"
	gi := record()
	if err := recordGuestIDs(context.Background(), guest{r: printRunner(base + ext)}, login{}, &gi); err != nil {
		t.Fatal(err)
	}
	if gi.Base.Guest != testImageID("2") || gi.Extensions[0].Guest != testImageID("4") {
		t.Errorf("recorded %+v", gi)
	}
	for name, out := range map[string]string{
		"one image":         base,
		"bad ID":            base + "latest {}\n",
		"other assets":      strings.Replace(base, "0123456789abcdef", "fedcba9876543210", 1) + ext,
		"other definition":  base + strings.Replace(ext, "sha256:def", "sha256:other", 1),
		"other base":        base + strings.Replace(ext, testImageID("1"), testImageID("9"), 1),
		"no labels":         base + testImageID("4") + " null\n",
		"labels unreadable": base + testImageID("4") + " {\n",
	} {
		gi := record()
		if err := recordGuestIDs(context.Background(), guest{r: printRunner(out)}, login{}, &gi); err == nil {
			t.Errorf("%s: guest answer %q accepted", name, out)
		}
	}
	gi = record()
	err := recordGuestIDs(context.Background(), guest{r: printRunner(base + strings.Replace(ext, "sha256:def", "sha256:other", 1))}, login{}, &gi)
	if err == nil || !strings.Contains(err.Error(), `emu-web-test:latest has emu.def="sha256:other", want "sha256:def"`) {
		t.Errorf("a loaded extension of another definition: %v", err)
	}
}

// A golden's name covers its disk archive and the host images loaded into it: another session image makes another
// golden, as another disk size does, the same ones the same name.
func TestLinuxGoldenNameCoversImages(t *testing.T) {
	gi := goldenImages{Base: goldenImage{Ref: "emu:latest", Host: testImageID("1")}}
	a := linuxGoldenName("sha256:"+strings.Repeat("a", 64), gi, 32)
	if !linuxGoldenPattern.MatchString(a) || a != "linux-golden-c3608847ce05.bundle" {
		t.Errorf("name %q; the default size keeps the name it had before the size counted", a)
	}
	other := gi
	other.Base.Host = testImageID("9")
	ext := gi
	ext.Extensions = []goldenImage{{Ref: "emu-web-test:latest", Host: testImageID("3"), Ext: "web-test"}}
	for _, n := range []string{linuxGoldenName("sha256:"+strings.Repeat("a", 64), other, 32), linuxGoldenName("sha256:"+strings.Repeat("a", 64), ext, 32),
		linuxGoldenName("sha256:"+strings.Repeat("b", 64), gi, 32),
		linuxGoldenName("sha256:"+strings.Repeat("a", 64), gi, 64)} {
		if n == a || !linuxGoldenPattern.MatchString(n) {
			t.Errorf("%q: not a golden's name of its own", n)
		}
	}
}

// The session's container (D-411) keeps the container route's hardening, never pulls, and gets no Docker socket: the
// agent's processes have no way to the guest's Docker.
func TestContainerOptions(t *testing.T) {
	l := &linuxLayout
	opts := l.containerOptions(containerRun{image: testImageID("2"), shm: sys.Mem(sys.GiB), cpus: 2})
	joined := strings.Join(opts, " ")
	for _, want := range [][]string{{"--cap-drop", "ALL"}, {"--security-opt", "no-new-privileges"}, {"--read-only"}, {"--user", "1000:1000"},
		{"--pull", "never"}, {"--network", "host"}, {"-e", "HTTPS_PROXY=http://" + guestPort}, {"--shm-size", sys.Mem(sys.GiB).Docker()}} {
		if !strings.Contains(" "+joined+" ", " "+strings.Join(want, " ")+" ") {
			t.Errorf("options lack %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "docker.sock") || slices.Contains(opts, "--privileged") || strings.Contains(joined, "EMU_CONTEXT") {
		t.Errorf("options: %s", joined)
	}
	if !slices.Contains(l.containerOptions(containerRun{context: true, shm: sys.Mem(sys.GiB)}), "EMU_CONTEXT="+l.context) {
		t.Error("a session with GitHub context does not point the entrypoint at its guide")
	}
}

// fakeDocker is a stand-in for docker in dir for containerScript: it logs its arguments to dir/log; `run` fails
// unless its stdin starts with the line FAKE_STDIN (when set), then runs a sleep of FAKE_SLEEP seconds (when set) whose
// pid it keeps in dir/pid and exits FAKE_RC; `rm` ends that sleep, as removing the container ends its processes.
func fakeDocker(t *testing.T, dir string) string {
	t.Helper()
	docker := filepath.Join(dir, "docker")
	writeFile(t, docker, `#!/bin/bash
d=$(dirname "$0")
echo "$*" >> "$d/log"
case "$1" in
run)
  if [ -n "${FAKE_STDIN:-}" ]; then read -r line; [ "$line" = "$FAKE_STDIN" ] || exit 99; fi
  if [ -n "${FAKE_SLEEP:-}" ]; then sleep "$FAKE_SLEEP" & echo $! > "$d/pid"; wait; fi
  exit "${FAKE_RC:-0}" ;;
rm)
  if [ -f "$d/pid" ]; then kill "$(cat "$d/pid")" 2>/dev/null; fi ;;
esac`)
	if err := os.Chmod(docker, 0o755); err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(containerScript, "/usr/bin/docker", docker)
}

// fakeContainerRunning reports whether the fake docker's run has started its sleep, which writes its pid to dir/pid.
func fakeContainerRunning(dir string) bool {
	b, _ := os.ReadFile(filepath.Join(dir, "pid"))
	return strings.TrimSpace(string(b)) != ""
}

// dockerCalls is the fake docker's log, one call a line.
func dockerCalls(dir string) []string {
	b, _ := os.ReadFile(filepath.Join(dir, "log"))
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// containerScript with a stand-in for docker: a container left under the name is removed first; the root-owned paths
// are mounted read-only only where the guest has them; the container gets the script's stdin; its status is the
// script's; and it is removed when the script ends, also when the tool's ssh hangs up.
func TestContainerScript(t *testing.T) {
	dir := t.TempDir()
	script := fakeDocker(t, dir)
	have := filepath.Join(dir, "hooks")
	if err := os.Mkdir(have, 0o755); err != nil {
		t.Fatal(err)
	}
	start := func(env ...string) *exec.Cmd {
		_ = os.Remove(filepath.Join(dir, "log"))
		_ = os.Remove(filepath.Join(dir, "pid"))
		cmd := exec.Command("/bin/bash", "-c", script, "emu", testImageID("2"), "-i", "--rm", "--network", "host", "--",
			have, filepath.Join(dir, "missing"), "--", "/bin/bash", "-c", "true")
		cmd.Env = append(os.Environ(), env...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return cmd
	}
	cmd := start("FAKE_RC=7", "FAKE_STDIN=hello")
	cmd.Stdin = strings.NewReader("hello\n")
	if out, err := cmd.CombinedOutput(); statusOf(err) != 7 {
		t.Fatalf("status %d, want the container's 7: %s", statusOf(err), out)
	}
	lines := dockerCalls(dir)
	rm := "rm -f " + sessionContainer
	run := "run --name " + sessionContainer + " --rm --network host -v " + have + ":" + have + ":ro -e TERM="
	if len(lines) != 3 || lines[0] != rm || !strings.HasPrefix(lines[1], run) ||
		!strings.HasSuffix(lines[1], " -i "+testImageID("2")+" /bin/bash -c true") || lines[2] != rm {
		t.Errorf("docker calls:\n%s", strings.Join(lines, "\n"))
	}
	cmd = start("FAKE_SLEEP=30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	for deadline := time.Now().Add(time.Minute); !fakeContainerRunning(dir); time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-exited:
			t.Fatalf("the script ended before the container ran: status %d: %q", statusOf(err), dockerCalls(dir))
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the container never ran: %q", dockerCalls(dir))
		}
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP) // a terminal's hangup reaches the whole session
	if err := <-exited; statusOf(err) != 129 {
		t.Errorf("hung up: status %d, want 129", statusOf(err))
	}
	if lines := dockerCalls(dir); lines[len(lines)-1] != rm {
		t.Errorf("the container was not removed at the hangup:\n%s", strings.Join(lines, "\n"))
	}
}

// lostSSHBound is how long TestContainerScriptLostSSH waits for each event it polls for. The test goes on the moment
// the event happens, so the bound only ends a hang; how soon it happens is host speed, which has no ceiling: the
// container runs only after a fresh copy of the test binary has started (macOS vets a new executable at its first run)
// and the script has spawned its first `docker rm`, `ps` and `docker run`, and the watchdog removes it at its next
// one-second tick, with another spawn.
const lostSSHBound = time.Minute

// Without a terminal nothing signals containerScript when ssh is lost: its watchdog removes the container once the
// ssh session's process, its first ancestor named sshd*, is gone.
func TestContainerScriptLostSSH(t *testing.T) {
	dir := t.TempDir()
	script := fakeDocker(t, dir)
	// The ssh session's process is a copy of this test binary named like sshd's, running the script as its child
	// (TestContainerScriptSSHParent); macOS kills a copy of /bin/bash.
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	sshd := filepath.Join(dir, "sshd-session")
	if err := os.WriteFile(sshd, self, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sshd, "-test.run=^TestContainerScriptSSHParent$")
	cmd.Env = append(os.Environ(), "EMU_TEST_SSHD_SCRIPT="+script, "FAKE_SLEEP=30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }()
	for deadline := time.Now().Add(lostSSHBound); !exists(filepath.Join(dir, "pid")); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the container never ran: %q", dockerCalls(dir))
		}
	}
	_ = cmd.Process.Kill() // ssh lost: the session's process ends, the script lives on
	_ = cmd.Wait()
	for deadline := time.Now().Add(lostSSHBound); len(dockerCalls(dir)) < 3; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the container was not removed after ssh was lost: %q", dockerCalls(dir))
		}
	}
	if lines := dockerCalls(dir); lines[2] != "rm -f "+sessionContainer {
		t.Errorf("docker calls: %q", lines)
	}
}

// TestContainerScriptSSHParent is the ssh session's process of TestContainerScriptLostSSH; it runs only as its child.
func TestContainerScriptSSHParent(t *testing.T) {
	script := os.Getenv("EMU_TEST_SSHD_SCRIPT")
	if script == "" {
		t.Skip("child of TestContainerScriptLostSSH only")
	}
	_ = exec.Command("/bin/bash", "-c", script, "emu", testImageID("2"), "-i", "--", "--", "true").Run()
}

// The tool script in the container: a missing workspace is 125 and a missing tool 127, as toolScript's; the session's
// environment is read once and deleted.
func TestContainerToolScript(t *testing.T) {
	dir := t.TempDir()
	env := filepath.Join(dir, "env")
	run := func(args ...string) int {
		out, err := exec.Command("/bin/bash", append([]string{"-c", containerToolScript(env), "emu"}, args...)...).CombinedOutput()
		t.Logf("%q: %s", args, out)
		return statusOf(err)
	}
	if rc := run(filepath.Join(dir, "missing"), "true"); rc != 125 {
		t.Errorf("missing workspace: %d", rc)
	}
	if rc := run(dir, "no-such-tool-emu"); rc != 127 {
		t.Errorf("missing tool: %d", rc)
	}
	writeFile(t, env, envFile([]string{"ANTHROPIC_API_KEY=a 'quoted' key"}))
	if rc := run(dir, "/bin/sh", "-c", `[ "$ANTHROPIC_API_KEY" = "a 'quoted' key" ] && [ "$PWD" = "`+dir+`" ] && exit 7`); rc != 7 {
		t.Errorf("environment or workspace: %d", rc)
	}
	writeFile(t, env, envFile([]string{"A=1", driver.ScopeVar("@acme") + "=http://f/it's/"}))
	if rc := run(dir, "/usr/bin/env", "bash", "-c", `env | grep -qxF "npm_config_@acme:registry=http://f/it's/" && [ "$A" = 1 ] && exit 7`); rc != 7 {
		t.Errorf("a variable that is no shell identifier: %d", rc)
	}
	if exists(env) {
		t.Error("the env file outlived the tool's start")
	}
}

// The golden takes an extension only when it was built from the image sources of the golden's base (emu.assets), which
// may be another image than the host's base: a pinned pull beside a local build of the same sources.
func TestSessionExtensionsNeedTheGoldensBase(t *testing.T) {
	const golden = "0123456789abcdef"
	for _, tc := range []struct {
		local string
		want  int
	}{{"fedcba9876543210", 0}, {golden, 1}} {
		c := &config.Config{HostStateDir: t.TempDir(), ConfigDir: t.TempDir(), Image: "emu:latest"}
		st, web := imageStore(c), imageext.Name("web")
		dir := imageext.Dir(c.ConfigDir, web)
		writeFile(t, filepath.Join(dir, "Dockerfile"), "ARG BASE\nFROM ${BASE}\n")
		writeFile(t, filepath.Join(dir, "pins"), "")
		def, err := imageext.DefDigest(dir)
		if err != nil {
			t.Fatal(err)
		}
		base := storeImage(t, st, map[string]string{dockerdriver.LabelAssets: tc.local}, "base")
		ext := storeImage(t, st, map[string]string{dockerdriver.LabelAssets: tc.local, "emu.image": "web",
			imageext.LabelBase: base.ID(), imageext.LabelDef: def}, "base", "extension")
		if err := errors.Join(st.Tag(c.Image, base), st.Tag(web.Tag(), ext)); err != nil {
			t.Fatal(err)
		}
		got, err := sessionExtensions(context.Background(), c, st, []string{"web"},
			goldenImage{Ref: c.Image, Host: testImageID("9"), Assets: golden})
		if err != nil || len(got) != tc.want {
			t.Errorf("an extension on a base of assets %s: %+v, %v; want %d", tc.local, got, err, tc.want)
		}
	}
}
