//go:build !integration

package docker

import (
	"testing"
	"time"

	"github.com/jpease/emu/internal/testinstance"
)

// TestMain runs the unit tests as the default emu instance whatever the shell exports; the integration tests' TestMain
// (integration_test.go) makes them an instance of their own instead.
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	awakeNow = func() (string, time.Duration, bool) { return "", 0, false } // awake_test.go sets its own
	m.Run()
}
