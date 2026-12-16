//go:build vm

package vm

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
)

// swiftPackage writes a SwiftPM package with one library and one XCTest target into dir: add(2, 2) is 4 unless broken
// is set. It has no dependencies, which a verify run could not fetch (git hosts are not reachable from it).
func swiftPackage(t *testing.T, dir string, broken bool) {
	t.Helper()
	op := "+"
	if broken {
		op = "-"
	}
	files := map[string]string{
		"Package.swift": `// swift-tools-version:5.9
import PackageDescription

let package = Package(
    name: "Calc",
    targets: [
        .target(name: "Calc"),
        .testTarget(name: "CalcTests", dependencies: ["Calc"]),
    ]
)
`,
		"Sources/Calc/Calc.swift": "public func add(_ a: Int, _ b: Int) -> Int { a " + op + " b }\n",
		"Tests/CalcTests/CalcTests.swift": `import XCTest
@testable import Calc

final class CalcTests: XCTestCase {
    func testAdd() { XCTAssertEqual(Calc.add(2, 2), 4) }
}
`,
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// emu verify of a SwiftPM package on the macOS VM route runs swift test in a throwaway clone of the golden: it passes
// on a working commit and fails on a broken one, as the container route reports them, and leaves no clone behind.
//
//	go test -tags vm -count=1 -timeout 90m -v ./internal/driver/vm/ -run TestVMVerifySwiftPackage
func TestVMVerifySwiftPackage(t *testing.T) {
	x := newVMIT(t)
	root, slug := x.appleRepo("calc")
	swiftPackage(t, root.String(), false)
	x.git(root.String(), "add", ".")
	x.git(root.String(), "commit", "-q", "-m", "calc")
	state := t.TempDir()
	v := importer.Verification{Command: "swift test", Verifier: x.d,
		Store: importer.VerifyStore(state, slug), BaseStore: importer.VerifyBaseStore(state, slug)}
	var out strings.Builder
	if err := importer.VerifyManualTo(&out, false, root.String(), slug, nil, nil, "", v); err != nil {
		t.Fatalf("a passing package: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "passed") {
		t.Errorf("result:\n%s", out.String())
	}

	swiftPackage(t, root.String(), true)
	x.git(root.String(), "commit", "-q", "-am", "break add")
	out.Reset()
	err := importer.VerifyManualTo(&out, false, root.String(), slug, nil, nil, "", v)
	var exit sys.ExitError
	if !errors.As(err, &exit) || exit.Code != 1 || !strings.Contains(out.String(), "VERIFY (manual run) FAILED") {
		t.Errorf("a failing package: %v\n%s", err, out.String())
	}

	vmDir, err := x.d.vmDir()
	if err != nil {
		t.Fatal(err)
	}
	if exists(images{dir: vmDir}.scratchOf(verifyPurpose, os.Getpid())) {
		t.Error("the verify clone was left behind")
	}
}
