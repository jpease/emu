package vm

// A dev VM session, and an llm one with the repo's policy llm_registry, reaches emu's Go module and registry proxy
// (#237, #243), the emu-goproxy container in the proxy VM, through its tunnel: the tunnel forwards the guest's
// guestGoProxy to the relay's socket for its port (-R, D-511), and the session's GOPROXY and registry settings point at
// it (driver.RegistryEnv). Golden provisioning's tunnel forwards it too, for the npm and pip installs
// (provisionRegistry). Any other llm session's tunnel has no such forward.

// guestGoProxy is the guest's end of the forward to the Go module proxy.
const guestGoProxy = "127.0.0.1:3131"

// guestGoProxyPort is guestGoProxy's port, which --publish refuses.
const guestGoProxyPort = 3131

// goproxyURL is the Go module proxy as the guest's go command reaches it; Go never sends a loopback request through
// HTTP_PROXY, so the guest's proxy settings leave it alone.
const goproxyURL = "http://" + guestGoProxy
