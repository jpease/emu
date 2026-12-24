package emu

import (
	"strings"
	"testing"
)

func TestRenderImages(t *testing.T) {
	t.Parallel()
	if got := renderImages(nil); got != "" {
		t.Errorf("no extension in use: %q, want nothing", got)
	}
	got := renderImages([]imageRow{{"web-1a2b", "emu-web-test:latest", "not built (emu build web-test)"}})
	if !strings.HasPrefix(got, "session images") || !strings.Contains(got, "web-1a2b  emu-web-test:latest  not built (emu build web-test)") {
		t.Errorf("renderImages = %q", got)
	}
}
