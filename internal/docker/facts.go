package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// Facts memoizes what the daemon answers about itself and its images for the length of one command's start, so the
// steps of `emu run` that each need the engine's version, CPU count or memory, or the session image's id, platform and
// labels ask once. A context carries it (WithFacts); without one every call asks the daemon, as `emu reap` and the
// long-lived processes must, since the daemon can go away under them. Only successes are kept, and an image is kept
// under its name for as long as the command runs: nothing in a start rebuilds the session image.
type Facts struct {
	mu      sync.Mutex
	version string
	engine  engineInfo
	images  map[string]ImageInfo
}

// ask runs docker with args and returns its output; a variable so a test can stand in for the daemon.
var ask = func(ctx context.Context, args ...string) ([]byte, error) {
	return sys.OutputCmd(ctx, DockerContext(ctx, args...))
}

// versionTimeout bounds `docker version`, the daemon probe behind every NeedDocker: a daemon that is up answers in
// milliseconds, so one that has not in this long is hung, and a caller (`emu reap` runs every 10 s from a LaunchAgent)
// must not wait on it. The same as the reaper's bound on `docker kill`.
var versionTimeout = 10 * time.Second

// errNoAnswer marks a docker CLI that was waited on for versionTimeout and gave no answer.
var errNoAnswer = errors.New("docker did not answer")

type factsKey struct{}

// WithFacts returns ctx with a fresh Facts.
func WithFacts(ctx context.Context) context.Context {
	return context.WithValue(ctx, factsKey{}, &Facts{images: map[string]ImageInfo{}})
}

func factsOf(ctx context.Context) *Facts {
	f, _ := ctx.Value(factsKey{}).(*Facts)
	return f
}

// ServerVersion is the Docker Engine's version, which also proves the daemon answers. ctx is the trace parent of its
// docker version; it does not cancel it, but versionTimeout does, with an error wrapping errNoAnswer.
func ServerVersion(ctx context.Context) (string, error) {
	f := factsOf(ctx)
	if f != nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.version != "" {
			return f.version, nil
		}
	}
	vctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), versionTimeout)
	defer cancel()
	out, err := ask(vctx, "version", "--format", "{{.Server.Version}}")
	if err != nil {
		if vctx.Err() != nil {
			return "", fmt.Errorf("%w within %s", errNoAnswer, versionTimeout)
		}
		return "", err
	}
	v := strings.TrimSpace(string(out))
	if f != nil {
		f.version = v
	}
	return v, nil
}

// engineInfo is what the daemon says of the machine the Docker engine runs on (on macOS, Docker's VM).
type engineInfo struct {
	cpus int
	mem  uint64 // bytes
}

// EngineCPUs is the engine's number of CPUs: `docker info`'s NCPU. ctx is the trace parent of its docker info.
func EngineCPUs(ctx context.Context) (int, error) {
	e, err := askEngine(ctx)
	return e.cpus, err
}

// EngineMemory is the engine's memory in bytes: `docker info`'s MemTotal. ctx is the trace parent of its docker info.
func EngineMemory(ctx context.Context) (uint64, error) {
	e, err := askEngine(ctx)
	return e.mem, err
}

func askEngine(ctx context.Context) (engineInfo, error) {
	f := factsOf(ctx)
	if f != nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.engine.cpus > 0 {
			return f.engine, nil
		}
	}
	out, err := ask(ctx, "info", "--format", "{{.NCPU}} {{.MemTotal}}")
	if err != nil {
		return engineInfo{}, err
	}
	cpus, mem, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	var e engineInfo
	if e.cpus, err = strconv.Atoi(cpus); err != nil || e.cpus <= 0 {
		return engineInfo{}, fmt.Errorf("docker info reports %q CPUs", cpus)
	}
	if e.mem, err = strconv.ParseUint(mem, 10, 63); err != nil || e.mem == 0 {
		return engineInfo{}, fmt.Errorf("docker info reports %q bytes of memory", mem)
	}
	if f != nil {
		f.engine = e
	}
	return e, nil
}

// EngineRuntimes are the names of the container runtimes the daemon has: `docker info`'s Runtimes, in order.
func EngineRuntimes(ctx context.Context) ([]string, error) {
	out, err := ask(ctx, "info", "--format", "{{json .Runtimes}}")
	if err != nil {
		return nil, err
	}
	var rts map[string]json.RawMessage
	if err := json.Unmarshal(out, &rts); err != nil {
		return nil, fmt.Errorf("docker info: %w", err)
	}
	return slices.Sorted(maps.Keys(rts)), nil
}

// EngineDefaultRuntime is the runtime of a container that names none.
func EngineDefaultRuntime(ctx context.Context) (string, error) {
	out, err := ask(ctx, "info", "--format", "{{.DefaultRuntime}}")
	return strings.TrimSpace(string(out)), err
}

// ImageInfo is what the session start reads of a local image.
type ImageInfo struct {
	ID           string            // the image id
	OS           string            // GOOS of its platform
	Architecture string            // GOARCH of its platform
	Labels       map[string]string // its config labels
}

// InspectImage reads image's id, platform and labels with one `docker image inspect`. The error is the inspect's,
// which includes the local store not holding the image. ctx is the trace parent of the docker inspect.
func InspectImage(ctx context.Context, image string) (ImageInfo, error) {
	f := factsOf(ctx)
	if f != nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		if info, ok := f.images[image]; ok {
			return info, nil
		}
	}
	out, err := ask(ctx, "image", "inspect", "--format", "{{json .}}", image)
	if err != nil {
		return ImageInfo{}, err
	}
	var raw struct {
		ID           string `json:"Id"`
		OS           string `json:"Os"`
		Architecture string
		Config       struct{ Labels map[string]string }
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return ImageInfo{}, err
	}
	info := ImageInfo{ID: raw.ID, OS: raw.OS, Architecture: raw.Architecture, Labels: raw.Config.Labels}
	if f != nil {
		f.images[image] = info
	}
	return info, nil
}
