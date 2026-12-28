package proxy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/sys"
)

// The Go module proxy (internal/goproxy, #237): one shared container of the proxy's compose project
// (GoProxyContainer). It sits on its own internal network with the proxy, whose goproxy listener is its only egress,
// and on the proxy's egress network only so that its port can be published for the macOS VM route; emu run joins it
// to the network of each session that reaches it (driver.RunOptions.HasRegistry).
const goProxyService = "goproxy"

// The compose.yaml variables of the Go module proxy that emu sets before `docker compose up`.
const (
	GoProxyImageEnv  = "EMU_GOPROXY_IMAGE"          // its image, emu-goproxy:<digest of its sources>
	goProxySubnetEnv = "EMU_GOPROXY_SUBNET"         // its network's subnet: Pools.GoProxy
	goProxyCacheEnv  = "EMU_GOPROXY_CACHE"          // the cache it bind-mounts: GoModCacheDir
	goProxyUserEnv   = "EMU_GOPROXY_USER"           // uid:gid it runs as: the host user's, who owns the cache
	goProxyRefuseEnv = "EMU_GOPROXY_NO_IMAGES"      // the pool whose clients its image route refuses: Pools.LLM
	goProxyGitHubEnv = "EMU_GOPROXY_GITHUB_CLIENTS" // the networks it serves GitHub to: Pools.GitHubClients
)

// GoProxyURL is the Go module proxy as a container session names it.
var GoProxyURL = "http://" + GoProxyHost + ":" + strconv.Itoa(goproxy.Port)

// GoModCacheDir is the Go module proxy's cache on the host, bounded to goproxy.DefaultCap.
func GoModCacheDir(c *config.Config) string { return filepath.Join(c.StateDir, "gomod") }

// GoProxyCheck is the start self-check's probe of the Go module proxy at base, as URL=STATUS: its checksum database
// support answers 200 for a session that reaches it (registry), and for any other, whose network or tunnel never
// does, nothing answers (curl's 000).
func GoProxyCheck(registry bool, base string) string {
	want := "000"
	if registry {
		want = "200"
	}
	return base + "/sumdb/sum.golang.org/supported=" + want
}

// setGoProxyEnv sets the Go module proxy's compose.yaml variables. Its image must already be set (its builder, which
// lives with the other helper images in internal/driver/docker, sets GoProxyImageEnv); the cache directory is made.
func setGoProxyEnv(c *config.Config) error {
	if os.Getenv(GoProxyImageEnv) == "" {
		return sys.Errorf("internal: %s is not set (the Go module proxy's image was not built)", GoProxyImageEnv)
	}
	pools, err := PoolsFromEnv()
	if err != nil {
		return err
	}
	dir := GoModCacheDir(c)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for k, v := range map[string]string{
		goProxySubnetEnv: pools.GoProxy().String(),
		goProxyCacheEnv:  dir,
		goProxyUserEnv:   fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		goProxyRefuseEnv: pools.LLM.String(),
		goProxyGitHubEnv: pools.GitHubClients(),
	} {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}

// runningGoProxyImage is the image the Go module proxy container runs, when it is running.
func runningGoProxyImage(ctx context.Context) (image string, running bool) {
	out, err := sys.OutputCmd(ctx, docker.Docker("inspect", "--format", "{{.State.Running}} {{.Config.Image}}", GoProxyContainer()))
	if err != nil {
		return "", false
	}
	state, image, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	return image, state == "true"
}

// keepGoProxy reports whether Up leaves the running Go module proxy alone instead of bringing its service up: when it
// runs an older image while sessions are live, since compose would replace it with a container on none of their
// networks. It says so on stderr; emu reload replaces it.
func keepGoProxy(ctx context.Context, live func(context.Context) (int, error)) (bool, error) {
	have, running := runningGoProxyImage(ctx)
	want := os.Getenv(GoProxyImageEnv)
	if !running || have == want {
		return false, nil
	}
	n, err := live(ctx)
	if err != nil || n == 0 {
		return false, err
	}
	sys.Warn("the Go module proxy runs an older image (%s) until it is replaced (live sessions: %d)\n%s", sys.SanitizeLine(have), n, sys.TryLine("emu reload"))
	return true, nil
}
