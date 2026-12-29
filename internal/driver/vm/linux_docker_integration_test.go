//go:build integration || vm

// Docker in a Linux session VM (D-470 to D-476) against real VMs, as the Linux VM tests run (linux_integration_test.go:
// the instance's vm_dir holds a Linux golden made from this checkout's
// vm/host/guest/linux, whose sshd lets the tunnel forward the image route's port). The dev sessions and the verify run
// pull public images of Docker Hub and ghcr.io through the image route in the instance's proxy VM (D-463, D-471), so
// the host needs the internet. A session's VM is 2 GiB (1 GiB each for the session and the engine); the verify run's
// is the instance's mem plus 1 GiB; the proxy VM beside them 2 GiB.
//
//	go test -tags vm -count=1 -timeout 30m -v ./internal/driver/vm/ -run '^TestLinuxVMDocker'
package vm

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/service"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// dockerITImage and dockerITGHCR are small public images of the two registries the image route serves (the second has an
// attestation manifest, whose referrers the engine asks for), dockerITRyuk the Testcontainers reaper, and dockerITOther an image of another registry, which the route does not serve.
const (
	dockerITImage = "busybox:1.37"
	dockerITRyuk  = "testcontainers/ryuk:0.14.0"
	dockerITGHCR  = "ghcr.io/astral-sh/uv:0.9.0"
	dockerITOther = "quay.io/prometheus/busybox:latest"
)

// dockerRepo is a committed Linux repo whose sessions get the guest's Docker engine, holding a compose file (a web
// server on a bind mount of www/ with a mapped port, and a service that writes into a bind mount of out/), a Dockerfile
// with a BuildKit cache mount, and check.sh, the checks a session runs.
func (x *vmIT) dockerRepo(name string) (repo.Path, repo.Slug) {
	t := x.t
	root, slug := x.linuxRepo(name)
	dir := root.String()
	writeFile(t, filepath.Join(dir, "compose.yaml"), `services:
  web:
    image: `+dockerITImage+`
    command: ["httpd", "-f", "-p", "8080", "-h", "/www"]
    volumes:
      - ./www:/www:ro
    ports:
      - "18080:8080"
  writer:
    image: `+dockerITImage+`
    command: ["sh", "-c", "echo from-compose > /out/written.txt && mkdir -p /out/private && echo kept > /out/private/f && chown -R 1234:1234 /out/private && chmod 700 /out/private"]
    volumes:
      - ./out:/out
  probe:
    image: `+dockerITImage+`
    command: ["sh", "/egress.sh", "web"]
    volumes:
      - ./egress.sh:/egress.sh:ro
`)
	writeFile(t, filepath.Join(dir, "egress.sh"), dockerEgressScript)
	writeFile(t, filepath.Join(dir, "www", "index.html"), "hello-from-bind\n")
	writeFile(t, filepath.Join(dir, "Dockerfile"), "FROM "+dockerITImage+"\nARG N=1\nRUN --mount=type=cache,target=/cache sh -c 'echo $N >> /cache/n; wc -l < /cache/n > /count'\n")
	writeFile(t, filepath.Join(dir, "check.sh"), dockerCheckScript)
	x.git(dir, "add", ".")
	x.git(dir, "commit", "-q", "-m", "docker fixtures")
	if x.docker == nil {
		x.docker = map[string]bool{}
	}
	x.docker[dir] = true
	return root, slug
}

// dockerEgressScript is what a nested container checks, with busybox: a compose service's name ($1, when given)
// resolves, but no external name does; no direct connection; and the proxy the docker CLI's proxies setting names
// answers CONNECT static.rust-lang.org with 200 (a dev session's list).
const dockerEgressScript = `set -u
if [ -n "${1:-}" ]; then nslookup "$1" >/dev/null 2>&1 || { echo "nested: no service DNS for $1"; exit 1; }; fi
if timeout 5 nslookup example.com >/dev/null 2>&1; then echo "nested: external DNS"; exit 1; fi
if nc -w 3 1.1.1.1 443 </dev/null >/dev/null 2>&1; then echo "nested: direct connection"; exit 1; fi
hp=${HTTPS_PROXY:-}
hp=${hp#http://}
hp=${hp%/}
[ -n "$hp" ] || { echo "nested: no proxy setting"; exit 1; }
line=$(printf 'CONNECT static.rust-lang.org:443 HTTP/1.1\r\nHost: static.rust-lang.org:443\r\n\r\n' | nc -w 5 "${hp%:*}" "${hp##*:}" | head -1)
case "$line" in *" 200 "*) ;; *) echo "nested: CONNECT static.rust-lang.org through $hp: $line"; exit 1 ;; esac
echo nested-egress-ok
`

