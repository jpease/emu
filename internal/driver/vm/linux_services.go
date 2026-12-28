package vm

import (
	"context"
	"strings"

	"github.com/jpease/emu/internal/service"
	"github.com/jpease/emu/internal/sys"
)

// servicesCommand is the remote command line, for the guest admin's login, that starts services in the agent's Docker
// engine and says which are not ready (service.StartScript).
func servicesCommand(services []service.Service) string {
	args := []string{"/usr/bin/sudo", "-n", "/bin/bash", "-c", service.StartScript}
	return "cd / && " + remoteCommand(append(args, service.Args(dockerCLI, "unix://"+dockerSock, service.ReadyLimit, services)...)...)
}

// startServices starts the services the repo declares (D-747) in the agent's engine, which dockerIn has started, and
// returns a line for each that is not ready, with why; none for a repo without services.
func (s *session) startServices(ctx context.Context) []string {
	if len(s.p.services) == 0 {
		return nil
	}
	names := make([]string, len(s.p.services))
	for i, svc := range s.p.services {
		names[i] = svc.Name
	}
	sys.Info("starting the repo's services: %s", strings.Join(names, ", "))
	// A failed command leaves the services it said nothing about to NotReady.
	out, _ := s.push.capture(ctx, s.p.admin, servicesCommand(s.p.services), nil, guestOutputLimit)
	return service.NotReady(out, s.p.services)
}

// servicesIn is startServices for a session, which starts without a service that is not ready and says so.
func (s *session) servicesIn(ctx context.Context) error {
	bad := s.startServices(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(bad) > 0 {
		sys.Warn("the session starts without these services:\n  %s", strings.Join(bad, "\n  "))
	}
	return nil
}
