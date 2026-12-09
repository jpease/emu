package vm

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/jpease/emu/internal/driver"
)

// The tunnel's ssh carries the published ports in, each from the session's address only to the guest's loopback;
// the plain and tool connections still forward nothing.
func TestTunnelPublishesPorts(t *testing.T) {
	l := login{user: "agent", key: "/k/agent"}
	fwd := publishForwards(driver.Published{Addr: "127.0.0.2", Ports: []int{3000, 8080}})
	tunnel := sshArgs(l, "/k/known", "g", sshMode{forward: tunnelForward(3130), publish: fwd}, "")
	common := tunnel[:slices.Index(tunnel, "PermitLocalCommand=no")+1]
	want := []string{"-N", "-T", "-R", "127.0.0.1:3128:127.0.0.1:3130",
		"-L", "127.0.0.2:3000:127.0.0.1:3000", "-L", "127.0.0.2:8080:127.0.0.1:8080", "-l", "agent", "--", "g"}
	if !reflect.DeepEqual(tunnel[len(common):], want) {
		t.Errorf("tunnel tail %q, want %q", tunnel[len(common):], want)
	}
	for _, m := range []sshMode{{}, {tty: true}, {tty: true, publish: fwd}} {
		if args := sshArgs(l, "/k/known", "g", m, "true"); slices.Contains(args, "-L") {
			t.Errorf("%+v forwards: %q", m, args)
		}
	}
}

// emu run's leased address reaches the session's tunnel, and only the tunnel, which closes at the session's end.
func TestSessionTunnelCarriesThePublishedPorts(t *testing.T) {
	r := newRig(t)
	r.seed()
	pub := driver.Published{Addr: "127.0.0.4", Ports: []int{5173}}
	rc, err := r.d.Run(context.Background(), r.idle(), driver.Session{Opts: r.opts(), Slug: r.slug, Publish: pub})
	if err != nil || rc != 0 {
		t.Fatalf("rc %d, err %v", rc, err)
	}
	tun := r.starts[1].args
	if i := slices.Index(tun, "-L"); i < 0 || tun[i+1] != "127.0.0.4:5173:127.0.0.1:5173" {
		t.Errorf("tunnel %q lacks -L 127.0.0.4:5173:127.0.0.1:5173", tun)
	}
	if slices.Contains(r.toolArg, "-L") {
		t.Errorf("the tool's ssh forwards: %q", r.toolArg)
	}
	if !slices.Contains(r.log(), "signal tunnel TERM") {
		t.Errorf("the tunnel, and with it the published ports, was not closed: %q", r.log())
	}
}
