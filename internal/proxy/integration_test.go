//go:build integration

package proxy

import (
	"os/exec"
	"testing"
)

func needDocker(t *testing.T) {
	t.Helper()
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("Docker is not running")
	}
}
