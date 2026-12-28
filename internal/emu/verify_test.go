package emu

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/wsscript"
)

// The macOS VM route runs the verify command in a clone of its golden (its own package tests how); on a host where
// the route is not set up, its driver says the command was not run, why, and which command to try, and runs nothing.
func TestVerifyNotRunOnAnUnsetUpMacOSVM(t *testing.T) {
	t.Parallel()
	job := importer.VerifyJob{Commit: strings.Repeat("a", 40), Command: "just check-repo"}
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	// Without the key the driver would use the host's own images.
	if err := os.WriteFile(filepath.Join(c.ConfigDir, policy.PolicyFile), []byte("vm_dir = \""+t.TempDir()+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := vm.New(c).Verify(context.Background(), job)
	if r.Ran || r.Flags() || r.Commit != job.Commit || r.Command != job.Command ||
		!strings.Contains(r.Reason, "the macOS VM route is not set up") || !strings.Contains(r.Reason, "try: emu vm doctor") {
		t.Errorf("%+v", r)
	}
}

// emu import's verification comes from the host policy only: the repo's verify and image keys, its cpus and mem as
// the exporting backend would give its sessions, the results file under the state directory, and that backend.
func TestImportVerification(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	text := "cpus = 5\n[repo.\"/\"]\nverify = \"just check-repo\"\nimage = \"web-test\"\nmem = \"3g\"\nbase = \"trunk\"\nmin_free = \"30g\"\n"
	if err := os.WriteFile(filepath.Join(cfg, policy.PolicyFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadPolicy(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := &config.Config{ConfigDir: cfg, StateDir: "/state"}
	slug := repopkg.Slug{S: "r-1"}
	d := dockerdriver.Driver{Config: c}
	v, err := importVerification(c, p, "/", slug, d)
	if err != nil {
		t.Fatal(err)
	}
	if v.Command != "just check-repo" || v.Image != "web-test" || v.CPUs != "5" || v.Mem.String() != "3g" || v.MinFree.String() != "30g" ||
		v.Store != "/state/verify/r-1.json" || v.BaseStore != "/state/verify/base/r-1.json" || v.Trunk != "trunk" || v.Verifier != driver.Driver(d) {
		t.Errorf("verification = %+v", v)
	}
	if other := verificationOf(c, p, "/other", slug); other.Command != "" || other.Image != "" {
		t.Errorf("another repo got the verify command: %+v", other)
	}
}

// Verification carries the inputs a session of the repo gets from the host policy (include, env, siblings, base, shm),
// checked against the host as emu run checks them, and keys its stored results by all of them: review, which checks
// nothing on the host, computes the same key as import, and a changed input changes it. An include path the host
// lacks leaves the run unready, with the reason.
func TestVerificationCarriesSessionInputs(t *testing.T) {
	t.Parallel()
	repoDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repoDir, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	load := func(extra string) *policy.Policy {
		cfg := t.TempDir()
		text := "[repo.\"" + repoDir + "\"]\nverify = \"just check\"\nimage = \"web-test\"\nbase = \"main\"\nshm = \"2g\"\n" + extra +
			"[repo.\"" + repoDir + "\".env]\nDATABASE_URL = \"postgres://t\"\n"
		if err := os.WriteFile(filepath.Join(cfg, policy.PolicyFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := policy.LoadPolicy(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	slug := repopkg.Slug{S: "r-1"}
	d := dockerdriver.Driver{Config: c}

	p := load("include = [\"vendor\"]\n")
	v, err := importVerification(c, p, repoDir, slug, d)
	if err != nil {
		t.Fatal(err)
	}
	if v.Unready != "" || len(v.Include) != 1 || v.Include[0].String() != "vendor" || !slices.Equal(v.IncludeRels, []string{"vendor"}) ||
		!slices.Equal(v.Env, []string{"DATABASE_URL=postgres://t"}) || v.Trunk != "main" || v.Shm.String() != "2g" {
		t.Errorf("verification = %+v", v)
	}
	if r := verificationOf(c, p, repoDir, slug); r.Key() != v.Key() {
		t.Errorf("review's key %s differs from import's %s", r.Key(), v.Key())
	}
	for name, extra := range map[string]string{"no include": "", "another include": "include = [\"vendor\", \"extra\"]\n"} {
		if other := verificationOf(c, load(extra), repoDir, slug); other.Key() == v.Key() {
			t.Errorf("%s: the key did not change", name)
		}
	}
	// verify_timeout and verify_allow (D-191) reach the run and key it.
	allow := verificationOf(c, load("include = [\"vendor\"]\nverify_timeout = \"90m\"\nverify_allow = [\"cdn.example.com\"]\n"), repoDir, slug)
	if allow.Timeout != 90*time.Minute || !slices.Equal(allow.Hosts, []string{"cdn.example.com"}) || allow.Key() == v.Key() {
		t.Errorf("verify_timeout and verify_allow: %v %q, key changed %v", allow.Timeout, allow.Hosts, allow.Key() != v.Key())
	}

	missing := load("include = [\"nowhere\"]\n")
	u, err := importVerification(c, missing, repoDir, slug, d)
	if err != nil || u.Unready == "" || !strings.Contains(u.Unready, "nowhere") {
		t.Errorf("a missing include path: %+v, %v", u, err)
	}
}

// A session of a repo whose policy sets verify gets emu-verify in its context directory, executable, with the command,
// its time limit in seconds (the default without verify_timeout, D-191), the policy include paths (not --include,
// which emu import's run lacks), the base and the command's environment read-only beside it; one without verify gets
// none of them.
func TestStageVerify(t *testing.T) {
	t.Parallel()
	registry := dockerdriver.Driver{}.RegistryURL()
	dir := t.TempDir()
	if err := stageVerify(dir, registry, &driver.RunOptions{RepoInclude: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("no verify, yet staged %v", ents)
	}
	base := repopkg.BranchName{Name: "main"}
	o := &driver.RunOptions{Verify: "just test", RepoInclude: []string{"vendor", "a b"}, Include: []string{"flag"}, Base: &base}
	if err := stageVerify(dir, registry, o); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]struct {
		body string
		mode os.FileMode
	}{
		wsscript.VerifyExe: {wsscript.VerifySessionScript, 0o555}, wsscript.VerifyCommandFile: {"just test", 0o444},
		wsscript.VerifyTimeoutFile: {"1800", 0o444},
		wsscript.VerifyEnvFile:     {strings.Join(driver.SessionVerifyEnv(o, registry), "\n") + "\n", 0o444},
		wsscript.VerifyIncludeFile: {"vendor\x00a b\x00", 0o444}, wsscript.VerifyBaseFile: {"main", 0o444},
	} {
		p := filepath.Join(dir, name)
		got, err := os.ReadFile(p)
		st, serr := os.Stat(p)
		if err != nil || serr != nil || string(got) != want.body || st.Mode().Perm() != want.mode {
			t.Errorf("%s: %v %v %q %v", name, err, serr, got, st)
		}
	}
	for _, o := range []*driver.RunOptions{{Verify: "x", Net: proxy.NetLLM}, {Verify: "x", Net: proxy.NetLLM, LLMRegistry: true}, {Verify: "x", Net: proxy.NetDev}} {
		d := t.TempDir()
		if err := stageVerify(d, registry, o); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(d, wsscript.VerifyNoRegistryFile)); (err == nil) == o.HasRegistry() {
			t.Errorf("%s, llm_registry %v: the no-registry file: %v", o.Net, o.LLMRegistry, err)
		}
	}
	raised := t.TempDir()
	if err := stageVerify(raised, registry, &driver.RunOptions{Verify: "just test", VerifyTimeout: 2 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(raised, wsscript.VerifyTimeoutFile)); err != nil || string(got) != "7200" {
		t.Errorf("with verify_timeout 2h: %q, %v", got, err)
	}
}

// verify_docker (D-360) keys the run's stored results and, on the container and macOS VM routes, leaves the run
// unready with the refusal naming the precondition: emu import and emu verify report the run as not run and run
// nothing. The Linux VM route runs it (D-470, D-473). A repo without it keeps its key.
func TestImportVerificationDockerRefused(t *testing.T) {
	t.Parallel()
	load := func(table string) *policy.Policy {
		cfg := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfg, policy.PolicyFile), []byte("[repo.\"/\"]\nverify = \"just test\"\n"+table), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := policy.LoadPolicy(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	c := &config.Config{ConfigDir: t.TempDir(), StateDir: t.TempDir(), TmpDir: t.TempDir()}
	slug := repopkg.Slug{S: "r-1"}
	plain, withDocker := load(""), load("verify_docker = true\n")
	for _, d := range []driver.Driver{dockerdriver.Driver{Config: c}, vm.New(c)} {
		v, err := importVerification(c, withDocker, "/", slug, d)
		want := policy.DockerRefusal("verify_docker", false, d.Kind()).Error()
		if err != nil || !v.Docker || v.Unready != want || !strings.Contains(v.Unready, "remove verify_docker") {
			t.Errorf("%s: unready %q, docker %v, err %v; want %q", d.Kind(), v.Unready, v.Docker, err, want)
		}
		if u, err := importVerification(c, plain, "/", slug, d); err != nil || u.Unready != "" || u.Docker {
			t.Errorf("%s without verify_docker: unready %q, docker %v, err %v", d.Kind(), u.Unready, u.Docker, err)
		}
	}
	if verificationOf(c, withDocker, "/", slug).Key() == verificationOf(c, plain, "/", slug).Key() {
		t.Error("verify_docker does not change the key, so a result stored without an engine would be reused")
	}
	if v, err := importVerification(c, withDocker, "/", slug, vm.NewLinux(c)); err != nil || v.Unready != "" || !v.Docker || v.Engine == "" {
		t.Errorf("the Linux VM route: unready %q, docker %v, engine %q, err %v", v.Unready, v.Docker, v.Engine, err)
	}
	withRedis := load("verify_docker = true\n[repo.\"/\".services.redis]\nimage = \"redis:7\"\nport = 6379\n")
	if v := verificationOf(c, withRedis, "/", slug); len(v.Services) != 1 || v.Key() == verificationOf(c, withDocker, "/", slug).Key() {
		t.Errorf("services %+v: a declared service must reach the run and change the key", v.Services)
	}
	other := verificationOf(c, withDocker, "/", slug)
	other.Engine = "0000000000000000"
	if other.Key() == verificationOf(c, withDocker, "/", slug).Key() {
		t.Error("the engine's sources do not change the key, so a result stored by another engine would be reused")
	}
}
