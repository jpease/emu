//go:build integration

package mcpgw

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"net"
	"net/http"
	"net/url"
)

// testCA is a base64-encoded PEM certificate that a gateway built for the integration tests trusts instead of the
// system roots, reaching its fake MCP server directly rather than through the egress proxy (Squid would refuse the
// fake server's private address). It is set only by the linker (-ldflags -X) when the test builds that gateway, and it
// exists only under the integration tag, so no production build can reach it: it has no flag, no environment variable
// and no configuration file. The server URL rule (https, a host name, port 443) does not change.
var testCA string

// testDial, when testCA is set, is the host:port every connection to an MCP server goes to, whatever the server URL
// names: a fake server on an ephemeral port of the test host, which the URL rule (port 443) cannot name. The URL
// still gives the TLS server name. It is set only by the linker, as testCA is, and exists only under the integration tag.
var testDial string

// Transport is what carries the gateway's and the host client's requests to an MCP server: through the egress proxy
// with the system roots, or, when the linker set testCA, directly with testCA as the only root.
func Transport(egress *url.URL) *http.Transport {
	t := egressTransport(egress)
	if testCA == "" {
		return t
	}
	pem, err := base64.StdEncoding.DecodeString(testCA)
	if err != nil {
		panic("mcpgw: testCA is not base64: " + err.Error())
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		panic("mcpgw: testCA holds no PEM certificate")
	}
	t.Proxy = nil
	t.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	if testDial != "" {
		t.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, testDial)
		}
	}
	return t
}
