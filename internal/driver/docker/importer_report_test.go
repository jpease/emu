package docker

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/wsscript"
)

func TestExportJob(t *testing.T) {
	j := importer.ExportJob{Repo: "/r", Out: "/tmp/x", Patterns: []string{"target/"}, Limit: 1000}
	if got := j.Bundle(); got != "/tmp/x/export.bundle" {
		t.Errorf("bundle = %q", got)
	}
	args := dockerArgs(j, "emu-ws-s", "img")
	for _, tc := range []struct {
		name string
		want []string
	}{
		{"network", []string{"--network", "none"}},
		{"mounts", []string{"-v", "emu-ws-s:/work", "img", "bash", "-c", wsscript.ExportScript, "emu", "target/"}},
	} {
		if !strings.Contains(strings.Join(args, "\x00"), strings.Join(tc.want, "\x00")) {
			t.Errorf("%s: %q not in %q", tc.name, tc.want, args)
		}
	}
	if got := j.TooBig("/tmp").Error(); !strings.Contains(got, "/tmp and /r") {
		t.Errorf("tooBig = %q", got)
	}
	if !slices.Contains(args[:slices.Index(args, "img")], "-i") {
		t.Errorf("export args keep stdin closed, so the script gets no haves: %q", args)
	}
}

// The export container writes nothing on the host: no bind mount but the workspace volume, no host path, no file
// size ulimit (the host caps the stream instead).
func TestExportArgsHoldNoHostMount(t *testing.T) {
	j := importer.ExportJob{Repo: "/r", Out: "/host/tmp/export-1", Limit: 1000}
	args := dockerArgs(j, "emu-ws-s", "img")
	joined := strings.Join(args, " ")
	for _, bad := range []string{"/out", "/host/tmp", "--ulimit", "fsize"} {
		if strings.Contains(joined, bad) {
			t.Errorf("export args contain %q: %q", bad, args)
		}
	}
	for i, a := range args {
		if a == "-v" && args[i+1] != "emu-ws-s:/work" {
			t.Errorf("unexpected mount %q", args[i+1])
		}
	}
	if strings.Contains(wsscript.ExportScript, "/out") {
		t.Error("export script still writes to /out")
	}
}

func TestStreamBundleStopsAtLimit(t *testing.T) {
	j := importer.ExportJob{Repo: "/r", Out: t.TempDir(), Limit: 10}
	err := streamBundle(j, "/tmp", func(w io.Writer) error {
		_, err := w.Write([]byte("0123456789ab"))
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("err = %v, want the TooBig error", err)
	}
	if st, _ := os.Stat(j.Bundle()); st != nil && st.Size() > 10 {
		t.Errorf("wrote %d bytes past the limit", st.Size())
	}

	j = importer.ExportJob{Repo: "/r", Out: t.TempDir(), Limit: 10}
	if err := streamBundle(j, "/tmp", func(w io.Writer) error { _, err := w.Write([]byte("0123456789")); return err }); err != nil {
		t.Errorf("a bundle at the limit: %v", err)
	}
	if err := streamBundle(j, "/tmp", func(io.Writer) error { return nil }); err == nil {
		t.Error("an existing bundle file was reused")
	}
	j.Out = t.TempDir()
	boom := errors.New("boom")
	if err := streamBundle(j, "/tmp", func(io.Writer) error { return boom }); !errors.Is(err, boom) {
		t.Errorf("run error = %v", err)
	}
}
