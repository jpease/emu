package vm

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// The agent's engine's configuration (D-471) sends its pulls and fetches through the tunnel's proxy port, and names the
// image route at the tunnel's mirror port as its registry mirror only when the session forwards it; the default bridge
// and the address pool are the ones NO_PROXY names, and the cgroup driver needs no user manager.
func TestDockerDaemonConfig(t *testing.T) {
	type config struct {
		Proxies  map[string]string `json:"proxies"`
		Mirrors  []string          `json:"registry-mirrors"`
		ExecOpts []string          `json:"exec-opts"`
		BIP      string            `json:"bip"`
		Pools    []struct {
			Base string `json:"base"`
			Size int    `json:"size"`
		} `json:"default-address-pools"`
	}
	for _, mirror := range []bool{true, false} {
		var c config
		if err := json.Unmarshal([]byte(dockerDaemonConfig(mirror)), &c); err != nil {
			t.Fatalf("mirror %v: %v", mirror, err)
		}
		if c.Proxies["http-proxy"] != "http://127.0.0.1:3128" || c.Proxies["https-proxy"] != "http://127.0.0.1:3128" || c.Proxies["no-proxy"] != guestNoProxy {
			t.Errorf("mirror %v: proxies %v", mirror, c.Proxies)
		}
		want := []string(nil)
		if mirror {
			want = []string{"http://127.0.0.1:3132"}
		}
		if !slices.Equal(c.Mirrors, want) || !slices.Equal(c.ExecOpts, []string{"native.cgroupdriver=cgroupfs"}) {
			t.Errorf("mirror %v: registry-mirrors %q, exec-opts %q, want mirrors %q", mirror, c.Mirrors, c.ExecOpts, want)
		}
		if c.BIP != dockerBridgeIP+"/16" || len(c.Pools) != 1 || c.Pools[0].Base != dockerPoolNet || !strings.Contains(dockerNoProxy, dockerBridgeNet) {
			t.Errorf("mirror %v: bip %q, pools %+v", mirror, c.BIP, c.Pools)
		}
	}
}

// The engine's registry configuration is in a directory of root's, which its script fills only when the session has the
// image route: a hosts.toml for each registry registry-mirrors does not cover (D-746).
func TestDockerEngineMirrorsOtherRegistries(t *testing.T) {
	hosts := goproxy.MirrorHosts("http://127.0.0.1:3132")["ghcr.io"]
	if with := dockerEngineCommand("img", true, true); hosts == "" || !strings.Contains(with, "ghcr.io "+sys.ShellQuote(hosts)) {
		t.Errorf("the engine gets no hosts.toml for ghcr.io: %s", with)
	}
	if without := dockerEngineCommand("img", false, true); strings.Contains(without, "[host.") {
		t.Errorf("an engine without the image route gets a hosts.toml: %s", without)
	}
	// The script's own step, over a directory of the test's.
	dir := t.TempDir()
	script := strings.ReplaceAll(dockerHostsScript, dockerConfigHome, dir)
	script = strings.ReplaceAll(strings.ReplaceAll(script, " -o root -g root", ""), "/usr/bin/install", "install")
	if out, err := exec.Command("bash", "-c", "set -e\n"+script, "emu", "ghcr.io", hosts).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "docker", "certs.d", "ghcr.io", "hosts.toml")); err != nil || string(b) != hosts {
		t.Errorf("hosts.toml %q, %v", b, err)
	}
}

// A session with Docker forwards the guest's mirror port to the proxy VM relay's socket for the image route (D-471), a
// dev session and a verify run alike, so its engine's pulls leave through the proxy VM; one without forwards no such
// port, and none forwards it to a host TCP port.
func TestTunnelForwardsImageRoute(t *testing.T) {
	d := NewLinux(&config.Config{TmpDir: "/t/tmp", StateDir: "/t/state"})
	mirror := "-R " + guestImageMirror + ":/t/tmp/proxyvm/l-" + strconv.Itoa(goproxy.ImagePort) + ".sock "
	class := proxy.ClassOf(tool.ToolShell, false)
	for _, tc := range []struct {
		name string
		p    sessionPlan
		want bool
	}{
		{"dev session with Docker", sessionPlan{net: proxy.NetDev, class: class, mirror: true, docker: true}, true},
		{"verify run with Docker", sessionPlan{mirror: true, docker: true, registryOnly: true}, true},
		{"verify run with Docker and hosts", sessionPlan{mirror: true, docker: true, registryOnly: true, hosts: []proxy.Host{"a.example"}}, true},
		{"llm session with Docker", sessionPlan{net: proxy.NetLLM, class: class, docker: true}, false},
		{"session without Docker", sessionPlan{net: proxy.NetDev, class: class}, false},
	} {
		s := &session{d: d, p: tc.p, slot: slot{pool: &linuxSlots}}
		args := strings.Join(sshArgs(login{user: "agent", key: "k"}, "kh", "h", s.tunnelMode(), ""), " ")
		if got := strings.Contains(args, mirror); got != tc.want {
			t.Errorf("%s: forwards the image route %v, want %v: %s", tc.name, got, tc.want, args)
		}
		if strings.Contains(args, guestImageMirror+":127.0.0.1:") {
			t.Errorf("%s: forwards the mirror's port to a host port: %s", tc.name, args)
		}
	}
	if err := checkTunnelPorts([]int{guestImageMirrorPort}); err == nil || !strings.Contains(err.Error(), "image route") {
		t.Errorf("publishing the mirror's guest port: %v", err)
	}
}

