package vm

import (
	"testing"

	"github.com/jpease/emu/internal/testgit"
	"github.com/jpease/emu/internal/testinstance"
)

// TestMain runs the tests as the default emu instance; the integration tests that boot VMs enter the test instance
// themselves (enterTestInstance).
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	testgit.Main(m)
}
