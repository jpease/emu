//go:build !integration

package keyproxy

import (
	"bytes"
	"go/build"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// The integration tests point the forwarder at a local upstream (upstream_integration.go) and emu at that forwarder's
// image (internal/driver/docker/keyimage_integration.go). A production build must not contain either override.

// overrideNames are the identifiers and the variable the two overrides are made of.
var overrideNames = []string{"testUpstream", "EMU_TEST_KEYPROXY_IMAGE", "testKeyproxyImageEnv"}

func TestProductionBuildExcludesTestOverrides(t *testing.T) {
	ctx := build.Default
	ctx.BuildTags = nil
	for _, dir := range []string{".", "../../cmd/emu-keyproxy", "../driver/docker", "../../cmd/emu"} {
		pkg, err := ctx.ImportDir(dir, 0)
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		for _, f := range pkg.GoFiles {
			src, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range overrideNames {
				if bytes.Contains(src, []byte(name)) {
					t.Errorf("%s/%s is part of a production build and mentions %q", dir, f, name)
				}
			}
		}
	}
	for dir, file := range map[string]string{".": "upstream_integration.go", "../driver/docker": "keyimage_integration.go"} {
		pkg, err := ctx.ImportDir(dir, 0)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(pkg.GoFiles, file) || !slices.Contains(pkg.IgnoredGoFiles, file) {
			t.Errorf("%s/%s must be excluded from a build without the integration tag", dir, file)
		}
	}
}

// A production forwarder has no testUpstream variable for a linker flag to set, so the flag cannot redirect it. The
// control build with the integration tag shows the symbol check can see the variable.
func TestProductionForwarderHasNoUpstreamVariable(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not in PATH")
	}
	hasSymbol := func(tags string) bool {
		t.Helper()
		bin := filepath.Join(t.TempDir(), "emu-keyproxy")
		cmd := exec.Command(goTool, "build", "-tags", tags, "-o", bin, "./cmd/emu-keyproxy")
		cmd.Dir = filepath.Join("..", "..")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build: %v\n%s", err, out)
		}
		out, err := exec.Command(goTool, "tool", "nm", bin).Output()
		if err != nil {
			t.Fatalf("go tool nm: %v", err)
		}
		return bytes.Contains(out, []byte("internal/keyproxy.testUpstream"))
	}
	if !hasSymbol("integration") {
		t.Fatal("control: the integration build has no testUpstream symbol, so this check proves nothing")
	}
	if hasSymbol("") {
		t.Error("a production forwarder holds the test upstream variable")
	}
}
