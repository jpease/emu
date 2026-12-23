package machinecap

import (
	"testing"

	"github.com/jpease/emu/internal/testinstance"
)

// The unit tests expect the default instance's holder names, whatever the developer's shell exports.
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	m.Run()
}
