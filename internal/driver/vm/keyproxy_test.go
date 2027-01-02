package vm

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/guide"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

// fakeKey looks like a provider key and passes CheckKey; the tests look for it everywhere it must not be.
const fakeKey = "sk-ant-api03-FAKEfakeFAKE0123456789"

// keyRig is a rig whose env file holds kv, with EMU_TMP short enough for a socket path: t.TempDir's is not.
func keyRig(t *testing.T, kv string) *rig {
	t.Helper()
	r := newRig(t)
	tmp, err := os.MkdirTemp("", "emu")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	r.useTmp(tmp)
	r.seed()
	writeFile(t, filepath.Join(r.c.ConfigDir, "env"), kv+"\n")
	return r
}

func heldKey(t *testing.T, tl tool.Tool, kv string) tool.HeldKeys {
	t.Helper()
	k, _, ok := tool.HoldKey(tl, []string{kv})
	if !ok {
		t.Fatalf("%s holds no key from %q", tl, kv)
	}
	return tool.HeldKeys{k}
}

func TestKeySocket(t *testing.T) {
	if got, err := keySocket("/Users/me/.cache/emu/keys-1.2"); err != nil || got != "/Users/me/.cache/emu/keys-1.2/keyproxy.sock" {
		t.Errorf("keySocket: %q, %v", got, err)
	}
	long := "/" + strings.Repeat("d", maxSocketPath-len("//"+keySocketName))
	if p, err := keySocket(long); err != nil || len(p) != maxSocketPath {
		t.Errorf("a %d-byte path: %q, %v", maxSocketPath, p, err)
	}
	for _, dir := range []string{long + "d", "/tmp/a:b", "/tmp/a b"} {
		if p, err := keySocket(dir); err == nil {
			t.Errorf("keySocket(%q) = %q, want a refusal", dir, p)
		}
	}
}

// The forwarder's command line never holds the key; a bearer key is presented as one.
func TestKeyArgs(t *testing.T) {
	bearer := keyArgs(heldKey(t, tool.ToolClaude, "ANTHROPIC_AUTH_TOKEN="+fakeKey), nil, "/t/keyproxy.sock")
	if want := []string{"--provider", "anthropic", "--auth", "bearer", "--socket", "/t/keyproxy.sock", "--exit-on-stdin-eof"}; !reflect.DeepEqual(bearer, want) {
		t.Errorf("bearer args %q, want %q", bearer, want)
	}
	oauth := keyArgs(heldKey(t, tool.ToolClaude, "CLAUDE_CODE_OAUTH_TOKEN="+fakeKey), nil, "/t/keyproxy.sock")
	if want := []string{"--provider", "anthropic", "--auth", "oauth", "--socket", "/t/keyproxy.sock", "--exit-on-stdin-eof"}; !reflect.DeepEqual(oauth, want) {
		t.Errorf("oauth args %q, want %q", oauth, want)
	}
	plain := keyArgs(heldKey(t, tool.ToolGemini, "GEMINI_API_KEY="+fakeKey), nil, "/t/keyproxy.sock")
	if want := []string{"--provider", "gemini", "--socket", "/t/keyproxy.sock", "--exit-on-stdin-eof"}; !reflect.DeepEqual(plain, want) {
		t.Errorf("default-auth args %q, want %q", plain, want)
	}
}

// Only the tunnel forwards the guest's key port, to the socket; the tool's and plain connections forward nothing.
func TestTunnelForwardsKeys(t *testing.T) {
	l := login{user: "agent", key: "/k/agent"}
	m := sshMode{forward: guestPort + ":/t/l-3135.sock", keys: keyForward("/t/keyproxy.sock")}
	tunnel := sshArgs(l, "/k/known", "g", m, "")
	common := tunnel[:slices.Index(tunnel, "PermitLocalCommand=no")+1]
	want := []string{"-N", "-T", "-R", "127.0.0.1:3128:/t/l-3135.sock", "-R", "127.0.0.1:3129:/t/keyproxy.sock",
		"-l", "agent", "--", "g"}
	if !reflect.DeepEqual(tunnel[len(common):], want) {
		t.Errorf("tunnel tail %q, want %q", tunnel[len(common):], want)
	}
	for _, m := range []sshMode{{}, {tty: true}} {
		if args := sshArgs(l, "/k/known", "g", m, "true"); slices.Contains(args, "-R") {
			t.Errorf("%+v forwards: %q", m, args)
		}
	}
}

