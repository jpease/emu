package policy

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/service"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

const servicesTable = `
[repo."/r".services.redis]
image = "redis:7"
port = 6379
ready = "redis-cli ping"
[repo."/r".services.db]
image = "ghcr.io/owner/db:1"
port = 5433
env = { POSTGRES_PASSWORD = "postgres", B = "" }
`

// Each switch gives the declared services to what it turns Docker on for: docker to the sessions, verify_docker to the
// verify runs. emu policy show lists each service with its environment.
func TestServices(t *testing.T) {
	want := []service.Service{{Name: "db", Image: "ghcr.io/owner/db:1", Port: 5433, Env: []string{"B=", "POSTGRES_PASSWORD=postgres"}},
		{Name: "redis", Image: "redis:7", Port: 6379, Ready: "redis-cli ping"}}
	for keys, on := range map[string]struct{ session, verify bool }{
		"docker = true":                                              {true, false},
		"verify = \"x\"\nverify_docker = true":                       {false, true},
		"docker = true\nverify = \"x\"\nverify_docker = true":        {true, true},
		"docker = true\nverify = \"x\"\nverify_docker = false\n\n\n": {true, false},
	} {
		p, err := ParsePolicy("p.toml", "[repo.\"/r\"]\n"+keys+servicesTable)
		if err != nil {
			t.Fatalf("%s: %v", keys, err)
		}
		o := driver.RunOptions{Given: map[string]bool{}}
		p.Apply(&o, "/r", driver.Defaults{})
		es := p.DockerSettings("/r", sys.Mem(sys.GiB), workspace.KindLinuxVM)
		for what, got := range map[string]struct {
			on       bool
			services []service.Service
		}{"session": {on.session, o.Services}, "verify run": {on.verify, p.Repo("/r").VerifyServices}} {
			if got.on && !reflect.DeepEqual(got.services, want) || !got.on && len(got.services) != 0 {
				t.Errorf("%s: a %s gets %+v", keys, what, got.services)
			}
		}
		if e := (Effective{"service.redis", "redis:7 at 127.0.0.1:6379, ready: redis-cli ping", FromRepo}); !slices.Contains(es, e) {
			t.Errorf("policy show lacks %+v: %+v", e, es)
		}
	}
}

func TestServicesRefused(t *testing.T) {
	const on = "[repo.\"/r\"]\ndocker = true\n"
	many := on
	for i := range service.Max + 1 {
		many += "[repo.\"/r\".services.s" + string(rune('a'+i)) + "]\nimage = \"x\"\nport = " + "700" + string(rune('0'+i)) + "\n"
	}
	for name, tc := range map[string]struct{ text, want string }{
		"global":      {"[services.redis]\nimage = \"redis\"\nport = 6379\n", "services: only allowed inside a [repo"},
		"no engine":   {"[repo.\"/r\"]\n[repo.\"/r\".services.redis]\nimage = \"redis\"\nport = 6379\n", "services: needs docker = true or verify_docker = true"},
		"macOS route": {"[repo.\"/r\"]\nroute = \"macos\"\ndocker = true\n[repo.\"/r\".services.redis]\nimage = \"redis\"\nport = 6379\n", "has no Docker engine"},
		"no image":    {on + "[repo.\"/r\".services.redis]\nport = 6379\n", "services.redis: image: required"},
		"no port":     {on + "[repo.\"/r\".services.redis]\nimage = \"redis\"\n", "services.redis: port: required"},
		"unknown key": {on + "[repo.\"/r\".services.redis]\nimage = \"redis\"\nport = 6379\nvolume = \"x\"\n", "unknown key(s)"},
		"one port twice": {on + "[repo.\"/r\".services.a]\nimage = \"redis\"\nport = 6379\n[repo.\"/r\".services.b]\nimage = \"redis\"\nport = 6379\n",
			"services.b: port 6379 is also services.a's"},
		"a token": {on + "[repo.\"/r\".services.a]\nimage = \"redis\"\nport = 6379\nenv = { X = \"ghp_" + strings.Repeat("a", 36) + "\" }\n",
			"services.a: env: X refused: the value looks like a token"},
		"too many": {many, "services: at most 8"},
	} {
		if _, err := ParsePolicy("p.toml", tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want it to contain %q", name, err, tc.want)
		}
	}
}
