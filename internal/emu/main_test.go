package emu

import (
	"context"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/testgit"
	"github.com/jpease/emu/internal/testinstance"
)

// Tests run in parallel unless they touch state of the whole process: an import (GIT_OBJECT_DIRECTORY), a replaced
// os.Stdout, os.Stderr or os.Stdin, a replaced package variable (useConfirmer, withConsole, withFree, hostDrivers),
// t.Setenv or t.Chdir.
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	// emu run's agent CLI check runs the host's CLIs and asks Docker about the image; the tests of a run that are not
	// about it run without it, and clis_test.go tests it apart.
	cliCheck = func(context.Context, *config.Config, driver.Driver, *driver.RunOptions, repo.Path) error { return nil }
	testgit.Main(m)
}