// The golden holds gemini-cli's held-key settings where the session's GEMINI_CLI_SYSTEM_SETTINGS_PATH names them, with
// the content of the docker image's copy.
func TestGoldenGeminiSettings(t *testing.T) {
	var path string
	for _, kv := range heldKey(t, tool.ToolGemini, "GEMINI_API_KEY="+fakeKey).SessionEnv(keyURL) {
		if v, ok := strings.CutPrefix(kv, "GEMINI_CLI_SYSTEM_SETTINGS_PATH="); ok {
			path = v
		}
	}
	want, err := fs.ReadFile(shipped.Assets, "image/gemini-held-key.json")
	if err != nil {
		t.Fatal(err)
	}
	script := "set -euo pipefail\nroot() { :; }\nwrite() { echo \"write $*\"; cat; }\n" + guestFuncs(t, provisionScript, "gemini_settings") + "\ngemini_settings\n"
	out, err := exec.Command("/bin/bash", "-c", script).CombinedOutput()
	if got := "write " + path + " 644\n" + strings.TrimSpace(string(want)) + "\n"; err != nil || string(out) != got {
		t.Errorf("gemini_settings wrote %q (%v), want %q", out, err, got)
	}
}

// The guest gets the base URL and the placeholder in place of the key, once each, whatever policy env set.
func TestWithKeyEnv(t *testing.T) {
	k := heldKey(t, tool.ToolClaude, "ANTHROPIC_API_KEY="+fakeKey)
	got := withKeyEnv([]string{"A=1", "ANTHROPIC_BASE_URL=https://policy.example", "B=2"}, k, nil)
	want := []string{"A=1", "B=2", "ANTHROPIC_BASE_URL=http://127.0.0.1:3129", "ANTHROPIC_AUTH_TOKEN=emu-proxy-held"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("withKeyEnv %q, want %q", got, want)
	}
	// A subscription token's placeholder goes in CLAUDE_CODE_OAUTH_TOKEN, with no ANTHROPIC_AUTH_TOKEN beside it.
	k = heldKey(t, tool.ToolClaude, "CLAUDE_CODE_OAUTH_TOKEN="+fakeKey)
	got = withKeyEnv([]string{"A=1"}, k, nil)
	want = []string{"A=1", "ANTHROPIC_BASE_URL=http://127.0.0.1:3129", "CLAUDE_CODE_OAUTH_TOKEN=emu-proxy-held"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("oauth withKeyEnv %q, want %q", got, want)
	}
}

// A Linux guest's container cannot start codex's sandbox, so its codex is told; a macOS guest's codex is not.
func TestGuestCommandCodexSandbox(t *testing.T) {
	for _, linux := range []bool{true, false} {
		got := guestCommand(&driver.RunOptions{Tool: tool.ToolCodex}, nil, linux)
		if told := strings.Contains(strings.Join(got, "\n"), guide.CodexNoSandbox); told != linux {
			t.Errorf("linux %v: command %q", linux, got)
		}
	}
}

