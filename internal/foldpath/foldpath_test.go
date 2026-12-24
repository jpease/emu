package foldpath

import (
	"strings"
	"testing"
)

func TestFold(t *testing.T) {
	for r, s := range asciiFolds {
		if got := Fold("a" + string(r) + "b"); got != "a"+s+"b" {
			t.Errorf("Fold(%U) = %q, want %q", r, got, "a"+s+"b")
		}
	}
	for _, same := range [][2]string{{"\u00e9", "e\u0301"}, {"\ud55c\uae00", "\u1112\u1161\u11ab\u1100\u1173\u11af"}, {"x/\u2260", "x/=\u0338"}} {
		if a, b := Fold(same[0]), Fold(same[1]); a != b {
			t.Errorf("Fold(%+q) = %+q, Fold(%+q) = %+q", same[0], a, same[1], b)
		}
	}
	if got := Fold("Src/.LFSConfig\t;"); got != "src/.lfsconfig\t;" {
		t.Errorf("ASCII = %q", got)
	}
	if Fold("cafe") == Fold("caf\u00e9") {
		t.Error("cafe and café compare equal")
	}
	for _, p := range []string{"\u0301", "a/\u0301"} {
		if got := Fold(p); !strings.HasSuffix(got, "\ufffd") {
			t.Errorf("Fold(%+q) = %+q", p, got)
		}
	}
}
