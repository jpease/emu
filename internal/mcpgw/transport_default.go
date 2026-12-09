//go:build !integration

package mcpgw

import (
	"net/http"
	"net/url"
)

// Transport is what carries the gateway's and the host client's requests to an MCP server: through the egress proxy,
// TLS verified against the system roots.
func Transport(egress *url.URL) *http.Transport {
	return egressTransport(egress)
}
