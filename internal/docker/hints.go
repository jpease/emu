package docker

import (
	"context"

	"github.com/jpease/emu/internal/sys"
)

// What to install or start when Docker, its daemon or one of the two plugins emu needs is missing, worded for the
// platform goos (a runtime.GOOS value): Docker Desktop on macOS, the Docker Engine packages elsewhere.

const (
	engineInstallURL  = "https://docs.docker.com/engine/install/"
	desktopInstallURL = "https://docs.docker.com/desktop/setup/install/mac-install/"
)

// InstallHint says how to get a docker CLI.
func InstallHint(goos string) string {
	if goos == "darwin" {
		return "install Docker Desktop (" + desktopInstallURL + "), or put docker on PATH"
	}
	return "install Docker Engine (" + engineInstallURL + "), or put docker on PATH"
}

// DaemonHint says how to start the Docker daemon.
func DaemonHint(goos string) string {
	if goos == "darwin" {
		return "start Docker Desktop and wait until it reports the engine running"
	}
	return "start the daemon (sudo systemctl start docker), and add your user to the docker group to reach it without sudo (sudo usermod -aG docker $USER, then log in again)"
}

// BuildxHint says how to get BuildKit's docker buildx plugin, which `docker build` needs.
func BuildxHint(goos string) string {
	if goos == "darwin" {
		return "update Docker Desktop, which bundles docker buildx, or with Homebrew's docker: brew install docker-buildx"
	}
	return "install the docker-buildx-plugin package from Docker's package repository (" + engineInstallURL + "), e.g. sudo apt-get install docker-buildx-plugin"
}

// ComposeHint says how to get the docker compose plugin, which starts the egress proxy.
func ComposeHint(goos string) string {
	if goos == "darwin" {
		return "update Docker Desktop, which bundles docker compose, or with Homebrew's docker: brew install docker-compose"
	}
	return "install the docker-compose-plugin package from Docker's package repository (" + engineInstallURL + "), e.g. sudo apt-get install docker-compose-plugin"
}

// NeedCompose fails, naming what to install, unless `docker compose version` works. It is for the failure path of a
// compose run: without the plugin docker prints its usage text, which says nothing about the cause.
func NeedCompose(ctx context.Context, goos string) error {
	if err := DockerQuiet(ctx, "compose", "version"); err == nil {
		return nil
	}
	if err := ResolvedDocker().Err; err != nil {
		return err
	}
	return sys.Errorf("the docker compose plugin is missing (docker compose version fails); %s", ComposeHint(goos))
}
