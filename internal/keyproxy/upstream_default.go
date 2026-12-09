//go:build !integration

package keyproxy

import (
	"net/http"
	"net/url"
)

// target is where requests for the fixed upstream go and what carries them: upstream, through the egress proxy.
func target(upstream string, egress *url.URL) (string, http.RoundTripper) {
	return upstream, egressTransport(egress)
}
