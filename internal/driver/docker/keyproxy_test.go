package docker

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/guide"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// fakeKey stands in for a provider key; nothing it is sent to is real.
const fakeKey = "sk-ant-api03-FAKEFAKEFAKE"

// envValues are the -e entries of docker run args, by name; an entry without a value maps to "".
func envValues(args []string) map[string][]string {
	m := map[string][]string{}
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-e" {
			name, v, _ := strings.Cut(args[i+1], "=")
			m[name] = append(m[name], v)
		}
	}
	return m
}

// labels are the --label values of docker run args.
func labels(args []string) []string {
	var l []string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--label" {
			l = append(l, args[i+1])
		}
	}
	return l
}

func heldPlan(t *testing.T, o driver.RunOptions, env []string) containerPlan {
	t.Helper()
	h := containerHost{env: env, keyImage: "emu-keyproxy:0123", term: "xterm", pid: 7, now: time.Unix(1795000000, 0)}
	p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", h)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var claudeOpts = driver.RunOptions{Tool: tool.ToolClaude, CPUs: "2", Net: proxy.NetDev, Timeout: sys.Timeout(time.Hour)}

func TestPlanContainerHeldKey(t *testing.T) {
	p := heldPlan(t, claudeOpts, []string{"ANTHROPIC_API_KEY=" + fakeKey, "ANTHROPIC_AUTH_TOKEN=tok-FAKE"})
	if p.keys == nil {
		t.Fatal("no key forwarder planned")
	}
	name := p.id.String() + "-keys"
	if p.keys.name != name || len(p.keys.keys) != 1 || p.keys.keys[0].Value != fakeKey || p.keys.keys[0].Name != "ANTHROPIC_API_KEY" {
		t.Errorf("keys = %s %s", p.keys.name, p.keys.keys.Names())
	}
	// The key is in neither container's arguments nor the session client's environment.
	for _, s := range [][]string{p.args, p.keys.args, p.env} {
		if strings.Contains(strings.Join(s, " "), "FAKE") {
			t.Errorf("key in %q", s)
		}
	}
	env := envValues(p.args)
	url := "http://" + name + ":8080"
	if v := env["ANTHROPIC_BASE_URL"]; !slices.Equal(v, []string{url}) {
		t.Errorf("ANTHROPIC_BASE_URL = %q, want %s", v, url)
	}
	if v := env["ANTHROPIC_AUTH_TOKEN"]; !slices.Equal(v, []string{tool.PlaceholderKey}) {
		t.Errorf("ANTHROPIC_AUTH_TOKEN = %q", v)
	}
	if _, ok := env["ANTHROPIC_API_KEY"]; ok {
		t.Error("ANTHROPIC_API_KEY reaches the session")
	}
	if len(p.env) != 0 {
		t.Errorf("session client env = %q", p.env)
	}
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		if v := env[k]; len(v) != 1 || !slices.Contains(strings.Split(v[0], ","), name) || !slices.Contains(strings.Split(v[0], ","), proxy.ProxyHost) {
			t.Errorf("%s = %q, want it to name %s", k, v, name)
		}
	}
	if !strings.HasSuffix(p.banner, "\n  ANTHROPIC_API_KEY held by "+name+", provider-side tools refused") {
		t.Errorf("banner %q", p.banner)
	}
}

