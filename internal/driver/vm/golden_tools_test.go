package vm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

func rt(version, build string) runtimeImage {
	return runtimeImage{ID: "com.apple.CoreSimulator.SimRuntime.iOS-" + strings.ReplaceAll(version, ".", "-") + "-" + build,
		Version: version, Build: build, Platform: "iOS"}
}

func watchRT(version, build string) runtimeImage {
	return runtimeImage{ID: "com.apple.CoreSimulator.SimRuntime.watchOS-" + strings.ReplaceAll(version, ".", "-"),
		Version: version, Build: build, Platform: "watchOS"}
}

// The runtimes a repo's gates need (#98): the policy's versions, each its newest build, oldest first; none named is
// the newest; a version the host lacks names what it has.
func TestSelectRuntimes(t *testing.T) {
	host := []runtimeImage{rt("18.6", "22G86"), rt("27.0", "24A1"), rt("27.1", "24B5"), rt("27.2", "24C10"), rt("27.2", "24C20")}
	builds := func(rs []runtimeImage) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Build)
		}
		return out
	}
	for _, tc := range []struct {
		want []string
		got  []string
	}{
		{nil, []string{"24C20"}},
		{[]string{"27.2", "27.1", "18.6"}, []string{"22G86", "24B5", "24C20"}},
		{[]string{"27"}, []string{"24C20"}},
		{[]string{"27.2", "27.2.0"}, []string{"24C20"}},
	} {
		got, err := selectRuntimes(host, tc.want)
		if err != nil || !slices.Equal(builds(got), tc.got) {
			t.Errorf("%q: %q, %v; want %q", tc.want, builds(got), err, tc.got)
		}
	}
	_, err := selectRuntimes(host, []string{"27.1", "26.0"})
	if err == nil || !strings.Contains(err.Error(), "no ready iOS simulator runtime 26.0") || !strings.Contains(err.Error(), "18.6 (22G86)") {
		t.Errorf("missing runtime: %v; want it named with what the host has", err)
	}
	if _, err := selectRuntimes(nil, nil); err == nil {
		t.Error("a host without runtimes accepted")
	}
}

// On the owner's Mac, 27.2 has a general runtime (24B8117) and a later build that is an iPhone Duo-only runtime
// (iOS-27-2-iPhone19-4, 24B91016s): "27.2" and the default take the general one, so the agent's iPhone and the repo's
// own iPhone devices can be created on it. A version with only a device-specific runtime still gets it.
func TestSelectRuntimesPrefersTheGeneralRuntime(t *testing.T) {
	id := "com.apple.CoreSimulator.SimRuntime.iOS-"
	host := []runtimeImage{{ID: id + "18-6", Version: "18.6", Build: "22G86"}, {ID: id + "27-1", Version: "27.1", Build: "24A94425"},
		{ID: id + "27-2", Version: "27.2", Build: "24B8117"}, {ID: id + "27-2-iPhone19-4", Version: "27.2", Build: "24B91016s"},
		{ID: id + "27-3-iPhone20-1", Version: "27.3", Build: "24C1"}}
	for i := range host {
		host[i].Platform = "iOS"
	}
	for _, tc := range []struct {
		want []string
		got  []string
	}{
		{[]string{"27.2", "27.1", "18.6"}, []string{id + "18-6", id + "27-1", id + "27-2"}},
		{[]string{"27.3"}, []string{id + "27-3-iPhone20-1"}},
		{nil, []string{id + "27-3-iPhone20-1"}},
	} {
		got, err := selectRuntimes(host, tc.want)
		var ids []string
		for _, r := range got {
			ids = append(ids, r.ID)
		}
		if err != nil || !slices.Equal(ids, tc.got) {
			t.Errorf("%q: %q, %v; want %q", tc.want, ids, err, tc.got)
		}
	}
	if got, err := selectRuntimes(host[:4], nil); err != nil || len(got) != 1 || got[0].Build != "24B8117" {
		t.Errorf("default: %v, %v; want the general 27.2 (24B8117)", got, err)
	}
}

// A vm_runtimes entry may name a platform (#176): "watchOS 27.2" selects the host's watchOS runtime, a bare version
// stays iOS, and an iOS runtime is carried whatever else is named (the agent's iPhone is made on it).
func TestSelectRuntimesByPlatform(t *testing.T) {
	host := []runtimeImage{rt("26.4", "23E5"), rt("27.2", "24C20"), watchRT("10.5", "21T575"), watchRT("27.0", "24R362"), watchRT("27.2", "24S118")}
	builds := func(rs []runtimeImage) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Platform+" "+r.Build)
		}
		return out
	}
	for _, tc := range []struct {
		want []string
		got  []string
	}{
		{[]string{"watchOS 27.2"}, []string{"iOS 24C20", "watchOS 24S118"}},
		{[]string{"watchOS 27.2", "26.4"}, []string{"iOS 23E5", "watchOS 24S118"}},
		{[]string{"watchOS 27.2", "watchOS 10.5", "iOS 27.2"}, []string{"iOS 24C20", "watchOS 21T575", "watchOS 24S118"}},
		{[]string{"27.2", "iOS 27.2"}, []string{"iOS 24C20"}},
		{nil, []string{"iOS 24C20"}},
	} {
		got, err := selectRuntimes(host, tc.want)
		if err != nil || !slices.Equal(builds(got), tc.got) {
			t.Errorf("%q: %q, %v; want %q", tc.want, builds(got), err, tc.got)
		}
	}
	_, err := selectRuntimes(host, []string{"watchOS 26.0"})
	if err == nil || !strings.Contains(err.Error(), "no ready watchOS simulator runtime 26.0") || !strings.Contains(err.Error(), "27.2 (24S118)") ||
		strings.Contains(err.Error(), "23E5") {
		t.Errorf("missing watchOS version: %v; want the host's watchOS runtimes only", err)
	}
	_, err = selectRuntimes(host[:2], []string{"watchOS 27.2"})
	if err == nil || !strings.Contains(err.Error(), "xcodebuild -downloadPlatform watchOS") {
		t.Errorf("no watchOS runtime: %v; want the install command", err)
	}
	if _, err := selectRuntimes(host[2:], []string{"watchOS 27.2"}); err == nil || !strings.Contains(err.Error(), "no ready iOS") {
		t.Errorf("watchOS alone: %v; want the missing iOS runtime refused", err)
	}
	if got := (inputs{runtimes: mustSelect(t, host, []string{"watchOS 27.0"})}); got.agentRuntime().Build != "24C20" {
		t.Errorf("agentRuntime %q; want the newest iOS one", got.agentRuntime().Build)
	} else if w, ok := got.newest("watchOS"); !ok || w.Build != "24R362" {
		t.Errorf("newest watchOS %v, %v", w, ok)
	}
}

