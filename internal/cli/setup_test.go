package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// answers is a terminal that gives one line to each question and fails the test at a question too many.
type answers struct {
	t     *testing.T
	lines []string
}

func (a *answers) Read(p []byte) (int, error) {
	if len(a.lines) == 0 {
		a.t.Error("a question nobody expected")
		return 0, io.EOF
	}
	n := copy(p, a.lines[0]+"\n")
	a.lines = a.lines[1:]
	return n, nil
}

// fakeHost is a host in a scratch directory. The emu commands of a step only change its fields.
type fakeHost struct {
	t       *testing.T
	out     bytes.Buffer
	con     bytes.Buffer // the questions
	agents  *recordingAgents
	calls   []string // the emu commands
	fail    string   // the emu command that fails
	goos    string
	src     string
	home    string
	path    string
	conf    *config.Config
	answers *answers
	secrets []string

	// published says that the images of this build are published, so emu vm golden linux alone makes the golden.
	published       bool
	bundle, golden  bool // the build bundle and a current Linux golden
	base            bool // the session image emu build makes
	extensions      []string
	dockerGone      bool
	noInput, claude bool
}

func newFakeHost(t *testing.T, goos string) *fakeHost {
	t.Helper()
	h := &fakeHost{t: t, goos: goos, agents: &recordingAgents{}, src: binDir(t), home: t.TempDir(), path: "/usr/bin", published: true,
		answers: &answers{t: t}}
	h.conf = &config.Config{ConfigDir: filepath.Join(h.home, ".config", "emu"), StateDir: filepath.Join(h.home, "state")}
	return h
}

// emu is the installed emu.
func (h *fakeHost) emu(args ...string) error {
	line := strings.Join(args, " ")
	h.calls = append(h.calls, line)
	if line == h.fail {
		return errors.New("exit status 1")
	}
	switch line {
	case "vm golden linux":
		h.bundle = true
		if !h.published && !h.base {
			return errors.New("exit status 1")
		}
		h.golden = true
	case "build refresh":
		if h.goos == "darwin" && !h.bundle {
			return errors.New("exit status 1")
		}
		h.base, h.extensions = true, nil
	}
	return nil
}

func (h *fakeHost) steps(cmd string) hostSteps {
	dst := filepath.Join(h.home, ".local", "bin")
	loaded := func() bool { return slices.Contains(h.agents.calls, "install") }
	env := healthy(h.goos)
	env.ReapLoaded = loaded
	env.Look = func(string) (string, error) {
		if h.claude {
			return "/usr/bin/claude", nil
		}
		return "", errGone
	}
	env.LinuxGolden = func() []string {
		if h.golden {
			return nil
		}
		return []string{"vm_dir holds no Linux golden"}
	}
	env.Image = func(context.Context) error {
		if h.base {
			return nil
		}
		return errGone
	}
	if h.dockerGone {
		env.DockerCLI = func() error { return errGone }
	}
	inst := installer{w: &h.out, goos: h.goos, srcDir: h.src, dstDir: dst, logDir: "/logs", path: h.path,
		reapScheduled: func(context.Context) bool { return true }}
	if h.goos == "darwin" {
		inst.agents = h.agents
	}
	return hostSteps{cmd: cmd, w: &h.out, inst: inst, env: env, emu: h.emu,
		con:         sys.Console{In: h.answers, Out: &h.con, TTY: true, OutTTY: true, NoInput: h.noInput},
		extensions:  func() ([]string, error) { return h.extensions, nil },
		buildBundle: func() bool { return h.bundle }}
}

func (h *fakeHost) setup() error {
	h.calls = nil
	h.out.Reset()
	h.con.Reset()
	return hostSetup{hostSteps: h.steps("emu setup"), envFile: h.envFile(), startup: filepath.Join(h.home, ".zshrc"),
		credentials: func() ([]string, error) { return heldCredentials(h.conf) },
		setupToken:  func() error { h.calls = append(h.calls, "claude setup-token"); return nil },
		secret: func() (string, error) {
			if len(h.secrets) == 0 {
				h.t.Error("a secret asked for once too often")
				return "", nil
			}
			s := h.secrets[0]
			h.secrets = h.secrets[1:]
			return s, nil
		}}.run(context.Background())
}

func (h *fakeHost) envFile() string { return filepath.Join(h.conf.ConfigDir, "env") }

func (h *fakeHost) read(path string) string {
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		h.t.Fatal(err)
	}
	return string(b)
}

