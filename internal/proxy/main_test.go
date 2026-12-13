//go:build !integration

package proxy

import (
	"testing"

	"github.com/jpease/emu/internal/testinstance"
)

// TestMain runs the unit tests as the default emu instance whatever the shell exports; the integration tests' TestMain
// (proxy_integration_test.go) makes them an instance of their own instead.
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	m.Run()
}
