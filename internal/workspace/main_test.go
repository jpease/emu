package workspace

import (
	"testing"

	"github.com/jpease/emu/internal/testgit"
	"github.com/jpease/emu/internal/testinstance"
)

func TestMain(m *testing.M) {
	testinstance.UseDefault()
	testgit.Main(m)
}