// A subscription token is held like a key: the forwarder presents it as an OAuth bearer, and the session's tool gets
// the placeholder in CLAUDE_CODE_OAUTH_TOKEN and no ANTHROPIC_AUTH_TOKEN.
func TestPlanContainerHeldOAuthToken(t *testing.T) {
	const token = "sk-ant-oat01-FAKEFAKEFAKE"
	env := []string{"CLAUDE_CODE_OAUTH_TOKEN=" + token}
	p := heldPlan(t, claudeOpts, append(env, "ANTHROPIC_API_KEY="+fakeKey))
	if p.keys == nil || len(p.keys.keys) != 1 || p.keys.keys[0].Name != "CLAUDE_CODE_OAUTH_TOKEN" || p.keys.keys[0].Value != token {
		t.Fatalf("keys = %v", p.keys)
	}
	for _, s := range [][]string{p.args, p.keys.args, p.env} {
		if strings.Contains(strings.Join(s, " "), "FAKE") {
			t.Errorf("token in %q", s)
		}
	}
	if !containsRun(p.keys.args, []string{"--provider", "anthropic", "--auth", "oauth"}) {
		t.Errorf("forwarder args %q", p.keys.args)
	}
	got := envValues(p.args)
	if v := got["CLAUDE_CODE_OAUTH_TOKEN"]; !slices.Equal(v, []string{tool.PlaceholderKey}) {
		t.Errorf("CLAUDE_CODE_OAUTH_TOKEN = %q", v)
	}
	for _, k := range []string{"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY"} {
		if v, ok := got[k]; ok {
			t.Errorf("%s = %q reaches the session", k, v)
		}
	}
	if v := got["ANTHROPIC_BASE_URL"]; !slices.Equal(v, []string{"http://" + p.keys.name + ":8080"}) {
		t.Errorf("ANTHROPIC_BASE_URL = %q", v)
	}
}

func TestKeyArgs(t *testing.T) {
	p := heldPlan(t, claudeOpts, []string{"ANTHROPIC_AUTH_TOKEN=" + fakeKey})
	a := p.keys.args
	if !slices.Equal(a[:3], []string{"run", "-i", "--rm"}) {
		t.Errorf("args start %q", a[:3])
	}
	for _, want := range [][]string{
		{"--name", p.id.Keys()}, {"--network", p.id.KeysNetwork()}, {"--cap-drop", "ALL"}, {"--user", "1000:1000"},
		{"--ulimit", "core=0"}, {"--pids-limit", "64"},
		{"-e", "HTTPS_PROXY=http://emu-proxy-keys:3130"},
		{"emu-keyproxy:0123", "--provider", "anthropic", "--auth", "bearer", "--port", "8080", "--exit-on-stdin-eof"},
	} {
		if !containsRun(a, want) {
			t.Errorf("args %q lack %q", a, want)
		}
	}
	if !slices.Contains(a, "--read-only") {
		t.Errorf("args %q not read-only", a)
	}
	if !containsRun(a, strings.Fields(SidecarLogOpts)) {
		t.Errorf("args %q do not bound the container's log", a)
	}
	// The session's own label, reused: emu watch and emu reap find the forwarder through it.
	want := []string{"emu=1", "emu.deadline=1795003600", "emu.session=" + p.id.String(), instanceLabel + "=" + currentInstance()}
	if got := labels(a); !slices.Equal(got, want) {
		t.Errorf("labels %q, want %q", got, want)
	}
	if !slices.Contains(labels(p.args), "emu.session="+p.id.String()) {
		t.Errorf("session labels %q lack emu.session", labels(p.args))
	}
	if env := envValues(a); len(env) != 1 {
		t.Errorf("forwarder env %q: only HTTPS_PROXY belongs there", env)
	}
	// A key from ANTHROPIC_API_KEY keeps the provider's default header: no --auth.
	if p := heldPlan(t, claudeOpts, []string{"ANTHROPIC_API_KEY=" + fakeKey}); slices.Contains(p.keys.args, "--auth") {
		t.Errorf("api key args %q carry --auth", p.keys.args)
	}
	// It joins the session's network only after it runs; the session never joins the keys network.
	if p.keys.network != p.id.Network() || slices.Contains(p.args, p.id.KeysNetwork()) {
		t.Errorf("forwarder joins %q; session args %q", p.keys.network, p.args)
	}
	// A held-key session's network comes from the held class's slice.
	if got := p.class; got != proxy.ClassOf(tool.ToolClaude, true) {
		t.Errorf("class %s, want claude-held", got)
	}
	// Both profiles' forwarders leave through the keys listener, under the alias only the keys network has.
	o := claudeOpts
	o.Net = proxy.NetLLM
	if p := heldPlan(t, o, []string{"ANTHROPIC_API_KEY=" + fakeKey}); !containsRun(p.keys.args, []string{"-e", "HTTPS_PROXY=http://emu-proxy-keys:3130"}) {
		t.Errorf("llm args %q", p.keys.args)
	}
}

