package driver

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func dg(s string) Digest { return DigestOf([]byte(s)) }

func TestHelperDrift(t *testing.T) {
	tests := []struct {
		name  string
		pairs []HelperPair
		want  []string
	}{
		{"none", nil, nil},
		{"match", []HelperPair{{"vm-pf", dg("a"), dg("a")}}, nil},
		{"differs", []HelperPair{{"vm-pf", dg("a"), dg("b")}}, []string{"vm-pf: installed copy differs from this emu binary's"}},
		{"not installed", []HelperPair{{"pf.rules", Digest{}, dg("b")}}, []string{"pf.rules: not installed"}},
		{"not shipped", []HelperPair{{"pf.rules", dg("a"), Digest{}}}, []string{"pf.rules: not shipped with this emu binary"}},
		{"reports each in order", []HelperPair{
			{"install.sh", dg("a"), dg("a")},
			{"vm-pf", dg("a"), dg("b")},
			{"pf.rules", Digest{}, dg("c")},
		}, []string{"vm-pf: installed copy differs from this emu binary's", "pf.rules: not installed"}},
	}
	for _, tc := range tests {
		if got := HelperDrift(tc.pairs); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: HelperDrift = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFileDigest(t *testing.T) {
	dir := t.TempDir()
	if got, err := FileDigest(filepath.Join(dir, "absent")); err != nil || got.Present {
		t.Errorf("absent file: %+v, %v; want an absent digest", got, err)
	}
	p := filepath.Join(dir, "f")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := FileDigest(p); err != nil || got != dg("x") {
		t.Errorf("FileDigest = %+v, %v; want the digest of its content", got, err)
	}
	if _, err := FileDigest(dir); err == nil {
		t.Error("a directory must be a read error, not an absent file")
	}
}
