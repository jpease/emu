package docker

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func verifyJob() importer.VerifyJob {
	return importer.VerifyJob{Repo: "/host/repo", Slug: repo.SlugFor("/host/repo"), Ref: "refs/agent/s/feat", Branch: "feat",
		Commit: strings.Repeat("c", 40), Command: "just check-repo", Image: "web-test", CPUs: "2", Mem: sys.Mem(4 * sys.GiB), Shm: sys.Mem(sys.GiB)}
}

// The verify container is export's profile with a session's caps: its own network (whose only other member is the
// registry proxy), every hardening flag, the repo's session image, and nothing of the host. The tree arrives as a
// bundle on stdin; no bind mount, no session's HOME or workspace volume, no provider key and no web proxy reaches it. Its
// environment is LANG, EMU_VERIFY and a dev session's registry settings plus Hex's and rustup's mirrors (D-181).
func TestVerifyArgs(t *testing.T) {
	job := verifyJob()
	image := sessionImage("emu:latest", job.Image)
	args := verifyArgs(job, "emu-verify-x", image, "emu-verify-x-vnet", Deadline{Unix: 1795000000}, cpuPlan{}, nil)
	at := slices.Index(args, image)
	if image != "emu-web-test:latest" || at < 0 {
		t.Fatalf("image %q not in %q", image, args)
	}
	opts, cmd := args[:at], args[at:]
	joined := "\x00" + strings.Join(opts, "\x00") + "\x00"
	for _, want := range [][]string{
		{"run", "--rm", "-i"},
		{"--network", "emu-verify-x-vnet"},
		{"--cpus", "2"}, {"--shm-size", "1024m"}, {"--memory", "4096m"}, {"--memory-swap", "4096m"}, {"--pids-limit", "2048"},
		HardenArgs(),
		{"--mount", "type=volume,destination=/work"},
		{"--mount", "type=volume,destination=/home/agent"},
		{"--label", deadlineLabel + "=1795000000"},
		{"--label", slugLabel(job.Slug)},
	} {
		if !strings.Contains(joined, "\x00"+strings.Join(want, "\x00")+"\x00") {
			t.Errorf("verify container lacks %q: %q", want, opts)
		}
	}
	var env []string
	for i, a := range opts {
		switch {
		case a == "-v" || a == "--volume" || strings.HasPrefix(a, "--volume="):
			t.Errorf("verify container mounts %q", opts[i+1])
		case strings.Contains(a, "source=") || strings.Contains(a, "src=") || strings.Contains(a, "type=bind"):
			t.Errorf("verify container mounts a host path: %q", a)
		case strings.Contains(a, "emu-ws-") || strings.Contains(a, "emu-home-"):
			t.Errorf("verify container gets a session volume: %q", a)
		case a == "-e":
			env = append(env, opts[i+1])
		case a == "--env" || a == "--env-file" || a == "--privileged" || a == "--cap-add" || a == "--add-host" || a == "--dns":
			t.Errorf("verify container gets %s", a)
		}
	}
	const p = "http://emu-goproxy:3150"
	if want := []string{"LANG=C.UTF-8", "EMU_VERIFY=1",
		"GOPROXY=" + p + ",direct", "npm_config_registry=" + p + "/npm/", "pnpm_config_registry=" + p + "/npm/", "npm_config_audit=false",
		"YARN_NPM_REGISTRY_SERVER=" + p + "/npm", "YARN_UNSAFE_HTTP_WHITELIST=emu-goproxy", "BUN_CONFIG_REGISTRY=" + p + "/npm/",
		"PIP_INDEX_URL=" + p + "/pypi/simple/", "PIP_TRUSTED_HOST=emu-goproxy:3150", "UV_DEFAULT_INDEX=" + p + "/pypi/simple/",
		"HEX_MIRROR=" + p + "/hex", "EMU_REGISTRY_URL=" + p, "MVNW_REPOURL=" + p + "/maven/central", "RUSTUP_DIST_SERVER=" + p + "/rustup"}; !slices.Equal(env, want) {
		t.Errorf("verify environment = %q\nwant %q", env, want)
	}
	for _, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); strings.Contains(strings.ToLower(name), "proxy") && name != "GOPROXY" {
			t.Errorf("verify container gets a web proxy: %q", kv)
		}
	}
	if want := []string{image, "bash", "-c", driver.VerifyScript, "emu", "refs/agent/s/feat", "feat", job.Commit, "just check-repo", "", "", strconv.Itoa(importer.ReportMax + 1)}; !slices.Equal(cmd, want) {
		t.Errorf("command = %q, want %q", cmd, want)
	}
	// The policy's report path is the script's sixth argument, and only the policy sets it.
	job.Report = importer.ReportSpec{Format: "junit", Path: "build/junit.xml"}
	if got := driver.VerifyScriptArgs(job); got[6] != "build/junit.xml" || got[7] != strconv.Itoa(importer.ReportMax+1) {
		t.Errorf("script arguments = %q", got)
	}
}

