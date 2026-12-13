//go:build !integration

package docker

import (
	"testing"

	"github.com/jpease/emu/internal/testinstance"
)

// TestMain runs the unit tests as the default emu instance whatever the shell exports; the integration tests' TestMain
// (integration_test.go) makes them an instance of their own instead.
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	m.Run()
}