// containsRun reports whether want appears in a as consecutive elements.
func containsRun(a, want []string) bool {
	for i := 0; i+len(want) <= len(a); i++ {
		if slices.Equal(a[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

func TestPlanContainerNoHeldKey(t *testing.T) {
	for _, tc := range []struct {
		name string
		o    driver.RunOptions
		env  []string
	}{
		{"claude subscription", claudeOpts, nil},
		// Neither a key nor the shared login (a login in HOME at most): no forwarder, and codex's own arguments only.
		{"codex without a held key", driver.RunOptions{Tool: tool.ToolCodex, CPUs: "2", Net: proxy.NetDev}, nil},
	} {
		// No forwarder image is needed when nothing is held.
		p, err := planContainer(&tc.o, repo.SlugFor("/r/s"), "img", containerHost{env: tc.env, pid: 7, now: time.Unix(1795000000, 0)})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		env := envValues(p.args)
		if p.keys != nil || env["ANTHROPIC_BASE_URL"] != nil || env["ANTHROPIC_AUTH_TOKEN"] != nil || !slices.Equal(p.env, tc.env) {
			t.Errorf("%s: keys %v, env %q, client env %q", tc.name, p.keys, env, p.env)
		}
		if v := env["NO_PROXY"]; !slices.Equal(v, []string{"localhost,127.0.0.1,::1," + proxy.ProxyHost + "," + proxy.GoProxyHost}) {
			t.Errorf("%s: NO_PROXY %q", tc.name, v)
		}
		if strings.Contains(strings.Join(p.args, " "), "openai_base_url") {
			t.Errorf("%s: args %q point codex at a forwarder", tc.name, p.args)
		}
	}
}

func TestPlanContainerKeyErrors(t *testing.T) {
	o := claudeOpts
	slug := repo.SlugFor("/r/s")
	h := containerHost{env: []string{"ANTHROPIC_API_KEY=" + fakeKey}, pid: 7, now: time.Unix(1795000000, 0)}
	if _, err := planContainer(&o, slug, "img", h); err == nil {
		t.Error("held key without a forwarder image accepted")
	}
	h.keyImage = "emu-keyproxy:0123"
	h.env = []string{"ANTHROPIC_API_KEY=sk-FAKE\"bad"}
	_, err := planContainer(&o, slug, "img", h)
	if err == nil || !strings.Contains(err.Error(), "ANTHROPIC_API_KEY") || strings.Contains(err.Error(), "FAKE") {
		t.Errorf("bad key: %v", err)
	}
}

// A policy value for a variable the forwarder sets would reach docker beside the forwarder's.
func TestPlanContainerPolicyBaseURL(t *testing.T) {
	o := claudeOpts
	o.Env = map[string]string{"ANTHROPIC_BASE_URL": "http://elsewhere", "FOO": "bar"}
	p := heldPlan(t, o, []string{"ANTHROPIC_API_KEY=" + fakeKey})
	env := envValues(p.args)
	if v := env["ANTHROPIC_BASE_URL"]; !slices.Equal(v, []string{p.keys.url}) || !slices.Equal(env["FOO"], []string{"bar"}) {
		t.Errorf("env %q", env)
	}
	p = heldPlan(t, o, nil)
	if v := envValues(p.args)["ANTHROPIC_BASE_URL"]; !slices.Equal(v, []string{"http://elsewhere"}) {
		t.Errorf("keyless ANTHROPIC_BASE_URL %q", v)
	}
}

func TestHeadBuffer(t *testing.T) {
	b := &headBuffer{max: 5}
	for _, s := range []string{"abc", "defg", "hij"} {
		if n, err := b.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	if b.String() != "abcde" {
		t.Errorf("kept %q", b.String())
	}
}

func TestParseSessionMembers(t *testing.T) {
	out := "emu-claude-s-7\trunning\temu-claude-s-7\t2026-11-29 07:27:08 +0000 UTC\t\t1795000000\t\n" +
		"emu-claude-s-7-keys\trunning\temu-claude-s-7\t2026-11-29 08:27:08 +0100 CET\tabc\t\t\n\n" +
		"x\trunning\tx\tyesterday\t\t\t\n" +
		"z\texited\tz\t2026-11-29 07:27:08 +0000 UTC\t\tsoon\t\n" +
		"y\trunning\n"
	ms, errs := parseSessionMembers(out)
	if ms[0].Deadline.Unix != 1795000000 || ms[1].Deadline.Unix != 0 {
		t.Errorf("deadlines %v, %v", ms[0].Deadline, ms[1].Deadline)
	}
	if len(ms) != 2 || len(errs) != 3 {
		t.Fatalf("members %+v, errors %v", ms, errs)
	}
	if !ms[0].Created.Equal(ms[1].Created) || ms[1].Name != "emu-claude-s-7-keys" || ms[1].Session != "emu-claude-s-7" || ms[1].State != "running" || ms[0].Instance != "" || ms[1].Instance != "abc" {
		t.Errorf("members %+v", ms)
	}
}

func TestOrphanSidecars(t *testing.T) {
	now := time.Unix(1795000000, 0)
	old, young := now.Add(-2*time.Minute), now.Add(-10*time.Second)
	ms := []sessionMember{
		{Name: "a", State: "running", Session: "a", Created: old},
		{Name: "a-keys", State: "running", Session: "a", Created: old}, // its session runs
		{Name: "b", State: "exited", Session: "b", Created: old},
		{Name: "b-keys", State: "running", Session: "b", Created: old},   // its session ended
		{Name: "c-keys", State: "running", Session: "c", Created: old},   // its session is gone
		{Name: "d-keys", State: "running", Session: "d", Created: young}, // its session may still be starting
		{Name: "e", State: "created", Session: "e", Created: young},
		{Name: "e-keys", State: "exited", Session: "e", Created: old},
	}
	if got, want := orphanSidecars(ms, now), []string{"b-keys", "c-keys"}; !slices.Equal(got, want) {
		t.Errorf("orphanSidecars = %q, want %q", got, want)
	}
}

// An ended or never-started session container is removed by the reaper only once its deadline is past by netGrace: before that emu run
// or its watcher may still be reading its exit state. A running one, a sidecar and one without a deadline are not.
func TestEndedSessions(t *testing.T) {
	now := time.Unix(1795000000, 0)
	past := Deadline{Unix: now.Unix() - int64(netGrace/time.Second) - 1}
	ms := []sessionMember{
		{Name: "a", State: "exited", Session: "a", Deadline: past},
		{Name: "b", State: "dead", Session: "b", Deadline: past},
		{Name: "c", State: "exited", Session: "c", Deadline: Deadline{Unix: now.Unix()}}, // an owner may still be reading it
		{Name: "d", State: "running", Session: "d", Deadline: past},
		{Name: "e", State: "exited", Session: "e"}, // no deadline label
		{Name: "a-keys", State: "exited", Session: "a", Deadline: past},
		{Name: "f", State: "created", Session: "f", Deadline: past},                       // never started, deadline long past
		{Name: "g", State: "created", Session: "g", Deadline: Deadline{Unix: now.Unix()}}, // an emu run may be about to start it
		{Name: "h", State: "created", Session: "h"},                                       // no deadline label
	}
	if got, want := endedSessions(ms, now), []string{"a", "b", "f"}; !slices.Equal(got, want) {
		t.Errorf("endedSessions = %q, want %q", got, want)
	}
}

func TestPlanContainerGemini(t *testing.T) {
	o := claudeOpts
	o.Tool = tool.ToolGemini
	p := heldPlan(t, o, []string{"GEMINI_API_KEY=" + fakeKey, "NO_BROWSER=true"})
	if p.keys == nil {
		t.Fatal("no key forwarder planned")
	}
	name := p.id.String() + "-keys"
	if !containsRun(p.keys.args, []string{"emu-keyproxy:0123", "--provider", "gemini", "--port", "8080", "--exit-on-stdin-eof"}) {
		t.Errorf("forwarder args %q", p.keys.args)
	}
	for _, s := range [][]string{p.args, p.keys.args, p.env} {
		if strings.Contains(strings.Join(s, " "), "FAKE") {
			t.Errorf("key in %q", s)
		}
	}
	env := envValues(p.args)
	if v := env["GOOGLE_GEMINI_BASE_URL"]; !slices.Equal(v, []string{"http://" + name + ":8080"}) {
		t.Errorf("GOOGLE_GEMINI_BASE_URL = %q", v)
	}
	if v := env["GEMINI_API_KEY"]; !slices.Equal(v, []string{tool.PlaceholderKey}) {
		t.Errorf("GEMINI_API_KEY = %q, want the placeholder", v)
	}
	if v := env["GEMINI_CLI_SYSTEM_SETTINGS_PATH"]; !slices.Equal(v, []string{"/etc/emu-gemini-held-key.json"}) {
		t.Errorf("GEMINI_CLI_SYSTEM_SETTINGS_PATH = %q", v)
	}
	// NO_BROWSER is passed by name, its value in the client's environment, as before.
	if v := env["NO_BROWSER"]; !slices.Equal(v, []string{""}) || !slices.Equal(p.env, []string{"NO_BROWSER=true"}) {
		t.Errorf("NO_BROWSER = %q, client env %q", v, p.env)
	}
}

func TestPlanContainerCodex(t *testing.T) {
	o := claudeOpts
	o.Tool = tool.ToolCodex
	o.Yolo = true
	o.Extra = []string{"exec", "hi"}
	p := heldPlan(t, o, []string{"OPENAI_API_KEY=" + fakeKey})
	if p.keys == nil {
		t.Fatal("no key forwarder planned")
	}
	name := p.id.String() + "-keys"
	if !containsRun(p.keys.args, []string{"emu-keyproxy:0123", "--provider", "openai", "--port", "8080", "--exit-on-stdin-eof"}) {
		t.Errorf("forwarder args %q", p.keys.args)
	}
	for _, s := range [][]string{p.args, p.keys.args, p.env} {
		if strings.Contains(strings.Join(s, " "), "FAKE") {
			t.Errorf("key in %q", s)
		}
	}
	env := envValues(p.args)
	if v := env["OPENAI_API_KEY"]; !slices.Equal(v, []string{tool.PlaceholderKey}) {
		t.Errorf("OPENAI_API_KEY = %q, want the placeholder", v)
	}
	if env["OPENAI_BASE_URL"] != nil || len(p.env) != 0 {
		t.Errorf("OPENAI_BASE_URL %q, client env %q", env["OPENAI_BASE_URL"], p.env)
	}
	if v := env["NO_PROXY"]; len(v) != 1 || !strings.HasSuffix(v[0], ","+name) {
		t.Errorf("NO_PROXY %q lacks the forwarder", v)
	}
	if fs := p.keys.keys.SessionFiles(p.keys.url); len(fs) != 1 || fs[0].Home != ".codex/auth.json" {
		t.Errorf("session files %+v, want codex's auth.json", fs)
	}
	// The base URL is a config argument ahead of codex's own, which keep their order; codex's web search is off
	// because the policy allows no provider-side tool.
	i := slices.Index(p.args, "img")
	want := append([]string{"img"}, codexLinked("codex", "-c", `openai_base_url="http://`+name+`:8080/v1"`, "-c", `web_search="disabled"`,
		"--no-daemon", "-c", "developer_instructions="+strconv.Quote(guide.Prompt), "--dangerously-bypass-approvals-and-sandbox", "exec", "hi")...)
	if got := p.args[i:]; !slices.Equal(got, want) {
		t.Errorf("command %q, want %q", got, want)
	}
}

// The repo's provider_tools reach the forwarder as --provider-tools, the banner names them, and codex keeps its web
// search when web_search is among them.
func TestPlanContainerProviderTools(t *testing.T) {
	o := claudeOpts
	o.Tool = tool.ToolCodex
	o.ProviderTools = []keyproxy.ProviderTool{keyproxy.WebSearch, keyproxy.WebFetch}
	p := heldPlan(t, o, []string{"OPENAI_API_KEY=" + fakeKey})
	if p.keys == nil {
		t.Fatal("no key forwarder planned")
	}
	if !containsRun(p.keys.args, []string{"--provider", "openai", "--provider-tools", "web_search,web_fetch", "--port"}) {
		t.Errorf("forwarder args %q", p.keys.args)
	}
	if containsRun(p.keys.args, []string{"--allow-betas"}) {
		t.Errorf("forwarder args %q carry --allow-betas unasked", p.keys.args)
	}
	if !strings.HasSuffix(p.banner, ", provider-side tools allowed: web_search, web_fetch") {
		t.Errorf("banner %q", p.banner)
	}
	if slices.Contains(p.args, `web_search="disabled"`) {
		t.Errorf("codex's web search is off although the policy allows it: %q", p.args)
	}
}

// An omp session with a subscription token in the env file and the shared ChatGPT login has one forwarder holding
// both: the session gets omp's OAuth placeholder, the base URL and SSE in its env, models.yml for ChatGPT, no token,
// and the egress class of both held providers.
func TestPlanContainerOmpBothProviders(t *testing.T) {
	const token = "sk-ant-oat01-FAKEFAKEFAKE"
	login, ok := tool.LoginKey(tool.ToolOmp, "eyJ.FAKECHATGPT.sig")
	if !ok {
		t.Fatal("omp's login is not held")
	}
	o := driver.RunOptions{Tool: tool.ToolOmp, CPUs: "2", Net: proxy.NetLLM, Timeout: sys.Timeout(time.Hour)}
	h := containerHost{env: []string{"CLAUDE_CODE_OAUTH_TOKEN=" + token}, keyImage: "emu-keyproxy:0123", term: "xterm",
		pid: 7, now: time.Unix(1795000000, 0), loginKey: &login}
	p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", h)
	if err != nil {
		t.Fatal(err)
	}
	if p.keys == nil || !slices.Equal(p.keys.keys.Providers(), []keyproxy.Provider{keyproxy.Anthropic, keyproxy.ChatGPT}) {
		t.Fatalf("keys %v", p.keys)
	}
	if !containsRun(p.keys.args, []string{"--provider", "anthropic", "--auth", "oauth", "--provider", "chatgpt", "--port"}) {
		t.Errorf("forwarder args %q", p.keys.args)
	}
	if got := p.keys.keys.Stdin(); got != token+"\neyJ.FAKECHATGPT.sig\n" {
		t.Errorf("forwarder stdin holds %d lines", strings.Count(got, "\n"))
	}
	for _, s := range [][]string{p.args, p.keys.args, p.env} {
		if strings.Contains(strings.Join(s, " "), "FAKE") {
			t.Errorf("token in %q", s)
		}
	}
	env := envValues(p.args)
	for name, want := range map[string]string{"ANTHROPIC_OAUTH_TOKEN": tool.OmpOAuthPlaceholder,
		"ANTHROPIC_BASE_URL": p.keys.url, "PI_CODEX_WEBSOCKET": "0", "PI_CONFIG_FILES": tool.OmpSettingsFile} {
		if !slices.Equal(env[name], []string{want}) {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if _, ok := env["ANTHROPIC_API_KEY"]; ok {
		t.Error("ANTHROPIC_API_KEY reaches the session")
	}
	files := p.keys.keys.SessionFiles(p.keys.url)
	if len(files) != 1 || !strings.Contains(string(files[0].Data), p.keys.url+"/backend-api") || strings.Contains(string(files[0].Data), "FAKE") {
		t.Errorf("session files %+v", files)
	}
	if want := proxy.ClassFor(tool.ToolOmp, []keyproxy.Provider{keyproxy.Anthropic, keyproxy.ChatGPT}); p.class != want || p.class.String() != "omp-claude-codex" {
		t.Errorf("class %s, want %s", p.class, want)
	}
	if !slices.Contains(p.args, "--auto-approve") == o.Yolo {
		t.Errorf("args %q", p.args)
	}
}

// A codex session with the shared ChatGPT login: the forwarder holds the token, and the session gets its URL, an
// auth.json with the placeholder, and the class that reaches no OpenAI host.
func TestPlanContainerCodexLogin(t *testing.T) {
	login, ok := tool.LoginKey(tool.ToolCodex, "eyJ.FAKECHATGPT.sig")
	if !ok {
		t.Fatal("codex's login is not held")
	}
	o := driver.RunOptions{Tool: tool.ToolCodex, CPUs: "2", Net: proxy.NetLLM, Timeout: sys.Timeout(time.Hour)}
	h := containerHost{keyImage: "emu-keyproxy:0123", term: "xterm", pid: 7, now: time.Unix(1795000000, 0), login: "/tmp/login-7", loginKey: &login}
	p, err := planContainer(&o, repo.SlugFor("/r/s"), "img", h)
	if err != nil {
		t.Fatal(err)
	}
	if p.keys == nil || !containsRun(p.keys.args, []string{"--provider", "chatgpt", "--port"}) || p.keys.keys.Stdin() != "eyJ.FAKECHATGPT.sig\n" {
		t.Fatalf("forwarder plan %+v", p.keys)
	}
	if !containsRun(p.args, []string{"-c", `openai_base_url="` + p.keys.url + `/backend-api/codex"`, "-c", `web_search="disabled"`}) {
		t.Errorf("codex is not pointed at the forwarder: %q", p.args)
	}
	dir := t.TempDir()
	if err := driver.StageKeyFiles(dir, p.keys.keys, p.keys.url); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "codex-auth.json"))
	if err != nil || !strings.Contains(string(b), tool.PlaceholderKey) {
		t.Errorf("auth.json %s, %v", b, err)
	}
	for _, s := range [][]string{p.args, p.keys.args, p.env, {string(b)}} {
		if strings.Contains(strings.Join(s, " "), "FAKE") {
			t.Errorf("token in %q", s)
		}
	}
	if p.class != proxy.ClassOf(tool.ToolCodex, true) {
		t.Errorf("class %s", p.class)
	}
}

// The repo's allow_betas reach the container forwarder as --allow-betas.
func TestPlanContainerAllowBetas(t *testing.T) {
	o := claudeOpts
	o.AllowBetas = []string{"new-thing-2026-12-01"}
	p := heldPlan(t, o, []string{"ANTHROPIC_API_KEY=" + fakeKey})
	if p.keys == nil || !containsRun(p.keys.args, []string{"--allow-betas", "new-thing-2026-12-01", "--port"}) {
		t.Errorf("forwarder plan %+v", p.keys)
	}
}

// docker ps prints CreatedAt in the local zone, whose name may be an offset with minutes.
func TestParseSessionMembersInAnyZone(t *testing.T) {
	want := time.Date(2026, 11, 29, 7, 27, 8, 0, time.UTC)
	for _, created := range []string{"2026-11-29 07:27:08 +0000 UTC", "2026-11-29 13:12:08 +0545 +0545",
		"2026-11-29 10:57:08 +0330 +0330", "2026-11-29 04:27:08 -0300 -03"} {
		ms, errs := parseSessionMembers("k\trunning\ts\t" + created + "\t\t\t\n")
		if len(errs) != 0 || len(ms) != 1 || !ms[0].Created.Equal(want) {
			t.Errorf("%q: %+v, %v", created, ms, errs)
		}
	}
}
