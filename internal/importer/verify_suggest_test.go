package importer

import (
	"strings"
	"testing"

	"github.com/jpease/emu/internal/sys"
)

func TestVerifyRecipe(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"check:\n    go test ./...\n":                               "check",
		"test:\n    x\n\ncheck: test lint\n":                        "check",
		"test:\n    x\n":                                            "test",
		"@check :\r\n    x\r\n":                                     "check",
		"check mode=\"fast:all\" *args: build\n    x\n":             "check",
		"check $CI='1' profile=default():\n    x\n":                 "check",
		"check target:\n    x\ntest:\n    x\n":                      "test",
		"check +files:\n    x\n":                                    "",
		"check := \"x\"\ntest:= 'y'\n":                              "",
		"# check:\n\ncheck-fast:\n    x\nalias check := check-fast": "",
		"build:\n    check:\n    test:\n":                           "",
		"":                                                          "",
	} {
		if got := verifyRecipe(text); got != want {
			t.Errorf("verifyRecipe(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestParseVerifySuggest(t *testing.T) {
	t.Parallel()
	if o, err := ParseVerify([]string{"--suggest", "/r"}); err != nil || !o.Suggest || o.RepoArg != "/r" {
		t.Errorf("%+v, %v", o, err)
	}
	for _, args := range []string{"--suggest --json", "--suggest --branch b", "--suggest --branch b --task t"} {
		if _, err := ParseVerify(strings.Fields(args)); err == nil || !strings.Contains(err.Error(), "--suggest") {
			t.Errorf("%s: %v, want a usage error", args, err)
		} else if _, ok := err.(sys.UsageError); !ok {
			t.Errorf("%s: %T", args, err)
		}
	}
}
