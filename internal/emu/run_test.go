package emu

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

func TestParseRunMinFree(t *testing.T) {
	t.Parallel()
	o, err := ParseRun([]string{"shell"})
	if err != nil || o.MinFree != 10*sys.GiB {
		t.Fatalf("default --min-free = %v, %v; want 10g", o, err)
	}
	if o, err = ParseRun([]string{"--min-free", "25g", "shell"}); err != nil || o.MinFree != 25*sys.GiB {
		t.Errorf("--min-free 25g = %v, %v", o, err)
	}
	if _, err = ParseRun([]string{"--min-free", "0", "shell"}); err == nil {
		t.Error("--min-free 0 should fail")
	}
	var ue sys.UsageError
	if _, err = ParseRun([]string{"shell", "--min-free"}); !errors.As(err, &ue) {
		t.Errorf("--min-free without a value = %v, want a usage error", err)
	}
}

func TestBuildSizeWarning(t *testing.T) {
	t.Parallel()
	slug := repo.Slug{S: "r-abc123"}
	for _, c := range []struct {
		size, limit sys.Size
		warn        bool
	}{
		{0, 5 * sys.GiB, false},
		{5 * sys.GiB, 5 * sys.GiB, false},
		{5*sys.GiB + 1, 5 * sys.GiB, true},
		{40 * sys.GiB, 5 * sys.GiB, true},
	} {
		w := driver.BuildSizeWarning(slug, c.size, c.limit)
		if (w != "") != c.warn {
			t.Errorf("BuildSizeWarning(%s, %s) = %q, want warning: %v", c.size, c.limit, w, c.warn)
		}
		if c.warn && !strings.Contains(w, "--max-build "+c.limit.String()) {
			t.Errorf("warning %q does not name the limit", w)
		}
	}
}

func TestParseRunMaxBuild(t *testing.T) {
	t.Parallel()
	o, err := ParseRun([]string{"shell"})
	if err != nil || o.MaxBuild != defaultMaxBuild {
		t.Fatalf("default --max-build = %v, %v; want 5g", o, err)
	}
	if o, err = ParseRun([]string{"--max-build", "20g", "shell"}); err != nil || o.MaxBuild != 20*sys.GiB {
		t.Errorf("--max-build 20g = %v, %v", o, err)
	}
	if _, err = ParseRun([]string{"--max-build", "0", "shell"}); err == nil {
		t.Error("--max-build 0 should fail")
	}
	var ue sys.UsageError
	if _, err = ParseRun([]string{"shell", "--max-build"}); !errors.As(err, &ue) {
		t.Errorf("--max-build without a value = %v, want a usage error", err)
	}
}

func TestParseRunMaxHome(t *testing.T) {
	t.Parallel()
	o, err := ParseRun([]string{"shell"})
	if err != nil || o.MaxHome != sys.GiB {
		t.Fatalf("default --max-home = %v, %v; want 1g", o.MaxHome, err)
	}
	for v, want := range map[string]sys.Size{"2g": 2 * sys.GiB, "512m": 512 * sys.MiB, "0": 0, "0g": 0} {
		if o, err = ParseRun([]string{"--max-home", v, "shell"}); err != nil || o.MaxHome != want {
			t.Errorf("--max-home %s = %v, %v; want %v", v, o.MaxHome, err, want)
		}
	}
	if _, err = ParseRun([]string{"--max-home", "lots", "shell"}); err == nil {
		t.Error("--max-home lots should fail")
	}
}

