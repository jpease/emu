package vm

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/sys"
)

// Docker in a Linux session VM (DECISIONS D-470 to D-476). A repo whose policy sets docker = true gets a Docker
// Engine of the agent's own: rootless dockerd, run as the agent's uid by a system unit the admin starts, in a user and
// mount namespace of rootlesskit's; its containers' network namespace is rootlesskit's, behind slirp4netns, while
// dockerd itself stays in the guest's (rootlesskit's detached network namespace). Its socket is shared into the
// session's container (which root's engine runs, D-411); the agent never holds root's engine or root in the guest, so
// the guest's own filter (D-392) still confines it, nested containers included. A repo without the key gets none of
// this. verify_docker gives a verify run the same.
//
// What the engine reaches is set here, in one place: its daemon configuration (dockerDaemonConfig), written root-owned
// before the engine starts. dockerd's own pulls and BuildKit's fetches leave from the guest's network as the agent:
// its proxy is the tunnel's guestPort, and its registry mirror the Go module proxy's read-only image route (D-430) in
// the proxy VM, which the tunnel forwards the guest's guestImageMirror to through the relay's socket when the session
// has the registry proxy (dev, and every verify run): both leave the guest only through the proxy VM (D-463).
// Nested containers reach the same proxy at nestedProxy, slirp4netns's gateway to the guest's loopback; anything else
// they send leaves through slirp4netns as the agent's own connections, which the guest's filter drops.

const (
	// guestImageMirror is the guest's end of the tunnel's forward to the image route, through the proxy VM relay's
	// socket for its port: the engine's registry mirror, and its host for the
	// other registries of the route.
	guestImageMirror = "127.0.0.1:3132"
	// guestImageMirrorPort is guestImageMirror's port, which --publish refuses (checkTunnelPorts).
	guestImageMirrorPort = 3132
	// rootlessHost is the guest's loopback as the rootless engine's containers see it: slirp4netns's gateway, with
	// rootlesskit's host-loopback forwarding on. nestedProxy is the tunnel's guestPort there.
	rootlessHost = "10.0.2.2"
	nestedProxy  = rootlessHost + ":3128"
	// dockerBridgeIP is the address of the engine's default bridge in its namespace, fixed by dockerDaemonConfig's
	// bip; dockerBridgeNet and dockerPoolNet are that bridge's network and the pool the engine takes every other
	// network from (compose's among them), so NO_PROXY can name them in advance.
	dockerBridgeIP  = "172.17.0.1"
	dockerBridgeNet = "172.17.0.0/16"
	dockerPoolNet   = "172.18.0.0/16"
	// dockerSockDir is the agent's engine's runtime directory (its XDG_RUNTIME_DIR, agent-owned, 0700) and dockerSock
	// its socket, at the same path in the guest and in the session container: a client mounts the path it reaches the
	// engine by (the Testcontainers reaper does), and the engine resolves it in the guest.
	dockerSockDir = "/run/emu-docker"
	dockerSock    = dockerSockDir + "/docker.sock"
	// dockerDataDir holds the agent's engine's data (images, containers, build cache) and its XDG data home,
	// outside HOME, which the export keeps; the clone takes it away. dockerConfigFile is its configuration,
	// root-owned, so nothing of the agent's chooses where the engine sends its traffic.
	dockerDataDir    = "/var/lib/emu-docker"
	dockerConfigFile = "/etc/emu-docker/daemon.json"
	// dockerConfigHome is the engine's XDG_CONFIG_HOME, root-owned for the same reason: the engine reads the hosts.toml
	// of a registry below it (dockerHostsScript).
	dockerConfigHome = "/etc/emu-docker/config"
	// rootlessUnit is the system unit the agent's engine runs in, as the agent's uid, with its cgroup delegated.
	rootlessUnit = "emu-docker"
	// dockerCLI and dockerPlugins are the guest's docker CLI and its plugins (compose, buildx), the versions image.env
	// pins beside the engine, and dockerCLIIn and dockerPluginsIn where a session's container gets them, read-only:
	// first on the image's PATH, and the CLI's own plugin directory under /usr/local.
	dockerCLI       = "/usr/bin/docker"
	dockerPlugins   = "/usr/libexec/docker/cli-plugins"
	dockerCLIIn     = "/usr/local/bin/docker"
	dockerPluginsIn = "/usr/local/libexec/docker/cli-plugins"
)

// guestNoProxy is the loopback, which no client sends through a proxy.
const guestNoProxy = "localhost,127.0.0.1,::1"

