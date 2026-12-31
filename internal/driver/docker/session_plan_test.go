package docker

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/guide"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

func TestContainerCommand(t *testing.T) {
	codexInstr := "developer_instructions=" + strconv.Quote(guide.Prompt)
	for _, tc := range []struct {
		name string
		o    driver.RunOptions
		want []string
	}{
		{"shell", driver.RunOptions{Tool: tool.ToolShell}, []string{"bash"}},
		{"shell with args", driver.RunOptions{Tool: tool.ToolShell, Extra: []string{"make", "test"}}, []string{"make", "test"}},
		{"shell yolo", driver.RunOptions{Tool: tool.ToolShell, Yolo: true}, []string{"bash"}},
		{"claude", driver.RunOptions{Tool: tool.ToolClaude, Extra: []string{"-p", "hi"}}, []string{"claude", "--append-system-prompt", guide.Prompt, "-p", "hi"}},
		{"claude yolo", driver.RunOptions{Tool: tool.ToolClaude, Yolo: true}, []string{"claude", "--append-system-prompt", guide.Prompt, "--dangerously-skip-permissions"}},
		{"gemini yolo", driver.RunOptions{Tool: tool.ToolGemini, Yolo: true, Extra: []string{"x"}}, []string{"gemini", "--yolo", "x"}},
		// Without it codex copies its 426 MB daemon into every repo's HOME volume.
		{"codex", driver.RunOptions{Tool: tool.ToolCodex, Extra: []string{"login"}}, []string{"codex", "--no-daemon", "-c", codexInstr, "login"}},
		{"codex yolo", driver.RunOptions{Tool: tool.ToolCodex, Yolo: true}, []string{"codex", "--no-daemon", "-c", codexInstr, "--dangerously-bypass-approvals-and-sandbox"}},
	} {
		if got := containerCommand(&tc.o, nil, nil, false); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Under Docker's default runtime codex's sandbox cannot start, so the session's codex is told; a runtime of the
// policy's, which may give the sandbox its user namespace, leaves codex as it was.
func TestPlanContainerCodexSandbox(t *testing.T) {
	for runtime, told := range map[string]bool{"": true, "runsc": false} {
		o := driver.RunOptions{Tool: tool.ToolCodex, CPUs: "2", Net: proxy.NetLLM, Timeout: sys.Timeout(time.Hour)}
		p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", containerHost{term: "xterm", pid: 7, runtime: runtime})
		if err != nil {
			t.Fatal(err)
		}
		want := guide.Prompt
		if told {
			want += guide.CodexNoSandbox
		}
		if !slices.Contains(p.args, "developer_instructions="+strconv.Quote(want)) {
			t.Errorf("runtime %q: args %q, want instructions %q", runtime, p.args, want)
		}
	}
}

func TestPlanContainer(t *testing.T) {
	codexInstr := "developer_instructions=" + strconv.Quote(guide.Prompt)
	slug := repo.SlugFor("/r/s")
	h := containerHost{env: []string{"K=v"}, term: "screen", tty: true, pid: 7, now: time.Unix(1795000000, 123)}
	for _, tc := range []struct {
		name     string
		o        driver.RunOptions
		wantTail []string // the floor label if any, image and command
		banner   string
	}{
		{"shell", driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetDev, Timeout: sys.Timeout(8 * time.Hour), MinFree: sys.Size(10 * sys.GiB)},
			[]string{"--label", "emu.minfree=10737418240", "img", "bash"}, "shell in emu-shell-" + slug.String() + "-7 (net=dev mem=6g cpus=3 timeout=8h min-free=10g)"},
		{"codex yolo", driver.RunOptions{Tool: tool.ToolCodex, CPUs: "2", Net: proxy.NetLLM, Timeout: sys.Timeout(8 * time.Hour), Yolo: true, Extra: []string{"login"}},
			append([]string{"img"}, codexLinked("codex", "--no-daemon", "-c", codexInstr, "--dangerously-bypass-approvals-and-sandbox", "login")...), ""},
	} {
		p, err := planContainer(&tc.o, slug, "img", h)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if want := newSessionID(tc.o.Tool, slug, 7); p.id != want {
			t.Errorf("%s: id %s, want %s", tc.name, p.id, want)
		}
		if p.deadline.Unix != 1795028801 {
			t.Errorf("%s: deadline %v", tc.name, p.deadline)
		}
		args, _ := containerArgs(&tc.o, h.env, h.term, p.id, slug, h.tty, nil, nil)
		want := append(args, "--label", "emu.deadline=1795028801")
		want = append(want, tc.wantTail...)
		if !slices.Equal(p.args, want) {
			t.Errorf("%s: args\n %q\nwant\n %q", tc.name, p.args, want)
		}
		if !slices.Contains(p.args, "TERM=screen") || !slices.Contains(p.args, "-it") || !slices.Contains(p.args, "K") {
			t.Errorf("%s: host values missing from %q", tc.name, p.args)
		}
		if tc.banner != "" && p.banner != tc.banner {
			t.Errorf("%s: banner %q, want %q", tc.name, p.banner, tc.banner)
		}
	}
	for _, cpus := range []string{"0", "-1", "lots"} {
		if _, err := planContainer(&driver.RunOptions{Tool: tool.ToolShell, CPUs: cpus}, slug, "img", h); err == nil || err.Error() != "bad --cpus: "+cpus {
			t.Errorf("--cpus %s: %v", cpus, err)
		}
	}
}

func TestMemKilled(t *testing.T) {
	for _, tc := range []struct {
		name string
		rc   int
		out  string
		want bool
	}{
		{"oom kill", 137, "true\n", true},
		{"manual kill -9", 137, "false\n", false},
		{"inspect failed", 137, "", false},
		{"other status with flag", 1, "true", false},
		{"clean exit", 0, "false", false},
	} {
		if got := memKilled(tc.rc, tc.out); got != tc.want {
			t.Errorf("%s: memKilled(%d, %q) = %v, want %v", tc.name, tc.rc, tc.out, got, tc.want)
		}
	}
}

func TestMemKilledMessage(t *testing.T) {
	m := memKilledMessage(sys.Mem(6 * sys.GiB))
	if !strings.Contains(m, "--mem 6") || !strings.Contains(m, "raise") {
		t.Errorf("message %q lacks the cap or the advice", m)
	}
}

// A browser needs /dev/shm larger than Docker's 64 MB default, a repo needs to know it is in a session and what
// its caps are, and a repo's policy env reaches only that repo's container (#79).
func TestContainerArgsShmSessionEnvAndPolicyEnv(t *testing.T) {
	slug := repo.SlugFor("/r/s")
	args := func(o *driver.RunOptions) string {
		a, err := containerArgs(o, nil, "xterm", SessionID{s: "n"}, slug, false, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return " " + strings.Join(a, " ") + " "
	}
	def := args(&driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetDev})
	if !strings.Contains(def, " --shm-size 1024m ") {
		t.Errorf("default shm: %s", def)
	}
	shm := sys.Mem(2 * sys.GiB)
	mem := sys.Mem(3 * sys.GiB)
	withEnv := args(&driver.RunOptions{Tool: tool.ToolCodex, CPUs: "1.5", Net: proxy.NetLLM, Mem: &mem, Shm: &shm,
		Env: map[string]string{"DATABASE_URL": "postgresql://localhost:5433/t", "FLAG": "1"}})
	for _, must := range []string{" --shm-size 2048m ", " EMU_SESSION=1 ", " EMU_TOOL=codex ", " EMU_NET=llm ", " EMU_CPUS=1.5 ",
		" EMU_MEM_BYTES=3221225472 ", " EMU_ROUTE=container ", " DATABASE_URL=postgresql://localhost:5433/t ", " FLAG=1 "} {
		if !strings.Contains(withEnv, must) {
			t.Errorf("missing %q in %s", must, withEnv)
		}
	}
	if strings.Contains(def, "DATABASE_URL") || strings.Contains(def, " FLAG=1 ") {
		t.Errorf("another repo's env leaked: %s", def)
	}
}

// Every variable containerArgs sets by value must be one policy env is refused, so a repo cannot override it, except a
// dev session's package-manager settings, which a repo's policy env replaces (driver.RegistryEnv).
func TestContainerSetVariablesAreReserved(t *testing.T) {
	for _, spec := range tool.ToolTable() {
		a, err := containerArgs(&driver.RunOptions{Tool: spec.Tool, CPUs: "3", Net: proxy.NetDev}, nil, "xterm", SessionID{s: "n"}, repo.SlugFor("/r/s"), false, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i, x := range a {
			if x != "-e" {
				continue
			}
			name, _, _ := strings.Cut(a[i+1], "=")
			if !driver.ReservedEnv(name) && !driver.RegistryVar(name) {
				t.Errorf("%s session: %s is set by emu but not reserved against policy env", spec.Tool, name)
			}
		}
	}
}

// A dev container session gets emu's proxy as GOPROXY and as npm's and pip's registry, and leaves it out of the
// egress proxy; an llm session gets none; a variable the repo's policy env sets is the only one the session sees.
func TestContainerRegistryEnv(t *testing.T) {
	args := func(o driver.RunOptions) string {
		t.Helper()
		o.Tool, o.CPUs = tool.ToolShell, "2"
		a, err := containerArgs(&o, nil, "xterm", SessionID{s: "n"}, repo.SlugFor("/r/s"), false, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(a, " ")
	}
	dev := args(driver.RunOptions{Net: proxy.NetDev})
	for _, want := range []string{" GOPROXY=http://emu-goproxy:3150,direct ", ",emu-goproxy ",
		" npm_config_registry=http://emu-goproxy:3150/npm/ ", " pnpm_config_registry=http://emu-goproxy:3150/npm/ ", " PIP_INDEX_URL=http://emu-goproxy:3150/pypi/simple/ ",
		" PIP_TRUSTED_HOST=emu-goproxy:3150 ", " UV_DEFAULT_INDEX=http://emu-goproxy:3150/pypi/simple/ ", " HEX_MIRROR=http://emu-goproxy:3150/hex ",
		" EMU_REGISTRY_URL=http://emu-goproxy:3150 ", " MVNW_REPOURL=http://emu-goproxy:3150/maven/central ",
		"=url.http://emu-goproxy:3150/github/.insteadOf ", " CARGO_NET_GIT_FETCH_WITH_CLI=true "} {
		if !strings.Contains(dev, want) {
			t.Errorf("dev args lack %q: %s", want, dev)
		}
	}
	if llm := args(driver.RunOptions{Net: proxy.NetLLM}); strings.Contains(llm, "GOPROXY") || strings.Contains(llm, "emu-goproxy") {
		t.Errorf("llm args name the Go module proxy: %s", llm)
	}
	keyed := args(driver.RunOptions{Net: proxy.NetLLM, LLMRegistry: true})
	for _, want := range []string{" GOPROXY=http://emu-goproxy:3150 ", ",emu-goproxy ", " npm_config_registry=http://emu-goproxy:3150/npm/ ",
		" HTTPS_PROXY=http://emu-proxy:3128 "} {
		if !strings.Contains(keyed, want) {
			t.Errorf("llm args with llm_registry lack %q: %s", want, keyed)
		}
	}
	own := args(driver.RunOptions{Net: proxy.NetDev, Env: map[string]string{"GOPROXY": "direct"}})
	if strings.Count(own, "GOPROXY=") != 1 || !strings.Contains(own, " GOPROXY=direct ") {
		t.Errorf("policy GOPROXY: %s", own)
	}
}

// Folder trust is off in every Gemini session, with a held key or without one: gemini -p exits 55 in an untrusted
// folder whatever the login. Only a held key adds the settings file that selects api-key auth. No other tool gets the
// variable.
func TestContainerGeminiTrustsWorkspace(t *testing.T) {
	args := func(tl tool.Tool, keys *keyPlan) map[string][]string {
		t.Helper()
		a, err := containerArgs(&driver.RunOptions{Tool: tl, CPUs: "3", Net: proxy.NetDev}, nil, "xterm", SessionID{s: "n"}, repo.SlugFor("/r/s"), false, keys, nil)
		if err != nil {
			t.Fatal(err)
		}
		return envValues(a)
	}
	want := []string{"true"}
	keyless := args(tool.ToolGemini, nil)
	if got := keyless[tool.TrustWorkspaceEnv]; !slices.Equal(got, want) {
		t.Errorf("keyless gemini: %s = %q, want %q", tool.TrustWorkspaceEnv, got, want)
	}
	if got, ok := keyless["GEMINI_CLI_SYSTEM_SETTINGS_PATH"]; ok {
		t.Errorf("keyless gemini selects settings %q: only a held key does", got)
	}
	held, _, _ := tool.HoldKey(tool.ToolGemini, []string{"GEMINI_API_KEY=" + fakeKey})
	withKey := args(tool.ToolGemini, &keyPlan{name: "n-keys", url: "http://n-keys:8080", keys: tool.HeldKeys{held}})
	if got := withKey[tool.TrustWorkspaceEnv]; !slices.Equal(got, want) {
		t.Errorf("held-key gemini: %s = %q, want %q", tool.TrustWorkspaceEnv, got, want)
	}
	if got := withKey["GEMINI_CLI_SYSTEM_SETTINGS_PATH"]; !slices.Equal(got, []string{"/etc/emu-gemini-held-key.json"}) {
		t.Errorf("held-key gemini: GEMINI_CLI_SYSTEM_SETTINGS_PATH = %q", got)
	}
	for _, tl := range []tool.Tool{tool.ToolClaude, tool.ToolCodex, tool.ToolShell} {
		if got, ok := args(tl, nil)[tool.TrustWorkspaceEnv]; ok {
			t.Errorf("%s session sets %s=%q", tl, tool.TrustWorkspaceEnv, got)
		}
	}
}

// A repo's rustup state must live in its own HOME volume, which the image's RUSTUP_HOME and entrypoint rely on.
func TestContainerRustupStateIsPerRepoHome(t *testing.T) {
	a1, err := containerArgs(&driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetDev}, nil, "xterm", SessionID{s: "n"}, repo.SlugFor("/r/one"), false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a2, _ := containerArgs(&driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetDev}, nil, "xterm", SessionID{s: "n"}, repo.SlugFor("/r/two"), false, nil, nil)
	mount := func(a []string) string {
		for i, x := range a {
			if x == "-v" && strings.HasSuffix(a[i+1], ":/home/agent") {
				return a[i+1]
			}
		}
		return ""
	}
	if mount(a1) == "" || mount(a1) == mount(a2) {
		t.Errorf("HOME volumes %q and %q: want a distinct one per repo", mount(a1), mount(a2))
	}
	if slices.Contains(a1, "--read-only") == false {
		t.Errorf("root fs must stay read-only: %v", a1)
	}
	df, err := os.ReadFile("../../../image/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"RUSTUP_HOME=/home/agent/.rustup", `ENTRYPOINT ["/usr/local/bin/emu-entrypoint"]`} {
		if !strings.Contains(string(df), want) {
			t.Errorf("image/Dockerfile lacks %s", want)
		}
	}
}

// Docker holds back every byte that may start its detach sequence, so the session's starts with one no key types.
func TestContainerArgsDetachKeys(t *testing.T) {
	a, err := containerArgs(&driver.RunOptions{Tool: tool.ToolShell, CPUs: "3", Net: proxy.NetDev}, nil, "xterm", SessionID{s: "n"}, repo.SlugFor("/r/s"), true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.Index(a, "--detach-keys")
	if i < 0 {
		t.Fatalf("no --detach-keys in %q", a)
	}
	for _, k := range strings.Split(a[i+1], ",") {
		// Docker takes one byte per key here; bytes from 0xF8 up are in no UTF-8 text.
		if len(k) != 1 || k[0] < 0xf8 {
			t.Errorf("detach key %q of %q can be typed", k, a[i+1])
		}
	}
}