// dockerCheckScript is what a dev session with Docker checks, with bash in the session's container: the agent's
// rootless engine's socket and client settings, and no root engine's socket; compose with a bind mount served on a
// mapped port, a service on the compose network confined to the proxy, and nested writes into the workspace (one as
// another id); a BuildKit build whose cache mount persists between builds; a Testcontainers-style start with the Ryuk
// reaper on the same-path socket, which removes the labelled container once the client's connection closes; a nested
// container on the default bridge confined to the proxy; and that neither the agent nor a privileged nested container
// is root in the guest: no sudo, a user namespace whose root is the agent's uid, the guest's /usr and /proc/1 not
// writable, the guest's network not theirs, and direct egress still dropped afterwards.
const dockerCheckScript = `set -euo pipefail
test -S /run/emu-docker/docker.sock
test "$DOCKER_HOST" = unix:///run/emu-docker/docker.sock
test "$TESTCONTAINERS_HOST_OVERRIDE" = 127.0.0.1
test ! -e /var/run/docker.sock
if sudo -n true 2>/dev/null; then echo "the agent has sudo"; exit 1; fi
docker version --format '{{.Server.Version}}'
docker info --format '{{join .SecurityOptions " "}}' | grep -q rootless
docker compose up -d --quiet-pull web
ok=
for _ in $(seq 1 30); do
  if [ "$(curl -sf --max-time 2 http://127.0.0.1:18080/index.html)" = hello-from-bind ]; then ok=1; break; fi
  sleep 1
done
test -n "$ok"
docker compose run --rm probe
docker compose run --rm writer
test "$(cat out/written.txt)" = from-compose
docker compose down
if docker pull -q ` + dockerITOther + ` >/dev/null 2>&1; then echo "pulled an image of another registry"; exit 1; fi
docker pull -q ` + dockerITGHCR + `
if docker push ` + dockerITGHCR + ` >/dev/null 2>&1; then echo "pushed to ghcr.io"; exit 1; fi
if docker pull -q registry-1.docker.io/library/` + dockerITImage + ` >/dev/null 2>&1; then echo "pulled from the registry past the image route"; exit 1; fi
if curl -s --noproxy '*' --max-time 5 -o /dev/null https://registry-1.docker.io/v2/; then echo "reached the registry directly"; exit 1; fi
c=$(curl -s -o /dev/null -w '%{http_connect}' --max-time 30 https://registry-1.docker.io/v2/ || true)
test "$c" = 403 || { echo "CONNECT registry-1.docker.io through the session's proxy: $c"; exit 1; }
docker build --progress=plain -t emu-it-cache1 . 2>&1 | tail -3
docker build --progress=plain --build-arg N=2 -t emu-it-cache2 . 2>&1 | tail -3
count=$(docker run --rm emu-it-cache2 cat /count)
test "$count" = 2 || { echo "the build cache mount counted $count"; exit 1; }
echo "nested --memory 64m: memory.max $(docker run --rm -m 64m ` + dockerITImage + ` cat /sys/fs/cgroup/memory.max 2>&1)"
docker run -d -p 8080 --name emu-it-ryuk -e RYUK_RECONNECTION_TIMEOUT=2s -v "${DOCKER_HOST#unix://}:/var/run/docker.sock" ` + dockerITRyuk + ` >/dev/null
port=$(docker port emu-it-ryuk 8080/tcp | head -1 | sed 's/.*://')
ack=
for _ in $(seq 1 30); do
  if exec 3<>"/dev/tcp/$TESTCONTAINERS_HOST_OVERRIDE/$port"; then
    printf 'label=org.testcontainers.session-id=emu-it\n' >&3 || true
    read -r -t 5 ack <&3 || true
    [ "$ack" = ACK ] && break
    exec 3>&-
  fi 2>/dev/null
  sleep 1
done
test "$ack" = ACK || { echo "no ACK from Ryuk at port $port: $(docker logs emu-it-ryuk 2>&1 | tail -5)"; exit 1; }
docker run -d --label org.testcontainers.session-id=emu-it ` + dockerITImage + ` sleep 600 >/dev/null
test -n "$(docker ps -q --filter label=org.testcontainers.session-id=emu-it)"
exec 3>&-
gone=
for _ in $(seq 1 60); do
  if [ -z "$(docker ps -aq --filter label=org.testcontainers.session-id=emu-it)" ]; then gone=1; break; fi
  sleep 1
done
test -n "$gone"
docker run --rm -v "$PWD/egress.sh:/egress.sh:ro" ` + dockerITImage + ` sh /egress.sh
map=$(docker run --rm --privileged ` + dockerITImage + ` cat /proc/self/uid_map | awk 'NR == 1 { print $1, $2, $3 }')
test "$map" = "0 1000 1" || { echo "a privileged nested container's uid map starts: $map"; exit 1; }
docker run --rm --privileged -v /:/host ` + dockerITImage + ` sh -c 'touch /host/usr/emu-escape 2>/dev/null; test ! -e /host/usr/emu-escape' ||
  { echo "a privileged nested container wrote the guest's /usr"; exit 1; }
docker run --rm --privileged --pid host ` + dockerITImage + ` sh -c '! echo -1000 2>/dev/null > /proc/1/oom_score_adj' ||
  { echo "a privileged nested container wrote the guest's /proc/1"; exit 1; }
docker run --rm --privileged --network host ` + dockerITImage + ` sh -c '! ip link add emu0 type dummy 2>/dev/null' ||
  { echo "a privileged nested container on the guest's network changed it"; exit 1; }
docker run --rm --privileged --network host ` + dockerITImage + ` sh -c '! nc -w 3 1.1.1.1 443 </dev/null >/dev/null 2>&1' ||
  { echo "a privileged nested container on the guest's network reached 1.1.1.1:443"; exit 1; }
if curl -s --noproxy '*' --max-time 5 -o /dev/null https://1.1.1.1; then echo "direct egress from the session"; exit 1; fi
echo docker-checks-passed`

