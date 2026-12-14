package config

import (
	"maps"
	"os"
	"testing"
)

// The default instance keeps today's defaults; a named one defaults to directories and an image of its own but shares
// the host's VM state directory, and an explicit setting wins in both.
func TestEmuEnvInstance(t *testing.T) {
	env := func(vars map[string]string) map[string]string {
		return EmuEnv("/h", func(k string) string { return vars[k] })
	}
	if got, want := env(nil), map[string]string{
		"EMU_IMAGE": "emu:latest", "EMU_CONFIG": "/h/.config/emu", "EMU_TMP": "/h/.cache/emu", "EMU_STATE": "/h/.local/state/emu",
		"EMU_HOST_STATE": "/h/.local/state/emu-host-shared",
	}; !maps.Equal(got, want) {
		t.Errorf("default instance: %v, want %v", got, want)
	}
	if got, want := env(map[string]string{"EMU_INSTANCE": "it"}), map[string]string{
		"EMU_IMAGE": "emu-it.emu:latest", "EMU_CONFIG": "/h/.config/emu-it", "EMU_TMP": "/h/.cache/emu-it", "EMU_STATE": "/h/.local/state/emu-it",
		"EMU_HOST_STATE": "/h/.local/state/emu-host-shared",
	}; !maps.Equal(got, want) {
		t.Errorf("named instance: %v, want %v", got, want)
	}
	if got := env(map[string]string{"EMU_INSTANCE": "it", "EMU_STATE": "/s"}); got["EMU_STATE"] != "/s" {
		t.Errorf("an explicit EMU_STATE: %v", got)
	}
}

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
