package importer

import (
	"testing"

	"github.com/jpease/emu/internal/testgit"
	"github.com/jpease/emu/internal/testinstance"
)

// Tests run in parallel unless they touch state of the whole process: ImportBundle (GIT_OBJECT_DIRECTORY and signal
// handlers), a captured os.Stdout or os.Stderr, a replaced package variable (useScanner, setCaps, setLargeBlob), a
// signal to this process, the output fence (sys.SetOutputFence), or t.Setenv. A parallel test passes its scanner in the Acceptance (noScan).
func TestMain(m *testing.M) {
	testinstance.UseDefault()
	testgit.Main(m)
}
