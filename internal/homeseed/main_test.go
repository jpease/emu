package homeseed

import (
	"testing"

	"github.com/jpease/emu/internal/testinstance"
)

// TestMain runs the tests as the default emu instance whatever the shell exports.
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	m.Run()
}