// A codex session's plan takes its base URL as a config argument ahead of its own, and its env holds no key.
func TestSessionPlanCodexKey(t *testing.T) {
	r := keyRig(t, "OPENAI_API_KEY="+fakeKey)
	o := r.opts()
	o.Tool = tool.ToolCodex
	dir := t.TempDir()
	p, err := r.d.sessionPlan(context.Background(), driver.Session{Opts: o, Slug: r.slug, Login: dir})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "codex-auth.json")); err != nil || !strings.Contains(string(b), tool.PlaceholderKey) {
		t.Errorf("auth.json %s, %v", b, err)
	}
	if want := append([]string{"codex", "-c", `openai_base_url="http://127.0.0.1:3129/v1"`, "-c", `web_search="disabled"`},
		driver.ToolArgs(o, r.d.plat.linux)...); !reflect.DeepEqual(p.command, want) {
		t.Errorf("command %q, want %q", p.command, want)
	}
	if len(p.keys) != 1 || p.keys[0].Value != fakeKey {
		t.Fatalf("the plan holds no key: %v", p.keys.Names())
	}
	if !slices.Contains(p.env, "OPENAI_API_KEY="+tool.PlaceholderKey) || strings.Contains(strings.Join(p.env, "\n"), fakeKey) {
		t.Errorf("env %q", p.env)
	}
	if !strings.Contains(p.banner(), "OPENAI_API_KEY held by the host's key forwarder, provider-side tools refused") {
		t.Errorf("banner %q", p.banner())
	}

	// The repo's provider_tools go to the forwarder and the banner; with web_search among them codex keeps its search.
	o.ProviderTools = []keyproxy.ProviderTool{keyproxy.WebSearch}
	if p, err = r.d.sessionPlan(context.Background(), driver.Session{Opts: o, Slug: r.slug, Login: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(p.command, `web_search="disabled"`) {
		t.Errorf("command %q turns off the search the policy allows", p.command)
	}
	if got := keyArgs(p.keys, nil, "/t/k.sock"); !slices.Contains(got, "--provider-tools") || got[slices.Index(got, "--provider-tools")+1] != "web_search" {
		t.Errorf("forwarder args %q", got)
	}
	o.AllowBetas = []string{"new-thing-2026-12-01"}
	if p, err = r.d.sessionPlan(context.Background(), driver.Session{Opts: o, Slug: r.slug, Login: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if got := keyArgs(p.keys, nil, "/t/k.sock"); !slices.Contains(got, "--allow-betas") || got[slices.Index(got, "--allow-betas")+1] != "new-thing-2026-12-01" {
		t.Errorf("forwarder args %q lack --allow-betas", got)
	}
	if !strings.HasSuffix(p.banner(), ", provider-side tools allowed: web_search") {
		t.Errorf("banner %q", p.banner())
	}
}

// A session with a held key starts the forwarder in the proxy VM before its own VM (D-511), gives it the key on stdin
// only, forwards the guest's key port to its socket, sends the guest only the URL and placeholder, and ends it (stdin
// closed, socket directory gone) before the export. Nothing the session leaves on the host holds the key.
func TestSessionHoldsKey(t *testing.T) {
	r := keyRig(t, "ANTHROPIC_API_KEY="+fakeKey)
	var dirMode fs.FileMode
	r.onTool = func(*fakeProc) {
		if fi, err := os.Stat(filepath.Dir(sidecarSocket(r.starts[0]))); err == nil {
			dirMode = fi.Mode().Perm()
		}
	}
	rc, err := r.runSession(r.opts())
	if err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	if !inOrder(r.log(), []string{"start keyproxy", "emu-vm clone --mac 02:65:6d:75:00:01", "start ssh tunnel", "ssh receive env",
		"start ssh tool", "signal tunnel TERM", "ssh kill agent"}) {
		t.Errorf("events %q", r.log())
	}
	kp := r.starts[0]
	sock := sidecarSocket(kp)
	// The forwarder runs in the proxy VM, as its admin, and leaves through Squid's keys listener there (3130); the
	// guest's tunnel reaches the relay's socket for the held claude dev listener, which refuses api.anthropic.com
	// (#186).
	if remote := kp.args[len(kp.args)-1]; !isSidecar(kp, roleKeyProxy) || !kp.setpgid || !strings.Contains(remote, " "+strconv.Itoa(proxy.SquidPortKeys)+" --provider ") ||
		kp.args[slices.Index(kp.args, "-l")+1] != linuxAdmin || strings.Contains(strings.Join(kp.args, " "), fakeKey) {
		t.Errorf("forwarder %+v", kp)
	}
	if !strings.Contains(kp.args[len(kp.args)-1], dockerdriver.SidecarLogOpts) {
		t.Errorf("the forwarder's log in the proxy VM is not bounded: %q", kp.args)
	}
	fwd := guestPort + ":" + r.d.proxyVM().sock(proxy.VMListener(0, proxy.NetDev, proxy.ClassOf(tool.ToolClaude, true)).Port)
	if !slices.ContainsFunc(r.starts, func(s procSpec) bool { return slices.Contains(s.args, fwd) }) {
		t.Errorf("no tunnel forwards %s (the relay's socket for the vm0-dev-claude-held listener)", fwd)
	}
	if filepath.Dir(filepath.Dir(sock)) != r.c.TmpDir || dirMode != 0o700 {
		t.Errorf("socket %s: its directory, mode %v during the session, is not a 0700 one in EMU_TMP %s", sock, dirMode, r.c.TmpDir)
	}
	select {
	case line := <-r.keyLine:
		if line != fakeKey+"\n" {
			t.Errorf("the forwarder read %q on stdin", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the forwarder read nothing on stdin")
	}
	select {
	case <-r.keyEOF:
	case <-time.After(5 * time.Second):
		t.Error("the forwarder's stdin was never closed")
	}
	if exists(filepath.Dir(sock)) {
		t.Errorf("the socket's directory %s outlived the session", filepath.Dir(sock))
	}
	tun := r.starts[2].args
	if i := slices.Index(tun, "-R"); i < 0 || tun[i+2] != "-R" || tun[i+3] != keyForward(sock) {
		t.Errorf("tunnel %q lacks -R %s", tun, keyForward(sock))
	}
	env := r.stdins["receive env"]
	if strings.Contains(env, fakeKey) ||
		!strings.Contains(env, envFile([]string{"ANTHROPIC_BASE_URL=http://127.0.0.1:3129", "ANTHROPIC_AUTH_TOKEN=emu-proxy-held"})) {
		t.Errorf("the guest's env:\n%s", env)
	}
	for _, dir := range []string{r.c.StateDir, r.c.TmpDir} {
		_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(fakeKey)) {
				t.Errorf("%s holds the key", p)
			}
			return nil
		})
	}
}

// Claude Code's welcome screens are marked as done in the guest's HOME over the admin's login, once home.tar is in and
// before HOME is listed, when the forwarder holds claude's key. Without a held key the guest's file is not touched.
func TestWelcomeIsSkippedWithAHeldKey(t *testing.T) {
	r := keyRig(t, "CLAUDE_CODE_OAUTH_TOKEN="+fakeKey)
	r.labels[macLayout.claudeWelcomeCommand()] = "skip welcome"
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	if !inOrder(r.log(), []string{"ssh seed", "ssh skip welcome", "ssh list home", "start ssh tool"}) || r.users["skip welcome"] != "admin" {
		t.Errorf("events %q, over %q's login", r.log(), r.users["skip welcome"])
	}

	r = newRig(t)
	r.seed()
	r.labels[macLayout.claudeWelcomeCommand()] = "skip welcome"
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v", rc, err)
	}
	if slices.Contains(r.log(), "ssh skip welcome") {
		t.Errorf("without a held key: %q", r.log())
	}
}

// A forwarder that exits before it listens ends the session before a VM boots, with its reason, and leaves nothing.
func TestSessionKeyForwarderFails(t *testing.T) {
	r := keyRig(t, "ANTHROPIC_API_KEY="+fakeKey)
	r.keyFails = true
	_, err := r.runSession(r.opts())
	if err == nil || !strings.Contains(err.Error(), "address already in use") || strings.Contains(err.Error(), fakeKey) {
		t.Fatalf("err %v", err)
	}
	if got := r.log(); !reflect.DeepEqual(got, []string{"start keyproxy"}) {
		t.Errorf("events %q", got)
	}
	if left, _ := os.ReadDir(r.c.TmpDir); slices.ContainsFunc(left, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), "keys-") }) {
		t.Errorf("the socket's directory outlived the failure: %v", left)
	}
}

