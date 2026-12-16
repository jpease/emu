//go:build !integration

package mcpgw

import (
	"bytes"
	"go/build"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// The integration tests point the gateway at a local fake MCP server with a test CA (transport_integration.go) and
// emu at that gateway's image (internal/driver/docker/mcpimage_integration.go, and in the proxy VM
// internal/driver/vm/mcpimage_integration.go). A production build must not contain either override.

// overrideNames are the identifiers and the variable the overrides are made of.
var overrideNames = []string{"testCA", "testDial", "EMU_TEST_MCPGW_IMAGE", "testGatewayImageEnv"}

func TestProductionBuildExcludesTestOverrides(t *testing.T) {
	ctx := build.Default
	ctx.BuildTags = nil
	for _, dir := range []string{".", "../../cmd/emu-mcpgw", "../driver/docker", "../driver/vm", "../../cmd/emu"} {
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
	for dir, file := range map[string]string{".": "transport_integration.go", "../driver/docker": "mcpimage_integration.go",
		"../driver/vm": "mcpimage_integration.go"} {
		pkg, err := ctx.ImportDir(dir, 0)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(pkg.GoFiles, file) || !slices.Contains(pkg.IgnoredGoFiles, file) {
			t.Errorf("%s/%s must be excluded from a build without the integration tag", dir, file)
		}
	}
}

// A production gateway has no testCA variable for a linker flag to set, so the flag cannot make it trust another CA
// or skip the egress proxy. The control build with the integration tag shows the symbol check can see the variable.
// Both builds are for Linux, as the gateway's image builds it, so an import that does not build there fails here
// rather than at emu build.
func TestProductionGatewayHasNoTestCAVariable(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not in PATH")
	}
	hasSymbol := func(tags string) bool {
		t.Helper()
		bin := filepath.Join(t.TempDir(), "emu-mcpgw")
		cmd := exec.Command(goTool, "build", "-tags", tags, "-o", bin, "./cmd/emu-mcpgw")
		cmd.Dir = filepath.Join("..", "..")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=arm64")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build: %v\n%s", err, out)
		}
		out, err := exec.Command(goTool, "tool", "nm", bin).Output()
		if err != nil {
			t.Fatalf("go tool nm: %v", err)
		}
		return bytes.Contains(out, []byte("internal/mcpgw.testCA"))
	}
	if !hasSymbol("integration") {
		t.Fatal("control: the integration build has no testCA symbol, so this check proves nothing")
	}
	if hasSymbol("") {
		t.Error("a production gateway holds the test CA variable")
	}
}
