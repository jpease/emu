package docker

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/transcripts"
)

// The helper that reads the transcripts gets HOME read-only, no network and no other mount.
func TestTranscriptsArgs(t *testing.T) {
	args := transcriptsArgs("emu-home-app-0a1b2c", "img")
	if n := slices.Index(args, "--network"); n < 0 || args[n+1] != "none" {
		t.Errorf("network in %q", args)
	}
	if strings.Count(strings.Join(args, " "), " -v ") != 1 || !slices.Contains(args, "emu-home-app-0a1b2c:/h:ro") {
		t.Errorf("mounts in %q", args)
	}
	if !slices.Equal(args[len(args)-len(transcripts.Paths()):], transcripts.Paths()) {
		t.Errorf("paths in %q", args)
	}
}
