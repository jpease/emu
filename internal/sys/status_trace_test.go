package sys

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Each Status call is a span named by its constant format string, parented to StartStatus's context, ended by the
// next call or the stop; the arguments never reach the trace. Without a terminal the spans are still written.
func TestStatusCallsAreSpansWithoutTheirArguments(t *testing.T) {
	_, stop := traced(t)
	ctx, parent := StartSpan(context.Background(), "stage")
	end := StartStatus(ctx)
	Status("step [%d/%d]: %s", 1, 2, "/secret/path")
	Status("last: %s", "tool-spec")
	end()
	parent.End(nil)
	got := stop()
	one, two := got["step [%d/%d]: %s"], got["last: %s"]
	if one.ID == 0 || two.ID == 0 {
		t.Fatalf("spans = %v, want one per Status call", got)
	}
	if one.Parent != got["stage"].ID || two.Parent != got["stage"].ID || one.End > two.Start+1 || two.Open {
		t.Errorf("one = %+v, two = %+v: want siblings under stage, ended in order", one, two)
	}
}

func TestStartProfileWritesPrivateFileAndUnsetsTheVariable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "prof")
	t.Setenv(PprofEnv, dir)
	stop := StartProfile()
	if _, ok := os.LookupEnv(PprofEnv); ok {
		t.Error("EMU_PPROF is still set")
	}
	stop()
	m, _ := filepath.Glob(filepath.Join(dir, "emu-*.pprof"))
	if len(m) != 1 {
		t.Fatalf("profiles = %v", m)
	}
	if fi, err := os.Stat(m[0]); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("profile: %v, %v; want 0600", fi, err)
	}
}

func TestStartProfileRefusesASessionRoot(t *testing.T) {
	root := t.TempDir()
	t.Setenv(PprofEnv, filepath.Join(root, "p"))
	StartProfile(root)()
	if _, err := os.Stat(filepath.Join(root, "p")); err == nil {
		t.Error("profile directory created inside a session root")
	}
}