// imageRouteLog is the lines of the proxy VM's Go module proxy log (its image route's requests among them) that hold
// path.
func (x *vmIT) imageRouteLog(path string) string {
	x.t.Helper()
	g, admin := x.proxyGuest()
	out, err := g.output(context.Background(), admin, remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c",
		`/usr/bin/docker logs emu-goproxy 2>&1 | grep -aF -- "$1" || true`, "emu", path))
	if err != nil {
		x.t.Fatalf("reading the proxy VM's Go module proxy log: %v", err)
	}
	return out
}

// A dev session of a repo with docker = true drives the agent's own rootless Docker engine (D-470): compose with a
// bind mount and a mapped port, a BuildKit build, a Testcontainers-style start with Ryuk's cleanup, nested containers
// confined to the session's proxy, and no way to root in the guest (dockerCheckScript); the engine's pulls go through
// emu's image route in the proxy VM (D-471), which logs them, and a pull or connection that bypasses it fails. What
// nested containers wrote into the workspace, one directory as another id that only it could read, is exported
// (D-475). An llm session's engine has no image source: a pull is refused, while a build from scratch works. A session
// of the same repo without the key has no socket. Nothing is left.
func TestLinuxVMDocker(t *testing.T) {
	x := newLinuxIT(t)
	root, slug := x.dockerRepo("docker")
	dir := root.String()
	x.mustRun(root, shell(proxy.NetDev, "bash check.sh"))
	x.noVMLeft(slug)
	if log := x.imageRouteLog("/v2/library/busybox/"); log == "" {
		t.Errorf("the proxy VM's image route logged no pull of %s", dockerITImage)
	} else {
		t.Logf("the proxy VM's image route:\n%s", log)
	}
	if log := x.imageRouteLog("/v2/astral-sh/uv/"); log == "" {
		t.Errorf("the proxy VM's image route logged no pull of %s", dockerITGHCR)
	}
	if log := x.imageRouteLog("/v2/prometheus/busybox/"); log != "" {
		t.Errorf("the engine asked the image route, which does not serve its registry, for %s:\n%s", dockerITOther, log)
	}
	if err := x.importWork(root); err != nil {
		t.Fatalf("import after compose wrote into the workspace as root: %v", err)
	}
	for f, want := range map[string]string{"out/written.txt": "from-compose", "out/private/f": "kept"} {
		if got := x.git(dir, "show", "refs/agent/"+slug.String()+"/"+workspace.WipBranch+":"+f); got != want {
			t.Errorf("imported compose output %s: %q", f, got)
		}
	}
	x.mustRun(root, shell(proxy.NetLLM, `set -e
docker info >/dev/null
! docker pull -q `+dockerITImage+` >/dev/null 2>&1
mkdir -p /tmp/b && echo x > /tmp/b/f && printf 'FROM scratch\nCOPY f /f\n' > /tmp/b/Dockerfile
docker build -q -t emu-it-scratch /tmp/b >/dev/null`))
	x.noVMLeft(slug)
	x.docker[dir] = false
	x.mustRun(root, shell(proxy.NetLLM, `set -e; test ! -e /var/run/docker.sock; test ! -e /run/docker.sock; ! command -v docker`))
	x.noVMLeft(slug)
}