// The repo's [repo.env] table comes first and replaces a registry setting it names, as in a session; the rest stay.
func TestVerifyArgsPolicyEnvWins(t *testing.T) {
	job := verifyJob()
	job.Env = []string{"FOO=bar", "HEX_MIRROR=https://hex.example.com", "UV_DEFAULT_INDEX=https://pypi.example.com/simple/"}
	args := verifyArgs(job, "emu-verify-x", "emu:latest", "emu-verify-x-vnet", Deadline{Unix: 1795000000}, cpuPlan{}, nil)
	var env []string
	for i, a := range args {
		if a == "-e" {
			env = append(env, args[i+1])
		}
	}
	count := func(prefix string) int {
		return len(slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return !strings.HasPrefix(kv, prefix) }))
	}
	if !slices.Equal(env[2:5], job.Env) || count("HEX_MIRROR=") != 1 || count("UV_DEFAULT_INDEX=") != 1 ||
		!slices.Contains(env, "RUSTUP_DIST_SERVER=http://emu-goproxy:3150/rustup") || !slices.Contains(env, "PIP_INDEX_URL=http://emu-goproxy:3150/pypi/simple/") {
		t.Errorf("verify environment = %q", env)
	}
}

// A job with verify_allow hosts (D-191) also gets a dev session's web proxy settings, naming the proxy on its network's
// dev listener, with the registry proxy and the proxy itself reached directly; the registry settings are unchanged.
func TestVerifyArgsWithHosts(t *testing.T) {
	job := verifyJob()
	job.Hosts = []string{"cdn.example.com"}
	args := verifyArgs(job, "emu-verify-x", "emu:latest", "emu-verify-x-vhnet", Deadline{Unix: 1795000000}, cpuPlan{}, nil)
	var env []string
	for i, a := range args {
		if a == "-e" {
			env = append(env, args[i+1])
		}
	}
	for _, want := range []string{"HTTPS_PROXY=http://emu-proxy:3129", "https_proxy=http://emu-proxy:3129", "HTTP_PROXY=http://emu-proxy:3129",
		"ALL_PROXY=http://emu-proxy:3129", "NO_PROXY=localhost,127.0.0.1,::1,emu-proxy,emu-goproxy", "NODE_USE_ENV_PROXY=1",
		"GOPROXY=http://emu-goproxy:3150,direct", "HEX_MIRROR=http://emu-goproxy:3150/hex"} {
		if !slices.Contains(env, want) {
			t.Errorf("verify environment lacks %q: %q", want, env)
		}
	}
	if !slices.Contains(args, "emu-verify-x-vhnet") {
		t.Errorf("verify container is not on its network: %q", args)
	}
}