// dockerNoProxy is NO_PROXY in a session with Docker, in the session's container and in the containers its docker
// CLI starts: the loopback and the engine's networks, where mapped ports and compose services answer. A client that
// takes no CIDR in NO_PROXY sends a compose service's name to the proxy, which refuses it; such a stack names its
// services in its own NO_PROXY.
const dockerNoProxy = guestNoProxy + "," + dockerBridgeNet + "," + dockerPoolNet

// dockerDaemonConfig is the agent's engine's configuration for a session or verify run with Docker (D-471): the
// tunnel's guestPort as its proxy and, when mirror is set, the image route at guestImageMirror as its registry mirror
// (plain HTTP, which dockerd allows on the loopback), the default bridge and address pool fixed, and the cgroupfs
// driver. Everything that decides where the engine's traffic goes is here.
func dockerDaemonConfig(mirror bool) string {
	type pool struct {
		Base string `json:"base"`
		Size int    `json:"size"`
	}
	c := struct {
		Proxies  map[string]string `json:"proxies"`
		Mirrors  []string          `json:"registry-mirrors,omitempty"`
		BIP      string            `json:"bip"`
		Pools    []pool            `json:"default-address-pools"`
		ExecOpts []string          `json:"exec-opts"`
	}{
		Proxies: map[string]string{"http-proxy": "http://" + guestPort, "https-proxy": "http://" + guestPort, "no-proxy": guestNoProxy},
		BIP:     dockerBridgeIP + "/16",
		Pools:   []pool{{Base: dockerPoolNet, Size: 24}},
		// The agent has no systemd user manager to create its containers' scopes; the engine manages them itself, in
		// the cgroup its unit delegates to it.
		ExecOpts: []string{"native.cgroupdriver=cgroupfs"},
	}
	if mirror {
		c.Mirrors = []string{"http://" + guestImageMirror}
	}
	b, _ := json.MarshalIndent(c, "", "  ") // a struct of strings cannot fail to encode
	return string(b) + "\n"
}

// dockerHostsScript writes, for each pair of arguments NAME HOSTS, the hosts.toml that says where the engine pulls the
// images of the registry NAME from, root-owned (D-746).
const dockerHostsScript = `while [ $# -gt 1 ]; do
  /usr/bin/install -d -o root -g root -m 755 ` + dockerConfigHome + `/docker/certs.d/"$1"
  printf '%s' "$2" > ` + dockerConfigHome + `/docker/certs.d/"$1"/hosts.toml
  shift 2
done
`

