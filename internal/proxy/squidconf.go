package proxy

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/sys"
)

// proxy/squid.conf.in placeholders, filled by RenderSquidConf.
const (
	squidListenersMark = "@LISTENERS@" // http_port lines
	squidSources       = "@SOURCES@"   // listener, source and vendor ACLs
	squidBind          = "@BIND@"      // each listener refused to sources it does not serve
	squidEgress        = "@EGRESS@"    // the held-key refusals, then what each class, profile and route reaches
)

// RenderSquidConf fills the template's placeholders from the pools, the listeners ls of the Squid it is for and the
// classes. The rules name every Squid's listeners, so the Squids' files differ in their http_port lines alone. extraLLM
// says whether the owner's allow_llm list (allow-llm-extra.txt) has hosts, and mcp whether the MCP servers' list
// (allow-mcp.txt) has any; an empty one is left out, as Squid warns about an empty ACL.
func RenderSquidConf(tmpl string, ps Pools, ls []Listener, extraLLM, mcp bool) (string, error) {
	for _, ph := range []string{squidListenersMark, squidSources, squidBind, squidEgress} {
		// Exactly once, alone on its line: a placeholder anywhere else (in a comment, say) would be replaced too and
		// put live directives where Squid reads them as a comment's continuation or a bungled line.
		if strings.Count(tmpl, ph) != 1 || !slices.Contains(strings.Split(tmpl, "\n"), ph) {
			return "", sys.Errorf("proxy/squid.conf.in must hold %s exactly once, alone on its line", ph)
		}
	}
	return strings.NewReplacer(
		squidListenersMark, squidListenerLines(ls),
		squidSources, squidSourceLines(ps, extraLLM, mcp),
		squidBind, squidBindLines(),
		squidEgress, squidEgressLines(extraLLM, mcp),
	).Replace(tmpl), nil
}

// stackListeners are the listeners of the Docker stack's Squid: the fixed ones. The VM slots' tunnels end in the proxy
// VM.
func stackListeners() []Listener {
	return []Listener{listenerLLM, listenerDev, ListenerKeys, ListenerMCP, listenerGoProxy}
}

// firstSquidListeners are the listeners of the proxy VM's first Squid: the fixed ones and those of the VM slots below
// firstSquidSlots.
func firstSquidListeners() []Listener {
	return append(stackListeners(), slotListeners(0, firstSquidSlots)...)
}

// secondSquidListeners are the listeners of the proxy VM's second Squid: those of the other VM slots.
func secondSquidListeners() []Listener { return slotListeners(firstSquidSlots, VMSlots) }

// slotListeners are the listeners of the VM slots from first to before end: every VM listener, then the verify ones.
func slotListeners(first, end int) []Listener {
	var ls, verify []Listener
	for s := first; s < end; s++ {
		for _, p := range vmProfiles {
			for _, c := range classes {
				ls = append(ls, VMListener(s, p, c))
			}
		}
		verify = append(verify, VMVerifyListener(s))
	}
	return append(ls, verify...)
}

func squidListenerLines(ls []Listener) string {
	var b strings.Builder
	for i, l := range ls {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "http_port %d name=%s", l.Port, l.Name)
	}
	return b.String()
}

// vmMacDevNames are the names of the macOS slots' dev listeners, the only ones that serve Swift's hosts: a Linux VM
// session's dev profile reaches what a container session's does (D-400).
func vmMacDevNames() string {
	var names []string
	for s := range MacVMSlots {
		for _, c := range classes {
			names = append(names, VMListener(s, NetDev, c).Name)
		}
	}
	return strings.Join(names, " ")
}

// vmNames are the names of the VM listeners of every slot, every profile in ps and every class for which keep holds.
func vmNames(ps []NetProfile, keep func(Class) bool) string {
	var names []string
	for s := range VMSlots {
		for _, p := range ps {
			for _, c := range classes {
				if keep(c) {
					names = append(names, VMListener(s, p, c).Name)
				}
			}
		}
	}
	return strings.Join(names, " ")
}

// sessionSlices are the session slices of profiles ps for every class for which keep holds.
func sessionSlices(pools Pools, ps []NetProfile, keep func(Class) bool) string {
	var out []string
	for _, p := range ps {
		for _, c := range classes {
			if keep(c) {
				out = append(out, pools.Session(p, c).String())
			}
		}
	}
	return strings.Join(out, " ")
}