func mustSelect(t *testing.T, host []runtimeImage, want []string) []runtimeImage {
	t.Helper()
	got, err := selectRuntimes(host, want)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestToolSet(t *testing.T) {
	node := policy.VMTool{Name: "node", Version: "22.11.0", Kind: policy.VMToolArchive,
		Bin: []string{"node-v22.11.0-darwin-arm64/bin/node", "node-v22.11.0-darwin-arm64/bin/npm"}}
	just := policy.VMTool{Name: "just", Version: "1.40.0", Kind: policy.VMToolArchive, Bin: []string{"just"}}
	graph := policy.VMTool{Name: "@colbymchenry/codegraph", Version: "0.7.1", Kind: policy.VMToolNPM, Bin: []string{"codegraph"}}
	semgrep := policy.VMTool{Name: "semgrep", Version: "1.100.0", Kind: policy.VMToolPip, Bin: []string{"semgrep"}}
	names := func(ts []policy.VMTool) []string {
		var out []string
		for _, t := range ts {
			out = append(out, t.Name)
		}
		return out
	}
	got, err := toolSet([]policy.VMTool{graph, just, semgrep, node})
	want := []string{"bash", "git-lfs", "just", "node", "@colbymchenry/codegraph", "semgrep", "@anthropic-ai/claude-code", "@openai/codex",
		"@google/gemini-cli", "@oven/bun-darwin-aarch64", "@oh-my-pi/pi-coding-agent"}
	if err != nil || !slices.Equal(names(got), want) {
		t.Errorf("install order %q, %v; want GNU bash, git-lfs, archives, then packages, then the agent CLIs", names(got), err)
	}
	// Without a Node of the owner's, emu's pinned one is built in, so every golden has the agent CLIs (#463).
	clis := []string{"@anthropic-ai/claude-code", "@openai/codex", "@google/gemini-cli", "@oven/bun-darwin-aarch64", "@oh-my-pi/pi-coding-agent"}
	got, err = toolSet(nil)
	if err != nil || !slices.Equal(names(got), slices.Concat([]string{"bash", "git-lfs", "node"}, clis)) {
		t.Errorf("no vm_tools: %q, %v; want the built-in tools and the agent CLIs", names(got), err)
	}
	got, err = toolSet([]policy.VMTool{just, graph})
	if err != nil || !slices.Equal(names(got), slices.Concat([]string{"bash", "git-lfs", "node", "just", "@colbymchenry/codegraph"}, clis)) {
		t.Errorf("an npm package and no Node of the owner's: %q, %v", names(got), err)
	}
	bare := policy.VMTool{Name: "nodejs", Version: "22.11.0", Kind: policy.VMToolArchive, Bin: []string{"bin/node"}}
	if _, err := toolSet([]policy.VMTool{bare}); err == nil || !strings.Contains(err.Error(), "npm") {
		t.Errorf("a Node in vm_tools without npm: %v; want a refusal naming npm", err)
	}
	fake := policy.VMTool{Name: "x", Version: "1.0.0", Kind: policy.VMToolArchive, Bin: []string{"bin/claude"}}
	if _, err := toolSet([]policy.VMTool{fake}); err == nil || !strings.Contains(err.Error(), "claims claude") {
		t.Errorf("a tool shadowing an agent CLI: %v", err)
	}
	codex := policy.VMTool{Name: "@openai/codex", Version: "0.1.0", Kind: policy.VMToolNPM, Bin: []string{"cx"}}
	if _, err := toolSet([]policy.VMTool{codex}); err == nil || !strings.Contains(err.Error(), "installs from image/clis' lockfile") {
		t.Errorf("vm_tools naming an agent CLI: %v", err)
	}
	// A vm_tools entry that provides bash is the owner's pin: it replaces emu's GNU bash, and installs with the other
	// archives, after the built-in git-lfs.
	own := policy.VMTool{Name: "bash", Version: "5.2.15", Kind: policy.VMToolArchive, Bin: []string{"bash"}}
	if got, err := toolSet([]policy.VMTool{own, just}); err != nil ||
		!slices.Equal(names(got), slices.Concat([]string{"git-lfs", "node", "bash", "just"}, clis)) || got[2].Kind != policy.VMToolArchive {
		t.Errorf("vm_tools bash: %+v, %v; want it in place of GNU bash", got, err)
	}
	// So does one that provides git-lfs: emu's pinned release is left out.
	ownLFS := policy.VMTool{Name: "lfs", Version: "3.0.0", Kind: policy.VMToolArchive, Bin: []string{"bin/git-lfs"}}
	if got, err := toolSet([]policy.VMTool{ownLFS}); err != nil || !slices.Equal(names(got), slices.Concat([]string{"bash", "node", "lfs"}, clis)) {
		t.Errorf("vm_tools git-lfs: %q, %v; want it in place of emu's git-lfs", names(got), err)
	}
}

// The agent CLIs in the golden are the versions image/clis locks for the container image: its package.json names each
// as a dependency, Bun's platform package as an optional one (the image takes the Linux ones beside it), and its
// package-lock.json locks the same versions; every locked package carries an integrity value.
func TestAgentCLIPinsMatchTheImage(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "image", "clis")
	var manifest struct {
		Dependencies         map[string]string `json:"dependencies"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
	}
	var lock struct {
		Packages map[string]struct {
			Version   string `json:"version"`
			Integrity string `json:"integrity"`
			Link      bool   `json:"link"`
		} `json:"packages"`
	}
	for file, into := range map[string]any{"package.json": &manifest, "package-lock.json": &lock} {
		b, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, into); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	for name := range manifest.Dependencies {
		if !slices.ContainsFunc(agentCLIs, func(c policy.VMTool) bool { return c.Name == name }) {
			t.Errorf("image/clis/package.json names %s, which the golden does not install", name)
		}
	}
	for _, c := range agentCLIs {
		got, ok := manifest.Dependencies[c.Name]
		if !ok {
			got = manifest.OptionalDependencies[c.Name]
		}
		if got != c.Version {
			t.Errorf("image/clis/package.json pins %s@%q; the golden installs %s", c.Name, got, c.Version)
		}
		if got := lock.Packages["node_modules/"+c.Name].Version; got != c.Version {
			t.Errorf("image/clis/package-lock.json locks %s@%q; the golden installs %s", c.Name, got, c.Version)
		}
	}
	for name, v := range manifest.OptionalDependencies {
		if !strings.HasPrefix(name, "@oven/bun-") || v != manifest.OptionalDependencies["@oven/bun-darwin-aarch64"] {
			t.Errorf("image/clis/package.json: optional %s@%s is not a Bun platform package at the golden's Bun version", name, v)
		}
	}
	// The golden's built-in Node is of the release series the image's is; `just pins` compares the exact versions.
	df, err := os.ReadFile(filepath.Join(dir, "..", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	major, _, _ := strings.Cut(goldenNode.Version, ".")
	if !strings.Contains(string(df), "\nARG NODE_IMAGE=node:"+major+"-") {
		t.Errorf("image/Dockerfile's Node image is not Node %s, the golden's built-in one", major)
	}
	for name, p := range lock.Packages {
		if name != "" && !p.Link && p.Integrity == "" {
			t.Errorf("image/clis/package-lock.json: %s has no integrity value", name)
		}
	}
}

func TestManifest(t *testing.T) {
	in := inputs{xcodeBuild: "17A1", macOS: guestOS{"27.2.1", "26B131"}, runtimes: []runtimeImage{rt("27.1", "24B5"), watchRT("27.2", "24S118")},
		tools: []policy.VMTool{
			bashTool(),
			{Name: "just", Version: "1.40.0", Kind: policy.VMToolArchive, SHA256: "ab", Bin: []string{"just-1.40.0/just"}, Check: []string{"--version"}},
			{Name: "@x/mcp", Version: "1.0.0", Kind: policy.VMToolNPM, Bin: []string{"mcp"}},
		}}
	want := "macos\t27.2.1\t26B131\n" +
		"xcode\t17A1\n" +
		"runtime\tiOS\t27.1\t24B5\tcom.apple.CoreSimulator.SimRuntime.iOS-27-1-24B5\n" +
		"runtime\twatchOS\t27.2\t24S118\tcom.apple.CoreSimulator.SimRuntime.watchOS-27-2\n" +
		"tool\tsource\tbash\t" + bashTool().Version + "\tbash\t--version\t" + gnuBash.tarball.sha256 + "\n" +
		"tool\tarchive\tjust\t1.40.0\tjust\t--version\tab\n" +
		"tool\tnpm\t@x/mcp\t1.0.0\tmcp\t-\t-\n"
	if got := in.manifest(); got != want {
		t.Errorf("manifest:\n%s\nwant:\n%s", got, want)
	}
}

// The package verbs get the registry settings as --env words ahead of their arguments; the archive and source verbs,
// which fetch nothing in the guest, get none.
func TestToolInstallVerbs(t *testing.T) {
	sum := strings.Repeat("c", 64)
	reg := []string{"npm_config_registry=http://127.0.0.1:3131/npm/", "PIP_INDEX_URL=http://127.0.0.1:3131/pypi/simple/"}
	env := []string{"--env", reg[0], "--env", reg[1]}
	for _, tc := range []struct {
		t    policy.VMTool
		want string
	}{
		{policy.VMTool{Name: "swiftlint", Version: "0.57.1", Kind: policy.VMToolArchive, URL: "https://github.com/x/portable_swiftlint.zip",
			SHA256: sum, Bin: []string{"swiftlint"}}, asRoot("tool-archive", "swiftlint", "0.57.1", sum, "zip", "swiftlint")},
		{policy.VMTool{Name: "jq", Version: "1.7.1", Kind: policy.VMToolArchive, URL: "https://github.com/jqlang/jq/releases/download/jq-1.7.1/jq-macos-arm64",
			SHA256: sum, Bin: []string{"jq"}}, asRoot("tool-archive", "jq", "1.7.1", sum, "file", "jq")},
		{policy.VMTool{Name: "semgrep", Version: "1.100.0", Kind: policy.VMToolPip, Bin: []string{"semgrep", "pysemgrep"}},
			asRoot("tool-pip", slices.Concat(env, []string{"semgrep", "1.100.0", "semgrep", "pysemgrep"})...)},
		{policy.VMTool{Name: "esbuild-tool", Version: "1.0.0", Kind: policy.VMToolNPM, Bin: []string{"et"}, Scripts: true},
			asRoot("tool-npm", slices.Concat(env, []string{"esbuild-tool", "1.0.0", "--scripts", "et"})...)},
		{policy.VMTool{Name: "semgrep", Version: "1.100.0", Kind: policy.VMToolPip, Bin: []string{"semgrep"}, Scripts: true},
			asRoot("tool-pip", slices.Concat(env, []string{"semgrep", "1.100.0", "--scripts", "semgrep"})...)},
		{bashTool(), asRoot("tool-bash", slices.Concat([]string{bashTool().Version, gnuBash.tarball.sha256}, patchSums())...)},
	} {
		if got := toolInstall(tc.t, reg); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.t.Name, got, tc.want)
		}
	}
}

// Provisioning's registry settings are a dev session's without the GitHub ones, at the guest's end of the forward to the registry proxy.
func TestProvisionRegistryIsTheSessions(t *testing.T) {
	got := provisionRegistry()
	for _, s := range []string{"npm_config_registry=http://127.0.0.1:3131/npm/", "npm_config_audit=false",
		"PIP_INDEX_URL=http://127.0.0.1:3131/pypi/simple/", "PIP_TRUSTED_HOST=127.0.0.1:3131"} {
		if !slices.Contains(got, s) {
			t.Errorf("provisionRegistry() %q lacks %s", got, s)
		}
	}
	if session := driver.RegistryEnv(&driver.RunOptions{Net: proxy.NetDev}, goproxyURL); !slices.Equal(got, session[:len(got)]) {
		t.Errorf("provisionRegistry() %q; a dev VM session gets %q", got, session)
	}
	if strings.Contains(strings.Join(got, " "), "/github/") {
		t.Errorf("provisionRegistry() %q names the GitHub route, which its tunnel does not reach", got)
	}
}

// Provisioning's tunnel ends on the relay's sockets for its slot's dev listener of a shell session and for the registry
// proxy's port without GitHub (D-711).
func TestProvisionForwardsHaveNoGitHub(t *testing.T) {
	pv := New(&config.Config{TmpDir: "/t/tmp", StateDir: "/t/state"}).proxyVM()
	want := provisionForwards{proxy: guestPort + ":" + pv.sock(proxy.VMListener(1, proxy.NetDev, proxy.ClassOf(tool.ToolShell, false)).Port),
		registry: guestGoProxy + ":" + pv.sock(goproxy.Port)}
	if got := pv.provisionForwards(1); got != want {
		t.Errorf("forwards %+v, want %+v", got, want)
	}
}

// Downloads are fetched once, checked on the host against their pin, and a mismatch never enters the guest.
func TestFetchFile(t *testing.T) {
	body := "release bytes"
	h := sha256.Sum256([]byte(body))
	sum := hex.EncodeToString(h[:])
	dir := filepath.Join(t.TempDir(), "tools")
	served := body
	f := &fakeRunner{reply: func(c call) (string, error) {
		out := c.args[slices.Index(c.args, "-o")+1]
		return "", os.WriteFile(out, []byte(served), 0o600)
	}}
	p := pin{"https://github.com/x/just.tgz", sum}
	file, err := fetchFile(context.Background(), f, dir, "vm_tools just@1.40.0", p)
	if err != nil || file != filepath.Join(dir, sum) {
		t.Fatalf("fetch: %q, %v", file, err)
	}
	if c := f.calls[0]; c.name != "/usr/bin/curl" || !slices.Contains(c.args, "=https") || c.args[len(c.args)-1] != p.url {
		t.Errorf("curl %q", c.args)
	}
	if _, err := fetchFile(context.Background(), f, dir, "vm_tools just@1.40.0", p); err != nil || len(f.calls) != 1 {
		t.Errorf("a cached file was fetched again: %d calls, %v", len(f.calls), err)
	}
	served = "tampered"
	p.sha256 = strings.Repeat("0", 64)
	if _, err := fetchFile(context.Background(), f, dir, "vm_tools just@1.40.0", p); err == nil ||
		!strings.Contains(err.Error(), "not "+p.sha256) || !strings.HasPrefix(err.Error(), "vm_tools just@1.40.0: ") {
		t.Errorf("a mismatching download: %v", err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Errorf("tools dir holds %d files; the mismatching download must be deleted", len(ents))
	}
}

// Two provisions fetch into one tools directory at once, so each download has a file of its own (#514).
func TestFetchFileConcurrent(t *testing.T) {
	body := "release bytes"
	h := sha256.Sum256([]byte(body))
	p := pin{"https://github.com/x/just.tgz", hex.EncodeToString(h[:])}
	dir := filepath.Join(t.TempDir(), "tools")
	var running sync.WaitGroup
	running.Add(2)
	f := &fakeRunner{reply: func(c call) (string, error) {
		out := c.args[slices.Index(c.args, "-o")+1]
		err := os.WriteFile(out, []byte(body), 0o600)
		running.Done()
		running.Wait() // both downloads are on disk before either is checked
		return "", err
	}}
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			file, err := fetchFile(context.Background(), f, dir, "vm_tools just@1.40.0", p)
			if err == nil {
				err = checkDigest(file, p.sha256)
			}
			errs <- err
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("tools dir holds %d files, want the download alone", len(ents))
	}
}

func patchSums() []string {
	var out []string
	for _, p := range gnuBash.patches {
		out = append(out, p.sha256)
	}
	return out
}

// The GNU bash pins are one GNU release and its official patches, in order and complete up to the patch level the
// version names, each with a well-formed digest; the version is what `bash --version` prints after the last patch.
func TestGNUBashPins(t *testing.T) {
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+$`).MatchString(gnuBash.base) {
		t.Fatalf("base %q is not MAJOR.MINOR", gnuBash.base)
	}
	if want := "https://ftp.gnu.org/gnu/bash/bash-" + gnuBash.base + ".tar.gz"; gnuBash.tarball.url != want {
		t.Errorf("tarball %s, want %s", gnuBash.tarball.url, want)
	}
	hexSum := regexp.MustCompile(`^[0-9a-f]{64}$`)
	seen := map[string]bool{}
	for i, p := range sourcePins(bashTool()) {
		if !hexSum.MatchString(p.sha256) || seen[p.sha256] {
			t.Errorf("%s: sha256 %q is malformed or repeated", p.url, p.sha256)
		}
		seen[p.sha256] = true
		if i == 0 {
			continue
		}
		want := fmt.Sprintf("https://ftp.gnu.org/gnu/bash/bash-%s-patches/bash%s-%03d", gnuBash.base,
			strings.ReplaceAll(gnuBash.base, ".", ""), i)
		if p.url != want {
			t.Errorf("patch %d is %s, want %s", i, p.url, want)
		}
	}
	bash := bashTool()
	if want := fmt.Sprintf("%s.%d", gnuBash.base, len(gnuBash.patches)); bash.Version != want {
		t.Errorf("version %s, want %s", bash.Version, want)
	}
	if bash.Kind != kindSource || bash.SHA256 != gnuBash.tarball.sha256 || !slices.Equal(bash.Bin, []string{"bin/bash"}) {
		t.Errorf("bash tool %+v", bash)
	}
	if sourcePins(policy.VMTool{Kind: policy.VMToolArchive}) != nil {
		t.Error("an archive has source pins")
	}
}

