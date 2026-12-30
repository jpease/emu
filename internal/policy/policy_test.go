package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
)

func TestParsePolicyRejects(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"typo", `tiemout = "2h"`, "unknown key(s) tiemout"},
		{"bad host in a repo table", "[repo.\"/r\"]\nallow_dev = [\"*.x.io\"]", `[repo."/r"]: allow_dev: "*.x.io": wildcards`},
		{"registry host in a repo table", "[repo.\"/r\"]\nallow_dev = [\"registry.npmjs.org\"]", `[repo."/r"]: allow_dev: registry.npmjs.org is a registry host`},
		{"registry host in a repo's allow_llm", "[repo.\"/r\"]\nallow_llm = [\"Static.Crates.io\"]", "read-only registry proxy"},
		{"PyPI's upload host in a repo table", "[repo.\"/r\"]\nallow_dev = [\"upload.pypi.org\"]", `[repo."/r"]: allow_dev: upload.pypi.org is a registry host`},
		{"TestPyPI in a repo table", "[repo.\"/r\"]\nallow_dev = [\"test.pypi.org\"]", `[repo."/r"]: allow_dev: test.pypi.org is a registry host`},
		{"relative repo", "[repo.\"app\"]\ntool = \"codex\"", `[repo."app"]: the repo must be an absolute path`},
		{"bad value names table and key", "[repo.\"/r\"]\nmem = \"lots\"", `[repo."/r"]: mem:`},
		{"bad global value", `net = "wide"`, "net:"},
		{"zero cpus", `cpus = 0`, "cpus: must be greater than zero"},
		{"bad tool", `tool = "vim"`, "tool:"},
		{"bad host", `allow_llm = ["https://x.io"]`, "allow_llm:1:"},
		{"not TOML", `net = dev`, "p.toml"},
		{"relative vm_dir", `vm_dir = "images"`, `vm_dir: must be an absolute path, got "images"`},
		{"vm_dir in a repo table", "[repo.\"/r\"]\nvm_dir = \"/v\"", `unknown key(s) repo."/r".vm_dir`},
	} {
		_, err := ParsePolicy("p.toml", tc.text)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}

