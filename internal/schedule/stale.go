package schedule

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
)

// Effective is what emu would use now, to judge a plist's captured environment against (#235): the process
// environment and home that decide the EMU_* settings, and the docker endpoint resolver.
type Effective struct {
	Home    string
	Environ []string // KEY=VALUE, as os.Environ gives it
	// Endpoint is the docker daemon endpoint that DOCKER_HOST host and DOCKER_CONTEXT dockerContext reach; both ""
	// is Docker's own current context, read from its config and not from this shell's variables. nil skips the
	// docker comparison.
	Endpoint func(host, dockerContext string) (string, error)
}

// CurrentEffective is this process's: its environment, home and the `docker context` resolver.
func CurrentEffective() Effective {
	home, _ := os.UserHomeDir()
	return Effective{Home: home, Environ: os.Environ(), Endpoint: dockerEndpoint}
}

// dockerEndpoint resolves host, else the context named dockerContext, else the current one, with `docker context
// inspect`, which reads Docker's config and never the daemon. DOCKER_HOST and DOCKER_CONTEXT are taken out of its
// environment so the shell cannot answer for the config.
func dockerEndpoint(host, dockerContext string) (string, error) {
	if host != "" {
		return host, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	args := []string{"context", "inspect", "--format", "{{.Endpoints.docker.Host}}"}
	if dockerContext != "" {
		args = append(args, dockerContext)
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); k != "DOCKER_HOST" && k != "DOCKER_CONTEXT" {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// emuPaths are the EMU_* settings that name a directory, which a plist's copy must still find.
var emuPaths = []string{"EMU_CONFIG", "EMU_STATE", "EMU_TMP"}

// StaleEnv names the variables of a job's captured environment that no longer match what emu uses (cur), sorted. A
// job and the reaper run with the environment `emu schedule add` or `just install` copied. What counts is the effect, not
// the text of this shell: the docker endpoint the captured DOCKER_HOST, else its DOCKER_CONTEXT, else the default
// context reaches is compared with the current context's endpoint, and the captured EMU_* values with the ones emu
// resolves now (config.EmuEnv); an EMU_* directory it names must also still exist.
func StaleEnv(captured map[string]string, cur Effective) []string {
	stale := append(staleDocker(captured, cur), staleEmu(captured, cur)...)
	slices.Sort(stale)
	return stale
}

// staleDocker is DOCKER_HOST, or DOCKER_CONTEXT when the plist holds no host, when the endpoint the plist's variables
// reach is not the current context's, or its context no longer exists; nothing when the plist holds neither or the
// current endpoint cannot be read.
func staleDocker(captured map[string]string, cur Effective) []string {
	host, dockerContext := captured["DOCKER_HOST"], captured["DOCKER_CONTEXT"]
	if cur.Endpoint == nil || (host == "" && dockerContext == "") {
		return nil
	}
	want, err := cur.Endpoint("", "")
	if err != nil {
		return nil
	}
	got, err := cur.Endpoint(host, dockerContext)
	if err == nil && got == want {
		return nil
	}
	if host != "" {
		return []string{"DOCKER_HOST"}
	}
	return []string{"DOCKER_CONTEXT"}
}

// staleEmu is each EMU_* variable the plist resolves to another value than emu does now, and each directory the plist
// names that is gone.
func staleEmu(captured map[string]string, cur Effective) []string {
	shell := map[string]string{}
	for _, kv := range cur.Environ {
		k, v, _ := strings.Cut(kv, "=")
		shell[k] = v
	}
	now := config.EmuEnv(cur.Home, func(k string) string { return shell[k] })
	then := config.EmuEnv(cur.Home, func(k string) string { return captured[k] })
	var stale []string
	for k, v := range now {
		if then[k] != v {
			stale = append(stale, k)
		}
	}
	for _, k := range emuPaths {
		if _, err := os.Stat(captured[k]); captured[k] != "" && err != nil && !slices.Contains(stale, k) {
			stale = append(stale, k)
		}
	}
	return stale
}