// A failed verify run's dependency fetches are counted from the registry proxy's log: only the 5xx answers to a
// client on the run's own network, whatever any other client got.
func TestCountFetchErrors(t *testing.T) {
	subnet := netip.MustParsePrefix("172.30.180.16/28")
	log := strings.Join([]string{
		"2026/12/12 10:00:00 172.30.180.18 GET /npm/left-pad 200",
		"2026/12/12 10:00:01 172.30.180.18 GET /hex/tarballs/plug-1.0.0.tar 502",
		"2026/12/12 10:00:01 172.30.180.18 GET /rustup/dist/channel-rust-1.80.0.toml 503",
		"2026/12/12 10:00:02 172.30.180.18 GET /npm/no-such-package 404",
		"2026/12/12 10:00:02 172.30.180.18 PUT /npm/left-pad 405",
		"2026/12/12 10:00:03 172.30.128.18 GET /pypi/simple/requests/ 502", // a session's
		"2026/12/12 10:00:03 172.30.180.40 GET /pypi/simple/requests/ 502", // another verify run's
		"2026/12/12 10:00:04 - GET /x 502",
		"2026/12/12 10:00:04 GET /x 502", // a log line of the older format: no client
		"2026/12/12 10:00:05 172.30.180.18 GET /crates/dl/serde/1.0.0/download 502",
		"emu-goproxy: listening on :3150",
		"",
	}, "\n")
	if n := countFetchErrors(log, subnet); n != 3 {
		t.Errorf("countFetchErrors = %d, want 3", n)
	}
	if n := countFetchErrors("", subnet); n != 0 {
		t.Errorf("empty log: %d", n)
	}
}

// The history a verify run starts from is mounted read-only at /seed, and nothing else of the host is.
func TestVerifyMountsTheSeedReadOnly(t *testing.T) {
	job := verifyJob()
	job.Seed = importer.VerifySeed{Dir: t.TempDir(), Tips: []string{strings.Repeat("a", 40)}}
	d := Driver{Config: &config.Config{}}
	mounts, release, err := d.verifyMounts(context.Background(), job, t.TempDir())
	defer release()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-v", job.Seed.Dir + ":/seed:ro"}; !slices.Equal(mounts, want) {
		t.Errorf("mounts = %q, want %q", mounts, want)
	}
}

// A verify run is bounded by min_free as a session is: the container carries the floor for emu reap, and one that
// takes Docker's disk below it is killed and reported as not run.
func TestVerifyStopsAtTheFloor(t *testing.T) {
	// The container runs until docker kill, and for 20 s at most.
	dir, child := inFakeDocker(t, `case "$1" in
run) i=0; while [ ! -e "$dir/killed" ] && [ $i -lt 200 ]; do sleep 0.1; i=$((i+1)); done; exit 137;;
kill) : > "$dir/killed";;
esac`)
	if !child {
		if calls, _ := os.ReadFile(filepath.Join(dir, "calls")); !strings.Contains(string(calls), "kill emu-verify-x") {
			t.Errorf("no docker kill of the run: %q", calls)
		}
		return
	}
	job := verifyJob()
	job.MinFree = 10 * sys.GiB
	job.Seed = importer.VerifySeed{Tips: []string{job.Commit}} // the seed holds the commit: no bundle
	args := verifyArgs(job, "emu-verify-x", "img", "emu-verify-x-vnet", Deadline{Unix: 1795000000}, cpuPlan{}, nil)
	if !hasPair(args, "--label", minFreeLabel+"=10737418240") {
		t.Errorf("no floor label for emu reap in %q", args)
	}
	disk := sys.DiskProbe{Where: "Docker's disk", Free: func() (sys.Size, error) { return sys.GiB, nil }}
	r := runVerifyContainer(context.Background(), job, disk, "img", "emu-verify-x", args)
	if r.Ran || !strings.Contains(r.Reason, "min_free") {
		t.Errorf("result = %+v, want not run for min_free", r)
	}
}