// provision.sh tool-bash checks each streamed file against its digest, applies the patches in order with -p0, and
// configures, builds and installs offline into emu-tools/bash-VERSION; a file that does not match stops it before
// anything is built.
func TestToolBashBuildsPatchedSource(t *testing.T) {
	needGuestTool(t, "patch")
	dir := t.TempDir()
	src, in, tools := filepath.Join(dir, "bash-1.0"), filepath.Join(dir, "in"), filepath.Join(dir, "tools")
	for _, d := range []string{src, in, tools} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(src, "version"):   "1.0\n",
		filepath.Join(src, "configure"): "#!/bin/sh\necho \"PREFIX=${1#--prefix=}\" >config.mk\n",
		filepath.Join(src, "Makefile"): "include config.mk\nall:\n\tcp version built\ninstall:\n\tmkdir -p $(PREFIX)/bin\n" +
			"\tprintf '#!/bin/sh\\necho fake bash %s\\n' \"$$(cat built)\" >$(PREFIX)/bin/bash\n\tchmod 755 $(PREFIX)/bin/bash\n",
	}
	for p, s := range files {
		if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sumOf := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	tgz := filepath.Join(dir, "bash-1.0.tar.gz")
	if out, err := exec.Command("/usr/bin/tar", "-czf", tgz, "-C", dir, "bash-1.0").CombinedOutput(); err != nil {
		t.Fatalf("tar: %v\n%s", err, out)
	}
	tb, err := os.ReadFile(tgz)
	if err != nil {
		t.Fatal(err)
	}
	patch := []byte("--- version\n+++ version\n@@ -1 +1 @@\n-1.0\n+1.0.1\n")
	tsum, psum, bad := sumOf(tb), sumOf(patch), strings.Repeat("e", 64)
	for name, b := range map[string][]byte{tsum: tb, psum: patch, bad: patch} {
		if err := os.WriteFile(filepath.Join(in, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stream := filepath.Join(dir, "stream.tar")
	if out, err := exec.Command("/usr/bin/tar", "-cf", stream, "-C", in, tsum, psum, bad).CombinedOutput(); err != nil {
		t.Fatalf("tar: %v\n%s", err, out)
	}
	script := "set -euo pipefail\nroot() { :; }\ntool_dirs() { :; }\npublish() { echo \"publish $*\"; }\nTOOLS=" + tools +
		"\nSCRATCH=\n" + guestFuncs(t, provisionScript, "fail", "safe", "scratch", "tool_bash") + "\ntool_bash \"$@\"\n"
	run := func(sums ...string) (string, error) {
		cmd := exec.Command("/bin/bash", append([]string{"-c", script, "provision.sh", "1.0.1"}, sums...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=" + dir}
		f, err := os.Open(stream)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		cmd.Stdin = f
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	dest := filepath.Join(tools, "bash-1.0.1")
	if out, err := run(tsum, bad); err == nil || !strings.Contains(out, "does not match its sha256 "+bad) {
		t.Errorf("a file not matching its digest: %v\n%s", err, out)
	}
	if _, err := os.Stat(dest); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused stream left %s: %v", dest, err)
	}
	out, err := run(tsum, psum)
	if err != nil || !strings.Contains(out, "publish "+dest+" bin/bash\n") {
		t.Fatalf("tool-bash: %v\n%s", err, out)
	}
	if got, err := exec.Command(filepath.Join(dest, "bin", "bash")).Output(); err != nil || string(got) != "fake bash 1.0.1\n" {
		t.Errorf("the installed bash printed %q, %v; want the patched version", got, err)
	}
}

// The policy load and provision.sh's safe give the same answer for an archive's bin path, so a path the guest would
// refuse is named before provisioning starts (#499).
func TestArchiveBinPathsMatchTheGuest(t *testing.T) {
	script := "set -euo pipefail\n" + guestFuncs(t, provisionScript, "fail", "safe") + "\nsafe \"$1\"\n"
	for bin, want := range map[string]bool{
		"bin/jq": true, "node-v1.2.3-darwin-arm64/bin/npm": true, "@x/y+z/tool_1": true, ".hidden/tool": true,
		"Some Tool.app/Contents/MacOS/sometool": false, "Tool(x)/tool": false, "a..b/tool": false, "-x/tool": false,
		"d\u00e9/tool": false, "it's/tool": false, "/abs/tool": false, "../tool": false,
	} {
		_, err := policy.ParsePolicy("p.toml", "[[vm_tools]]\nname = \"x\"\nversion = \"1.0.0\"\nurl = \"https://x/a.tar.gz\"\n"+
			"sha256 = \""+strings.Repeat("a", 64)+"\"\nbin = ["+strconv.Quote(bin)+"]\n")
		for _, locale := range []string{"C", "en_US.UTF-8"} { // where a range such as A-Z can hold accented letters
			cmd := exec.Command("/bin/bash", "-c", script, "provision.sh", bin)
			cmd.Env = append(os.Environ(), "LC_ALL="+locale)
			out, gerr := cmd.CombinedOutput()
			if (err == nil) != want || (gerr == nil) != want {
				t.Errorf("%q in locale %s: the policy says %v, safe says %v %s; want accepted = %v", bin, locale, err, gerr, out, want)
			}
		}
	}
}

// needGuestTool skips a test that runs a guest script needing name, a macOS tool absent elsewhere (ditto, plutil) or
// from a bare Linux toolchain image (patch): emu's unit tests also run on Linux in its own sessions (#244).
func needGuestTool(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skipf("no %s", name)
	}
}

// guestInstall runs one of provision.sh's package verbs on the host, in dir, with what needs root stubbed: sudo logs
// its arguments and runs the command as the caller, pkill and publish log theirs, and the account and directory
// checks are no-ops. Its fakes (npm, python3) sit in dir/bin, which is BIN. It returns the verb's stdout and the log.
func guestInstall(t *testing.T, dir, verb string, args ...string) (stdout, log string, err error) {
	t.Helper()
	logFile := filepath.Join(dir, "log")
	script := "set -euo pipefail\nLOG=" + logFile + "\nBIN=" + filepath.Join(dir, "bin") + "\nTOOLS=" + filepath.Join(dir, "tools") +
		"\nPYTHON=" + filepath.Join(dir, "bin", "python3") + "\nBUILD=_emu-build\nPROXY_URL=http://127.0.0.1:3128\nSCRATCH=\nWORK=\n" +
		"root() { :; }\ntool_dirs() { :; }\nbuild_user() { :; }\nnpm_ready() { :; }\n" +
		"build_scratch() { scratch \"$1\"; WORK=\"$SCRATCH/build\"; mkdir \"$WORK\"; }\n" +
		"install() { local a=(); while [ $# -gt 0 ]; do case $1 in -o|-g) shift 2 ;; *) a+=(\"$1\"); shift ;; esac; done; command install \"${a[@]}\"; }\n" +
		"sudo() { echo \"sudo $*\" >>\"$LOG\"; shift 3; \"$@\"; }\n" +
		"pkill() { echo \"pkill $*\" >>\"$LOG\"; return 1; }\n" +
		"publish() { echo \"publish $*\" >>\"$LOG\"; }\n" +
		guestFuncs(t, provisionScript, "fail", "safe", "scratch", "registry_add", "registry_of", "as_build", "stage_into", "npm_tree",
			"resolved", "package_bins", "agent_bins", "tool_npm", "tool_pip", "tool_go", "agent_clis") + "\n" + verb + " \"$@\"\n"
	cmd := exec.Command("/bin/bash", append([]string{"-c", script, "provision.sh"}, args...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=" + dir}
	if in := filepath.Join(dir, "stdin.tar"); fileExists(in) {
		f, err := os.Open(in)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		cmd.Stdin = f
	}
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	b, _ := os.ReadFile(logFile)
	_ = os.Remove(logFile)
	if err != nil {
		err = fmt.Errorf("%w\n%s", err, errOut.String())
	}
	return out.String(), string(b), err
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// registryArgs are the package verbs' --env words as provisioning gives them, then args.
func registryArgs(args ...string) []string { return slices.Concat(envArgs(provisionRegistry()), args) }

// asBuild checks that every line of log starting with prefix ran under `sudo -u _emu-build` with a cleared environment,
// and returns those lines.
func asBuild(t *testing.T, log, prefix string) []string {
	t.Helper()
	lines := strings.Split(log, "\n")
	var out []string
	for i, l := range lines {
		if !strings.HasPrefix(l, prefix) {
			continue
		}
		if i == 0 || !strings.HasPrefix(lines[i-1], "sudo -n -u _emu-build /usr/bin/env -i ") || !strings.Contains(lines[i-1], " HOME=") {
			t.Errorf("%q did not run as _emu-build; log:\n%s", l, log)
		}
		out = append(out, l)
	}
	return out
}

// fakeNPM is an npm that logs its arguments and then the registry its environment names, installs a package with one
// command into --prefix (or the current directory for ci), and lists a two-package tree; with dir/evil present the
// install also links out of the prefix, and with dir/offline present it fails as an unreachable registry would.
func fakeNPM(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "bin", "npm"), `#!/bin/sh
echo "npm $*" >>`+filepath.Join(dir, "log")+`
echo "registry ${npm_config_registry:-none}" >>`+filepath.Join(dir, "log")+`
prefix=$PWD prev=
for a; do [ "$prev" = --prefix ] && prefix=$a; prev=$a; done
case "$1" in
install)
  [ ! -f `+filepath.Join(dir, "offline")+` ] || { echo "npm error connect ECONNREFUSED 127.0.0.1:3131" >&2; exit 1; }
  mkdir -p "$prefix/lib/node_modules/cg/bin" "$prefix/bin"
  printf '#!/bin/sh\n' >"$prefix/lib/node_modules/cg/bin/cg.js" && chmod 755 "$prefix/lib/node_modules/cg/bin/cg.js"
  ln -s ../lib/node_modules/cg/bin/cg.js "$prefix/bin/codegraph"
  [ ! -f `+filepath.Join(dir, "evil")+` ] || ln -s /etc/hosts "$prefix/bin/evil"
  ;;
ci)
  mkdir -p "$prefix/node_modules/cg/bin" "$prefix/node_modules/.bin"
  printf '#!/bin/sh\n' >"$prefix/node_modules/cg/bin/cg.js" && chmod 755 "$prefix/node_modules/cg/bin/cg.js"
  ln -s ../cg/bin/cg.js "$prefix/node_modules/.bin/claude"
  ;;
ls) printf '%s\n' "$prefix/lib/node_modules/cg/node_modules/dep:dep@1.2.3" "$prefix/lib/node_modules/cg:cg@0.7.1" "$prefix" ;;
esac
`)
	if err := os.Chmod(filepath.Join(dir, "bin", "npm"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// provision.sh tool-npm resolves and installs as _emu-build with --ignore-scripts into a staging prefix, runs the
// package's own script (npm rebuild NAME, still as _emu-build) only with --scripts, copies the prefix into place,
// refuses a link out of it, and prints the resolved tree without the staging path.
func TestToolNPMInstallsUnprivilegedWithoutScripts(t *testing.T) {
	needGuestTool(t, "ditto")
	dir := t.TempDir()
	fakeNPM(t, dir)
	dest := filepath.Join(dir, "tools", "npm", "@colbymchenry+codegraph-0.7.1")
	out, log, err := guestInstall(t, dir, "tool_npm", registryArgs("@colbymchenry/codegraph", "0.7.1", "codegraph")...)
	if err != nil {
		t.Fatalf("tool-npm: %v", err)
	}
	npm := asBuild(t, log, "npm ")
	if len(npm) != 2 || !strings.Contains(npm[0], "npm install -g --prefix ") || !strings.Contains(npm[0], " --ignore-scripts ") ||
		!strings.HasSuffix(npm[0], " @colbymchenry/codegraph@0.7.1") || !strings.HasPrefix(npm[1], "npm ls --all --parseable --long -g --prefix ") {
		t.Errorf("npm calls %q; want install --ignore-scripts and ls, nothing else", npm)
	}
	if !strings.Contains(log, "sudo -n -u _emu-build /usr/bin/env -i ") || !strings.Contains(log, "HTTPS_PROXY=http://127.0.0.1:3128") {
		t.Errorf("the install's environment:\n%s", log)
	}
	if !strings.Contains(log, " @colbymchenry/codegraph@0.7.1\nregistry http://127.0.0.1:3131/npm/\n") {
		t.Errorf("the install did not get the registry proxy as its registry:\n%s", log)
	}
	if !strings.Contains(log, "pkill -KILL -U _emu-build") || !strings.Contains(log, "publish "+dest+" bin/codegraph\n") {
		t.Errorf("log:\n%s", log)
	}
	tree := "lib/node_modules/cg/node_modules/dep:dep@1.2.3\nlib/node_modules/cg:cg@0.7.1\n"
	if !strings.HasSuffix(out, tree) {
		t.Errorf("stdout %q; want the tree without the staging path, sorted", out)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "emu-resolved.txt")); err != nil || !strings.HasSuffix(string(b), tree) {
		t.Errorf("emu-resolved.txt %q, %v", b, err)
	}
	if fi, err := os.Stat(filepath.Join(dest, "bin", "codegraph")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("the staged command was not copied into place: %v", err)
	}

	_, log, err = guestInstall(t, dir, "tool_npm", registryArgs("@colbymchenry/codegraph", "0.7.1", "--scripts", "codegraph")...)
	if err != nil {
		t.Fatalf("tool-npm --scripts: %v", err)
	}
	if npm := asBuild(t, log, "npm "); len(npm) != 3 || !strings.HasPrefix(npm[1], "npm rebuild -g --prefix ") ||
		!strings.HasSuffix(npm[1], " @colbymchenry/codegraph") {
		t.Errorf("npm calls %q; want the package's own rebuild between install and ls", npm)
	}

	writeFile(t, filepath.Join(dir, "evil"), "")
	if _, _, err := guestInstall(t, dir, "tool_npm", registryArgs("@colbymchenry/codegraph", "0.7.1", "codegraph")...); err == nil ||
		!strings.Contains(err.Error(), "leads out of "+dest) {
		t.Errorf("a staged link out of the tool: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "evil")); err != nil {
		t.Fatal(err)
	}

	// A failed install names the registry it used; without one the verb refuses before npm runs.
	writeFile(t, filepath.Join(dir, "offline"), "")
	if _, _, err := guestInstall(t, dir, "tool_npm", registryArgs("@colbymchenry/codegraph", "0.7.1", "codegraph")...); err == nil ||
		!strings.Contains(err.Error(), "tool-npm @colbymchenry/codegraph@0.7.1: npm install from http://127.0.0.1:3131/npm/ failed") {
		t.Errorf("an unreachable registry: %v", err)
	}
	if _, log, err := guestInstall(t, dir, "tool_npm", "@colbymchenry/codegraph", "0.7.1", "codegraph"); err == nil ||
		!strings.Contains(err.Error(), "tool-npm: no npm_config_registry among the --env settings") || strings.Contains(log, "npm ") {
		t.Errorf("no registry: %v\n%s", err, log)
	}
}

// provision.sh tool-pip resolves and downloads wheels only, as _emu-build; root installs those wheels offline into
// the venv, and the venv's python (which runs .pth files) lists the tree as _emu-build again. With --scripts the
// package alone may be built from source, into a wheel, still as _emu-build.
func TestToolPipInstallsUnprivilegedWithoutScripts(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "bin", "python3"), `#!/bin/sh
echo "python $*" >>`+filepath.Join(dir, "log")+`
echo "index ${PIP_INDEX_URL:-none} ${PIP_TRUSTED_HOST:-none}" >>`+filepath.Join(dir, "log")+`
case "$*" in
"-m venv "*) mkdir -p "$3/bin" && cp "$0" "$3/bin/python3" ;;
"-m pip wheel "*) prev=; for a; do [ "$prev" = --wheel-dir ] && mkdir -p "$a" && : >"$a/semgrep-1.0-py3-none-any.whl"; prev=$a; done ;;
"-m pip install "*) printf '#!/bin/sh\n' >"$(dirname "$0")/semgrep" && chmod 755 "$(dirname "$0")/semgrep" ;;
"-m pip freeze "*) printf 'semgrep==1.100.0\nattrs==1\n' ;;
esac
`)
	if err := os.Chmod(filepath.Join(dir, "bin", "python3"), 0o755); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "tools", "pip", "semgrep-1.100.0")
	out, log, err := guestInstall(t, dir, "tool_pip", registryArgs("semgrep", "1.100.0", "semgrep")...)
	if err != nil {
		t.Fatalf("tool-pip: %v", err)
	}
	built := asBuild(t, log, "python -m pip wheel ")
	if len(built) != 1 || strings.Contains(built[0], "--no-binary") || !strings.Contains(built[0], "--only-binary=:all:") ||
		!strings.HasSuffix(built[0], " semgrep==1.100.0") {
		t.Errorf("pip wheel %q; want wheels only", built)
	}
	if !strings.Contains(log, " semgrep==1.100.0\nindex http://127.0.0.1:3131/pypi/simple/ 127.0.0.1:3131\n") {
		t.Errorf("pip wheel did not get the registry proxy as its index:\n%s", log)
	}
	if len(asBuild(t, log, "python -m pip freeze ")) != 1 {
		t.Errorf("no pip freeze as _emu-build:\n%s", log)
	}
	if !strings.Contains(log, "\npython -m pip install --no-index --find-links ") || !strings.Contains(log, "publish "+dest+" bin/semgrep\n") {
		t.Errorf("root's install is not offline from the wheels, or not published:\n%s", log)
	}
	if out != "attrs==1\nsemgrep==1.100.0\n" {
		t.Errorf("stdout %q; want the sorted freeze", out)
	}
	_, log, err = guestInstall(t, dir, "tool_pip", registryArgs("semgrep", "1.100.0", "--scripts", "semgrep")...)
	if err != nil {
		t.Fatalf("tool-pip --scripts: %v", err)
	}
	if built := asBuild(t, log, "python -m pip wheel "); len(built) != 1 || !strings.Contains(built[0], "--only-binary=:all: --no-binary=semgrep ") {
		t.Errorf("pip wheel %q; want the package alone from source", built)
	}
	if _, _, err := guestInstall(t, dir, "tool_pip", "semgrep", "1.100.0", "semgrep"); err == nil ||
		!strings.Contains(err.Error(), "tool-pip: no PIP_INDEX_URL among the --env settings") {
		t.Errorf("no index: %v", err)
	}
}

// tool-pip builds its venv with the python an archive of vm_tools put in BIN, not the guest's own.
func TestToolPipPrefersTheToolSetPython(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "bin", "python3"), `#!/bin/sh
echo "toolset $*" >>`+filepath.Join(dir, "log")+`
case "$*" in
"-m venv "*) mkdir -p "$3/bin" && cp "$0" "$3/bin/python3" ;;
"-m pip install "*) printf '#!/bin/sh\n' >"$(dirname "$0")/semgrep" && chmod 755 "$(dirname "$0")/semgrep" ;;
esac
`)
	if err := os.Chmod(filepath.Join(dir, "bin", "python3"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The guest's own python fails whatever it is asked.
	_, log, err := guestInstall(t, dir, "PYTHON=/usr/bin/false; tool_pip", registryArgs("semgrep", "1.189.0", "semgrep")...)
	if err != nil {
		t.Fatalf("tool-pip: %v", err)
	}
	for _, want := range []string{"toolset -m pip wheel ", "toolset -m venv "} {
		if !strings.Contains(log, want) {
			t.Errorf("no %q in:\n%s", want, log)
		}
	}
}

// provision.sh tool-go installs the package at its version as _emu-build through the module proxy, never switching
// toolchains, publishes the one command and prints its module list; a build without that command is refused.
func TestToolGoInstallsUnprivileged(t *testing.T) {
	needGuestTool(t, "ditto")
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "bin", "go"), `#!/bin/sh
echo "go $*" >>`+filepath.Join(dir, "log")+`
echo "env $GOTOOLCHAIN $GOPROXY" >>`+filepath.Join(dir, "log")+`
case "$1" in
install) mkdir -p "$GOBIN" && printf '#!/bin/sh\n' >"$GOBIN/tool" && chmod 755 "$GOBIN/tool" ;;
version) printf '%s: go1.27\n\tpath\texample.com/x/tool\n\tmod\texample.com/x\tv1.2.3\th1:a=\n\tdep\texample.com/y\tv0.1.0\th1:b=\n' "$3" ;;
esac
`)
	if err := os.Chmod(filepath.Join(dir, "bin", "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, log, err := guestInstall(t, dir, "tool_go", registryArgs("example.com/x/tool", "v1.2.3", "tool")...)
	if err != nil {
		t.Fatalf("tool-go: %v", err)
	}
	dest := filepath.Join(dir, "tools", "gopkg", "example.com+x+tool-v1.2.3")
	if !strings.Contains(log, " install example.com/x/tool@v1.2.3\nenv local http://127.0.0.1:3131,direct\n") ||
		!strings.Contains(log, "sudo -n -u _emu-build /usr/bin/env -i ") || !strings.Contains(log, "publish "+dest+" bin/tool\n") {
		t.Errorf("log:\n%s", log)
	}
	if want := "dep example.com/y\tv0.1.0\th1:b=\nmod example.com/x\tv1.2.3\th1:a=\n"; out != want {
		t.Errorf("stdout %q, want %q", out, want)
	}
	if _, _, err := guestInstall(t, dir, "tool_go", registryArgs("example.com/x/tool", "v1.2.3", "other")...); err == nil ||
		!strings.Contains(err.Error(), "builds no command other") {
		t.Errorf("a missing command: %v", err)
	}
}

// provision.sh agent-clis installs the stdin's lock with npm ci --ignore-scripts as _emu-build, rebuilds only the named
// packages, and publishes each command from node_modules/.bin, or a path in the tree as it is.
func TestAgentCLIsInstallFromTheLock(t *testing.T) {
	needGuestTool(t, "ditto")
	dir := t.TempDir()
	fakeNPM(t, dir)
	in := filepath.Join(dir, "in")
	writeFile(t, filepath.Join(in, "package.json"), "{}")
	writeFile(t, filepath.Join(in, "package-lock.json"), "LOCK")
	if out, err := exec.Command("/usr/bin/tar", "-cf", filepath.Join(dir, "stdin.tar"), "-C", in, "package.json", "package-lock.json").CombinedOutput(); err != nil {
		t.Fatalf("tar: %v\n%s", err, out)
	}
	sum := sha256.Sum256([]byte("LOCK"))
	dest := filepath.Join(dir, "tools", "npm", "agent-clis-"+hex.EncodeToString(sum[:])[:12])
	_, log, err := guestInstall(t, dir, "agent_clis", registryArgs("--scripts", "@anthropic-ai/claude-code", "claude", "codex", "node_modules/@oven/x/bin/bun")...)
	if err != nil {
		t.Fatalf("agent-clis: %v", err)
	}
	npm := asBuild(t, log, "npm ")
	want := []string{"npm ci --omit=dev --ignore-scripts --no-fund --no-audit --no-update-notifier",
		"npm rebuild @anthropic-ai/claude-code", "npm ls --all --parseable --long"}
	if !slices.Equal(npm, want) {
		t.Errorf("npm calls %q, want %q", npm, want)
	}
	if !strings.Contains(log, "\nnpm ci --omit=dev --ignore-scripts --no-fund --no-audit --no-update-notifier\nregistry http://127.0.0.1:3131/npm/\n") {
		t.Errorf("npm ci did not get the registry proxy as its registry:\n%s", log)
	}
	if !strings.Contains(log, "publish "+dest+" node_modules/.bin/claude node_modules/.bin/codex node_modules/@oven/x/bin/bun\n") {
		t.Errorf("log:\n%s", log)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "package-lock.json")); err != nil || string(b) != "LOCK" {
		t.Errorf("the lock in %s: %q, %v", dest, b, err)
	}
}

func TestRuntimeReport(t *testing.T) {
	js := `{"runtimes":[
	 {"name":"iOS 27.1","version":"27.1","buildversion":"24B5","platform":"iOS","isAvailable":true,
	  "supportedDeviceTypes":[{"name":"iPhone Duo"}]},
	 {"name":"iOS 27.2","version":"27.2","buildversion":"24C20","platform":"iOS","isAvailable":true,
	  "supportedDeviceTypes":[{"name":"iPhone 17 Pro Max"},{"name":"iPad Pro 13-inch (M4)"}]},
	 {"name":"watchOS 12.0","version":"12.0","buildversion":"23R1","platform":"watchOS","isAvailable":true,"supportedDeviceTypes":[{"name":"Apple Watch Series 11 (46mm)"}]},
	 {"name":"macOS 27","version":"27","buildversion":"1","platform":"macOS","isAvailable":true,"supportedDeviceTypes":[]}]}`
	got, err := runtimeReport(js)
	want := "simulator runtime iOS 27.1 24B5: iPhone Duo\nsimulator runtime iOS 27.2 24C20: iPhone 17 Pro Max, iPad Pro 13-inch (M4)\n" +
		"simulator runtime watchOS 12.0 23R1: Apple Watch Series 11 (46mm)\n"
	if err != nil || got != want {
		t.Errorf("report %q, %v", got, err)
	}
	if _, err := runtimeReport(`{"runtimes":[]}`); err == nil {
		t.Error("a golden without iOS runtimes passed")
	}
	if _, err := runtimeReport(`{"runtimes":[{"name":"watchOS 12.0","version":"12.0","buildversion":"23R1","platform":"watchOS","isAvailable":true}]}`); err == nil {
		t.Error("a golden with a watchOS runtime but no iOS one passed")
	}
}
