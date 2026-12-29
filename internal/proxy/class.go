package proxy

import (
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/tool"
)

// Class is what a session's tool adds to its profile's egress (#186): its own vendor's hosts
// (proxy/allow-llm-<tool>.txt) and no other vendor's. When the key forwarder holds the session's key or login it adds
// nothing, so that the forwarder is the one route to the vendor (D-716); an omp session with a held provider is such a
// class (#180). A tool without a vendor list (shell) adds nothing either. Held classes stay apart from shell's and from
// each other by the upstream hosts no list lets through (HeldHosts).
// Squid tells classes apart by the session network's source address on the container route (each class has its own
// slice of the profile's pool) and by the listener on the macOS VM route (each class has its own published port in
// each VM slot).
type Class struct {
	Tool tool.Tool
	Held bool
	// Lists are the vendor tools whose providers an omp class uses, one bit per vendorTools entry; 0 for every other
	// class.
	Lists uint8
}

// vendorTools are the tools with a vendor list, in the order their classes take pool slices and listener ports.
var vendorTools = []tool.Tool{tool.ToolClaude, tool.ToolCodex, tool.ToolGemini}

// ompProviders are the providers an omp session's forwarder can hold, by the vendor tool of each (#180).
var ompProviders = map[tool.Tool]keyproxy.Provider{tool.ToolClaude: keyproxy.Anthropic, tool.ToolCodex: keyproxy.ChatGPT}

// ompClass is omp's class with the providers of ts.
func ompClass(ts ...tool.Tool) Class {
	c := Class{Tool: tool.ToolOmp, Held: true}
	for i, v := range vendorTools {
		if slices.Contains(ts, v) {
			c.Lists |= 1 << i
		}
	}
	return c
}

// classes are every class, in slice and port order: each vendor tool without and with a held key, omp's with the
// ChatGPT login alone and with both providers, then shell. omp with an Anthropic key alone is claude's held class: the
// same hosts.
var classes = func() []Class {
	var cs []Class
	for _, t := range vendorTools {
		cs = append(cs, Class{Tool: t}, Class{Tool: t, Held: true})
	}
	cs = append(cs, ompClass(tool.ToolCodex), ompClass(tool.ToolClaude, tool.ToolCodex))
	return append(cs, Class{Tool: tool.ToolShell})
}()

// ClassOf is the class of a session of a vendor tool t whose key the forwarder holds (held) or not. Any other tool is
// the shell class, never held; omp's class depends on its providers (ClassFor).
func ClassOf(t tool.Tool, held bool) Class {
	if slices.Contains(vendorTools, t) {
		return Class{Tool: t, Held: held}
	}
	return Class{Tool: tool.ToolShell}
}

// ClassFor is the class of a session of t whose forwarder holds keys for held, the providers in tool.HeldKeys order.
// An omp session without a held provider configures none and is the shell class.
func ClassFor(t tool.Tool, held []keyproxy.Provider) Class {
	if t != tool.ToolOmp {
		return ClassOf(t, len(held) > 0)
	}
	var ts []tool.Tool
	for _, v := range vendorTools {
		if p, ok := ompProviders[v]; ok && slices.Contains(held, p) {
			ts = append(ts, v)
		}
	}
	switch {
	case len(ts) == 0:
		return Class{Tool: tool.ToolShell}
	case len(ts) == 1 && ts[0] == tool.ToolClaude:
		return ClassOf(tool.ToolClaude, true)
	}
	return ompClass(ts...)
}

// ToolClasses are the classes a session of t can have, for emu policy check: without and with a held key for a vendor
// tool, omp's widest (both providers), and shell's.
func ToolClasses(t tool.Tool) []Class {
	switch {
	case slices.Contains(vendorTools, t):
		return []Class{ClassOf(t, false), ClassOf(t, true)}
	case t == tool.ToolOmp:
		return []Class{ClassFor(t, []keyproxy.Provider{keyproxy.Anthropic, keyproxy.ChatGPT})}
	}
	return []Class{ClassOf(t, false)}
}

// String names the class as squid.conf and the listener names do: the tool, with -held when the key is held; omp's
// with the vendor tools whose providers it uses.
func (c Class) String() string {
	if c.Tool == tool.ToolOmp {
		var n []string
		for _, v := range c.vendors() {
			n = append(n, string(v))
		}
		return "omp-" + strings.Join(n, "-")
	}
	if c.Held {
		return string(c.Tool) + "-held"
	}
	return string(c.Tool)
}

// index is c's place in classes: its pool slice and its offset among a profile's VM listeners.
func (c Class) index() int {
	for i, x := range classes {
		if x == c {
			return i
		}
	}
	return len(classes) - 1 // shell
}

// lists are the vendor tools whose lists c reaches.
func (c Class) lists() []tool.Tool {
	if c.Held {
		return nil
	}
	return c.vendors()
}

// vendors are the vendor tools whose providers c's sessions use: directly, or through the key forwarder when Held.
func (c Class) vendors() []tool.Tool {
	if c.Tool == tool.ToolOmp {
		var ts []tool.Tool
		for i, v := range vendorTools {
			if c.Lists&(1<<i) != 0 {
				ts = append(ts, v)
			}
		}
		return ts
	}
	if slices.Contains(vendorTools, c.Tool) {
		return []tool.Tool{c.Tool}
	}
	return nil
}