// docker_mem sizes the VM (D-474): the engine's memory is added to the session's, as much again by default.
func TestPlanDocker(t *testing.T) {
	p := sessionPlan{size: vmSize{cpus: 2, memGB: 6}}
	p.planDocker(nil, true)
	if !p.docker || !p.mirror || p.dockerGB != 6 || p.size.memGB != 12 || p.size.cpus != 2 {
		t.Errorf("default: %+v", p)
	}
	m := sys.Mem(2*sys.GiB + 1)
	p = sessionPlan{size: vmSize{cpus: 2, memGB: 4}}
	p.planDocker(&m, false)
	if p.mirror || p.dockerGB != 3 || p.size.memGB != 7 {
		t.Errorf("docker_mem just over 2 GiB: %+v", p)
	}
}

// A session with Docker tells the tool its own memory in EMU_MEM_BYTES, not the VM's, which holds the engine's too.
func TestSessionPlanDockerMemEnv(t *testing.T) {
	r := newRig(t)
	r.seed()
	o := r.opts()
	m := sys.Mem(4 * sys.GiB)
	o.Docker, o.DockerMem = true, &m
	p, err := r.d.sessionPlan(context.Background(), driver.Session{Opts: o, Slug: r.slug})
	if err != nil {
		t.Fatal(err)
	}
	if want := "EMU_MEM_BYTES=" + strconv.FormatInt(int64(16*sys.GiB), 10); !slices.Contains(p.env, want) {
		t.Errorf("env %q; want %s", p.env, want)
	}
	if p.size.memGB != 20 {
		t.Errorf("VM memory %d GiB; want the session's 16 and the engine's 4", p.size.memGB)
	}
}