// dockerRouteScript runs in a dev session with Docker, whose loopback holds the tunnel to the proxy VM's image route
// (guestImageMirror): the route answers the registry API's root and a manifest by tag, refuses every method but GET
// and HEAD (405), and every path but manifests and blobs (404): nothing pushes through it or lists the registry. A
// CONNECT to the registry host through the session's proxy gets 403 (D-430), one to static.rust-lang.org, on the dev list, 200,
// and one to GitHub 403.
var dockerRouteScript = `set -u
base=http://` + guestImageMirror + `
code() { curl -s -o /dev/null -w '%{http_code}' --noproxy '*' --max-time 30 "$@"; }
bad=0
want() { [ "$2" = "$3" ] || { echo "$1: got $2, want $3"; bad=1; }; }
want "GET /v2/" "$(code $base/v2/)" 200
want "HEAD busybox manifest by tag" "$(code -I $base/v2/library/busybox/manifests/` + strings.TrimPrefix(dockerITImage, "busybox:") + `)" 200
want "PUT manifest" "$(code -X PUT $base/v2/library/busybox/manifests/emu-it)" 405
want "POST upload" "$(code -X POST $base/v2/library/busybox/blobs/uploads/)" 405
want "DELETE manifest" "$(code -X DELETE $base/v2/library/busybox/manifests/emu-it)" 405
want "GET catalog" "$(code $base/v2/_catalog)" 404
want "GET tag list" "$(code $base/v2/library/busybox/tags/list)" 404
want "CONNECT registry" "$(curl -s -o /dev/null -w '%{http_connect}' --max-time 30 https://registry-1.docker.io/v2/ || true)" 403
want "CONNECT static.rust-lang.org" "$(curl -s -o /dev/null -w '%{http_connect}' --max-time 30 https://static.rust-lang.org/ || true)" 200
want "CONNECT github.com" "$(curl -s -o /dev/null -w '%{http_connect}' --max-time 30 https://github.com/ || true)" 403
exit $bad
`

