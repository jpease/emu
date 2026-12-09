package emu

import (
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
)

// leasePublish leases the session's own loopback address for its published ports, and returns them with the
// lease's release; the zero Published when the session publishes nothing.
func leasePublish(c *config.Config, o *driver.RunOptions) (driver.Published, func(), error) {
	ports := o.PublishPorts()
	if len(ports) == 0 {
		return driver.Published{}, func() {}, nil
	}
	l, err := driver.LeasePublish(filepath.Join(c.TmpDir, "locks"), ports, driver.ProbeLoopback)
	if err != nil {
		return driver.Published{}, nil, err
	}
	return l.Published, l.Release, nil
}