func squidSourceLines(ps Pools, extraLLM, mcp bool) string {
	all := func(Class) bool { return true }
	l := []string{
		"acl on_" + listenerLLM.Name + " myportname " + listenerLLM.Name,
		"acl on_" + listenerDev.Name + " myportname " + listenerDev.Name,
		"acl on_" + ListenerKeys.Name + " myportname " + ListenerKeys.Name,
		"acl on_" + ListenerMCP.Name + " myportname " + ListenerMCP.Name,
		"acl on_vm_llm myportname " + vmNames([]NetProfile{NetLLM}, all),
		"acl on_vm_dev myportname " + vmNames([]NetProfile{NetDev}, all),
		"acl on_vm_swift myportname " + vmMacDevNames(),
		"acl net_pools src " + ps.LLM.String() + " " + ps.Dev.String(),
		"acl net_llm src " + sessionSlices(ps, []NetProfile{NetLLM}, all),
		"acl net_dev src " + sessionSlices(ps, []NetProfile{NetDev}, all),
		"acl net_mcp src " + ps.MCP.String(),
		"acl net_verify src " + ps.Verify().String(),
		"acl on_vm_verify myportname " + vmVerifyNames(),
		"acl on_" + listenerGoProxy.Name + " myportname " + listenerGoProxy.Name,
		"acl net_goproxy src " + ps.GoProxy().String(),
	}
	for _, t := range vendorTools {
		hasList := func(x Class) bool { return slices.Contains(x.lists(), t) }
		a := string(t)
		l = append(l,
			"acl net_"+a+" src "+sessionSlices(ps, vmProfiles, hasList),
			"acl on_vm_"+a+" myportname "+vmNames(vmProfiles, hasList),
			"acl "+a+"_hosts dstdomain -n \"/etc/squid/"+vendorListFile(t)+"\"",
		)
	}
	for _, p := range heldProviders() {
		holds := func(x Class) bool { return slices.Contains(x.HeldProviders(), p) }
		a := string(p)
		l = append(l,
			"acl net_"+a+"_held src "+sessionSlices(ps, vmProfiles, holds),
			"acl on_vm_"+a+"_held myportname "+vmNames(vmProfiles, holds),
			"acl "+a+"_api dstdomain -n "+keyproxy.UpstreamHost(p),
		)
	}
	if extraLLM {
		l = append(l, `acl extra_llm_hosts dstdomain -n "/etc/squid/`+extraLLMFile+`"`)
	}
	if mcp {
		l = append(l, `acl mcp_hosts dstdomain -n "/etc/squid/`+mcpFile+`"`)
	}
	return strings.Join(l, "\n")
}

// squidBindLines refuse each listener to the sources it does not serve: llm serves only its own profile's sessions,
// and dev its own and the verify runs' networks (D-191), which reach no other listener; keys serves the key forwarders'
// slices and the host, never a session; mcp serves the MCP gateways' pool and the host, never a session or a key
// forwarder, and a gateway's network reaches no other listener; goproxy serves the Go module proxy's network alone,
// which reaches no other listener; the VM listeners, the verify runs' among them, serve only the host. No class rule
// names the verify runs' networks or the VM verify listeners: they reach only their own per-session hosts.
func squidBindLines() string {
	return strings.Join([]string{
		"http_access deny on_llm !net_llm",
		"http_access deny on_dev !net_dev !net_verify",
		"http_access deny net_verify !on_dev",
		"http_access deny on_keys net_llm",
		"http_access deny on_keys net_dev",
		"http_access deny on_mcp net_pools",
		"http_access deny net_mcp !on_mcp",
		"http_access deny on_goproxy !net_goproxy",
		"http_access deny net_goproxy !on_goproxy",
		"http_access deny on_vm_llm net_pools",
		"http_access deny on_vm_dev net_pools",
		"http_access deny on_vm_verify net_pools",
	}, "\n")
}

// vmVerifyNames are the names of every VM slot's verify listener.
func vmVerifyNames() string {
	names := make([]string, VMSlots)
	for s := range VMSlots {
		names[s] = VMVerifyListener(s).Name
	}
	return strings.Join(names, " ")
}

// heldProviders are the providers some class holds, in keyproxy.Providers order: each gets its own held-source ACLs.
func heldProviders() []keyproxy.Provider {
	var out []keyproxy.Provider
	for _, p := range keyproxy.Providers() {
		if slices.ContainsFunc(classes, func(c Class) bool { return slices.Contains(c.HeldProviders(), p) }) {
			out = append(out, p)
		}
	}
	return out
}

// allowLine is an allow rule for a source and a host list. The private-address ACLs come last because Squid
// evaluates a rule's ACLs left to right and stops at the first that does not match: a dst ACL makes Squid resolve the
// requested name, so only a name already on the list reaches it, and a name off the list is refused without a lookup
// (a lookup would carry the name to an outside DNS server, #338).
func allowLine(src, hosts string) string {
	return "http_access allow " + src + " " + hosts + " !private_dst !private_dst6"
}

func squidEgressLines(extraLLM, mcp bool) string {
	var l []string
	l = append(l, "# A held key: the provider's API host only through the session's key forwarder.")
	for _, p := range heldProviders() {
		a := string(p)
		l = append(l, "http_access deny net_"+a+"_held "+a+"_api", "http_access deny on_vm_"+a+"_held "+a+"_api")
	}
	l = append(l, "# Each tool's own vendor hosts, without a held key; shell has none.")
	for _, t := range vendorTools {
		a := string(t)
		l = append(l, allowLine("net_"+a, a+"_hosts"), allowLine("on_vm_"+a, a+"_hosts"))
	}
	if extraLLM {
		l = append(l, "# The owner's allow_llm, for every session.")
		for _, src := range []string{"net_llm", "net_dev", "on_vm_llm", "on_vm_dev"} {
			l = append(l, allowLine(src, "extra_llm_hosts"))
		}
	}
	l = append(l, "# dev: allow-dev.txt (with allow_dev); the macOS VM route's dev listeners add Swift's hosts.",
		allowLine("net_dev", "dev_hosts"),
		allowLine("on_vm_dev", "dev_hosts"),
		allowLine("on_vm_swift", "swift_hosts"))
	if mcp {
		l = append(l, "# mcp: the hosts of the policy's [mcp_server] urls, for the MCP gateways only.",
			allowLine("on_mcp", "mcp_hosts"))
	}
	return strings.Join(l, "\n")
}