// dockerEngineScript runs as root (the admin's sudo) in place of dockerReadyCommand's for a session or verify run
// with Docker: $1 the session image's guest ID, $2 the agent's engine's configuration, $3 reach or none, then
// dockerHostsScript's pairs. It starts root's engine for the session's container and checks the image is there (D-411),
// writes the agent's engine's configuration root-owned, makes its runtime and data directories the agent's, starts it
// as the agent's uid in rootlessUnit (slirp4netns, the guest's loopback reachable at rootlessHost from its containers)
// and waits for its socket. Then, from a container on that engine's default bridge, made of the guest's own bash, timeout and getent, it
// checks what a nested container reaches: no direct connection and no DNS, and with reach the session's proxy at
// nestedProxy (any status: the proxy's lists decide the rest). One ok: or FAIL: line each; exit 1 on a failure.
const dockerEngineScript = `set -e
img=$1 config=$2 reach=$3
shift 3
/usr/bin/systemctl start docker.service
[ "$(/usr/bin/docker image inspect --format '{{.Id}}' "$img")" = "$img" ]
/usr/bin/install -d -o root -g root -m 755 ` + "$(dirname " + dockerConfigFile + ")" + `
printf '%s' "$config" > ` + dockerConfigFile + `
` + dockerHostsScript + `/usr/bin/install -d -o ` + agentUser + ` -g ` + agentUser + ` -m 700 ` + dockerSockDir + ` ` + dockerDataDir + `
/usr/bin/systemd-run --quiet --unit ` + rootlessUnit + ` --uid ` + agentUser + ` --gid ` + agentUser + ` -p Delegate=yes \
  --setenv=HOME=/home/` + agentUser + ` --setenv=PATH=/usr/bin:/usr/sbin:/bin:/sbin --setenv=XDG_RUNTIME_DIR=` + dockerSockDir + ` \
  --setenv=XDG_DATA_HOME=` + dockerDataDir + `/data --setenv=XDG_CONFIG_HOME=` + dockerConfigHome + ` \
  --setenv=DOCKERD_ROOTLESS_ROOTLESSKIT_NET=slirp4netns --setenv=DOCKERD_ROOTLESS_ROOTLESSKIT_DISABLE_HOST_LOOPBACK=false \
  /usr/bin/dockerd-rootless.sh --config-file ` + dockerConfigFile + ` --data-root ` + dockerDataDir + `/engine
d() { /usr/bin/docker -H unix://` + dockerSock + ` "$@"; }
up=
for _ in $(seq 1 120); do
  if d version >/dev/null 2>&1; then up=1; break; fi
  sleep 0.25
done
if [ -z "$up" ]; then
  echo "FAIL: the agent's rootless Docker engine did not answer: $(/usr/bin/journalctl -u ` + rootlessUnit + ` -n 8 --no-pager 2>&1 | tr '\n' ' ')"
  exit 1
fi
case "$(d info --format '{{join .SecurityOptions " "}}')" in
  *rootless*) echo "ok: the agent's Docker engine runs rootless" ;;
  *) echo "FAIL: the agent's Docker engine is not rootless"; exit 1 ;;
esac
tar=$(mktemp)
libs=$(for b in /usr/bin/bash /usr/bin/timeout /usr/bin/getent; do ldd "$b"; done | grep -oE '/[^ ]+' | sort -u | sed 's|^/||')
# shellcheck disable=SC2086 # one path per word
tar -C / -chf "$tar" usr/bin/bash usr/bin/timeout usr/bin/getent etc/nsswitch.conf $libs
d import "$tar" emu-nested-check:local >/dev/null
rm -f "$tar"
set +e
d run --rm --network bridge emu-nested-check:local /usr/bin/bash -c '
PATH=/usr/bin
timeout 3 bash -c "exec 3<>/dev/tcp/1.1.1.1/443" 2>/dev/null & tcp=$!
timeout 3 getent hosts example.com >/dev/null & dns=$!
fail=0
if wait $tcp; then echo "FAIL: a nested container reached 1.1.1.1:443 directly"; fail=1; else echo "ok: no direct connection from a nested container"; fi
if wait $dns; then echo "FAIL: a nested container resolved example.com"; fail=1; else echo "ok: no DNS in a nested container"; fi
if [ "$1" = reach ]; then
  c=$(timeout 8 bash -c "exec 3<>/dev/tcp/` + rootlessHost + `/3128 && printf \"CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n\" >&3 && read -r _ c _ <&3 && echo \$c" 2>/dev/null)
  case $c in
    [1-5][0-9][0-9]) echo "ok: a nested container reaches the session'"'"'s proxy at ` + nestedProxy + ` (CONNECT $c)" ;;
    *) echo "FAIL: a nested container gets no answer from the session'"'"'s proxy at ` + nestedProxy + `"; fail=1 ;;
  esac
fi
exit $fail' emu "$reach"
rc=$?
d image rm -f emu-nested-check:local >/dev/null 2>&1
exit "$rc"`

// dockerEngineCommand is the remote command line, for the guest admin's login, of dockerEngineScript for the image's
// guest ID, with the image route as the engine's mirror when mirror is set, and the nested check of the proxy when
// reach is set (a verify run without verify_allow hosts has no proxy behind its guestPort).
func dockerEngineCommand(image string, mirror, reach bool) string {
	r := "none"
	if reach {
		r = "reach"
	}
	args := []string{"/usr/bin/sudo", "-n", "/bin/bash", "-c", dockerEngineScript, "emu", image, dockerDaemonConfig(mirror), r}
	if mirror {
		hosts := goproxy.MirrorHosts("http://" + guestImageMirror)
		for _, name := range slices.Sorted(maps.Keys(hosts)) {
			args = append(args, name, hosts[name])
		}
	}
	return "cd / && " + remoteCommand(args...)
}

// dockerGoldenProbe prints ok when the guest can run a Docker session: its sshd lets the tunnel listen on the image
// route's port (sshd -T's effective PermitListen) and it has the rootless engine. Over the admin's login.
const dockerGoldenProbe = `cd / && if /usr/bin/sudo -n /usr/sbin/sshd -T 2>/dev/null | ` +
	`/usr/bin/grep -qE '^permitlisten .*(^| |:)3132( |$)' && test -x /usr/bin/dockerd-rootless.sh; ` +
	`then echo ok; else echo old; fi`

// dockerGolden refuses a Docker session or verify run on a golden made from an image older than Docker sessions,
// before the tunnel opens: its sshd would refuse the image route's forward, which ssh reports only as a failed forward,
// and it has no rootless engine.
func (s *session) dockerGolden(ctx context.Context) error {
	var out strings.Builder
	if err := s.g.ssh(ctx, s.p.admin, dockerGoldenProbe, cmdIO{stdout: &out}); err != nil {
		return sys.Errorf("check the Linux golden for Docker sessions: %v", err)
	}
	if strings.TrimSpace(out.String()) != "ok" {
		return sys.Refuse("the Linux golden is too old for Docker sessions; make a new one\n"+
			"  no forward of port "+strconv.Itoa(guestImageMirrorPort)+", or no rootless Docker engine", "emu vm golden linux")
	}
	return nil
}

