package proxy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/tool"
)

// ProxyDirEnv tells compose.yaml where the rendered proxy files are; the default is proxy/ beside compose.yaml.
const ProxyDirEnv = "EMU_PROXY_DIR"

func ProxyDir(c *config.Config) string { return filepath.Join(c.StateDir, "proxy") }

// The rendered lists that no shipped file holds: the owner's allow_llm, the key forwarders' upstream hosts, the Go
// module proxy's and the MCP servers' hosts.
const (
	extraLLMFile = "allow-llm-extra.txt"
	keysFile     = "allow-keys.txt"
	goproxyFile  = "allow-goproxy.txt"
	mcpFile      = "allow-mcp.txt"
)

// SquidConfFile is the configuration of the Docker stack's Squid, and VMSquidConfFiles those of the proxy VM's first
// Squid and of its second (D-755).
const SquidConfFile = "squid.conf"

var VMSquidConfFiles = []string{"squid-1.conf", "squid-2.conf"}

// ProxyInputs is everything the rendered proxy configuration depends on.
type ProxyInputs struct {
	SquidTemplate string
	Pools         Pools
	Vendors       map[tool.Tool]string // proxy/allow-llm-<tool>.txt by tool, for every vendor tool
	AllowDev      string
	AllowSwift    string
	ExtraLLM      []Host
	ExtraDev      []Host
	MCP           []Host // the hosts of the policy's [mcp_server] urls: the mcp listener's allowlist
	Credential    []Host // the hosts of the policy's [credential] tables, which the key forwarders also send to
}

// ShippedInputs reads the template and the shipped allowlists under root/proxy: everything but the pools and the
// owner's extras.
func ShippedInputs(root string) (ProxyInputs, error) {
	in := ProxyInputs{Vendors: map[tool.Tool]string{}}
	read := func(name string) (string, error) {
		b, err := os.ReadFile(filepath.Join(root, "proxy", name))
		return string(b), err
	}
	var err error
	for name, dst := range map[string]*string{
		"squid.conf.in":   &in.SquidTemplate,
		"allow-dev.txt":   &in.AllowDev,
		"allow-swift.txt": &in.AllowSwift,
	} {
		if *dst, err = read(name); err != nil {
			return in, err
		}
	}
	for _, t := range vendorTools {
		if in.Vendors[t], err = read(ClassOf(t, false).ListFile()); err != nil {
			return in, err
		}
	}
	return in, nil
}

// RenderProxy is the proxy's files by name. The vendor lists and the swift list are served as shipped; allow_llm goes
// to its own list, which every session gets; allow_dev is merged into the dev list. The keys list is the forwarders'
// upstream hosts, the goproxy list the Go module proxy's, and the mcp list the MCP servers' hosts, which only the MCP
// gateways reach.
func RenderProxy(in ProxyInputs) (map[string]string, error) {
	extra, n := hostList("# The owner's allow_llm hosts (policy.toml), served to every session; emu writes this file.\n", in.ExtraLLM)
	mcp, m := hostList("# The hosts of the [mcp_server] urls (policy.toml), served to the MCP gateways only; emu writes this file.\n", in.MCP)
	files := map[string]string{
		extraLLMFile:      extra,
		keysFile:          keysList(in.Credential),
		goproxyFile:       goproxyList(),
		mcpFile:           mcp,
		"allow-dev.txt":   mergeAllowlist(in.AllowDev, in.ExtraDev),
		"allow-swift.txt": in.AllowSwift,
	}
	for name, ls := range map[string][]Listener{SquidConfFile: stackListeners(), VMSquidConfFiles[0]: firstSquidListeners(),
		VMSquidConfFiles[1]: secondSquidListeners()} {
		conf, err := RenderSquidConf(in.SquidTemplate, in.Pools, ls, n > 0, m > 0)
		if err != nil {
			return nil, err
		}
		files[name] = conf
	}
	for _, t := range vendorTools {
		files[ClassOf(t, false).ListFile()] = in.Vendors[t]
	}
	return files, nil
}

// hostList is hosts as a list file under header, each once, and how many it holds.
func hostList(header string, hosts []Host) (string, int) {
	var b strings.Builder
	b.WriteString(header)
	seen := map[Host]bool{}
	for _, h := range hosts {
		if !seen[h] {
			seen[h] = true
			b.WriteString(string(h) + "\n")
		}
	}
	return b.String(), len(seen)
}

// keysList is the keys listener's allowlist: every provider's upstream host (chatgpt.com for a ChatGPT login
// among them) and the hosts of the policy's credentials, the only hosts a key forwarder sends to.
func keysList(credentials []Host) string {
	var b strings.Builder
	b.WriteString("# The key forwarders' upstream hosts (internal/keyproxy) and the policy's [credential] hosts; emu writes this file.\n")
	seen := map[string]bool{}
	for _, p := range keyproxy.Providers() {
		seen[keyproxy.UpstreamHost(p)] = true
		b.WriteString(keyproxy.UpstreamHost(p) + "\n")
	}
	for _, h := range credentials {
		if !seen[string(h)] {
			seen[string(h)] = true
			b.WriteString(string(h) + "\n")
		}
	}
	return b.String()
}

// goproxyList is the goproxy listener's allowlist: the Go module proxy's upstream hosts, the only hosts it sends to.
func goproxyList() string {
	return "# The Go module proxy's upstream hosts (internal/goproxy); emu writes this file.\n" +
		strings.Join(goproxy.Hosts(), "\n") + "\n"
}
