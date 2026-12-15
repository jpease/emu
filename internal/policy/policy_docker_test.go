package policy

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// docker, verify_docker and docker_mem are per repo (D-360): emu run and import read them for that repo alone, and
// policy show lists them, each switch marked refused off the Linux VM route (D-470), and docker_mem with its default,
// the sessions' mem, when unset.
func TestPolicyDocker(t *testing.T) {
	p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\ndocker = true\nverify = \"just test\"\nverify_docker = true\ndocker_mem = \"4096m\"\n"+
		"[repo.\"/v\"]\nverify = \"just test\"\nverify_docker = true\n[repo.\"/off\"]\ndocker = false\n")
	if err != nil {
		t.Fatal(err)
	}
	var o driver.RunOptions
	p.Apply(&o, "/r", driver.Defaults{})
	if !o.Docker || !p.Repo("/r").VerifyDocker {
		t.Errorf("/r: docker %v, verify_docker %v", o.Docker, p.Repo("/r").VerifyDocker)
	}
	if o.DockerMem == nil || *o.DockerMem != sys.Mem(4*sys.GiB) || p.Repo("/r").DockerMem == nil || *p.Repo("/r").DockerMem != sys.Mem(4*sys.GiB) {
		t.Errorf("/r: docker_mem %v (session), %v (verify)", o.DockerMem, p.Repo("/r").DockerMem)
	}
	want := []Effective{{"docker", "true" + dockerRefused, FromRepo}, {"verify_docker", "true" + dockerRefused, FromRepo},
		{"docker_mem", "4g", FromRepo}}
	if got := p.DockerSettings("/r", sys.Mem(6*sys.GiB), workspace.KindContainer); !slices.Equal(got, want) {
		t.Errorf("policy show = %+v, want %+v", got, want)
	}
	// The Linux VM route serves both switches, so policy show does not mark them refused there.
	want = []Effective{{"docker", "true", FromRepo}, {"verify_docker", "true", FromRepo}, {"docker_mem", "4g", FromRepo}}
	if got := p.DockerSettings("/r", sys.Mem(6*sys.GiB), workspace.KindLinuxVM); !slices.Equal(got, want) {
		t.Errorf("policy show on the Linux VM route = %+v, want %+v", got, want)
	}
	// verify_docker needs verify, not docker; docker_mem defaults to the sessions' mem.
	var v driver.RunOptions
	p.Apply(&v, "/v", driver.Defaults{})
	want = []Effective{{"verify_docker", "true" + dockerRefused, FromRepo}, {"docker_mem", "6g (as mem)", FromDefault}}
	if got := p.DockerSettings("/v", sys.Mem(6*sys.GiB), workspace.KindMacOS); v.Docker || !p.Repo("/v").VerifyDocker || !slices.Equal(got, want) {
		t.Errorf("/v: docker %v, verify_docker %v, policy show %+v, want %+v", v.Docker, p.Repo("/v").VerifyDocker, got, want)
	}
	for _, root := range []string{"/off", "/elsewhere"} {
		var other driver.RunOptions
		p.Apply(&other, root, driver.Defaults{})
		if shown := p.DockerSettings(root, sys.Mem(6*sys.GiB), workspace.KindLinuxVM); other.Docker || p.Repo(root).VerifyDocker || shown != nil {
			t.Errorf("%s: docker %v, verify_docker %v, shown %+v", root, other.Docker, p.Repo(root).VerifyDocker, shown)
		}
	}
	// route = "container" pins the route that has a Docker engine; it goes with both switches.
	if _, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nroute = \"container\"\ndocker = true\nverify = \"x\"\nverify_docker = true\n"); err != nil {
		t.Errorf("route = container with docker: %v", err)
	}
}

