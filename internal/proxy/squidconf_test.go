package proxy

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/tool"
)

const testTemplate = "@LISTENERS@\n@SOURCES@\n@BIND@\n@EGRESS@\n"

func renderTest(t *testing.T, extra bool) string {
	t.Helper()
	ps, err := ParsePools("10.1.0.0/16", "10.2.0.0/16", "10.3.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	conf, err := RenderSquidConf(testTemplate, ps, firstSquidListeners(), extra, extra)
	if err != nil {
		t.Fatal(err)
	}
	return conf
}

// The rendered configuration names each listener and the pool slices it serves: llm and dev only their own
// profile's session slices, each vendor list only the slices and VM listeners of the tool's class without a held
// key, the held refusals only the slices and listeners of the classes holding that provider.
func TestRenderSquidConfSlices(t *testing.T) {
	conf := renderTest(t, false)
	llm := func(i int) string { return fmt.Sprintf("10.1.%d.0/20", i*16) }
	dev := func(i int) string { return fmt.Sprintf("10.2.%d.0/20", i*16) }
	slices := func(f func(int) string, is ...int) []string {
		var out []string
		for _, i := range is {
			out = append(out, f(i))
		}
		return out
	}
	both := func(is ...int) string { return strings.Join(append(slices(llm, is...), slices(dev, is...)...), " ") }
	// The VM listeners named for slot 0, then the same for each later slot.
	vmSlots := func(names string) string {
		var out []string
		for s := range VMSlots {
			out = append(out, strings.ReplaceAll(names, "vm-", fmt.Sprintf("vm%d-", s)))
		}
		return strings.Join(out, " ")
	}
	for _, want := range []string{
		"http_port 3128 name=llm", "http_port 3129 name=dev", "http_port 3130 name=keys", "http_port 3151 name=goproxy",
		"http_port 3132 name=vm0-llm-claude", "http_port 3133 name=vm0-llm-claude-held",
		"http_port 3138 name=vm0-llm-omp-codex", "http_port 3139 name=vm0-llm-omp-claude-codex", "http_port 3140 name=vm0-llm-shell",
		"http_port 3141 name=vm0-dev-claude", "http_port 3149 name=vm0-dev-shell",
		"http_port 3152 name=vm1-llm-claude", "http_port 3160 name=vm1-llm-shell", "http_port 3169 name=vm1-dev-shell",
		"http_port 3170 name=vm0-verify", "http_port 3171 name=vm1-verify",
		"http_port 3172 name=vm2-llm-claude", "http_port 3189 name=vm2-dev-shell", "http_port 3190 name=vm2-verify",
		"http_port 3191 name=vm3-llm-claude", "http_port 3247 name=vm5-verify",
		"acl net_pools src 10.1.0.0/16 10.2.0.0/16",
		"acl net_llm src " + strings.Join(slices(llm, 0, 1, 2, 3, 4, 5, 6, 7, 8), " "),
		"acl net_dev src " + strings.Join(slices(dev, 0, 1, 2, 3, 4, 5, 6, 7, 8), " "),
		"acl net_claude src " + both(0),
		"acl net_codex src " + both(2),
		"acl net_anthropic_held src " + both(1, 7),
		"acl net_openai_held src " + both(3),
		"acl net_gemini_held src " + both(5),
		"acl net_chatgpt_held src " + both(3, 6, 7),
		"acl on_vm_codex myportname " + vmSlots("vm-llm-codex vm-dev-codex"),
		"acl on_vm_gemini_held myportname " + vmSlots("vm-llm-gemini-held vm-dev-gemini-held"),
		"acl on_vm_chatgpt_held myportname " + vmSlots("vm-llm-codex-held vm-llm-omp-codex vm-llm-omp-claude-codex vm-dev-codex-held vm-dev-omp-codex vm-dev-omp-claude-codex"),
		`acl claude_hosts dstdomain -n "/etc/squid/allow-llm-claude.txt"`,
		"acl anthropic_api dstdomain -n api.anthropic.com",
		"acl openai_api dstdomain -n api.openai.com",
		"acl gemini_api dstdomain -n generativelanguage.googleapis.com",
		"acl chatgpt_api dstdomain -n chatgpt.com",
		"http_access deny on_llm !net_llm", "http_access deny on_dev !net_dev !net_verify",
		"http_access deny net_verify !on_dev", "http_access deny on_vm_verify net_pools",
		"acl net_verify src " + dev(verifySlice), "acl on_vm_verify myportname " + vmSlots("vm-verify"),
		"acl on_vm_swift myportname vm0-dev-claude vm0-dev-claude-held vm0-dev-codex vm0-dev-codex-held vm0-dev-gemini vm0-dev-gemini-held vm0-dev-omp-codex vm0-dev-omp-claude-codex vm0-dev-shell vm1-dev-claude vm1-dev-claude-held vm1-dev-codex vm1-dev-codex-held vm1-dev-gemini vm1-dev-gemini-held vm1-dev-omp-codex vm1-dev-omp-claude-codex vm1-dev-shell",
		"http_access deny on_keys net_llm", "http_access deny on_keys net_dev",
		"http_access deny on_vm_llm net_pools", "http_access deny on_vm_dev net_pools",
		"http_access deny net_anthropic_held anthropic_api", "http_access deny on_vm_openai_held openai_api",
		"http_access deny net_chatgpt_held chatgpt_api", "http_access deny on_vm_chatgpt_held chatgpt_api",
		"http_access allow net_gemini gemini_hosts !private_dst !private_dst6", "http_access allow on_vm_gemini gemini_hosts !private_dst !private_dst6",
		"http_access allow net_dev dev_hosts !private_dst !private_dst6", "http_access allow on_vm_swift swift_hosts !private_dst !private_dst6",
		"http_access allow on_vm_dev dev_hosts !private_dst !private_dst6",
	} {
		if !strings.Contains(conf, want+"\n") {
			t.Errorf("squid.conf lacks %q", want)
		}
	}
	// The keys slices (the pools' last sixteenths) and the unused ones serve no session listener and no tool's hosts;
	// the dev pool's verify slice is named by net_verify alone (D-191), which no allow rule names.
	for i := 9; i < 16; i++ {
		rest := strings.ReplaceAll(conf, "acl net_verify src "+dev(verifySlice)+"\n", "")
		if strings.Contains(rest, llm(i)) || strings.Contains(rest, dev(i)) {
			t.Errorf("slice %d appears in a session ACL:\n%s", i, conf)
		}
	}
	for line := range strings.Lines(conf) {
		if strings.HasPrefix(line, "http_access allow") && (strings.Contains(line, "net_verify") || strings.Contains(line, "on_vm_verify")) {
			t.Errorf("a class rule allows the verify runs: %q", line)
		}
	}
	// No shell rule: shell reaches no vendor host.
	if strings.Contains(conf, "net_shell") || strings.Contains(conf, "shell_hosts") {
		t.Error("shell has a vendor rule")
	}
	if strings.Contains(conf, "extra_llm_hosts") {
		t.Error("an empty allow_llm list must not be served (Squid warns about an empty ACL)")
	}
	// Every held refusal comes before the first allow, so no list (allow_llm included) lets the API host through.
	lastDeny := strings.LastIndex(conf, "_api\n")
	if firstAllow := strings.Index(conf, "http_access allow"); firstAllow < lastDeny {
		t.Error("an allow rule precedes a held-key refusal")
	}
}

func TestRenderSquidConfExtraLLM(t *testing.T) {
	conf := renderTest(t, true)
	for _, want := range []string{`acl extra_llm_hosts dstdomain -n "/etc/squid/allow-llm-extra.txt"`,
		"http_access allow net_llm extra_llm_hosts !private_dst !private_dst6", "http_access allow net_dev extra_llm_hosts !private_dst !private_dst6",
		"http_access allow on_vm_llm extra_llm_hosts !private_dst !private_dst6", "http_access allow on_vm_dev extra_llm_hosts !private_dst !private_dst6"} {
		if !strings.Contains(conf, want+"\n") {
			t.Errorf("squid.conf lacks %q", want)
		}
	}
}

// Squid opens at most 128 listeners (MAXTCPLISTENPORTS, compiled in) and skips the rest with a warning, so each Squid's
// file stays well below that. Together the two have every VM slot's listeners, each once, and their files differ in the
// http_port lines alone. The second's ports are its own.
func TestTwoSquidsShareTheListeners(t *testing.T) {
	const most = 120
	in, err := ShippedInputs("../..")
	if err != nil {
		t.Fatal(err)
	}
	in.Pools = defaultTestPools(t)
	files, err := RenderProxy(in)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var rest []string
	for _, name := range VMSquidConfFiles {
		n := 0
		var other []string
		for line := range strings.Lines(files[name]) {
			port, ok := strings.CutPrefix(line, "http_port ")
			if !ok {
				other = append(other, line)
				continue
			}
			n++
			if seen[port] {
				t.Errorf("%s opens %q again", name, line)
			}
			seen[port] = true
		}
		if n == 0 || n > most {
			t.Errorf("%s has %d listeners, want 1 to %d: Squid skips those above 128", name, n, most)
		}
		rest = append(rest, strings.Join(other, ""))
	}
	if len(rest) != 2 || rest[0] != rest[1] {
		t.Error("the Squids' files differ in more than their http_port lines")
	}
	for s := range VMSlots {
		for _, l := range slotListeners(s, s+1) {
			if !seen[fmt.Sprintf("%d name=%s\n", l.Port, l.Name)] {
				t.Errorf("no Squid opens %s", l)
			}
		}
	}
	for _, line := range []string{"3250 name=vm6-llm-claude\n", "3268 name=vm6-verify\n", "3325 name=vm9-verify\n"} {
		if !strings.Contains(files[VMSquidConfFiles[1]], "http_port "+line) {
			t.Errorf("the second Squid lacks %q", line)
		}
	}
}

// The Docker stack's Squid listens for the container route and the host alone, no VM slot's tunnel. Its rules are the
// proxy VM's.
func TestStackSquidHasNoVMListener(t *testing.T) {
	in, err := ShippedInputs("../..")
	if err != nil {
		t.Fatal(err)
	}
	in.Pools = defaultTestPools(t)
	files, err := RenderProxy(in)
	if err != nil {
		t.Fatal(err)
	}
	split := func(name string) (ports []string, rules string) {
		var b strings.Builder
		for line := range strings.Lines(files[name]) {
			if port, ok := strings.CutPrefix(line, "http_port "); ok {
				ports = append(ports, strings.TrimSpace(port))
			} else {
				b.WriteString(line)
			}
		}
		return ports, b.String()
	}
	ports, rules := split(SquidConfFile)
	if want := []string{"3128 name=llm", "3129 name=dev", "3130 name=keys", "3131 name=mcp", "3151 name=goproxy"}; !slices.Equal(ports, want) {
		t.Errorf("listeners %q, want %q", ports, want)
	}
	if _, vm := split(VMSquidConfFiles[0]); rules != vm {
		t.Error("the Docker stack's rules differ from the proxy VM's")
	}
}

// The mcp listener serves the MCP gateways' pool and the host only: no session slice and no key forwarder slice may
// use it, a gateway's network may use no other listener, and the MCP hosts are reachable on it alone. Without MCP
// servers the list is not served at all.
func TestRenderSquidConfMCP(t *testing.T) {
	conf := renderTest(t, true)
	for _, want := range []string{"http_port 3131 name=mcp", "acl on_mcp myportname mcp", "acl net_mcp src 10.3.0.0/16",
		`acl mcp_hosts dstdomain -n "/etc/squid/allow-mcp.txt"`, "http_access deny on_mcp net_pools",
		"http_access deny net_mcp !on_mcp", "http_access allow on_mcp mcp_hosts !private_dst !private_dst6"} {
		if !strings.Contains(conf, want+"\n") {
			t.Errorf("squid.conf lacks %q", want)
		}
	}
	if strings.Count(conf, "mcp_hosts") != 2 {
		t.Errorf("mcp_hosts is allowed beyond the mcp listener:\n%s", conf)
	}
	// The refusals come before any allow, so no allowlist reaches past them.
	if strings.Index(conf, "http_access deny net_mcp !on_mcp") > strings.Index(conf, "http_access allow") {
		t.Error("an allow rule precedes the mcp refusals")
	}
	if strings.Contains(renderTest(t, false), "mcp_hosts") {
		t.Error("an empty MCP list must not be served (Squid warns about an empty ACL)")
	}
}

func TestRenderSquidConfPlaceholders(t *testing.T) {
	ps, _ := ParsePools("", "", "")
	for _, ph := range []string{squidListenersMark, squidSources, squidBind, squidEgress} {
		if _, err := RenderSquidConf(strings.Replace(testTemplate, ph, "", 1), ps, firstSquidListeners(), false, false); err == nil || !strings.Contains(err.Error(), ph) {
			t.Errorf("a template without %s: %v", ph, err)
		}
		// A placeholder named in a comment would be replaced there too, splicing directives into the comment
		// and Squid would refuse to start.
		if _, err := RenderSquidConf("# fills "+ph+"\n"+testTemplate, ps, firstSquidListeners(), false, false); err == nil || !strings.Contains(err.Error(), ph) {
			t.Errorf("a template naming %s in a comment: %v", ph, err)
		}
	}
}

// Every VM slot has its own VM listener for each profile and class (D-188): each slot's ports are consecutive from
// its first, VMSlotOf gives the slot back from each, and none is another listener's, a fixed listener's, the MCP
// gateway's 3131 or one of the Go module proxy's three ports, which are published beside them.
func TestVMListeners(t *testing.T) {
	seen := map[int]string{SquidPortLLM: "llm", SquidPortDev: "dev", SquidPortKeys: "keys", SquidPortMCP: "mcp",
		SquidPortGoProxy: "goproxy", goproxy.Port: "the Go module proxy", goproxy.ImagePort: "the image route",
		goproxy.GitHubPort: "the Go module proxy with GitHub"}
	fixed := len(seen)
	for s := range VMSlots {
		for _, p := range vmProfiles {
			for _, c := range classes {
				l := VMListener(s, p, c)
				if other, dup := seen[l.Port]; dup {
					t.Errorf("%s shares port %d with %s", l.Name, l.Port, other)
				}
				seen[l.Port] = l.Name
				if l.Port < vmSlotFirst(s) || l.Port > vmSlotLast(s) {
					t.Errorf("%s at %d is outside %d-%d", l.Name, l.Port, vmSlotFirst(s), vmSlotLast(s))
				}
				if got, ok := VMSlotOf(l.Port); !ok || got != s {
					t.Errorf("VMSlotOf(%d) = %d, %v; want slot %d", l.Port, got, ok, s)
				}
			}
		}
		if n := vmSlotLast(s) - vmSlotFirst(s) + 1; n != vmSlotListeners {
			t.Errorf("slot %d: %d ports for %d listeners", s, n, vmSlotListeners)
		}
	}
	if got := len(seen) - fixed; got != VMSlots*vmSlotListeners {
		t.Errorf("%d VM listeners, want %d", got, VMSlots*vmSlotListeners)
	}
	for _, port := range []int{SquidPortKeys, SquidPortMCP, goproxy.Port, goproxy.ImagePort, goproxy.GitHubPort, SquidPortGoProxy,
		VMVerifyListener(VMSlots-1).Port + 1} {
		if s, ok := VMSlotOf(port); ok {
			t.Errorf("VMSlotOf(%d) = slot %d; it is no VM listener's", port, s)
		}
	}
	// Each macOS slot's verify listener (D-191) follows the macOS slots' VM listeners, and each Linux slot's its own VM
	// listeners (D-400), on a port of its own; VMSlotOf gives its slot back.
	for s := range VMSlots {
		l := VMVerifyListener(s)
		after := vmSlotLast(MacVMSlots - 1)
		if IsLinuxVMSlot(s) {
			after = vmSlotLast(s)
		}
		if other, dup := seen[l.Port]; dup || l.Port <= after {
			t.Errorf("%s at %d shares its port with %q or is not after its VM listeners", l.Name, l.Port, other)
		}
		seen[l.Port] = l.Name
		if got, ok := VMSlotOf(l.Port); !ok || got != s {
			t.Errorf("VMSlotOf(%d) = %d, %v; want slot %d", l.Port, got, ok, s)
		}
	}
	if l := VMListener(1, NetDev, ClassOf(tool.ToolGemini, true)); l.Name != "vm1-dev-gemini-held" {
		t.Errorf("listener name %q", l.Name)
	}
}

// Squid resolves a name to evaluate a dst ACL, so no rule before the allowlists may use one: a name off the list
// would reach the proxy's resolver, and from there any DNS server, before being refused (#338). Every allow rule
// ends in the private-address ACLs instead, which only a name already on its list gets to.
func TestSquidConfDstOnlyAfterAllowlist(t *testing.T) {
	tmpl, err := os.ReadFile("../../proxy/squid.conf.in")
	if err != nil {
		t.Fatal(err)
	}
	ps, err := ParsePools("10.1.0.0/16", "10.2.0.0/16", "10.3.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	for _, mcp := range []bool{false, true} {
		conf, err := RenderSquidConf(string(tmpl), ps, firstSquidListeners(), mcp, mcp)
		if err != nil {
			t.Fatal(err)
		}
		allows := 0
		for _, line := range strings.Split(conf, "\n") {
			f := strings.Fields(line)
			if len(f) < 2 || f[0] != "http_access" {
				continue
			}
			dst := slices.ContainsFunc(f[2:], func(a string) bool {
				return strings.TrimPrefix(a, "!") == "private_dst" || strings.TrimPrefix(a, "!") == "private_dst6"
			})
			switch f[1] {
			case "allow":
				allows++
				if n := len(f); n < 5 || f[n-2] != "!private_dst" || f[n-1] != "!private_dst6" {
					t.Errorf("allow rule does not end in !private_dst !private_dst6: %q", line)
				}
				if strings.Count(line, "private_dst") != 2 {
					t.Errorf("allow rule names a dst ACL more than once: %q", line)
				}
			default:
				if dst {
					t.Errorf("a %s rule evaluates a dst ACL, so Squid would resolve every requested name first: %q", f[1], line)
				}
			}
		}
		if allows == 0 {
			t.Fatal("no allow rule rendered")
		}
		if strings.Contains(conf, "http_access deny private_dst") {
			t.Error("a standalone private_dst refusal is back")
		}
	}
}

// The rendered config keeps one rotated access log: the health check's `squid -k rotate` renames access.log to
// access.log.0, which readLogArgs reads; Squid's default of ten would leave files the readers never look at.
func TestSquidConfRotatesToOneLog(t *testing.T) {
	tmpl, err := os.ReadFile("../../proxy/squid.conf.in")
	if err != nil {
		t.Fatal(err)
	}
	ps, err := ParsePools("10.1.0.0/16", "10.2.0.0/16", "10.3.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	conf, err := RenderSquidConf(string(tmpl), ps, firstSquidListeners(), false, false)
	if err != nil {
		t.Fatal(err)
	}
	var rotate []string
	for _, l := range strings.Split(conf, "\n") {
		if strings.HasPrefix(l, "logfile_rotate") {
			rotate = append(rotate, l)
		}
	}
	if !slices.Equal(rotate, []string{"logfile_rotate 1"}) {
		t.Errorf("logfile_rotate lines = %q, want one: logfile_rotate 1", rotate)
	}
	if !strings.Contains(conf, "access_log stdio:"+AccessLogDir+"/access.log logformat=emu\n") {
		t.Errorf("access_log is not in %s, in the emu format", AccessLogDir)
	}
}

// The access log's format puts the fields ParseLog reads where it reads them, the listener's port as the eleventh: emu
// denied tells the macOS VM slots' requests apart by it (D-188).
func TestSquidConfLogsTheListenerPort(t *testing.T) {
	tmpl, err := os.ReadFile("../../proxy/squid.conf.in")
	if err != nil {
		t.Fatal(err)
	}
	var format []string
	for _, l := range strings.Split(string(tmpl), "\n") {
		if f := strings.Fields(l); len(f) > 2 && f[0] == "logformat" && f[1] == "emu" {
			format = f[2:]
		}
	}
	for i, code := range map[int]string{0: "%ts.%03tu", 2: "%>a", 3: "%Ss/%03>Hs", 4: "%<st", 5: "%rm", 6: "%ru", 10: "%>lp"} {
		if len(format) != 11 || format[i] != code {
			t.Errorf("logformat emu = %q; want 11 fields, field %d %s", format, i+1, code)
		}
	}
	e := ParseLog("1700000000.123 5 172.20.0.1 TCP_DENIED/403 3920 CONNECT a.example:443 - HIER_NONE/- text/html 3152\n", 1)
	if len(e) != 1 || e[0].Port != 3152 || e[0].URL != "a.example:443" {
		t.Errorf("a line in the emu format parses as %+v", e)
	}
}
