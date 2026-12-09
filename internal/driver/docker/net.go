package docker

import (
	"strconv"

	"github.com/jpease/emu/internal/proxy"
)

// ProxyURL is the proxy listener a Linux-container session uses; anything but dev gets the narrower llm one.
func ProxyURL(p proxy.NetProfile) string {
	port := proxy.SquidPortLLM
	if p == proxy.NetDev {
		port = proxy.SquidPortDev
	}
	return "http://" + proxy.ProxyContainer + ":" + strconv.Itoa(port)
}

// keysProxyAlias is the proxy's name on a session's key forwarder network only (createKeysNet): the forwarder, on both
// of the session's networks, resolves it to the proxy's address there, so its CONNECTs come from the keys slice.
const keysProxyAlias = "emu-proxy-keys"

// keysProxyURL is the keys listener as a key forwarder container reaches it.
var keysProxyURL = "http://" + keysProxyAlias + ":" + strconv.Itoa(proxy.ListenerKeys.Port)
