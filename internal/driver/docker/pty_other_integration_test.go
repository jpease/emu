//go:build integration && !linux

package docker

import (
	"os"
	"testing"
)

// openPTY is only called on the container route, which needs a Linux host.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	t.Fatal("no pseudo-terminal helper on this system")
	return nil, nil
}
