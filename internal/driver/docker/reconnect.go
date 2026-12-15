package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// reconnectPlan is the `docker network connect` runs that put the proxy and the Go module proxy back on the live
// session networks in ns, as createNet and createSessionNet joined them: the proxy to each session network, under
// keysProxyAlias on a key forwarder network and mcpProxyAlias on an MCP gateway network, and the Go module proxy to
// each network whose subnet is in the dev pool and to each verify run's network (createVerifyNet), which gets the proxy
// only when the run has verify_allow hosts (verifyHostsNetSuffix, D-191). A container already attached and a network
// the sweep removes (swept, judged with the listing's unreadable networks) get none.
func reconnectPlan(ns []sessionNetwork, unreadable []string, dev proxy.Pool, now time.Time) [][]string {
	gone := map[string]bool{}
	for _, n := range swept(ns, unreadable, now) {
		gone[n.Name] = true
	}
	var plan [][]string
	join := func(n sessionNetwork, container, alias string) {
		if !slices.Contains(n.Attached, container) {
			plan = append(plan, proxy.ConnectArgs(n.Name, container, alias))
		}
	}
	squid, gomod := proxy.ProxyContainer(), proxy.GoProxyContainer()
	for _, n := range ns {
		switch {
		case gone[n.Name]:
		case strings.HasSuffix(n.Name, "-keysnet"):
			join(n, squid, keysProxyAlias)
		case strings.HasSuffix(n.Name, "-mcpnet"):
			join(n, squid, mcpProxyAlias)
		case strings.HasSuffix(n.Name, verifyNetSuffix):
			join(n, gomod, "")
		case strings.HasSuffix(n.Name, verifyHostsNetSuffix):
			join(n, gomod, "")
			join(n, squid, "")
		case strings.HasSuffix(n.Name, "-net"):
			join(n, squid, "")
			if slices.ContainsFunc(n.Subnets, dev.Contains) {
				join(n, gomod, "")
			}
		}
	}
	return plan
}

// ReconnectProxy joins the proxy and the Go module proxy to the live sessions' networks again. Recreating either
// container (emu reload, or emu up after emu down) drops it from every network it was joined to, and only
// createSessionNet, createKeysNet and createMCPNet join them, so without this a running session keeps no route to
// the proxy. A session that starts while it runs finds its network joined already, or joined by its own start. ctx
// is the trace parent of its docker runs.
func ReconnectProxy(ctx context.Context) error {
	pools, err := proxy.PoolsFromEnv()
	if err != nil {
		return err
	}
	ns, unreadable, listErrs, err := listSessionNetworks(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range listErrs {
		errs = append(errs, sys.Errorf("not rejoined to the proxy: %v", e))
	}
	plan := reconnectPlan(ns, unreadable, pools.Dev, time.Now())
	for _, args := range plan {
		out, err := sys.CombinedOutputCmd(ctx, dockercli.Docker(args...))
		// A session that started after the listing joined its own network.
		if err != nil && !strings.Contains(string(out), "already exists") {
			errs = append(errs, sys.Errorf("joining %s to %s: %s", args[len(args)-1], args[len(args)-2], strings.TrimSpace(string(out))))
		}
	}
	if len(plan) > 0 {
		fmt.Fprintf(os.Stderr, "emu: rejoined the proxy containers to live session networks (%d joins)\n", len(plan))
	}
	return errors.Join(errs...)
}
