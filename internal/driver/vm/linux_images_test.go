package vm

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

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
	if err := checkGoldenImages(none); err == nil || !strings.Contains(err.Error(), "holds no session image") || !strings.Contains(err.Error(), "emu vm golden linux") {
		t.Errorf("a golden without a record: %v", err)
	}
	stale := goldenWithImages(t, goldenImages{Base: goldenImage{Ref: "emu:latest", Host: testImageID("1"), Guest: testImageID("2"), Assets: "fedcba9876543210"}})
	err = checkGoldenImages(stale)
	if err == nil || !strings.Contains(err.Error(), "built from image sources fedcba9876543210, this emu's are "+want) ||
		sys.RefusalOf(err.Error()).Try != "emu vm golden linux (after emu build refresh when the host's image is out of date too)" {
		t.Errorf("a golden with a stale session image: %v", err)
	}
	good := goldenWithImages(t, goldenImages{Base: goldenImage{Ref: "emu:latest", Host: testImageID("1"), Guest: testImageID("2"), Assets: want}})
	if err := checkGoldenImages(good); err != nil {
		t.Errorf("a golden with this emu's session image: %v", err)
	}
	if err := os.WriteFile(linuxGoldenImages(good), []byte(`{"base":{"ref":"emu:latest","guest_id":"latest"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkGoldenImages(good); err == nil || !strings.Contains(err.Error(), "without a guest image ID") {
		t.Errorf("a record without a guest image ID: %v", err)
	}
}

// A session's image (D-412): the base's guest ID without an extension; an extension the golden lacks is refused with
// the build and golden commands; a golden copy that is not the host's image now is refused; one built from an earlier
// definition runs with the container route's note.
func TestSessionImageExtension(t *testing.T) {
	gi := goldenImages{
		Base:       goldenImage{Ref: "emu:latest", Host: testImageID("1"), Guest: testImageID("2"), Assets: "0123456789abcdef"},
		Extensions: []goldenImage{{Ref: "emu-web-test:latest", Host: testImageID("3"), Guest: testImageID("4"), Ext: "web-test", Def: "sha256:def"}},
	}
	if id, note, err := sessionImage(gi, "", "", ""); id != testImageID("2") || note != "" || err != nil {
		t.Errorf("base: %q %q %v", id, note, err)
	}
	if id, note, err := sessionImage(gi, "web-test", testImageID("3"), "sha256:def"); id != testImageID("4") || note != "" || err != nil {
		t.Errorf("extension: %q %q %v", id, note, err)
	}
	if id, _, err := sessionImage(gi, "web-test", "", ""); id != testImageID("4") || err != nil {
		t.Errorf("extension with no host image to compare: %q %v", id, err)
	}
	if _, note, err := sessionImage(gi, "web-test", testImageID("3"), "sha256:edited"); err != nil || !strings.Contains(note, "earlier definition") {
		t.Errorf("edited extension: %q %v", note, err)
	}
	_, _, err := sessionImage(gi, "web-test", testImageID("5"), "sha256:def")
	if err == nil || sys.RefusalOf(err.Error()).Try != "emu vm golden linux" {
		t.Errorf("extension rebuilt on the host since: %v", err)
	}
	_, _, err = sessionImage(gi, imageext.Name("audio-rust"), "", "")
	if err == nil || sys.RefusalOf(err.Error()).Try != "emu build audio-rust, then emu vm golden linux" {
		t.Errorf("extension not in the golden: %v", err)
	}
}

// printRunner answers every command with its text on stdout.
type printRunner string

func (p printRunner) run(_ context.Context, _ string, _ []string, c cmdIO) error {
	_, err := io.WriteString(c.stdout, string(p))
	return err
}

// The load boot records the guest's ID of every image it loaded, base and extensions, in order; a count or ID that is
// not the guest Docker's answer for each image fails it.
func TestRecordGuestIDs(t *testing.T) {
	gi := goldenImages{Base: goldenImage{Ref: "emu:latest"}, Extensions: []goldenImage{{Ref: "emu-web-test:latest", Ext: "web-test"}}}
	if err := recordGuestIDs(context.Background(), guest{r: printRunner(testImageID("2") + "\n" + testImageID("4") + "\n")}, login{}, &gi); err != nil {
		t.Fatal(err)
	}
	if gi.Base.Guest != testImageID("2") || gi.Extensions[0].Guest != testImageID("4") {
		t.Errorf("recorded %+v", gi)
	}
	for _, out := range []string{testImageID("2") + "\n", testImageID("2") + "\nlatest\n"} {
		if err := recordGuestIDs(context.Background(), guest{r: printRunner(out)}, login{}, &gi); err == nil {
			t.Errorf("guest answer %q accepted", out)
		}
	}
}

// A golden's name covers its disk archive and the host images loaded into it: another session image makes another
// golden, the same ones the same name.
func TestLinuxGoldenNameCoversImages(t *testing.T) {
	gi := goldenImages{Base: goldenImage{Ref: "emu:latest", Host: testImageID("1")}}
	a := linuxGoldenName("sha256:"+strings.Repeat("a", 64), gi)
	if !linuxGoldenPattern.MatchString(a) || a != linuxGoldenName("sha256:"+strings.Repeat("a", 64), gi) {
		t.Errorf("name %q", a)
	}
	other := gi
	other.Base.Host = testImageID("9")
	ext := gi
	ext.Extensions = []goldenImage{{Ref: "emu-web-test:latest", Host: testImageID("3"), Ext: "web-test"}}
	for _, n := range []string{linuxGoldenName("sha256:"+strings.Repeat("a", 64), other), linuxGoldenName("sha256:"+strings.Repeat("a", 64), ext),
		linuxGoldenName("sha256:"+strings.Repeat("b", 64), gi)} {
		if n == a {
			t.Errorf("%q named like another golden", n)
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

// containerScript with a stand-in for docker: the root-owned paths are mounted read-only only where the guest has
// them, the container's status is the script's, and the container is removed when the script ends, also when the
// tool's ssh hangs up.
func TestContainerScript(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	docker := filepath.Join(dir, "docker")
	writeFile(t, docker, `#!/bin/bash
echo "$*" >> `+log+`
if [ "$1" = run ]; then
  [ "${FAKE_SLEEP:-}" = "" ] || sleep "$FAKE_SLEEP"
  exit "${FAKE_RC:-0}"
fi`)
	if err := os.Chmod(docker, 0o755); err != nil {
		t.Fatal(err)
	}
	have := filepath.Join(dir, "hooks")
	if err := os.Mkdir(have, 0o755); err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(containerScript, "/usr/bin/docker", docker)
	start := func(env ...string) *exec.Cmd {
		_ = os.Remove(log)
		cmd := exec.Command("/bin/bash", "-c", script, "emu", testImageID("2"), "-i", "--rm", "--network", "host", "--",
			have, filepath.Join(dir, "missing"), "--", "/bin/bash", "-c", "true")
		cmd.Env = append(os.Environ(), env...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return cmd
	}
	cmd := start("FAKE_RC=7")
	if out, err := cmd.CombinedOutput(); statusOf(err) != 7 {
		t.Fatalf("status %d, want the container's 7: %s", statusOf(err), out)
	}
	b, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	run := "run --name " + sessionContainer + " --rm --network host -v " + have + ":" + have + ":ro -e TERM="
	if len(lines) != 2 || !strings.HasPrefix(lines[0], run) || !strings.HasSuffix(lines[0], " -i "+testImageID("2")+" /bin/bash -c true") ||
		lines[1] != "rm -f "+sessionContainer {
		t.Errorf("docker calls:\n%s", b)
	}
	cmd = start("FAKE_SLEEP=30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP) // sshd's hangup reaches the whole session
	if err := cmd.Wait(); statusOf(err) != 129 {
		t.Errorf("hung up: status %d, want 129", statusOf(err))
	}
	if b, _ := os.ReadFile(log); !strings.HasSuffix(strings.TrimSpace(string(b)), "rm -f "+sessionContainer) {
		t.Errorf("the container was not removed at the hangup:\n%s", b)
	}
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
	if exists(env) {
		t.Error("the env file outlived the tool's start")
	}
}
