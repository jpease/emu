package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jpease/emu/internal/config"
)

// probe is a Command that keeps the config Execute gave it.
type probe struct{ got *config.Config }

func (p *probe) Exec(c *config.Config) error { p.got = c; return nil }

// probeLean is a probe that reads no embedded asset.
type probeLean struct{ probe }

func (*probeLean) noAssets() {}

// The reaper starts every 10 s and reads no asset, so Execute gives it the locations without writing the embedded
// tree; every other command still gets the assets.
func TestExecuteWritesAssetsOnlyForCommandsThatReadThem(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	t.Setenv("EMU_STATE", state)
	t.Setenv("EMU_TMP", filepath.Join(t.TempDir(), "tmp"))
	t.Setenv("EMU_CONFIG", filepath.Join(t.TempDir(), "config"))

	lean := &probeLean{}
	if err := Execute(context.Background(), lean); err != nil {
		t.Fatal(err)
	}
	if lean.got == nil || lean.got.StateDir != state || lean.got.Root != "" {
		t.Fatalf("config %+v; want the state directory and no assets root", lean.got)
	}
	if _, err := os.Lstat(filepath.Join(state, "assets")); !os.IsNotExist(err) {
		t.Errorf("a command that reads no asset got them written: %v", err)
	}

	full := &probe{}
	if err := Execute(context.Background(), full); err != nil {
		t.Fatal(err)
	}
	if full.got == nil || full.got.Root == "" {
		t.Fatalf("config %+v; want an assets root", full.got)
	}
	if st, err := os.Stat(full.got.Root); err != nil || !st.IsDir() {
		t.Errorf("assets root %q: %v", full.got.Root, err)
	}
}

func TestReapReadsNoAssets(t *testing.T) {
	if _, ok := Command(reapCommand{}).(noAssets); !ok {
		t.Error("emu reap writes the embedded assets on every tick")
	}
}

// probeAnyPorts is a probe that uses no port or pool.
type probeAnyPorts struct{ probe }

func (*probeAnyPorts) anyPorts() {}

// A purge is of an instance whose settings the caller may no longer know, so Execute asks it for no ports or pools;
// every other command of a named instance is refused without them.
func TestExecuteAsksPurgeForNoPorts(t *testing.T) {
	t.Setenv("EMU_INSTANCE", "w11")
	for _, k := range []string{"EMU_PORT_BASE", "EMU_NET_POOL_LLM", "EMU_NET_POOL_DEV", "EMU_NET_POOL_MCP"} {
		t.Setenv(k, "")
	}
	for _, k := range []string{"EMU_STATE", "EMU_TMP", "EMU_CONFIG"} {
		t.Setenv(k, t.TempDir())
	}
	if err := Execute(context.Background(), &probeAnyPorts{}); err != nil {
		t.Errorf("a command that uses no ports: %v", err)
	}
	if err := Execute(context.Background(), &probe{}); err == nil {
		t.Error("a command of a named instance ran without ports of its own")
	}
	if _, ok := Command(purgeCommand{}).(anyPorts); !ok {
		t.Error("emu down --purge asks for the instance's ports and pools")
	}
}
