package docker

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// Verified records what the docker-route integration tests last passed on: the Docker Engine's version and emu's
// asset digest. `just integration` writes it to $EMU_STATE/verified.json; emu run compares the engine's version.
type Verified struct {
	DockerVersion string `json:"docker_version"`
	Assets        string `json:"assets"`
}

func verifiedPath(stateDir string) string { return filepath.Join(stateDir, "verified.json") }

// ReadVerified reads the record; ok is false when none is recorded or it cannot be read (as good as none).
func ReadVerified(stateDir string) (v Verified, ok bool) {
	b, err := os.ReadFile(verifiedPath(stateDir))
	if err != nil || json.Unmarshal(b, &v) != nil || v.DockerVersion == "" {
		return Verified{}, false
	}
	return v, true
}

// WriteVerified records v.
func WriteVerified(stateDir string, v Verified) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(verifiedPath(stateDir), append(b, '\n'), 0o600)
}

// versionNote is the note for running engine version against the record, or "" when it is the recorded one.
func versionNote(rec Verified, recorded bool, running string) string {
	if running == "" || (recorded && rec.DockerVersion == running) {
		return ""
	}
	return "Docker " + running + " has not been through just integration"
}

// serverVersion is the Docker Engine's version. ctx is the trace parent of its docker version.
func serverVersion(ctx context.Context) (string, error) {
	v, err := dockercli.ServerVersion(ctx)
	if err != nil {
		return "", sys.Errorf("docker version: %v", err)
	}
	return v, nil
}

// noteUnverifiedEngine prints the note when the engine is not the one the integration tests last passed on. A
// version it cannot read is not worth a note: the session's own docker calls fail with the real error.
func noteUnverifiedEngine(ctx context.Context, stateDir string) {
	running, err := serverVersion(ctx)
	if err != nil {
		return
	}
	rec, ok := ReadVerified(stateDir)
	if n := versionNote(rec, ok, running); n != "" {
		sys.Info("%s", n)
	}
}