// A session without a forwarded key starts no forwarder and its tunnel forwards no key port.
func TestSessionWithoutKey(t *testing.T) {
	r := newRig(t)
	r.seed()
	if rc, err := r.runSession(r.opts()); err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	for _, s := range r.starts {
		if isSidecar(s, roleKeyProxy) {
			t.Errorf("started the key forwarder %q", s.args)
		}
	}
	// The dev session's tunnel forwards the proxy and the Go module proxy, each to the relay's socket, nothing else.
	tun := strings.Join(r.starts[1].args, " ")
	if n := strings.Count(tun, "-R "); n != 2 || !strings.Contains(tun, "-R "+guestGoProxy+":"+r.d.proxyVM().sock(goproxy.GitHubPort)+" ") {
		t.Errorf("tunnel has %d -R: %q", n, tun)
	}
	if env := r.stdins["receive env"]; !strings.Contains(env, envFile([]string{"GOPROXY=" + goproxyURL + ",direct"})) {
		t.Errorf("the dev guest's env lacks GOPROXY:\n%s", env)
	}
}

// --publish and the policy publish key both reach the VM plan as Session.Publish; emu's four tunnel ports are refused
// from either, and another port still plans. The constants must be the ports the tunnel strings name.
func TestPublishRefusesTunnelPorts(t *testing.T) {
	if guestPort != "127.0.0.1:"+strconv.Itoa(guestProxyPort) || guestKeys != "127.0.0.1:"+strconv.Itoa(guestKeysPort) ||
		guestMCP != "127.0.0.1:"+strconv.Itoa(guestMCPPort) || guestGoProxy != "127.0.0.1:"+strconv.Itoa(guestGoProxyPort) {
		t.Fatalf("tunnel port constants %d, %d, %d, %d do not match %q, %q, %q, %q", guestProxyPort, guestKeysPort, guestMCPPort,
			guestGoProxyPort, guestPort, guestKeys, guestMCP, guestGoProxy)
	}
	r := keyRig(t, "OPENAI_API_KEY="+fakeKey)
	for _, port := range []int{guestProxyPort, guestKeysPort, guestMCPPort, guestGoProxyPort} {
		for _, src := range []string{"flag", "policy"} {
			o := r.opts()
			if src == "flag" {
				o.Publish = []int{port}
			} else {
				o.RepoPublish = []int{port}
			}
			pub := driver.Published{Addr: "127.0.0.2", Ports: o.PublishPorts()}
			_, err := r.d.sessionPlan(context.Background(), driver.Session{Opts: o, Slug: r.slug, Publish: pub})
			if err == nil || !strings.Contains(err.Error(), "cannot publish port") || !strings.Contains(err.Error(), strconv.Itoa(port)) {
				t.Errorf("publish %d from the %s: err %v, want the port refused", port, src, err)
			}
		}
	}
	o := r.opts()
	o.Publish = []int{3000}
	if _, err := r.d.sessionPlan(context.Background(), driver.Session{Opts: o, Slug: r.slug, Publish: driver.Published{Addr: "127.0.0.2", Ports: o.PublishPorts()}}); err != nil {
		t.Errorf("publish 3000 refused: %v", err)
	}
}

