package policy

import (
	"slices"
	"strings"
	"testing"
)

const goodSum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestPolicyVMRuntimesAndTools(t *testing.T) {
	p, err := ParsePolicy("p.toml", `vm_runtimes = ["27.2", "27.1", "18.6", "watchOS 27.2"]

[[vm_tools]]
name = "node"
version = "22.11.0"
url = "https://nodejs.org/dist/v22.11.0/node-v22.11.0-darwin-arm64.tar.gz"
sha256 = "`+goodSum+`"
bin = ["node-v22.11.0-darwin-arm64/bin/node", "node-v22.11.0-darwin-arm64/bin/npm"]

[[vm_tools]]
name = "jq"
version = "1.7.1"
url = "https://github.com/jqlang/jq/releases/download/jq-1.7.1/jq-macos-arm64"
sha256 = "`+goodSum+`"
bin = ["jq"]

[[vm_tools]]
kind = "npm"
name = "@colbymchenry/codegraph"
version = "0.7.1"
bin = ["codegraph"]
check = []

[[vm_tools]]
kind = "pip"
name = "semgrep"
version = "1.100.0"
bin = ["semgrep"]
`)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.VMRuntimes, []string{"27.2", "27.1", "18.6", "watchOS 27.2"}) {
		t.Errorf("vm_runtimes %q", p.VMRuntimes)
	}
	if len(p.VMTools) != 4 || p.VMTools[0].Kind != VMToolArchive || !slices.Equal(p.VMTools[0].Check, []string{"--version"}) ||
		p.VMTools[2].Kind != VMToolNPM || len(p.VMTools[2].Check) != 0 {
		t.Fatalf("vm_tools %+v", p.VMTools)
	}
	got := FormatEffective(p.VMSettings())
	for _, want := range []string{"vm_runtimes 27.2 27.1 18.6", "archive:node@22.11.0", "npm:@colbymchenry/codegraph@0.7.1", "pip:semgrep@1.100.0", "# policy"} {
		if !strings.Contains(got, want) {
			t.Errorf("policy show:\n%s\nlacks %q", got, want)
		}
	}
	empty, err := ParsePolicy("p.toml", "")
	if err != nil {
		t.Fatal(err)
	}
	got = FormatEffective(empty.VMSettings())
	if !strings.Contains(got, "the host's newest ready iOS runtime") || !strings.Contains(got, "vm_tools   (none)") {
		t.Errorf("defaults:\n%s", got)
	}
}