const testToken = "sk-ant-oat01-abc_DEF-123"

// One emu setup takes a clean host to a first session, and a second one asks nothing and changes nothing.
func TestSetupOnACleanHostThenAgain(t *testing.T) {
	for _, tc := range []struct {
		goos  string
		steps []string
	}{
		{"darwin", []string{"vm golden linux", "doctor"}},
		{"linux", []string{"build refresh", "doctor"}},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			h := newFakeHost(t, tc.goos)
			h.answers.lines = []string{"y"}
			h.secrets = []string{testToken}
			if err := h.setup(); err != nil {
				t.Fatalf("%v\n%s", err, h.out.String())
			}
			if !slices.Equal(h.calls, tc.steps) {
				t.Errorf("emu commands %q, want %q", h.calls, tc.steps)
			}
			dst := filepath.Join(h.home, ".local", "bin")
			if got := h.read(filepath.Join(dst, "emu")); got != "binary emu" {
				t.Errorf("installed emu = %q", got)
			}
			if got, want := h.read(h.envFile()), "CLAUDE_CODE_OAUTH_TOKEN="+testToken+"\n"; got != want {
				t.Errorf("env file %q, want %q", got, want)
			}
			if st, err := os.Stat(h.envFile()); err != nil || st.Mode().Perm() != 0o600 {
				t.Errorf("env file mode %v, %v; want 0600", st.Mode(), err)
			}
			rc := filepath.Join(h.home, ".zshrc")
			if got, want := h.read(rc), "export PATH=\""+dst+":$PATH\"\n"; got != want {
				t.Errorf(".zshrc %q, want %q", got, want)
			}
			if shown := h.out.String() + h.con.String(); strings.Contains(shown, testToken) {
				t.Errorf("the token is shown:\n%s", shown)
			}
			if !strings.Contains(h.out.String(), "try: "+dst+"/emu run claude") {
				t.Errorf("the end names no first session that runs in this terminal:\n%s", h.out.String())
			}

			loads := len(h.agents.calls)
			if err := h.setup(); err != nil {
				t.Fatalf("second run: %v", err)
			}
			if !slices.Equal(h.calls, []string{"doctor"}) || len(h.agents.calls) != loads || strings.Contains(h.out.String(), "Copied") {
				t.Errorf("second run: emu commands %q, scheduler calls %q, output:\n%s", h.calls, h.agents.calls[loads:], h.out.String())
			}
			if h.read(rc) != "export PATH=\""+dst+":$PATH\"\n" || strings.Count(h.read(h.envFile()), "\n") != 1 {
				t.Error("the second run wrote to .zshrc or the env file")
			}
		})
	}
}

// A checkout whose images are not published gets a build bundle first, then builds, then makes the golden.
func TestSetupBuildsUnpublishedImages(t *testing.T) {
	h := newFakeHost(t, "darwin")
	h.published = false
	h.answers.lines = []string{"n"}
	h.secrets = []string{testToken}
	if err := h.setup(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"vm golden linux", "build refresh", "vm golden linux", "doctor"}; !slices.Equal(h.calls, want) {
		t.Errorf("emu commands %q, want %q", h.calls, want)
	}
}

// A step that fails ends the run and names the way on; the next run starts at that step.
func TestSetupResumesAtTheFailedStep(t *testing.T) {
	h := newFakeHost(t, "darwin")
	h.path = filepath.Join(h.home, ".local", "bin")
	h.fail = "vm golden linux"
	h.secrets = []string{testToken}
	err := h.setup()
	if err == nil || !strings.Contains(err.Error(), "emu vm golden linux") || !strings.Contains(err.Error(), "run emu setup again") {
		t.Fatalf("error %v, want the failed command and the way on", err)
	}
	if len(h.calls) != 1 || h.read(h.envFile()) != "" {
		t.Errorf("steps ran after the failed one: %q", h.calls)
	}
	loads := len(h.agents.calls)
	h.fail = ""
	if err := h.setup(); err != nil {
		t.Fatal(err)
	}
	if len(h.agents.calls) != loads || !slices.Equal(h.calls, []string{"vm golden linux", "doctor"}) {
		t.Errorf("the second run installed again, or ran %q", h.calls)
	}
}

