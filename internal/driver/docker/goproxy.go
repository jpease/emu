package docker

import (
	"context"
	"os"
	"strings"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// SetGoProxyImage builds the Go module proxy's image unless the local store holds it and names it to compose.yaml
// (proxy.GoProxyImageEnv), which every start of the proxy's compose project needs. ctx is the trace parent of its
// docker runs.
func SetGoProxyImage(ctx context.Context) error {
	image, err := GoProxyImage.Ensure(ctx)
	if err != nil {
		return err
	}
	return os.Setenv(proxy.GoProxyImageEnv, image)
}

// EnsureProxy is policy.EnsureProxy with the Go module proxy's image built first: it renders the proxy's files and
// starts the proxy and the Go module proxy. live counts the sessions, container and VM, that restarting them would
// cut off (CountLive). A proxy that was not running (after emu down), or that compose started or replaced on its own
// (a changed compose.yaml; proxy.Up's started), comes up on no session network, so it is joined to the live ones
// again (ReconnectProxy). A start that finds both containers up and unchanged adds no docker call. ctx is the trace parent of its docker runs.
func EnsureProxy(ctx context.Context, c *config.Config, live func(context.Context) (int, error)) error {
	if err := SetGoProxyImage(ctx); err != nil {
		return err
	}
	_, wasRunning := proxy.RunningDigest(ctx)
	started, err := policy.EnsureProxy(ctx, c, live)
	if err != nil {
		return err
	}
	if wasRunning && !started {
		return nil
	}
	return ReconnectProxy(ctx)
}

// joinGoProxy joins the Go module proxy to a dev session's network, where the session reaches it as
// proxy.GoProxyURL. An llm session's network never gets it.
func joinGoProxy(ctx context.Context, network string) error {
	if out, err := sys.CombinedOutputCmd(ctx, dockercli.Docker(proxy.ConnectArgs(network, proxy.GoProxyContainer(), "")...)); err != nil {
		return sys.Errorf("joining %s to %s: %s", proxy.GoProxyContainer(), network, strings.TrimSpace(string(out)))
	}
	return nil
}

// sharedContainer reports whether c is one of the proxy project's containers, which emu joins to session networks
// and which outlive every session.
func sharedContainer(c string) bool {
	return c == proxy.ProxyContainer() || c == proxy.GoProxyContainer()
}
