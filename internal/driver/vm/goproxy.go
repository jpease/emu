package vm

import (
	"strconv"

	"github.com/jpease/emu/internal/proxy"
)

// A dev VM session reaches emu's Go module and registry proxy (#237, #243), the shared emu-goproxy container that
// compose publishes on the host's loopback, through its tunnel: the tunnel forwards the guest's guestGoProxy to that
// port (-R), and the session's GOPROXY and registry settings point at it (driver.RegistryEnv). Golden provisioning's
// tunnel forwards it too, for the npm and pip installs (provisionRegistry). An llm session's tunnel has no such
// forward.

// guestGoProxy is the guest's end of the forward to the Go module proxy.
const guestGoProxy = "127.0.0.1:3131"

// guestGoProxyPort is guestGoProxy's port, which --publish refuses.
const guestGoProxyPort = 3131

// goproxyURL is the Go module proxy as the guest's go command reaches it; Go never sends a loopback request through
// HTTP_PROXY, so the guest's proxy settings leave it alone.
const goproxyURL = "http://" + guestGoProxy

// goproxyForward is the tunnel's -R to the Go module proxy: the guest's guestGoProxy to the host's port.
func goproxyForward(port int) string { return guestGoProxy + ":127.0.0.1:" + strconv.Itoa(port) }

// goproxyPort is the Go module proxy's host port, as EnsureProxy published it.
func goproxyPort(getenv func(string) string) (int, error) {
	h, err := proxy.HostPortsFromEnv(getenv)
	if err != nil {
		return 0, err
	}
	return h.GoProxy(), nil
}
