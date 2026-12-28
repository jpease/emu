package vm

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/service"
)

// testServices are a repo's declared services, and servicesRemote the guest command that starts them.
var (
	testServices   = []service.Service{{Name: "db", Image: "postgres:17", Port: 5432}, {Name: "redis", Image: "redis:7", Port: 6379}}
	servicesRemote = servicesCommand(testServices)
)

// serviceRig is a rig whose guest answers the start of testServices with reply.
func serviceRig(t *testing.T, reply string) *rig {
	r := newRig(t)
	r.labels[servicesRemote] = "services"
	r.replies = map[string]string{"services": reply}
	return r
}

// A session starts the repo's services over the admin's login, from the agent's engine, before its tool. One that is
// not ready is named with the reason, and the tool starts.
func TestSessionStartsServices(t *testing.T) {
	r := serviceRig(t, "redis\t\ndb\tcannot pull postgres:17: denied \x1b[31mred\n")
	r.seed()
	o := r.opts()
	o.Services = testServices
	var rc int
	var err error
	stderr := captureStderr(t, func() { rc, err = r.runSession(o) })
	if rc != 0 || err != nil {
		t.Fatalf("the session ended with %d, %v\n%s", rc, err, stderr)
	}
	log := r.log()
	started, tool := slices.Index(log, "ssh services"), slices.IndexFunc(log, func(e string) bool { return strings.HasPrefix(e, "start ssh tool") })
	if started < 0 || tool < started {
		t.Errorf("the services did not start before the tool: %q", log)
	}
	if r.users["services"] != "admin" || !strings.Contains(servicesRemote, "unix://"+dockerSock) {
		t.Errorf("the services started as %q with %s", r.users["services"], servicesRemote)
	}
	if !strings.Contains(stderr, "db: cannot pull postgres:17: denied [31mred") || strings.Contains(stderr, "redis:") {
		t.Errorf("the start says:\n%s\nwant db with its reason, and not redis", stderr)
	}
}

// A verify run whose service is not ready is not run, so it never flags the commit, and says which and why.
func TestVerifyNeedsItsServices(t *testing.T) {
	for reply, ran := range map[string]bool{"redis\t\ndb\t\n": true, "db\t\n": false, "redis\tit exited with status 1: no\ndb\t\n": false} {
		r := serviceRig(t, reply)
		job := r.verifyJob()
		job.Services = testServices
		v := r.d.Verify(context.Background(), job)
		if v.Ran != ran || !ran && !strings.Contains(v.Reason, "redis: ") {
			t.Errorf("services answered %q: %+v", reply, v)
		}
		if got := slices.Contains(r.log(), "ssh verify"); got != ran {
			t.Errorf("services answered %q: the command ran: %v", reply, got)
		}
		r.checkCleanedUp()
	}
}
