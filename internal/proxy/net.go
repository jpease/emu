// Package proxy is the shared egress proxy: network profiles and host ports, allowlists, session address
// pools, the rendered Squid configuration and the compose project.
package proxy

import (
	"strconv"

	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/sys"
)

// NetProfile is the egress profile of a session.
type NetProfile string

// The --net values.
const (
	NetLLM NetProfile = "llm"
	NetDev NetProfile = "dev"
)

// ParseNetProfile accepts the --net values.
func ParseNetProfile(s string) (NetProfile, error) {
	switch p := NetProfile(s); p {
	case NetLLM, NetDev:
		return p, nil
	}
	return "", sys.Errorf("--net must be llm or dev")
}

// The proxy's fixed listeners inside its container (http_port in the rendered squid.conf). They never move: container
// sessions reach llm and dev on their own networks, key forwarders reach keys and MCP gateways reach mcp on theirs,
// the Go module proxy reaches goproxy on its own (compose.yaml's goproxy network), and keys, mcp and the VM listeners
// are published on the host (HostPorts).
const (
	SquidPortLLM     = 3128
	SquidPortDev     = 3129
	SquidPortKeys    = 3130
	SquidPortMCP     = 3131
	SquidPortGoProxy = 3151 // after slot 0's VM listeners and the Go module proxy's own port; never published
)

// HostPorts are the 127.0.0.1 ports the proxy's compose project publishes for the macOS VM route and the host: the
// keys and mcp listeners, every VM slot's VM listeners and the Go module proxy (goproxy.Port), each at the port base
// plus its container port's distance from SquidPortLLM. The default base publishes each on its own number.
type HostPorts struct{ base int }

const DefaultPortBase = SquidPortLLM

func PortsAt(base int) HostPorts { return HostPorts{base: base} }

// Of is the host port of listener l.
func (h HostPorts) Of(l Listener) int { return h.base + l.Port - SquidPortLLM }

// GoProxy is the host port of the Go module proxy, which the macOS VM route's tunnel forwards a dev guest's port to.
func (h HostPorts) GoProxy() int { return h.base + goproxy.Port - SquidPortLLM }

// Image is the host port of the Go module proxy's image route (goproxy.ImagePort, D-430), which a Linux VM's tunnel
// forwards the guest's registry mirror port to when its Docker engine pulls (D-471).
func (h HostPorts) Image() int { return h.base + goproxy.ImagePort - SquidPortLLM }

// proxyPortEnv names the compose.yaml variables holding the published ports: the keys and mcp listeners', the Go
// module proxy's and its image route's, and the first and last of the VM slots' verify listeners (D-191). vmPortEnvs
// names those of each VM slot's range.
const (
	ProxyPortKeysEnv          = "EMU_PORT_KEYS"
	ProxyPortMCPEnv           = "EMU_PORT_MCP"
	ProxyPortGoProxyEnv       = "EMU_PORT_GOPROXY"
	ProxyPortImageEnv         = "EMU_PORT_IMAGE"
	proxyPortVMVerifyFirstEnv = "EMU_PORT_VMVERIFY_FIRST"
	proxyPortVMVerifyLastEnv  = "EMU_PORT_VMVERIFY_LAST"
	proxyPortVMLinuxFirstEnv  = "EMU_PORT_VMLINUX_FIRST"
	proxyPortVMLinuxLastEnv   = "EMU_PORT_VMLINUX_LAST"
)

// vmPortEnvs names the compose.yaml variables holding the first and last published port of macOS slot slot's VM
// listeners. The Linux slots' listeners are one range, proxyPortVMLinuxFirstEnv to proxyPortVMLinuxLastEnv.
func vmPortEnvs(slot int) (first, last string) {
	n := strconv.Itoa(slot)
	return "EMU_PORT_VM" + n + "_FIRST", "EMU_PORT_VM" + n + "_LAST"
}
