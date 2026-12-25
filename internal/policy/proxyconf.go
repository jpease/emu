package policy

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

func loadProxyInputs(c *config.Config) (proxy.ProxyInputs, error) {
	in, err := proxy.ShippedInputs(c.Root)
	if err != nil {
		return in, err
	}
	if in.Pools, err = proxy.PoolsFromEnv(); err != nil {
		return in, err
	}
	// allow_dev widens the dev profile (and so the macOS route); allow_llm reaches every session of both profiles. A
	// repo table's hosts are not rendered here: they reach that repo's sessions alone (proxy.StartSessionHosts,
	// proxy.StartSlotHosts).
	p, err := Load(c)
	if err != nil {
		return in, err
	}
	in.ExtraDev, in.ExtraLLM = p.AllowDev, p.AllowLLM
	// The MCP servers' hosts reach only the mcp listener, which no session can use; the credentials' hosts only the
	// keys listener, which only the key forwarders use.
	in.MCP = slices.Sorted(maps.Keys(p.MCPHostServers()))
	in.Credential = p.CredentialHosts()
	return in, nil
}

// RenderProxyConfig writes the proxy's squid.conf and allowlists under StateDir/proxy and points compose.yaml
// at them. Files are rewritten in place: they are bind-mounted individually, and a replaced file would leave
// the running proxy on the old inode. The sessions directory, which squid.conf includes, is created when missing and
// otherwise left alone: it holds the live sessions' rules (D-182).
func RenderProxyConfig(c *config.Config) error {
	files, err := renderFiles(c)
	if err != nil {
		return err
	}
	dir := proxy.ProxyDir(c)
	if err := proxy.EnsureSessionsConf(dir); err != nil {
		return err
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	if err := os.Setenv(proxy.ProxyDigestEnv, proxy.FilesDigest(files)); err != nil {
		return err
	}
	return os.Setenv(proxy.ProxyDirEnv, dir)
}

// ProxyFiles is what a proxy is started from, by name: its squid.conf and allowlists, rendered from the current policy
// without writing them. The proxy VM copies them into its guest (driver/vm, D-462).
func ProxyFiles(c *config.Config) (map[string]string, error) { return renderFiles(c) }

// renderFiles is what the proxy is started from: its squid.conf and allowlists, rendered from the current policy.
func renderFiles(c *config.Config) (map[string]string, error) {
	in, err := loadProxyInputs(c)
	if err != nil {
		return nil, err
	}
	return proxy.RenderProxy(in)
}

// StaleProxyWarning is the warning emu policy check and emu policy show print when the running proxy was started from
// other files than the current policy renders (Squid reads its lists at start, so it serves the older allowlist until
// emu reload); "" when it serves the current ones or is not running. running reads the digest the proxy was started
// with: the proxy container's label (proxy.RunningDigest), or the proxy VM's state on macOS. Nothing is written.
func StaleProxyWarning(c *config.Config, running func() (digest string, up bool)) (string, error) {
	have, up := running()
	if !up {
		return "", nil
	}
	files, err := renderFiles(c)
	if err != nil {
		return "", err
	}
	if proxy.FilesDigest(files) == have {
		return "", nil
	}
	return "the running proxy serves an older allowlist than this policy renders, so a host reported allowed here may still be denied to sessions; restarting it cuts the open connections of sessions already running, which cannot reach the proxy while it restarts\n" + sys.TryLine("emu reload"), nil
}

// EnsureProxy renders the proxy's files from the policy and starts the shared egress proxy (proxy.Up, which renders
// under the proxy lock so a starting proxy never reads a half-written file). It lives here, not in proxy, because the
// rendering reads the policy. live counts the sessions, container and VM, that restarting the proxy would cut off
// (driver/docker CountLive); the callers know which backends there are, proxy and policy do not. ctx is the trace
// parent of its docker runs.
func EnsureProxy(ctx context.Context, c *config.Config, live func(context.Context) (int, error)) (started bool, err error) {
	return proxy.Up(ctx, c, func() error { return RenderProxyConfig(c) }, live)
}