// The ownership fix (D-475) walks every top-level entry of the agent's home but root's: one a nested container made
// over to a subordinate id (the workspace, ~/.cache) is walked too. stat and find are stand-ins that report the
// entries' owners and record what is walked; the engine's stop is left out.
func TestOwnershipScriptSelection(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	home, bin := filepath.Join(dir, "home"), filepath.Join(dir, "bin")
	owners := map[string]string{"work": "100999", ".cache": "1000", ".config": "1000", "sibling": "0"}
	for name, uid := range owners {
		writeFile(t, filepath.Join(home, name, "f"), "")
		writeFile(t, filepath.Join(dir, "uid", name), uid)
	}
	walked := filepath.Join(dir, "walked")
	stub := func(name, body string) {
		writeFile(t, filepath.Join(bin, name), "#!/bin/sh\n"+body+"\n")
		if err := os.Chmod(filepath.Join(bin, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stub("stat", `cat "`+dir+`/uid/$(basename "$4")"`) // stat -c %u -- PATH
	stub("find", `basename "$1" >>"`+walked+`"`)       // find PATH -xdev ...
	script := strings.Replace(ownershipScript, "/usr/bin/systemctl", "true", 1)
	if script == ownershipScript {
		t.Fatal("the script no longer stops the engine with /usr/bin/systemctl")
	}
	cmd := exec.Command("bash", "-c", script, "emu", home)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, err := os.ReadFile(walked)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Fields(string(b))
	slices.Sort(got)
	if want := []string{".cache", ".config", "work"}; !slices.Equal(got, want) {
		t.Errorf("walked %q; want %q (every entry but root's)", got, want)
	}
}

// The session's container gets the agent's engine only with Docker: its runtime directory with the socket at the same
// path, the guest's CLI and plugins read-only, the client variables, and the engine's networks in NO_PROXY; and its
// command runs after the CLI's proxies setting is written. Without Docker it gets none of these (D-411); root's
// engine's socket it never gets.
func TestContainerOptionsDocker(t *testing.T) {
	l := &linuxLayout
	r := containerRun{image: testImageID("2"), shm: sys.Mem(sys.GiB), cpus: 2, docker: true}
	joined := " " + strings.Join(l.containerOptions(r), " ") + " "
	for _, want := range []string{"-v /run/emu-docker:/run/emu-docker ", "-v " + dockerCLI + ":" + dockerCLIIn + ":ro ",
		"-v " + dockerPlugins + ":" + dockerPluginsIn + ":ro ", "-e DOCKER_HOST=unix:///run/emu-docker/docker.sock ",
		"-e TESTCONTAINERS_HOST_OVERRIDE=127.0.0.1 ", "-e NO_PROXY=" + dockerNoProxy + " ", "--cap-drop ALL ", "--user 1000:1000 "} {
		if !strings.Contains(joined, " "+want) {
			t.Errorf("options lack %q:%s", want, joined)
		}
	}
	if strings.Contains(joined, "--privileged") || strings.Contains(joined, "--group-add") || strings.Contains(joined, "/var/run/docker.sock") {
		t.Errorf("options widen the container:%s", joined)
	}
	r.docker = false
	if plain := strings.Join(l.containerOptions(r), " "); strings.Contains(plain, "docker") || strings.Contains(plain, "DOCKER_HOST") || strings.Contains(plain, dockerPoolNet) {
		t.Errorf("a session without Docker: %s", plain)
	}
	cmd := l.containerCommand(containerRun{image: testImageID("2"), docker: true}, []string{"true"})
	if !strings.Contains(cmd, sys.ShellQuote(dockerClientScript)) || strings.Contains(l.containerCommand(containerRun{image: testImageID("2")}, []string{"true"}), "config.json") {
		t.Errorf("the client setup runs only with Docker: %s", cmd)
	}
}

// dockerClientScript sets the CLI's proxies for the containers it starts, keeps the rest of an existing config.json,
// leaves a file that is not a JSON object alone, and runs the command either way.
func TestDockerClientScript(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	run := func() string {
		out, err := exec.Command("/bin/bash", "-c", dockerClientScript, "emu", "/bin/echo", "ran").CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := filepath.Join(home, ".docker", "config.json")
	writeFile(t, cfg, `{"auths": {}, "currentContext": "x", "proxies": {"other": {"httpProxy": "y"}}}`)
	if out := run(); out != "ran\n" {
		t.Errorf("output %q", out)
	}
	var c map[string]any
	b, err := os.ReadFile(cfg)
	if err != nil || json.Unmarshal(b, &c) != nil {
		t.Fatalf("config.json: %v\n%s", err, b)
	}
	proxies, _ := c["proxies"].(map[string]any)
	def, _ := proxies["default"].(map[string]any)
	if c["currentContext"] != "x" || proxies["other"] == nil || def["httpsProxy"] != "http://"+nestedProxy || def["noProxy"] != dockerNoProxy {
		t.Errorf("config.json: %s", b)
	}
	writeFile(t, cfg, `[1]`)
	if out := run(); !strings.Contains(out, "nested containers get no proxy") || !strings.HasSuffix(out, "ran\n") {
		t.Errorf("a config.json that is not an object: %q", out)
	}
	if b, _ := os.ReadFile(cfg); string(b) != `[1]` {
		t.Errorf("a config.json that is not an object was changed: %s", b)
	}
}

// pulledImages names what a verify run's engine pulled: images with a registry digest that are not the session
// images emu loaded, each once, sanitized and sorted; a built image (no digest) is left out.
func TestPulledImages(t *testing.T) {
	session := testImageID("a")
	out := strings.Join([]string{
		session + " emu-it.emu@<none>",
		testImageID("b") + " busybox@sha256:" + strings.Repeat("1", 64),
		testImageID("b") + " busybox@sha256:" + strings.Repeat("1", 64),
		testImageID("c") + " postgres@sha256:" + strings.Repeat("2", 64),
		testImageID("d") + " built@<none>",
		testImageID("e") + " <none>@<none>",
		testImageID("f") + " evil\x1b[2Jname@sha256:" + strings.Repeat("3", 64),
		"",
	}, "\n")
	got := pulledImages(out, []string{session})
	want := []string{"busybox@sha256:" + strings.Repeat("1", 64), sys.SanitizeLine("evil\x1b[2Jname@sha256:" + strings.Repeat("3", 64)),
		"postgres@sha256:" + strings.Repeat("2", 64)}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("pulled %q, want %q", got, want)
	}
}