// vendorListFile is the shipped vendor list of vendor tool t.
func vendorListFile(t tool.Tool) string { return "allow-llm-" + string(t) + ".txt" }

// ListFile is the shipped vendor list of a vendor tool's class, "" for shell and omp.
func (c Class) ListFile() string {
	if c.Tool == tool.ToolOmp || !slices.Contains(vendorTools, c.Tool) {
		return ""
	}
	return vendorListFile(c.Tool)
}

// APIHost is the host the key forwarder of a vendor tool's class sends to, which its held class may not reach itself;
// "" for shell and omp.
func (c Class) APIHost() Host {
	if c.ListFile() == "" {
		return ""
	}
	return apiHost(c.Tool)
}

// apiHost is the upstream host of vendor tool t's forwarder.
func apiHost(t tool.Tool) Host {
	p, ok := tool.ForwardedProvider(t)
	if !ok {
		return ""
	}
	return Host(keyproxy.UpstreamHost(p))
}

// HeldProviders are the providers whose upstream host c may not reach itself: only its forwarder does.
func (c Class) HeldProviders() []keyproxy.Provider {
	if !c.Held {
		return nil
	}
	if c.Tool == tool.ToolOmp {
		var ps []keyproxy.Provider
		for _, v := range c.vendors() {
			ps = append(ps, ompProviders[v])
		}
		return ps
	}
	return tool.ForwardedProviders(c.Tool)
}

// HeldHosts are the upstream hosts of c's HeldProviders.
func (c Class) HeldHosts() []Host {
	var hs []Host
	for _, p := range c.HeldProviders() {
		hs = append(hs, Host(keyproxy.UpstreamHost(p)))
	}
	return hs
}

// Listener is one of the proxy's listeners: its name (Squid's myportname) and its port in the proxy container.
type Listener struct {
	Name string
	Port int
}

func (l Listener) String() string { return l.Name + " (" + strconv.Itoa(l.Port) + ")" }

// The container-only listeners, the key forwarders' listener, the MCP gateways' listener (docs/design/mcp-gateway.md,
// 5.4): the gateway sidecars reach it from their own egress network, the host's gateways and emu mcp at its published
// port; and the Go module proxy's listener, which it alone reaches, from its own network, never published.
var (
	listenerLLM     = Listener{"llm", SquidPortLLM}
	listenerDev     = Listener{"dev", SquidPortDev}
	ListenerKeys    = Listener{"keys", SquidPortKeys}
	ListenerMCP     = Listener{"mcp", SquidPortMCP}
	listenerGoProxy = Listener{"goproxy", SquidPortGoProxy}
)

// The proxy's VM slots (driver/vm): MacVMSlots for the macOS VM route, Virtualization.framework's limit of macOS VMs
// at once, then LinuxVMSlots for the Linux VM route's session VMs (D-400). A Linux VM in its pool's slot k holds proxy
// slot MacVMSlots+k. Each slot has VM listeners of its own, so that Squid tells the VMs apart by listener (D-188).
const (
	MacVMSlots   = 2
	LinuxVMSlots = 8
	VMSlots      = MacVMSlots + LinuxVMSlots
)

// firstSquidSlots is how many VM slots, from slot 0, have their listeners on the first Squid. A second Squid in the
// proxy VM has those of the rest (D-755), as one Squid opens at most 128 listeners.
const firstSquidSlots = 6

// vmSlotFirst is the container port of slot's first VM listener; each profile has one per class after it. Slot 0's
// follow the mcp listener, slot 1's the goproxy listener, and each Linux slot's the verify listener of the slot before
// it: from vmLinuxFirst on the first Squid, from secondSquidFirst on the second.
func vmSlotFirst(slot int) int {
	switch {
	case slot == 0:
		return SquidPortMCP + 1
	case slot == 1:
		return SquidPortGoProxy + 1
	case slot < firstSquidSlots:
		return vmLinuxFirst + (slot-MacVMSlots)*(vmSlotListeners+1)
	}
	return secondSquidFirst + (slot-firstSquidSlots)*(vmSlotListeners+1)
}

// IsLinuxVMSlot reports whether proxy slot slot is the Linux VM route's.
func IsLinuxVMSlot(slot int) bool { return slot >= MacVMSlots && slot < VMSlots }

// vmProfiles are the profiles with VM listeners, in port order.
var vmProfiles = []NetProfile{NetLLM, NetDev}

// vmSlotListeners is how many VM listeners each slot has: one per profile and class.
var vmSlotListeners = len(vmProfiles) * len(classes)

// VMListener is the listener a macOS VM session's tunnel reaches from VM slot slot (0 to VMSlots-1) for profile p and
// class c. The macOS slots' dev ones also serve the Swift list (proxy/allow-swift.txt).
func VMListener(slot int, p NetProfile, c Class) Listener {
	i := c.index()
	if p == NetDev {
		i += len(classes)
	}
	return Listener{"vm" + strconv.Itoa(slot) + "-" + string(p) + "-" + c.String(), vmSlotFirst(slot) + i}
}

