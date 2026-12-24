package importer

import (
	"testing"

	"github.com/jpease/emu/internal/sys"
)

func TestParseImportHelp(t *testing.T) {
	t.Parallel()
	for _, arg := range []string{"-h", "--help"} {
		_, err := ParseImport([]string{arg})
		if ue, ok := err.(sys.UsageError); !ok || !ue.Help {
			t.Errorf("%s: want help UsageError, got %#v", arg, err)
		}
	}
}
