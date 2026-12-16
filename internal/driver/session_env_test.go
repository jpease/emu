package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/tool"
)

func TestSessionEnv(t *testing.T) {
	o := &RunOptions{Tool: tool.ToolCodex, Net: proxy.NetLLM, Env: map[string]string{"Z": "1", "A": "x y"}}
	got := SessionEnv(o, RouteVM, "8", 17179869184)
	want := []string{"A=x y", "Z=1", "EMU_SESSION=1", "EMU_TOOL=codex", "EMU_NET=llm", "EMU_CPUS=8",
		"EMU_MEM_BYTES=17179869184", "EMU_ROUTE=vm", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"}
	if !slices.Equal(got, want) {
		t.Errorf("SessionEnv %q, want %q", got, want)
	}
}

// A dev session's git stages a uv.lock that uv wrote against the registry proxy as the lock PyPI's URLs make: the
// image's attributes file and GitConfigEnv's clean filter, on both routes' proxy addresses.
func TestRegistryCleanFilterRestoresPyPIURLs(t *testing.T) {
	const lock = `source = { registry = "https://pypi.org/simple" }
sdist = { url = "https://files.pythonhosted.org/packages/5f/56/a-0.8.0.tar.gz", hash = "sha256:00" }
`
	attrs, err := filepath.Abs(filepath.Join("..", "..", "image", "registry.gitattributes"))
	if err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"http://emu-goproxy:3150", "http://127.0.0.1:3131"} {
		dir := t.TempDir()
		env := os.Environ()
		for _, kv := range GitConfigEnv(&RunOptions{Net: proxy.NetDev}, url, "") {
			if kv == "GIT_CONFIG_VALUE_0="+RegistryAttributes {
				kv = "GIT_CONFIG_VALUE_0=" + attrs // the image's file, here from the source tree
			}
			env = append(env, kv)
		}
		session := strings.ReplaceAll(strings.ReplaceAll(lock, "https://pypi.org/simple", url+"/pypi/simple/"),
			"https://files.pythonhosted.org/", url+"/pypi/files/")
		if err := os.WriteFile(filepath.Join(dir, "uv.lock"), []byte(session), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q"}, {"add", "uv.lock"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir, cmd.Env = dir, env
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		cmd := exec.Command("git", "show", ":uv.lock")
		cmd.Dir, cmd.Env = dir, env
		if got, err := cmd.Output(); err != nil || string(got) != lock {
			t.Errorf("%s: staged uv.lock %q, %v; want %q", url, got, err, lock)
		}
	}
}

// A Gemini session gets folder trust off on every route that builds its env here, after emu's own variables, and no
// other tool gets it.
func TestSessionEnvSandbox(t *testing.T) {
	for _, route := range []string{RouteContainer, RouteVM} {
		o := &RunOptions{Tool: tool.ToolGemini, Net: proxy.NetLLM}
		got := SessionEnv(o, route, "4", 1)
		want := "GEMINI_CLI_TRUST_WORKSPACE=true"
		if len(got) == 0 || got[len(got)-1] != want || !slices.Contains(got, "EMU_ROUTE="+route) {
			t.Errorf("%s gemini: SessionEnv %q, want it to end with %q", route, got, want)
		}
		for _, tl := range []tool.Tool{tool.ToolClaude, tool.ToolCodex, tool.ToolShell} {
			o.Tool = tl
			if got := SessionEnv(o, route, "4", 1); slices.Contains(got, want) {
				t.Errorf("%s %s: SessionEnv %q sets the Gemini variable", route, tl, got)
			}
		}
	}
}

// The record names what a refresh deletes, so a line emu would not have written is never trusted.
func TestPathRecord(t *testing.T) {
	f := filepath.Join(t.TempDir(), "rec", "slug")
	if got, err := ReadPathRecord(f); err != nil || got != nil {
		t.Fatalf("no record: %q, %v", got, err)
	}
	if err := WritePathRecord(f, []string{"AGENTS.md", ".claude"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("AGENTS.md\n../escape\n.git\n.claude\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadPathRecord(f); err != nil || !slices.Equal(got, []string{"AGENTS.md", ".claude"}) {
		t.Errorf("record %q, %v; want the invalid lines dropped", got, err)
	}
	if err := WritePathRecord(f, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Errorf("an empty record was kept: %v", err)
	}
	if err := WritePathRecord(f, nil); err != nil {
		t.Errorf("removing an absent record: %v", err)
	}
}

// A build VM passes a dev session's registry settings as build arguments, which an extension may declare without a
// default: imageext.PassedArgs names exactly those settings.
func TestImageExtPassedArgsAreTheRegistrySettings(t *testing.T) {
	var names []string
	for _, kv := range RegistryEnv(&RunOptions{Net: proxy.NetDev}, "http://127.0.0.1:3131") {
		name, _, _ := strings.Cut(kv, "=")
		names = append(names, name)
	}
	if !slices.Equal(names, imageext.PassedArgs) {
		t.Errorf("RegistryEnv sets %v; imageext.PassedArgs = %v", names, imageext.PassedArgs)
	}
}

// An image extension may not set any variable a session sets itself: imageext's list covers reservedEnv, and
// every variable SessionEnv sets.
func TestImageExtOwnsEverySessionVariable(t *testing.T) {
	for _, n := range reservedEnv {
		if !imageext.OwnsEnv(n) {
			t.Errorf("imageext.OwnsEnv(%q) = false", n)
		}
	}
	for _, tl := range []tool.Tool{tool.ToolClaude, tool.ToolCodex, tool.ToolGemini, tool.ToolOmp} {
		for _, kv := range SessionEnv(&RunOptions{Tool: tl}, RouteContainer, "1", 1) {
			if name, _, _ := strings.Cut(kv, "="); !imageext.OwnsEnv(name) {
				t.Errorf("%s sets %q, which imageext.OwnsEnv does not cover", tl, name)
			}
		}
	}
}