// An omp session with a subscription token in the env file and the shared ChatGPT login: the host's forwarder holds
// both, the guest gets placeholders and no token, and models.yml naming the forwarder is staged with the login.
func TestSessionPlanOmpLogin(t *testing.T) {
	r := keyRig(t, "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-"+fakeKey)
	o := r.opts()
	o.Tool = tool.ToolOmp
	login, ok := tool.LoginKey(tool.ToolOmp, "eyJ.CHATGPT"+fakeKey+".sig")
	if !ok {
		t.Fatal("omp's login is not held")
	}
	dir := t.TempDir()
	p, err := r.d.sessionPlan(context.Background(), driver.Session{Opts: o, Slug: r.slug, Login: dir, LoginKey: &login})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.keys.Providers(), []keyproxy.Provider{keyproxy.Anthropic, keyproxy.ChatGPT}) {
		t.Fatalf("held %v", p.keys.Providers())
	}
	if got := keyArgs(p.keys, nil, "/t/k.sock"); !containsSeq(got, []string{"--provider", "anthropic", "--auth", "oauth", "--provider", "chatgpt"}) {
		t.Errorf("forwarder args %q", got)
	}
	if env := strings.Join(p.env, "\n"); strings.Contains(env, fakeKey) || !slices.Contains(p.env, "ANTHROPIC_OAUTH_TOKEN="+tool.OmpOAuthPlaceholder) ||
		!slices.Contains(p.env, "PI_CODEX_WEBSOCKET=0") || !slices.Contains(p.env, "ANTHROPIC_BASE_URL="+keyURL) {
		t.Errorf("guest env %q", p.env)
	}
	b, err := os.ReadFile(filepath.Join(dir, "omp-models.yml"))
	if err != nil || !strings.Contains(string(b), keyURL+"/backend-api") || strings.Contains(string(b), fakeKey) {
		t.Errorf("models.yml %s, %v", b, err)
	}
	if p.class.String() != "omp-claude-codex" {
		t.Errorf("class %s", p.class)
	}
}

// A codex session with the shared login: the forwarder holds the token, and the guest gets the forwarder's URL and an
// auth.json with the placeholder.
func TestSessionPlanCodexLogin(t *testing.T) {
	r := keyRig(t, "")
	o := r.opts()
	o.Tool = tool.ToolCodex
	login, ok := tool.LoginKey(tool.ToolCodex, "eyJ.CHATGPT"+fakeKey+".sig")
	if !ok {
		t.Fatal("codex's login is not held")
	}
	dir := t.TempDir()
	p, err := r.d.sessionPlan(context.Background(), driver.Session{Opts: o, Slug: r.slug, Login: dir, LoginKey: &login})
	if err != nil {
		t.Fatal(err)
	}
	if got := keyArgs(p.keys, nil, "/t/k.sock"); !containsSeq(got, []string{"--provider", "chatgpt"}) {
		t.Errorf("forwarder args %q", got)
	}
	b, err := os.ReadFile(filepath.Join(dir, "codex-auth.json"))
	if err != nil || !strings.Contains(string(b), tool.PlaceholderKey) {
		t.Errorf("auth.json %s, %v", b, err)
	}
	if cmd := strings.Join(p.command, " "); !strings.Contains(cmd, `openai_base_url="`+keyURL+`/backend-api/codex"`) ||
		strings.Contains(cmd+strings.Join(p.env, " ")+string(b), fakeKey) {
		t.Errorf("guest command %q, env %q", p.command, p.env)
	}
	if p.class.String() != "codex-held" {
		t.Errorf("class %s", p.class)
	}
}

func containsSeq(a, want []string) bool {
	for i := 0; i+len(want) <= len(a); i++ {
		if slices.Equal(a[i:i+len(want)], want) {
			return true
		}
	}
	return false
}