// A dev session's view of the image route (D-430): read-only, manifests and blobs only, and no CONNECT to the registry
// past it. An llm session has no image source (no route, no mirror) and its list stops GitHub: the CONNECT gets 403.
func TestLinuxVMDockerImageRoute(t *testing.T) {
	x := newLinuxIT(t)
	root, slug := x.dockerRepo("docker-route")
	x.mustRun(root, shell(proxy.NetDev, dockerRouteScript))
	x.noVMLeft(slug)
	x.mustRun(root, shell(proxy.NetLLM, `set -u
if curl -s -o /dev/null --noproxy '*' --max-time 5 http://`+guestImageMirror+`/v2/; then echo "llm: the image route answers"; exit 1; fi
c=$(curl -s -o /dev/null -w '%{http_connect}' --max-time 30 https://github.com/ || true)
test "$c" = 403 || { echo "llm: CONNECT github.com: $c"; exit 1; }`))
	x.noVMLeft(slug)
}

// A repo's declared Redis answers on 127.0.0.1 when the session's tool starts (D-747), and runs in the agent's engine.
func TestLinuxVMDockerServices(t *testing.T) {
	x := newLinuxIT(t)
	root, slug := x.dockerRepo("docker-services")
	o := shell(proxy.NetDev, `set -eu
test "$(bash -c 'exec 3<>/dev/tcp/127.0.0.1/6379; printf "PING\r\n" >&3; read -r -t 5 l <&3; echo "$l"' | tr -d '\r')" = +PONG
test "$(docker inspect -f '{{.State.Running}}' emu-service-redis)" = true`)
	o.Services = []service.Service{{Name: "redis", Image: "redis:8", Port: 6379, Ready: "redis-cli ping"}}
	x.mustRun(root, o)
	x.noVMLeft(slug)
}

// A Docker session killed during its tool leaves a clone whose workspace holds a directory a nested container wrote
// as one of the engine's subordinate ids, which the agent cannot read; emu import's recovery boots it, gives it back to
// the agent before the export (D-475), and brings the work home: nothing is kept for want of a readable file.
func TestLinuxVMDockerKilledRecovered(t *testing.T) {
	x := newLinuxIT(t)
	root, slug := x.linuxRepo("docker-killed")
	clone := x.killedLinuxSession(root, slug, true, childDockerEnv+"=1")
	if err := x.importWork(root); err != nil {
		t.Fatal(err)
	}
	if exists(clone) {
		t.Error("recovered clone not deleted")
	}
	for f, want := range map[string]string{"left.txt": "work", "p/f": "x"} {
		if got := x.git(root.String(), "show", "refs/agent/"+slug.String()+"/"+workspace.WipBranch+":"+f); got != want {
			t.Errorf("recovered %s: %q", f, got)
		}
	}
	x.noVMLeft(slug)
}

// A verify run with verify_docker gets the agent's rootless Docker engine (D-473): a command that pulls through the
// image route and runs a container passes, the result names the image it pulled, and a commit whose command fails is
// flagged.
func TestLinuxVMDockerVerify(t *testing.T) {
	x := newLinuxIT(t)
	root, slug := x.linuxRepo("dockerverify")
	dir := root.String()
	writeFile(t, filepath.Join(dir, "ok"), "yes\n")
	x.git(dir, "add", ".")
	x.git(dir, "commit", "-q", "-m", "ok")
	state := t.TempDir()
	v := importer.Verification{Command: "test -f ok && docker run --rm " + dockerITImage + " true", Verifier: x.d, Docker: true,
		DockerMem: sys.Mem(sys.GiB), Engine: "test", Store: importer.VerifyStore(state, slug), BaseStore: importer.VerifyBaseStore(state, slug)}
	var out strings.Builder
	if err := importer.VerifyManualTo(&out, false, dir, slug, nil, nil, "", v); err != nil || !strings.Contains(out.String(), "passed") {
		t.Fatalf("a passing run: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "with Docker images busybox@sha256:") {
		t.Errorf("the result does not name the image the run pulled:\n%s", out.String())
	}
	x.git(dir, "rm", "-q", "ok")
	x.git(dir, "commit", "-q", "-m", "drop ok")
	out.Reset()
	err := importer.VerifyManualTo(&out, false, dir, slug, nil, nil, "", v)
	var exit sys.ExitError
	if !errors.As(err, &exit) || exit.Code != 1 || !strings.Contains(out.String(), "FAILED (`test -f ok") {
		t.Errorf("a failing run: %v\n%s", err, out.String())
	}
	x.noVMLeft(slug)
}
