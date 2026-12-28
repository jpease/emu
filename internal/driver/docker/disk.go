package docker

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

// Probe time limits: the exec into the running proxy answers at once; the fallback starts a container, so it gets more.
const (
	diskExecTimeout   = 5 * time.Second
	diskHelperTimeout = 15 * time.Second
)

// dockerDisk probes the filesystem in Docker's VM that holds every volume. It asks the proxy container first: its log
// volume is on that filesystem and it runs whenever a session does. When that fails (the proxy is restarting or
// stopped) it asks a network-less helper from image that mounts the same volume read-only, which does not depend on
// the proxy. Both calls are time-limited. Its docker runs are not traced: the floor guard probes every second.
func dockerDisk(image string) sys.DiskProbe { return diskProbe(context.Background(), image, false) }

// spanDiskHelper marks a disk probe that fell back to the helper container.
const spanDiskHelper sys.SpanName = "disk.probe.helper"

// tracedDisk is dockerDisk for one check at session start: its docker runs are traced under ctx, and a fallback to the
// helper is a step of its own.
func tracedDisk(ctx context.Context, image string) sys.DiskProbe { return diskProbe(ctx, image, true) }

func diskProbe(ctx context.Context, image string, traced bool) sys.DiskProbe {
	return sys.DiskProbe{Where: "Docker's disk", Free: func() (sys.Size, error) {
		return probeWithFallback(
			func() (string, error) { return proxyDf(ctx, traced) },
			func() (string, error) {
				if err := markReapable(); err != nil {
					return "", err
				}
				hctx, span := ctx, (*sys.Span)(nil)
				if traced {
					hctx, span = sys.StartSpan(ctx, spanDiskHelper)
				}
				args := append(helperArgs("-v", proxy.LogVolume()+":/log:ro"), image, "df", "-Pk", "/log")
				ictx, cancel := context.WithTimeout(hctx, diskExecTimeout) // a hung daemon must not hold the floor guard
				fitHelperCPUs(ictx, args)
				cancel()
				out, err := dockerOutputWithin(hctx, traced, diskHelperTimeout, args...)
				span.End(err)
				return out, err
			})
	}}
}

// ProxyDisk is dockerDisk asked of the running proxy container alone, for a report: it starts no helper container.
func ProxyDisk(ctx context.Context) sys.DiskProbe {
	return sys.DiskProbe{Where: "Docker's disk", Free: func() (sys.Size, error) {
		out, err := proxyDf(ctx, false)
		if err != nil {
			return 0, err
		}
		return parseDfAvail(out)
	}}
}

// proxyDf is `df -Pk` of the proxy container's log volume.
func proxyDf(ctx context.Context, traced bool) (string, error) {
	return dockerOutputWithin(ctx, traced, diskExecTimeout, "exec", proxy.ProxyContainer(), "df", "-Pk", "/var/log/squid")
}

// probeWithFallback reads free space from primary, or from fallback when primary fails or prints something else.
func probeWithFallback(primary, fallback func() (string, error)) (sys.Size, error) {
	out, err := primary()
	if err == nil {
		if n, perr := parseDfAvail(out); perr == nil {
			return n, nil
		}
	}
	out, ferr := fallback()
	if ferr != nil {
		return 0, sys.Errorf("%v; helper probe: %v", errOr(err, "proxy probe gave no reading"), ferr)
	}
	return parseDfAvail(out)
}

func errOr(err error, msg string) error {
	if err != nil {
		return err
	}
	return sys.Errorf("%s", msg)
}

// dockerOutputWithin returns the stdout of docker args, giving up after timeout; traced, the run is a span under ctx.
// ctx does not cancel it.
func dockerOutputWithin(ctx context.Context, traced bool, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	cmd := dockercli.DockerContext(ctx, args...)
	if traced {
		out, err := sys.OutputCmd(ctx, cmd)
		return string(out), err
	}
	out, err := cmd.Output()
	return string(out), err
}

// parseDfAvail reads the Available column of `df -Pk` output for one filesystem.
func parseDfAvail(out string) (sys.Size, error) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 2 {
		if f := strings.Fields(lines[1]); len(f) == 6 && sys.Digits.MatchString(f[3]) {
			if n, err := strconv.ParseInt(f[3], 10, 64); err == nil && n <= math.MaxInt64/1024 {
				return sys.Size(n) * 1024, nil
			}
		}
	}
	return 0, sys.Errorf("unexpected df output: %q", out)
}