// vm_dir is global only; policy show prints it with its source. Without the key each instance has a directory of its
// own under the home directory, with a policy file and without one.
func TestPolicyVMDir(t *testing.T) {
	p, err := ParsePolicy("p.toml", `vm_dir = "/Volumes/Images/emu-vm/"`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := p.VMDirSetting(), (Effective{"vm_dir", "/Volumes/Images/emu-vm", FromGlobal}); got != want {
		t.Errorf("set: %+v, want %+v", got, want)
	}
	t.Setenv("HOME", "/home/me")
	withFile, noFile := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(withFile, PolicyFile), []byte("tool = \"claude\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"": "/home/me/.local/share/emu/vm", "two": "/home/me/.local/share/emu-two/vm"} {
		t.Setenv(instance.Env, name)
		for _, dir := range []string{withFile, noFile} {
			for _, load := range []func(string) (*Policy, error){LoadPolicy, LoadGlobalPolicy} {
				p, err := load(dir)
				if err != nil {
					t.Fatal(err)
				}
				if got := p.VMDirSetting(); got != (Effective{"vm_dir", want, FromDefault}) || p.VMDir != want {
					t.Errorf("instance %q, unset: %+v, VMDir %q; want %s", name, got, p.VMDir, want)
				}
			}
		}
	}
}

func TestPolicyEnv(t *testing.T) {
	ok := "[repo.\"/r\".env]\nDATABASE_URL = \"postgresql://postgres:password@localhost:5433/t\"\nTEST_BACKDOOR = \"1\"\nGIT_AUTHOR_NAME = \"x\"\nGIT_TERMINAL_PROMPT = \"0\"\n"
	p, err := ParsePolicy("p.toml", ok)
	if err != nil {
		t.Fatal(err)
	}
	var mine, other driver.RunOptions
	shown := p.Apply(&mine, "/r", driver.Defaults{})
	p.Apply(&other, "/elsewhere", driver.Defaults{})
	if mine.Env["TEST_BACKDOOR"] != "1" || len(mine.Env) != 4 {
		t.Errorf("repo env = %v", mine.Env)
	}
	if len(other.Env) != 0 {
		t.Errorf("env leaked to another repo: %v", other.Env)
	}
	if out := FormatEffective(shown); !strings.Contains(out, "env.TEST_BACKDOOR") {
		t.Errorf("policy show omits env:\n%s", out)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"secret name", "[repo.\"/r\".env]\nSTRIPE_API_KEY = \"x\"", "name contains KEY"},
		{"secret name lower", "[repo.\"/r\".env]\ndb_password = \"x\"", "name contains PASSWORD"},
		{"secret value", "[repo.\"/r\".env]\nFOO = \"ghp_abcdefghijklmnopqrstuvwxyz0123456789\"", "looks like a token"},
		{"emu variable", "[repo.\"/r\".env]\nEMU_SESSION = \"0\"", "cannot be overridden"},
		{"emu proxy variable", "[repo.\"/r\".env]\nHTTPS_PROXY = \"x\"", "cannot be overridden"},
		{"provider key", "[repo.\"/r\".env]\nNO_BROWSER = \"1\"", "provider key"},
		{"bad name", "[repo.\"/r\".env]\n\"A-B\" = \"1\"", "not a variable name"},
		{"policy key net", "[repo.\"/r\".env]\nnet = \"llm\"", "net is a policy key; it must come before the [..env] table"},
		{"policy key verify", "[repo.\"/r\".env]\nverify = \"just check\"", "verify is a policy key"},
		{"policy key upper", "[repo.\"/r\".env]\nTIMEOUT = \"1h\"", "TIMEOUT is a policy key"},
		{"policy key tool", "[repo.\"/r\".env]\ntool = \"codex\"", "tool is a policy key"},
		{"policy key route", "[repo.\"/r\".env]\nroute = \"macos\"", "route is a policy key"},
		{"policy key image", "[repo.\"/r\".env]\nimage = \"x\"", "image is a policy key"},
		{"policy key base", "[repo.\"/r\".env]\nbase = \"main\"", "base is a policy key"},
		{"policy key mem", "[repo.\"/r\".env]\nmem = \"2g\"", "mem is a policy key"},
		{"policy key provider_tools", "[repo.\"/r\".env]\nprovider_tools = \"x\"", "provider_tools is a policy key"},
		{"policy key unattended_overrides", "[repo.\"/r\".env]\nunattended_overrides = \"x\"", "unattended_overrides is a policy key"},
		{"policy key block_paths", "[repo.\"/r\".env]\nblock_paths = \"x\"", "block_paths is a policy key"},
		{"git config count", "[repo.\"/r\".env]\nGIT_CONFIG_COUNT = \"1\"", "GIT_CONFIG_COUNT is git's configuration channel"},
		{"git config key", "[repo.\"/r\".env]\nGIT_CONFIG_KEY_0 = \"core.hooksPath\"", "GIT_CONFIG_KEY_0 is git's"},
		{"git config value", "[repo.\"/r\".env]\nGIT_CONFIG_VALUE_0 = \"/tmp\"", "GIT_CONFIG_VALUE_0 is git's"},
		{"git config parameters", "[repo.\"/r\".env]\nGIT_CONFIG_PARAMETERS = \"'a=b'\"", "GIT_CONFIG_PARAMETERS is git's"},
		{"git config global file", "[repo.\"/r\".env]\nGIT_CONFIG_GLOBAL = \"/x\"", "GIT_CONFIG_GLOBAL is git's"},
		{"global git config count", "[env]\nGIT_CONFIG_COUNT = \"1\"", "never globally"},
		{"global env", "[env]\nFOO = \"1\"", "never globally"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestPolicyShm(t *testing.T) {
	p, err := ParsePolicy("p.toml", "shm = \"2g\"\n[repo.\"/r\"]\nshm = \"512m\"")
	if err != nil {
		t.Fatal(err)
	}
	var o driver.RunOptions
	p.Apply(&o, "/r", driver.Defaults{Shm: sys.Mem(sys.GiB)})
	if o.Shm == nil || *o.Shm != sys.Mem(512*sys.MiB) {
		t.Errorf("shm = %v", o.Shm)
	}
	if _, err := ParsePolicy("p.toml", `shm = "lots"`); err == nil || !strings.Contains(err.Error(), "shm:") {
		t.Errorf("bad shm: %v", err)
	}
}

// include, context, base and build_output are per repo: applied to that repo's run options and listed by policy show
// with their source, an --include flag listed beside the policy's.
// On a case-insensitive volume a [repo] path in other letters than the directory's would apply to nothing, so it
// fails the load and names the directory's spelling.
func TestPolicyRepoPathInOtherCase(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(root, "Code", "CaseRepo")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "code", "caserepo")
	if _, err := os.Stat(other); err != nil {
		t.Skip("case-sensitive volume")
	}
	dir := t.TempDir()
	load := func(key string, load func() (*Policy, error)) (*Policy, error) {
		t.Helper()
		text := fmt.Sprintf("[repo.%q]\nblock_paths = [\"secret\"]\nverify = \"make test\"\n", key)
		if err := os.WriteFile(filepath.Join(dir, PolicyFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return load()
	}
	all := func() (*Policy, error) { return LoadPolicy(dir) }
	scoped := func() (*Policy, error) { return LoadPolicyFor(dir, real) }
	for name, l := range map[string]func() (*Policy, error){"every table": all, "the repo's table": scoped} {
		if _, err := load(other, l); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q on disk", real)) {
			t.Errorf("%s: err = %v, want one that names %s", name, err, real)
		}
	}
	p, err := load(real, all)
	if err != nil {
		t.Fatal(err)
	}
	if v := p.VerifySetting(real); len(v) == 0 || v[0].Value != "make test" {
		t.Errorf("verify of %s = %v", real, v)
	}
}

func TestPolicyRepoPathKeys(t *testing.T) {
	text := "[repo.\"/r\"]\ninclude = [\"vendor\"]\ncontext = [\"AGENTS.md\", \".claude\"]\nbase = \"main\"\n" +
		"build_output = [\"/output/\", \"/.moon/cache/\", \"logs/\"]\n"
	p, err := ParsePolicy("p.toml", text)
	if err != nil {
		t.Fatal(err)
	}
	mine := driver.RunOptions{Include: []string{"data"}}
	shown := p.Apply(&mine, "/r", driver.Defaults{})
	if !slices.Equal(mine.RepoInclude, []string{"vendor"}) || !slices.Equal(mine.Include, []string{"data"}) ||
		!slices.Equal(mine.Context, []string{"AGENTS.md", ".claude"}) || mine.Base == nil || mine.Base.String() != "main" ||
		!slices.Equal(mine.BuildOutput, []string{"/output/", "/.moon/cache/", "logs/"}) {
		t.Errorf("applied: %+v", mine)
	}
	for _, want := range []Effective{
		{"include", `["vendor"]`, FromRepo}, {"include", `["data"]`, FromFlag}, {"context", `["AGENTS.md", ".claude"]`, FromRepo},
		{"base", "main", FromRepo}, {"build_output", `["/output/", "/.moon/cache/", "logs/"]`, FromRepo},
	} {
		if !slices.Contains(shown, want) {
			t.Errorf("policy show lacks %+v:\n%s", want, FormatEffective(shown))
		}
	}
	if k := p.Repo("/r"); k.Base == nil || len(k.Context) != 2 || len(k.BuildOutput) != 3 {
		t.Errorf("Repo = %+v", k)
	}
	var other driver.RunOptions
	p.Apply(&other, "/elsewhere", driver.Defaults{})
	if other.RepoInclude != nil || other.Context != nil || other.Base != nil || other.BuildOutput != nil {
		t.Errorf("keys leaked to another repo: %+v", other)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"global include", `include = ["vendor"]`, "include: only allowed inside"},
		{"global context", `context = ["AGENTS.md"]`, "context: only allowed inside"},
		{"global base", `base = "main"`, "base: only allowed inside"},
		{"global build_output", `build_output = ["/output/"]`, "build_output: only allowed inside"},
		{"include outside the repo", "[repo.\"/r\"]\ninclude = [\"../secrets\"]", "include: include must be a path inside the repo"},
		{"absolute include", "[repo.\"/r\"]\ninclude = [\"/etc\"]", "include: include must be a path inside the repo"},
		{"include of .git", "[repo.\"/r\"]\ninclude = [\".git/config\"]", "include must be a path inside the repo"},
		{"context glob", "[repo.\"/r\"]\ncontext = [\"*.md\"]", "glob characters"},
		{"context outside", "[repo.\"/r\"]\ncontext = [\"../x\"]", "policy context must be a path inside the repo"},
		{"bad base", "[repo.\"/r\"]\nbase = \"-main\"", "base: invalid branch name"},
		{"output without slash", "[repo.\"/r\"]\nbuild_output = [\"/output\"]", "must end with /"},
		{"output negation", "[repo.\"/r\"]\nbuild_output = [\"!/keep/\"]", "must not start with !"},
		{"output unanchored path", "[repo.\"/r\"]\nbuild_output = [\"a/b/\"]", `must start with "/"`},
		{"output escaping", "[repo.\"/r\"]\nbuild_output = [\"/../x/\"]", ".. or .git"},
		{"output git", "[repo.\"/r\"]\nbuild_output = [\"/.git/\"]", ".. or .git"},
		{"output everything", "[repo.\"/r\"]\nbuild_output = [\"/\"]", "names no directory"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestLoadPolicyRepoTables(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "repo")
	file := filepath.Join(root, "file")
	link := filepath.Join(root, "link")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	load := func(text string) (*Policy, error) {
		cfg := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfg, PolicyFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return LoadPolicy(cfg)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"missing path", "[repo.\"" + filepath.Join(root, "nope") + "\"]\nnet = \"llm\"", "does not exist"},
		{"file", "[repo.\"" + file + "\"]\nnet = \"llm\"", "not a directory"},
		{"duplicate through symlink", "[repo.\"" + dir + "\"]\nnet = \"llm\"\n[repo.\"" + link + "\"]\nnet = \"dev\"", "name the same directory"},
	} {
		if _, err := load(tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	p, err := load("[repo.\"" + link + "\"]\nnet = \"llm\"")
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if _, ok := p.RepoTable(real); !p.HasRepoTables() || !ok {
		t.Errorf("repo table lookup wrong for %s", real)
	}
	if _, ok := p.RepoTable(root); ok {
		t.Errorf("a table matched %s, which no table names", root)
	}
}

// Two keys that clean to one path are refused naming both, whatever order the map yields them in (#368).
func TestParsePolicyRepoTrailingSlashCollides(t *testing.T) {
	for range 20 {
		_, err := ParsePolicy("p", "[repo.\"/src/app\"]\nnet = \"llm\"\n[repo.\"/src/app/\"]\nnet = \"dev\"")
		if err == nil || !strings.Contains(err.Error(), `[repo."/src/app"] and [repo."/src/app/"] name the same directory; merge them into one table`) {
			t.Fatalf("got %v", err)
		}
	}
}

// LoadGlobalPolicy returns the global keys even when a [repo] table names a path that is gone (#368).
func TestLoadGlobalPolicyIgnoresRepoTables(t *testing.T) {
	cfg := t.TempDir()
	text := "vm_dir = \"/vms\"\n[repo.\"" + filepath.Join(cfg, "gone") + "\"]\nnet = \"llm\"\n"
	if err := os.WriteFile(filepath.Join(cfg, PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPolicy(cfg); err == nil {
		t.Fatal("LoadPolicy accepted a missing repo path")
	}
	p, err := LoadGlobalPolicy(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if p.VMDir != "/vms" {
		t.Errorf("VMDir = %q", p.VMDir)
	}
	if _, err := LoadGlobalPolicy(t.TempDir()); err != nil {
		t.Errorf("no policy file: %v", err)
	}
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{"vm_dir = \"/vms\"\n[repo.\"/r\"]\ntiemout = \"1h\"\n", true},
		{"vm_dir = \"/vms\"\n[repo.\"/r\"]\nmem = 6\n", true},
		{"vm_dir = \"/vms\"\ntiemout = \"1h\"\n", false},
	} {
		if err := os.WriteFile(filepath.Join(cfg, PolicyFile), []byte(tc.text), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := LoadGlobalPolicy(cfg)
		if (err == nil) != tc.ok || (tc.ok && p.VMDir != "/vms") {
			t.Errorf("%q: %v", tc.text, err)
		}
	}
}

func TestParsePolicyUnknownKeyIsShortAndSuggests(t *testing.T) {
	_, err := ParsePolicy("p.toml", `time_out = "2h"`)
	if err == nil || !strings.Contains(err.Error(), "did you mean timeout?") || !strings.Contains(err.Error(), "emu policy show --help") {
		t.Fatalf("err = %v; want a timeout suggestion and the help command", err)
	}
	if len(err.Error()) > 200 {
		t.Errorf("error is %d bytes; it must not list every key", len(err.Error()))
	}
	_, err = ParsePolicy("p.toml", "[repo.\"/r\"]\nvm_dir = \"/v\"")
	if err == nil || !strings.Contains(err.Error(), "vm_dir only outside [repo] tables") {
		t.Errorf("misplaced key: %v", err)
	}
}

// A repo table's allow_llm and allow_dev (D-182) stay that repo's: the global lists do not take them, another repo's
// table does not see them, emu run's options carry them, and emu policy show lists them as policy [repo]. A global
// list may still name a registry host; only a repo table is refused one.
func TestRepoAllowHosts(t *testing.T) {
	p, err := ParsePolicy("p.toml", "allow_dev = [\"g.example\", \"pypi.org\"]\n"+
		"[repo.\"/a\"]\nallow_llm = [\"Hub.Example\", \" \"]\nallow_dev = [\"cdn.example\"]\n[repo.\"/b\"]\ntool = \"codex\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.AllowDev) != 2 || len(p.AllowLLM) != 0 {
		t.Errorf("global lists %v %v took a repo's hosts", p.AllowDev, p.AllowLLM)
	}
	llm, dev := p.RepoAllow("/a")
	if !slices.Equal(llm, []proxy.Host{"hub.example"}) || !slices.Equal(dev, []proxy.Host{"cdn.example"}) {
		t.Errorf("RepoAllow(/a) = %v, %v", llm, dev)
	}
	if llm, dev := p.RepoAllow("/b"); llm != nil || dev != nil {
		t.Errorf("RepoAllow(/b) = %v, %v; want none", llm, dev)
	}
	o := driver.RunOptions{Net: proxy.NetLLM, Given: map[string]bool{}}
	es := p.Apply(&o, "/a", driver.Defaults{})
	if !slices.Equal(o.RepoHosts(), []proxy.Host{"hub.example"}) {
		t.Errorf("llm session hosts %v; want allow_llm only", o.RepoHosts())
	}
	o.Net = proxy.NetDev
	if !slices.Equal(o.RepoHosts(), []proxy.Host{"hub.example", "cdn.example"}) {
		t.Errorf("dev session hosts %v; want allow_llm, then allow_dev", o.RepoHosts())
	}
	for _, want := range []Effective{{"allow_llm", "hub.example", FromRepo}, {"allow_dev", "cdn.example", FromRepo}} {
		if !slices.Contains(es, want) {
			t.Errorf("policy show lacks %+v: %+v", want, es)
		}
	}
	ob := driver.RunOptions{Net: proxy.NetDev, Given: map[string]bool{}}
	p.Apply(&ob, "/b", driver.Defaults{})
	if len(ob.RepoHosts()) != 0 {
		t.Errorf("repo /b got %v", ob.RepoHosts())
	}
}

// The image registry's hosts, which the read-only image route serves (D-430), are refused in a repo table's allow_dev,
// allow_llm and verify_allow like the package registry hosts (D-182, #127), with a message naming the image route
// and the docker key; the global allow_dev may still list them.
func TestRepoAllowRefusesImageHosts(t *testing.T) {
	hosts := []string{goproxy.ImageHost, goproxy.ImageTokenHost, goproxy.ImageCDNHost, goproxy.ImageCloudFrontHost, goproxy.ImageR2Host,
		goproxy.GHCRHost, goproxy.GHCRBlobHost}
	for _, h := range hosts {
		for _, text := range []string{
			"[repo.\"/r\"]\nallow_dev = [\"" + h + "\"]",
			"[repo.\"/r\"]\nallow_llm = [\"ok.example\", \"" + strings.ToUpper(h) + "\"]",
			"[repo.\"/r\"]\nverify = \"x\"\nverify_allow = [\"" + h + "\"]",
		} {
			_, err := ParsePolicy("p.toml", text)
			if err == nil {
				t.Errorf("%q loaded", text)
				continue
			}
			for _, want := range []string{h + " is an image registry host", "read-only image route", "the docker key"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q: err %v, want it to contain %q", text, err, want)
				}
			}
		}
	}
	p, err := ParsePolicy("p.toml", "allow_dev = [\""+strings.Join(hosts, "\", \"")+"\"]")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.AllowDev) != len(hosts) {
		t.Errorf("global allow_dev = %v, want the %d image hosts", p.AllowDev, len(hosts))
	}
}

func TestLoadPolicyForSkipsOtherReposFaults(t *testing.T) {
	cfg, mine := t.TempDir(), t.TempDir()
	mine, _ = filepath.EvalSymlinks(mine)
	gone := filepath.Join(cfg, "gone")
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(cfg, PolicyFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("[repo.\"" + gone + "\"]\nnet = \"llm\"\n[repo.\"" + mine + "\"]\nnet = \"dev\"\n")
	if _, err := LoadPolicy(cfg); err == nil {
		t.Fatal("LoadPolicy accepted a missing repo path")
	}
	p, err := LoadPolicyFor(cfg, mine)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.RepoTable(mine); !ok {
		t.Error("own table dropped")
	}
	if _, err := LoadPolicyFor(cfg, gone); err == nil {
		t.Error("own table's fault was ignored")
	}

	// Another repo's table with an invalid value, a relative path or a doubled path is skipped too; a bad value in the
	// repo's own table still fails, and so does one in every table for LoadPolicy.
	other := t.TempDir()
	other, _ = filepath.EvalSymlinks(other)
	write("[repo.\"" + other + "\"]\nnet = \"bogus\"\n[repo.\"rel/path\"]\nnet = \"llm\"\n[repo.\"" + mine + "\"]\nnet = \"dev\"\n")
	if _, err := LoadPolicy(cfg); err == nil {
		t.Fatal("LoadPolicy accepted an invalid value")
	}
	p, err = LoadPolicyFor(cfg, mine)
	if err != nil {
		t.Fatalf("another repo's invalid table broke this repo's load: %v", err)
	}
	if _, ok := p.RepoTable(mine); !ok {
		t.Error("own table dropped")
	}
	if _, ok := p.RepoTable(other); ok {
		t.Error("a table with an invalid value was kept")
	}
	if _, err := LoadPolicyFor(cfg, other); err == nil || !strings.Contains(err.Error(), "--net must be") {
		t.Errorf("own table's invalid value: %v", err)
	}
	write("net = \"bogus\"\n[repo.\"" + mine + "\"]\nnet = \"dev\"\n")
	if _, err := LoadPolicyFor(cfg, mine); err == nil {
		t.Error("a bad global value was ignored")
	}

	for name, bad := range repoFaults {
		write(fmt.Sprintf("[repo.%q]\nnet = \"llm\"\n[repo.%q]\n%s\n", mine, other, bad))
		if _, err := LoadPolicy(cfg); err == nil {
			t.Errorf("%s: LoadPolicy accepted it", name)
		}
		p, err := LoadPolicyFor(cfg, mine)
		if err != nil {
			t.Errorf("%s: LoadPolicyFor: %v", name, err)
		} else if _, ok := p.RepoTable(other); ok {
			t.Errorf("%s: the faulty table was kept", name)
		} else if _, ok := p.RepoTable(mine); !ok {
			t.Errorf("%s: own table dropped", name)
		}
		if _, err := LoadGlobalPolicy(cfg); err != nil {
			t.Errorf("%s: LoadGlobalPolicy: %v", name, err)
		}
		write(fmt.Sprintf("[repo.%q]\n%s\n", mine, bad))
		if _, err := LoadPolicyFor(cfg, mine); err == nil {
			t.Errorf("%s: ignored in the repo's own table", name)
		}
	}
}

// repoFaults are a [repo] table's content with each kind of fault that is still valid TOML.
var repoFaults = map[string]string{
	"unknown key": `tiemout = "1h"`, "wrong type": `mem = 6`, "mcp name": `mcp = ["nosuch"]`,
	"credential name": `credentials = ["nosuch"]`, "bad value": `net = "x"`,
}

// A path with a space is one entry of a path list, and is told apart from two entries: policy show prints the list as a
// TOML array, and Paths reads the entries back for --json.
func TestPathListKeepsSpacesInOnePath(t *testing.T) {
	one, two := PathList("include", []string{"My Dir"}, FromRepo), PathList("include", []string{"My", "Dir"}, FromRepo)
	if one.Value != `["My Dir"]` || two.Value != `["My", "Dir"]` {
		t.Errorf("values = %s, %s", one.Value, two.Value)
	}
	odd := []string{"a\"b", `c\d`, "e\nf", "<g>&", "vendor"}
	got, ok := PathList("siblings", odd, FromRepo).Paths()
	if !ok || !slices.Equal(got, odd) {
		t.Errorf("Paths = %q, %v; want %q", got, ok, odd)
	}
	if _, ok := (Effective{"net", `["x"]`, FromDefault}).Paths(); ok {
		t.Error("a setting that is not a path list read as one")
	}
}
