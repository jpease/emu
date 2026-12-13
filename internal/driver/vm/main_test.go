package vm

import (
	"testing"

	"github.com/jpease/emu/internal/testgit"
	"github.com/jpease/emu/internal/testinstance"
)

// TestMain runs the tests as the default emu instance, as the macOS VM route's integration tests run too.
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	testgit.Main(m)
}
