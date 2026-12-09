//go:build integration

package keyproxy

import (
	"net/http"
	"net/url"
)

// testUpstream replaces every provider's and credential's fixed host in a forwarder built for the integration tests.
// It is set only by the linker (-ldflags -X) when the test builds that forwarder, and it exists only under the
// integration tag, so no production build can reach it: it has no flag, no environment variable and no configuration
// file.
var testUpstream string

// target is where requests for the fixed upstream go and what carries them: the test upstream (directly, with no
// egress proxy) when the linker set one, else upstream through the egress proxy.
func target(upstream string, egress *url.URL) (string, http.RoundTripper) {
	if testUpstream == "" {
		return upstream, egressTransport(egress)
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	return testUpstream, t
}
