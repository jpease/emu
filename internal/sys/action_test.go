package sys

import (
	"strings"
	"testing"
)

func TestNewActionQuotesEveryWord(t *testing.T) {
	got := NewAction("review", "emu", "review", "--branch", "feat/it's", "/work/my repo")
	if got.Action != "review" || got.Command != `emu review --branch 'feat/it'\''s' '/work/my repo'` {
		t.Errorf("NewAction = %+v", got)
	}
	if c := NewAction("import", "emu", "import", "$(rm -rf ~)").Command; strings.Contains(c, " $(") {
		t.Errorf("command substitution left unquoted: %s", c)
	}
}