// An unpinned entry is refused: a range or no version, an archive without its digest or over plain http.
func TestPolicyVMToolsRefuseUnpinned(t *testing.T) {
	tool := func(fields string) string { return "[[vm_tools]]\n" + fields }
	archive := func(version, url, sum string) string {
		return tool(`name = "just"` + "\nversion = \"" + version + "\"\nurl = \"" + url + "\"\nsha256 = \"" + sum + "\"\nbin = [\"just\"]\n")
	}
	gh := "https://github.com/casey/just/releases/download/1.40.0/just-1.40.0-aarch64-apple-darwin.tar.gz"
	for _, tc := range []struct{ name, text, want string }{
		{"range", archive("1.x", gh, goodSum), `version "1.x" is not an exact version`},
		{"latest", archive("latest", gh, goodSum), "not an exact version"},
		{"no version", archive("", gh, goodSum), "not an exact version"},
		{"no digest", archive("1.40.0", gh, ""), "is not 64 lower-case hex digits"},
		{"short digest", archive("1.40.0", gh, "abc"), "is not 64 lower-case hex digits"},
		{"http", archive("1.40.0", "http://github.com/x.tgz", goodSum), "not an https URL"},
		{"go without a version tag", tool("kind = \"go\"\nname = \"example.com/x\"\nversion = \"1.2.0\"\nbin = [\"x\"]\n"), "not an exact version"},
		{"go latest", tool("kind = \"go\"\nname = \"example.com/x\"\nversion = \"latest\"\nbin = [\"x\"]\n"), "not an exact version"},
		{"go not a package path", tool("kind = \"go\"\nname = \"gopls\"\nversion = \"v1.2.0\"\nbin = [\"gopls\"]\n"), "is not a go package name"},
		{"go two commands", tool("kind = \"go\"\nname = \"example.com/x\"\nversion = \"v1.2.0\"\nbin = [\"x\", \"y\"]\n"), "exactly the one command"},
		{"npm range", tool("kind = \"npm\"\nname = \"x\"\nversion = \"^1.2.0\"\nbin = [\"x\"]\n"), "not an exact version"},
		{"npm major only", tool("kind = \"npm\"\nname = \"x\"\nversion = \"1\"\nbin = [\"x\"]\n"), "not an exact version"},
		{"npm with digest", tool("kind = \"npm\"\nname = \"x\"\nversion = \"1.2.0\"\nsha256 = \"" + goodSum + "\"\nbin = [\"x\"]\n"), "pinned by its exact version"},
		{"archive name with ..", strings.Replace(archive("1.40.0", gh, goodSum), `"just"`, `"ju..st"`, 1), `ju..st: name and version take no ".."`},
		{"archive version with ..", archive("1.40.0-a..b", gh, goodSum), `just: name and version take no ".."`},
		{"npm name with ..", tool("kind = \"npm\"\nname = \"@a/x..y\"\nversion = \"1.2.0\"\nbin = [\"x\"]\n"), `@a/x..y: name and version take no ".."`},
		{"go version with ..", tool("kind = \"go\"\nname = \"example.com/x\"\nversion = \"v1.2.0-a..b\"\nbin = [\"x\"]\n"), `name and version take no ".."`},
		{"no bin", tool("kind = \"pip\"\nname = \"x\"\nversion = \"1.2.0\"\n"), "bin is empty"},
		{"unknown kind", tool("kind = \"brew\"\nname = \"x\"\nversion = \"1.2.0\"\nbin = [\"x\"]\n"), `kind "brew"`},
		{"twice", archive("1.40.0", gh, goodSum) + archive("1.41.0", gh, goodSum), "just is listed twice"},
		{"bare file with two commands", tool(`name = "jq"` + "\nversion = \"1.7.1\"\nurl = \"https://github.com/x/jq-macos-arm64\"\nsha256 = \"" + goodSum + "\"\nbin = [\"jq\", \"jq2\"]\n"), "exactly its command"},
		{"one command twice", archive("1.40.0", gh, goodSum) + tool(`name = "other"`+"\nversion = \"1.0.0\"\nurl = \""+gh+"\"\nsha256 = \""+goodSum+"\"\nbin = [\"x/just\"]\n"), "command just is also just's"},
		{"runtimes empty", `vm_runtimes = []`, "vm_runtimes: empty"},
		{"runtime not a version", `vm_runtimes = ["latest"]`, `"latest" is not a runtime`},
		{"runtime unknown platform", `vm_runtimes = ["macOS 27.2"]`, `"macOS 27.2" is not a runtime`},
		{"runtime platform lower case", `vm_runtimes = ["watchos 27.2"]`, `"watchos 27.2" is not a runtime`},
		{"runtime iOS spelled twice", `vm_runtimes = ["27.1", "iOS 27.1"]`, "listed twice"},
		{"runtime twice", `vm_runtimes = ["27.1", "27.1"]`, "listed twice"},
		{"tools in a repo table", "[repo.\"/r\"]\n[[repo.\"/r\".vm_tools]]\nname = \"x\"", "unknown key(s)"},
		{"runtimes in a repo table", "[repo.\"/r\"]\nvm_runtimes = [\"27.1\"]", `unknown key(s) repo."/r".vm_runtimes`},
	} {
		_, err := ParsePolicy("p.toml", tc.text)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
	_, err := ParsePolicy("p.toml", tool(`name = "just"`+"\nversion = \"1.0.0\"\nurl = \""+gh+"\"\nsha256 = \""+goodSum+"\"\nbin = [\"../just\"]\n"))
	if err == nil || !strings.Contains(err.Error(), "not a relative path inside the archive") {
		t.Errorf("a bin outside the archive: %v", err)
	}
}

// install_scripts is a per-package opt-in for npm and pip entries (#201): off unless named, shown by policy show, and
// refused on an archive, which has no install script.
func TestPolicyVMToolsInstallScripts(t *testing.T) {
	p, err := ParsePolicy("p.toml", `[[vm_tools]]
kind = "npm"
name = "esbuild-tool"
version = "1.0.0"
bin = ["et"]
install_scripts = true

[[vm_tools]]
kind = "pip"
name = "semgrep"
version = "1.100.0"
bin = ["semgrep"]
`)
	if err != nil {
		t.Fatal(err)
	}
	if !p.VMTools[0].Scripts || p.VMTools[1].Scripts {
		t.Errorf("Scripts %v %v; want only the entry that names install_scripts", p.VMTools[0].Scripts, p.VMTools[1].Scripts)
	}
	got := FormatEffective(p.VMSettings())
	if !strings.Contains(got, "npm:esbuild-tool@1.0.0(install_scripts) pip:semgrep@1.100.0") {
		t.Errorf("policy show:\n%s", got)
	}
	_, err = ParsePolicy("p.toml", `[[vm_tools]]
name = "jq"
version = "1.7.1"
url = "https://github.com/jqlang/jq/releases/download/jq-1.7.1/jq-macos-arm64"
sha256 = "`+goodSum+`"
bin = ["jq"]
install_scripts = true
`)
	if err == nil || !strings.Contains(err.Error(), "install_scripts is for npm and pip packages") {
		t.Errorf("install_scripts on an archive: %v", err)
	}
}

func TestArchiveFormat(t *testing.T) {
	for url, want := range map[string]string{
		"https://x/a.zip": "zip", "https://x/a.tar.gz": "tar", "https://x/a.TGZ": "tar", "https://x/a.tar.xz": "tar",
		"https://x/jq-macos-arm64": "", "https://x/a.zip?raw=1": "zip",
	} {
		if got := ArchiveFormat(url); got != want {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
}

func TestSplitVMRuntime(t *testing.T) {
	for in, want := range map[string][2]string{"27.2": {"iOS", "27.2"}, "iOS 27.2": {"iOS", "27.2"}, "watchOS 27.2.1": {"watchOS", "27.2.1"}} {
		if p, v := SplitVMRuntime(in); p != want[0] || v != want[1] {
			t.Errorf("SplitVMRuntime(%q) = %q, %q; want %q", in, p, v, want)
		}
	}
}
