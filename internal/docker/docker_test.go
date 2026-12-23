package docker

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestVolumeExists(t *testing.T) {
	const name = "emu-ws-app-1a2b3c"
	for _, tc := range []struct {
		desc, out    string
		err          error
		exists, fail bool
	}{
		{desc: "the name alone", out: name + "\n", exists: true},
		{desc: "no output"},
		{desc: "a longer name only", out: name + "-old\n"},
		{desc: "docker fails", err: errors.New("exit status 1"), fail: true},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			stubDaemon(t, func([]string) ([]byte, error) { return []byte(tc.out), tc.err })
			got, err := VolumeExists(context.Background(), name)
			if got != tc.exists || (err != nil) != tc.fail {
				t.Errorf("VolumeExists = %v, %v", got, err)
			}
		})
	}
}

func TestFindDocker(t *testing.T) {
	home := "/Users/u"
	desktop := "/Applications/Docker.app/Contents/Resources/bin/docker"
	tests := []struct {
		name     string
		onPath   string
		existing []string
		want     string
	}{
		{"PATH wins", "/opt/custom/docker", []string{desktop}, "/opt/custom/docker"},
		// launchd's PATH (/usr/bin:/bin:/usr/sbin:/sbin) has no docker; the LaunchAgent must still find it.
		{"Docker Desktop's CLI without PATH", "", []string{desktop}, desktop},
		{"user-level install", "", []string{"/Users/u/.docker/bin/docker"}, "/Users/u/.docker/bin/docker"},
		{"Homebrew before Docker.app", "", []string{desktop, "/opt/homebrew/bin/docker"}, "/opt/homebrew/bin/docker"},
	}
	for _, tc := range tests {
		lookPath := func(string) (string, error) {
			if tc.onPath == "" {
				return "", exec.ErrNotFound
			}
			return tc.onPath, nil
		}
		isExec := func(p string) bool {
			for _, e := range tc.existing {
				if e == p {
					return true
				}
			}
			return false
		}
		got, err := findDocker("darwin", lookPath, isExec, home)
		if err != nil || got != tc.want {
			t.Errorf("%s: findDocker = %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
	for goos, want := range map[string]string{"darwin": "Docker Desktop", "linux": "Docker Engine"} {
		_, err := findDocker(goos, func(string) (string, error) { return "", exec.ErrNotFound }, func(string) bool { return false }, home)
		if !errors.Is(err, errDockerMissing) {
			t.Errorf("%s, no docker anywhere: err = %v, want errDockerMissing", goos, err)
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q does not name %s", goos, err, want)
		}
		if goos == "linux" && strings.Contains(err.Error(), "Desktop") {
			t.Errorf("linux message names Docker Desktop: %q", err)
		}
	}
}

// A docker command built when the CLI cannot be found fails with errDockerMissing, not a bare "executable not found".
func TestDockerCmdWithoutDocker(t *testing.T) {
	cmd := dockerCommand(dockerPath{Err: errDockerMissing}, "info")
	if err := cmd.Run(); !errors.Is(err, errDockerMissing) {
		t.Errorf("Run = %v, want errDockerMissing", err)
	}
}

func TestErrDaemonDownSaysHowToStartDocker(t *testing.T) {
	for goos, want := range map[string]string{"darwin": "start Docker Desktop", "linux": "systemctl start docker"} {
		if err := errDaemonDown(goos); !strings.Contains(err.Error(), "Docker is not running: ") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v; want the start command %q", goos, err, want)
		}
	}
}
