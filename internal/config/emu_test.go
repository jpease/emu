package config

import (
	"os"
	"testing"
)

func TestParseOwnerOnly(t *testing.T) {
	for _, tc := range []struct {
		perm os.FileMode
		ok   bool
	}{
		{0o600, true},
		{0o400, true},
		{0o700, true},
		{0o200, false},
		{0o640, false},
		{0o604, false},
		{0o644, false},
		{0o000, false},
	} {
		got, err := ParseOwnerOnly("env", tc.perm)
		if (err == nil) != tc.ok {
			t.Errorf("%o: err = %v, want ok=%v", tc.perm, err, tc.ok)
		}
		if err == nil && got != "env" {
			t.Errorf("%o: path = %q", tc.perm, got)
		}
	}
}