// Without a way to ask, setup does the steps that need no answer, edits no shell file and refuses at the key.
func TestSetupWithoutInputStopsAtTheKey(t *testing.T) {
	h := newFakeHost(t, "darwin")
	h.noInput = true
	err := h.setup()
	var r sys.Refusal
	if !errors.As(err, &r) || r.Try != "emu setup" || !strings.Contains(r.What, h.envFile()) {
		t.Fatalf("error %v, want a refusal that names the env file and emu setup", err)
	}
	if !h.golden || h.read(filepath.Join(h.home, ".zshrc")) != "" || h.read(h.envFile()) != "" {
		t.Errorf("golden made: %v; a file was written without an answer", h.golden)
	}
	if !strings.Contains(h.out.String(), "export PATH=") {
		t.Errorf("the PATH line is not printed:\n%s", h.out.String())
	}
}

// A no leaves the startup file alone, and a startup file whose last line has no newline keeps that line.
func TestSetupEditsTheStartupFileOnlyAfterAYes(t *testing.T) {
	for answer, want := range map[string]string{"n": "alias a=b", "y": "alias a=b\nexport PATH=\"BIN:$PATH\"\n"} {
		h := newFakeHost(t, "darwin")
		rc := filepath.Join(h.home, ".zshrc")
		if err := os.WriteFile(rc, []byte("alias a=b"), 0o644); err != nil {
			t.Fatal(err)
		}
		h.answers.lines = []string{answer}
		h.secrets = []string{testToken}
		if err := h.setup(); err != nil {
			t.Fatal(err)
		}
		if got := strings.ReplaceAll(h.read(rc), filepath.Join(h.home, ".local", "bin"), "BIN"); got != want {
			t.Errorf("answer %s: .zshrc %q, want %q", answer, got, want)
		}
	}
}

// An existing env file keeps its lines and becomes owner-only; a value that is no Anthropic credential is asked for
// again and never shown.
func TestSetupAddsTheKeyToAnExistingEnvFile(t *testing.T) {
	h := newFakeHost(t, "linux")
	h.path = filepath.Join(h.home, ".local", "bin")
	h.claude = true
	h.answers.lines = []string{"y"}
	if err := os.MkdirAll(h.conf.ConfigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.envFile(), []byte("# keys"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.secrets = []string{"hunter2", "sk-ant-api03-a\x1bb", " sk-ant-api03-xyz\n"}
	if err := h.setup(); err != nil {
		t.Fatal(err)
	}
	if got, want := h.read(h.envFile()), "# keys\nANTHROPIC_API_KEY=sk-ant-api03-xyz\n"; got != want {
		t.Errorf("env file %q, want %q", got, want)
	}
	if st, err := os.Stat(h.envFile()); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("env file mode %v, %v; want 0600", st.Mode(), err)
	}
	if shown := h.out.String() + h.con.String(); strings.Contains(shown, "hunter2") || strings.Contains(shown, "xyz") {
		t.Errorf("a secret is shown:\n%s", shown)
	}
	if !slices.Contains(h.calls, "claude setup-token") {
		t.Errorf("the yes did not run claude setup-token: %q", h.calls)
	}
}

// A requirement no step can meet stops setup with doctor's fix, before anything is built.
func TestSetupStopsWithoutDocker(t *testing.T) {
	h := newFakeHost(t, "linux")
	h.path = filepath.Join(h.home, ".local", "bin")
	h.dockerGone = true
	err := h.setup()
	if err == nil || !strings.Contains(err.Error(), "docker CLI") || !strings.Contains(err.Error(), "fix: ") {
		t.Errorf("error %v, want the missing docker CLI and its fix", err)
	}
	if len(h.calls) != 0 {
		t.Errorf("ran %q", h.calls)
	}
}

func TestStartupFile(t *testing.T) {
	for _, tc := range []struct{ goos, shell, zdotdir, want string }{
		{"darwin", "/bin/zsh", "", "/h/.zshrc"},
		{"darwin", "/bin/zsh", "/h/z", "/h/z/.zshrc"},
		{"darwin", "/bin/bash", "", "/h/.bash_profile"},
		{"linux", "/usr/bin/bash", "", "/h/.bashrc"},
		{"darwin", "/opt/homebrew/bin/fish", "", ""},
		{"linux", "", "", ""},
	} {
		if got := startupFile(tc.goos, tc.shell, "/h", tc.zdotdir); got != tc.want {
			t.Errorf("startupFile(%q, %q, zdotdir %q) = %q, want %q", tc.goos, tc.shell, tc.zdotdir, got, tc.want)
		}
	}
}