func TestPolicyDockerRejects(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		// Placement: a global switch would give every repo's sessions an engine.
		{"global docker", `docker = true`, "docker: only allowed inside a [repo"},
		{"global verify_docker", `verify_docker = true`, "verify_docker: only allowed inside a [repo"},
		{"global docker_mem", `docker_mem = "4g"`, "docker_mem: only allowed inside a [repo"},
		{"global false", `docker = false`, "docker: only allowed inside a [repo"},
		{"not a boolean", "[repo.\"/r\"]\ndocker = \"yes\"", "docker"},
		{"verify_docker without verify", "[repo.\"/r\"]\nverify_docker = true", "verify_docker: needs verify"},
		{"docker_mem alone", "[repo.\"/r\"]\ndocker_mem = \"4g\"", "docker_mem: needs docker = true or verify_docker = true"},
		{"docker_mem with docker off", "[repo.\"/r\"]\ndocker = false\ndocker_mem = \"4g\"", "docker_mem: needs docker = true"},
		{"docker_mem not a size", "[repo.\"/r\"]\ndocker = true\ndocker_mem = \"lots\"", `docker_mem: "lots" is not a size`},
		{"docker_mem zero", "[repo.\"/r\"]\ndocker = true\ndocker_mem = \"0\"", `docker_mem: "0" is not a size`},
		// The macOS VM route has no Docker engine to give a session or a verify run.
		{"docker on the macOS route", "[repo.\"/r\"]\nroute = \"macos\"\ndocker = true", `docker: the macOS VM route (route = "macos") has no Docker engine`},
		{"verify_docker on the macOS route", "[repo.\"/r\"]\nroute = \"macos\"\nverify = \"x\"\nverify_docker = true", `verify_docker: the macOS VM route (route = "macos") has no Docker engine`},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v; want an error containing %q", tc.name, err, tc.want)
		}
	}
	if _, err := ParsePolicy("p.toml", "[repo.\"/r\"]\nroute = \"macos\"\ndocker = false\n"); err != nil {
		t.Errorf("docker = false on the macOS route: %v", err)
	}
}

// Off the Linux VM route, every session and verify run that asks for Docker is refused, and the refusal names the
// precondition: on a macOS host's container route, on a Linux host (no engine VM, so the host's own kernel, and no
// reaper), and on the macOS VM route, which has no engine at all. No command gets past it, so it has no try line. The
// Linux VM route, whose session VMs start their own engine (D-470), refuses neither key.
func TestDockerRefusal(t *testing.T) {
	for _, key := range []string{"docker", "verify_docker"} {
		if err := DockerRefusal(key, workspace.KindLinuxVM, "darwin"); err != nil {
			t.Errorf("the Linux VM route refuses %s: %v", key, err)
		}
	}
	for _, tc := range []struct {
		name, key string
		kind      workspace.Kind
		goos      string
		want      []string
	}{
		{"macOS container route", "docker", workspace.KindContainer, "darwin", []string{"needs emu's engine VM, not built yet", "Docker Desktop's kernel"}},
		{"Linux host", "docker", workspace.KindContainer, "linux", []string{"isolated engine emu does not have on linux", "host's own kernel", "no reaper"}},
		{"Linux host, verify run", "verify_docker", workspace.KindContainer, "linux", []string{"on linux", "host's own kernel"}},
		{"macOS VM route", "docker", workspace.KindMacOS, "darwin", []string{"macOS VM route has no engine", `route = "container"`, "engine VM"}},
		{"macOS VM route, verify run", "verify_docker", workspace.KindMacOS, "darwin", []string{"macOS VM route has no engine"}},
	} {
		err := DockerRefusal(tc.key, tc.kind, tc.goos)
		var r sys.Refusal
		if !errors.As(err, &r) || r.Try != "" {
			t.Errorf("%s: %#v is not a refusal without a try line", tc.name, err)
			continue
		}
		for _, w := range append(tc.want, "policy key "+tc.key+" (repo-only)", "remove "+tc.key+" from the repo's table") {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q lacks %q", tc.name, err, w)
			}
		}
	}
}

// The names that point a Docker client or a Testcontainers library at an engine are refused in policy env (D-361):
// DOCKER_HOST, DOCKER_CONTEXT, DOCKER_CONFIG and the whole TESTCONTAINERS_ family, as D-155 refuses GIT_CONFIG_*.
// Other DOCKER_ names, and names that merely contain TESTCONTAINERS, stay allowed.
func TestPolicyEnvRefusesDockerClientNames(t *testing.T) {
	for _, n := range []string{"DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "TESTCONTAINERS_HOST_OVERRIDE",
		"TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE", "TESTCONTAINERS_RYUK_DISABLED", "TESTCONTAINERS_"} {
		_, err := ParsePolicy("p.toml", "[repo.\"/r\".env]\n"+n+" = \"tcp://elsewhere:2375\"\n")
		if err == nil || !strings.Contains(err.Error(), n+" would point a session's Docker client at an engine") {
			t.Errorf("%s: %v", n, err)
		}
	}
	if _, err := ParsePolicy("p.toml", "[repo.\"/r\".env]\nDOCKER_BUILDKIT = \"1\"\nDOCKER_TLS_VERIFY = \"1\"\nTESTCONTAINERS = \"x\"\nMY_TESTCONTAINERS_X = \"1\"\n"); err != nil {
		t.Errorf("names outside the family refused: %v", err)
	}
}