func TestParseRun(t *testing.T) {
	t.Parallel()
	o, err := ParseRun([]string{"claude"})
	if err != nil || o.Tool != "claude" || o.RepoArg != "." || o.Net != "dev" || o.Timeout != driver.DefaultTimeout || o.Mem != nil {
		t.Fatalf("defaults: %+v, %v", o, err)
	}
	o, err = ParseRun([]string{"--net", "llm", "codex", "/r", "--mem", "8g", "--include", "vendor", "--include", "x", "--fresh", "--cpus", "2", "--", "login", "--device-auth"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Net != "llm" || o.Mem == nil || *o.Mem != sys.Mem(8*sys.GiB) || !o.Fresh || !o.Given["--cpus"] || o.CPUs != "2" || o.RepoArg != "/r" ||
		!slices.Equal(o.Include, []string{"vendor", "x"}) || !slices.Equal(o.Extra, []string{"login", "--device-auth"}) {
		t.Errorf("parsed wrong: %+v", o)
	}
	if o.Force {
		t.Error("--force set without the flag")
	}
	if o, err = ParseRun([]string{"claude", "--force", "--fresh"}); err != nil || !o.Fresh || !o.Force {
		t.Errorf("--fresh --force: %+v, %v", o, err)
	}
	// Without a tool name the policy supplies the tool (Config.Run refuses when it does not); a lone non-tool
	// positional is the repo.
	if o, err = ParseRun(nil); err != nil || o.Tool != "" || o.RepoArg != "." || o.Given["tool"] {
		t.Errorf("no positionals: %+v, %v", o, err)
	}
	if o, err = ParseRun([]string{"../app"}); err != nil || o.Tool != "" || o.RepoArg != "../app" {
		t.Errorf("repo only: %+v, %v", o, err)
	}
	for name, args := range map[string][]string{
		"bad tool":            {"vim", "/r"},
		"extra pos":           {"claude", "a", "b"},
		"bad net":             {"--net", "wide", "claude"},
		"no value":            {"claude", "--mem"},
		"unknown flag":        {"claude", "--root"},
		"bad timeout":         {"--timeout", "soon", "claude"},
		"zero timeout":        {"--timeout", "0", "claude"},
		"zero timeout units":  {"--timeout", "0s", "claude"},
		"zero mem":            {"--mem", "0", "claude"},
		"zero mem unit":       {"--mem", "0g", "claude"},
		"bad mem":             {"--mem", "lots", "claude"},
		"fractional mem":      {"--mem", "1.5g", "claude"},
		"force without fresh": {"--force", "claude"},
	} {
		if _, err := ParseRun(args); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := ParseRun([]string{"-h"}); err == nil {
		t.Error("-h should return a help UsageError")
	} else if ue, ok := err.(sys.UsageError); !ok || !ue.Help {
		t.Errorf("-h: %#v", err)
	}
}

func TestRunFlags(t *testing.T) {
	t.Parallel()
	eight, branch := sys.Mem(8*sys.GiB), repo.BranchName{Name: "main"}
	base := driver.RunOptions{Include: []string{"a"}}
	for _, tc := range []struct {
		flag, v string
		want    driver.RunOptions
	}{
		{"--net", "llm", driver.RunOptions{Net: "llm", Include: []string{"a"}}},
		{"--mem", "8g", driver.RunOptions{Mem: &eight, Include: []string{"a"}}},
		{"--cpus", "2", driver.RunOptions{CPUs: "2", Include: []string{"a"}}},
		{"--timeout", "90m", driver.RunOptions{Timeout: sys.Timeout(90 * time.Minute), Include: []string{"a"}}},
		{"--idle-timeout", "20m", driver.RunOptions{IdleTimeout: sys.Timeout(20 * time.Minute), Include: []string{"a"}}},
		{"--idle-timeout", "off", driver.RunOptions{Include: []string{"a"}}},
		{"--min-free", "2g", driver.RunOptions{MinFree: sys.Size(2 * sys.GiB), Include: []string{"a"}}},
		{"--max-build", "3g", driver.RunOptions{MaxBuild: sys.Size(3 * sys.GiB), Include: []string{"a"}}},
		{"--branch", "main", driver.RunOptions{Branch: &branch, Include: []string{"a"}}},
		{"--include", "b", driver.RunOptions{Include: []string{"a", "b"}}},
		{"--yolo", "", driver.RunOptions{Yolo: true, Include: []string{"a"}}},
		{"--fresh", "", driver.RunOptions{Fresh: true, Include: []string{"a"}}},
		{"--force", "", driver.RunOptions{Force: true, Include: []string{"a"}}},
		{"--force-linux", "", driver.RunOptions{ForceLinux: true, Include: []string{"a"}}},
		{"--wait", "", driver.RunOptions{Wait: true, Include: []string{"a"}}},
		{"--golden", "xcode-27", driver.RunOptions{Golden: "xcode-27", Include: []string{"a"}}},
	} {
		f, ok := RunFlags[tc.flag]
		if !ok {
			t.Fatalf("%s missing", tc.flag)
		}
		if f.Valued != (tc.v != "") {
			t.Errorf("%s: valued = %v", tc.flag, f.Valued)
		}
		got, err := f.set(base, tc.v)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s %s = %+v, %v; want %+v", tc.flag, tc.v, got, err, tc.want)
		}
	}
	for _, v := range []string{"", "Xcode", "a/b", "../x", "-x", strings.Repeat("a", 32)} {
		if _, err := RunFlags["--golden"].set(base, v); err == nil {
			t.Errorf("--golden %q accepted", v)
		}
	}
	if !slices.Equal(base.Include, []string{"a"}) {
		t.Errorf("setters changed their input: %q", base.Include)
	}
	for _, flag := range []string{"-h", "--help"} {
		var ue sys.UsageError
		if _, err := RunFlags[flag].set(base, ""); !errors.As(err, &ue) || !ue.Help {
			t.Errorf("%s: %v", flag, err)
		}
	}
}

func TestScanRunArgs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		args    []string
		pos     []string
		extra   []string
		wantErr string
	}{
		{"positionals around flags", []string{"--yolo", "claude", "--fresh", "/r"}, []string{"claude", "/r"}, nil, ""},
		{"dashdash", []string{"shell", "--", "--yolo", "x"}, []string{"shell"}, []string{"--yolo", "x"}, ""},
		{"trailing dashdash", []string{"shell", "--"}, []string{"shell"}, nil, ""},
		{"no value", []string{"claude", "--cpus"}, nil, nil, "--cpus needs a value"},
		{"unknown", []string{"-x", "claude"}, nil, nil, "unknown option: -x"},
		{"lone dash", []string{"-"}, nil, nil, "unknown option: -"},
		{"first error wins", []string{"--root", "--mem"}, nil, nil, "unknown option: --root"},
		{"net unchecked", []string{"--net", "wide"}, nil, nil, ""},
	} {
		o, pos, err := ScanRunArgs(tc.args)
		switch {
		case tc.wantErr != "":
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("%s: err %v, want %q", tc.name, err, tc.wantErr)
			}
		case err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case !slices.Equal(pos, tc.pos) || !slices.Equal(o.Extra, tc.extra):
			t.Errorf("%s: pos %q extra %q", tc.name, pos, o.Extra)
		}
	}
}

func TestFinishRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		o       driver.RunOptions
		pos     []string
		tool    tool.Tool
		repo    string
		wantErr bool
	}{
		{"tool only", driver.RunOptions{Net: proxy.NetDev}, []string{"claude"}, tool.ToolClaude, ".", false},
		{"tool and repo", driver.RunOptions{Net: proxy.NetLLM}, []string{"shell", "/r"}, tool.ToolShell, "/r", false},
		{"no positionals: the policy names the tool", driver.RunOptions{Net: proxy.NetDev}, nil, "", ".", false},
		{"repo only", driver.RunOptions{Net: proxy.NetDev}, []string{"vim"}, "", "vim", false},
		{"force without fresh", driver.RunOptions{Net: proxy.NetDev, Force: true}, []string{"claude"}, "", "", true},
		{"three positionals", driver.RunOptions{Net: proxy.NetDev}, []string{"claude", "a", "b"}, "", "", true},
		{"bad tool with a repo", driver.RunOptions{Net: proxy.NetDev}, []string{"vim", "/r"}, "", "", true},
		{"bad net", driver.RunOptions{Net: "wide"}, []string{"claude"}, "", "", true},
	} {
		got, err := finishRun(tc.o, tc.pos)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: expected an error", tc.name)
			}
			continue
		}
		if err != nil || got.RepoArg != tc.repo || got.Tool != tc.tool || got.Given["tool"] != (tc.tool != "") {
			t.Errorf("%s: %+v, %v", tc.name, got, err)
		}
	}
}

func TestFinishRunNamesTheToolsForATypo(t *testing.T) {
	t.Chdir(t.TempDir())
	_, err := finishRun(driver.RunOptions{Net: proxy.NetDev}, []string{"claud"})
	if err == nil || !strings.Contains(err.Error(), "claud is not a tool (claude, codex, gemini, omp, shell)") {
		t.Errorf("claud: %v; want the tool list", err)
	}
	if err := os.Mkdir("claud", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := finishRun(driver.RunOptions{Net: proxy.NetDev}, []string{"claud"}); err != nil {
		t.Errorf("an existing directory named claud is a repo: %v", err)
	}
	_, err = finishRun(driver.RunOptions{Net: proxy.NetDev}, []string{"claude", "a", "b"})
	var u sys.UsageError
	if !errors.As(err, &u) || !strings.Contains(u.Msg, "too many arguments") {
		t.Errorf("three positionals: %v; want a message", err)
	}
}

func TestUnimportedNote(t *testing.T) {
	t.Parallel()
	w := workspace.Info{Kind: workspace.KindMacOS, Slug: repo.SlugFor("/r/a")}
	for _, tc := range []struct {
		s    workspace.WorkState
		want string // substring; "" means no note
	}{
		{workspace.WorkState{}, ""},
		{workspace.WorkState{Commits: 2}, "holds work emu import has not brought back (2 commits)"},
		{workspace.WorkState{Dirty: true}, "(uncommitted changes)"},
		{workspace.WorkState{Unknown: "status failed, exit status 3"}, "cannot tell whether macos workspace"},
	} {
		got := unimportedNote(w, tc.s)
		if (got == "") != (tc.want == "") || !strings.Contains(got, tc.want) {
			t.Errorf("unimportedNote(%+v) = %q, want %q", tc.s, got, tc.want)
		}
	}
}