// vmSlotLast is the container port of slot's last VM listener.
func vmSlotLast(slot int) int { return vmSlotFirst(slot) + vmSlotListeners - 1 }

// vmVerifyFirst is the container port of slot 0's verify listener, after the macOS slots' VM listeners; slot 1's
// follows it.
var vmVerifyFirst = SquidPortGoProxy + 1 + vmSlotListeners

// vmLinuxFirst is the container port of the first Linux slot's first VM listener, after the macOS slots' verify
// listeners. The first Squid's Linux slots' ports are one run: each slot's VM listeners, then its verify listener.
var vmLinuxFirst = vmVerifyFirst + MacVMSlots

// secondSquidFirst is the container port of the second Squid's first listener, after the Go module proxy's image and
// GitHub ports. Its slots' ports are one run too.
const secondSquidFirst = goproxy.GitHubPort + 1

// VMVerifyListener is the listener a VM verify run's tunnel reaches from VM slot slot when the repo's policy sets
// verify_allow (D-191). No class rule names it: it allows only the slot's own entry of per-session hosts, which a
// verify run sets to its verify_allow hosts.
func VMVerifyListener(slot int) Listener {
	port := vmVerifyFirst + slot
	if IsLinuxVMSlot(slot) {
		port = vmSlotLast(slot) + 1
	}
	return Listener{"vm" + strconv.Itoa(slot) + "-verify", port}
}

// vmLinuxLast is the container port of the last listener of the first Squid's Linux slots, the highest that
// compose.yaml publishes.
func vmLinuxLast() int { return VMVerifyListener(firstSquidSlots - 1).Port }

// VMSlotOf is the VM slot whose listener, a session's or a verify run's, has container port port; ok is false for a
// port no VM listener has.
func VMSlotOf(port int) (slot int, ok bool) {
	for s := range VMSlots {
		if port >= vmSlotFirst(s) && port <= vmSlotLast(s) || port == VMVerifyListener(s).Port {
			return s, true
		}
	}
	return 0, false
}

// vmSlotNames are the names of slot's VM listeners, every profile and class, in port order.
func vmSlotNames(slot int) []string {
	var names []string
	for _, p := range vmProfiles {
		for _, c := range classes {
			names = append(names, VMListener(slot, p, c).Name)
		}
	}
	return names
}

// Check is one CONNECT a start self-check makes through the session's own listener, and the status it must get.
type Check struct {
	Host Host
	Want int // 200 (Squid tunnelled it) or 403 (Squid refused it)
}

// Arg is c as a self-check script argument, HOST=STATUS.
func (c Check) Arg() string { return string(c.Host) + "=" + strconv.Itoa(c.Want) }

// vendorHosts are the hosts of each shipped vendor list, which a held class's self-check tries one by one.
var vendorHosts = map[tool.Tool][]Host{
	tool.ToolClaude: {"api.anthropic.com", "console.anthropic.com", "platform.claude.com", "claude.ai"},
	tool.ToolCodex:  {"api.openai.com", "auth.openai.com", "chatgpt.com"},
	tool.ToolGemini: {"generativelanguage.googleapis.com", "cloudcode-pa.googleapis.com", "accounts.google.com",
		"oauth2.googleapis.com", "www.googleapis.com"},
}

// SelfChecks are the CONNECTs that show a session of profile p and class c gets its own egress and no more. Without a
// held key its vendor's API host passes; with one, every host of its providers' vendor lists is refused. Every other
// vendor's API host is refused. On dev a host of allow-dev.txt passes and a name on no list is refused; on llm
// github.com is refused. A host in owner, the allow_llm and allow_dev hosts the policy gives the session, is not checked
// for a refusal, except a held provider's upstream, which no list lets through. The first check that wants 200, if any,
// comes first.
func SelfChecks(p NetProfile, c Class, owner []Host) []Check {
	held := c.HeldHosts()
	var pass, refuse []Host
	if p == NetDev {
		pass, refuse = append(pass, devProbe), append(refuse, unlistedProbe)
	} else {
		refuse = append(refuse, "github.com")
	}
	for _, t := range vendorTools {
		switch {
		case slices.Contains(c.lists(), t):
			pass = append(pass, apiHost(t))
		case slices.Contains(c.vendors(), t):
			refuse = append(refuse, vendorHosts[t]...)
		default:
			refuse = append(refuse, apiHost(t))
		}
	}
	var out []Check
	for _, h := range pass {
		out = append(out, Check{h, 200})
	}
	for _, h := range held {
		out = append(out, Check{h, 403})
	}
	for _, h := range refuse {
		if !slices.Contains(held, h) && !slices.Contains(owner, h) {
			out = append(out, Check{h, 403})
		}
	}
	return out
}

// devProbe is the host of allow-dev.txt a dev self-check wants to pass, and unlistedProbe a name no list can usefully hold.
const (
	devProbe      Host = "static.rust-lang.org"
	unlistedProbe Host = "example.invalid"
)