// ownershipScript runs as root before an export of a clone whose session may have had Docker: it stops the agent's
// engine with everything it runs (rootlessUnit's cgroup), then gives the agent every file under its home's top-level
// entries that is not the agent's: what nested containers wrote under their user namespace's other ids (the agent's
// subordinate ids), which the export, running as the agent, could not read or remove. A nested container may own a
// top-level entry itself (the workspace or ~/.cache made over); only root-owned ones are left as they are: root's
// installs (the policy siblings' copies), which the export leaves out. $1 is the agent's home.
const ownershipScript = `/usr/bin/systemctl stop ` + rootlessUnit + `.service >/dev/null 2>&1
shopt -s dotglob nullglob
for e in "$1"/*; do
  [ "$(stat -c %u -- "$e")" = 0 ] && continue
  find "$e" -xdev ! -user ` + agentUser + ` -exec chown -h ` + agentUser + `:` + agentUser + ` -- {} +
done
exit 0`

// ownershipCommand is ownershipScript for the layout's agent home, over the admin's login.
func (l layout) ownershipCommand() string {
	return "cd / && " + remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c", ownershipScript, "emu", l.home)
}

// dockerImagesCommand lists the agent's engine's images as "ID NAME@DIGEST" lines, over the admin's login.
const dockerImagesCommand = `cd / && /usr/bin/sudo -n /usr/bin/docker -H unix://` + dockerSock + ` image ls --no-trunc --format '{{.ID}} {{.Repository}}@{{.Digest}}'`

// pulledImages are the images of dockerImagesCommand's out that have a registry digest and are none of known,
// sanitized and sorted: what a verify run's engine pulled (D-473). An image the run built has no digest and is left
// out.
func pulledImages(out string, known []string) []string {
	var got []string
	for _, line := range strings.Split(out, "\n") {
		id, ref, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || slices.Contains(known, id) || strings.HasSuffix(ref, "@<none>") || strings.HasPrefix(ref, "<none>@") {
			continue
		}
		if r := sys.SanitizeLine(ref); !slices.Contains(got, r) {
			got = append(got, r)
		}
	}
	slices.Sort(got)
	return got
}

// containerDockerOptions are the docker run options that give a session's or verify run's container the agent's
// engine: its runtime directory with the socket at the same path, the guest's docker CLI and plugins read-only (the
// session image has none; these are the engine's own versions), and the client variables that name the engine (a
// Testcontainers library reaches the ports it maps, which rootlesskit publishes on the guest's loopback, shared with
// the container).
func containerDockerOptions() []string {
	return []string{"-v", dockerSockDir + ":" + dockerSockDir, "-v", dockerCLI + ":" + dockerCLIIn + ":ro",
		"-v", dockerPlugins + ":" + dockerPluginsIn + ":ro",
		"-e", "DOCKER_HOST=unix://" + dockerSock, "-e", "TESTCONTAINERS_HOST_OVERRIDE=127.0.0.1"}
}

// dockerClientScript runs in a session's or verify run's container, as the agent, before its command: it sets the
// docker CLI's proxies setting in ~/.docker/config.json, which the CLI gives the containers and builds it starts
// (docker run, compose, build), to nestedProxy with dockerNoProxy, keeping the rest of the file. HOME is the agent's,
// so this is a default for nested containers, not a control: they have no other way out either way. A file that is
// not a JSON object is left alone, with a note.
const dockerClientScript = `python3 - <<'EOF' || echo "emu: warning: nested containers get no proxy: cannot write ~/.docker/config.json" >&2
import json, os
p = os.path.expanduser("~/.docker/config.json")
try:
    with open(p) as f:
        c = json.load(f)
except FileNotFoundError:
    c = {}
if not isinstance(c, dict):
    raise SystemExit(1)
u = "http://` + nestedProxy + `"
c.setdefault("proxies", {})["default"] = {"httpProxy": u, "httpsProxy": u, "noProxy": "` + dockerNoProxy + `"}
os.makedirs(os.path.dirname(p), exist_ok=True)
t = p + ".emu-tmp"
with open(t, "w") as f:
    json.dump(c, f, indent=2)
os.replace(t, p)
EOF
exec "$@"`
