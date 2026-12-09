package mcpauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/keyproxy"
)

// maxDoc bounds every metadata and token response read during login and refresh.
const maxDoc = 256 << 10

// CheckFetchURL refuses a URL emu would fetch during discovery or a token request that is not https:// with a host
// name: the URLs come from a server's metadata, so a hostile server could otherwise point a host process anywhere.
func CheckFetchURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("%q is not an https:// URL with a host name", s)
	}
	if _, err := netip.ParseAddr(strings.Trim(u.Hostname(), "[]")); err == nil {
		return nil, fmt.Errorf("%q names an IP address, not a host name", s)
	}
	return u, nil
}

// privateAddr reports whether a is an address Squid's private_dst refuses: private, loopback, link-local, CGNAT,
// unspecified or multicast.
func privateAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsUnspecified() ||
		a.IsMulticast() || a.IsInterfaceLocalMulticast() || netip.MustParsePrefix("100.64.0.0/10").Contains(a) ||
		netip.MustParsePrefix("fc00::/7").Contains(a)
}

// refusePrivate is a net.Dialer Control that refuses a connection to a private address, after resolution, so a
// host name that resolves to a local service is refused too.
func refusePrivate(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("refusing %s: not an address", address)
	}
	if privateAddr(ap.Addr()) {
		return fmt.Errorf("refusing %s: a private, loopback or link-local address", ap.Addr())
	}
	return nil
}

// sameHostRedirects follows a redirect only to the host of the first request, and only over https.
func sameHostRedirects(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if req.URL.Scheme != "https" || req.URL.Host != via[0].URL.Host {
		return fmt.Errorf("refusing a redirect to %s://%s", req.URL.Scheme, req.URL.Host)
	}
	return nil
}

// NewHTTPClient is the client login and refresh use: the host's network without a proxy, TLS verified against the
// host's roots, no private address and no redirect to another host.
func NewHTTPClient() *http.Client {
	d := &net.Dialer{Timeout: 15 * time.Second, Control: refusePrivate}
	return &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: sameHostRedirects,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         d.DialContext,
			TLSHandshakeTimeout: 15 * time.Second,
			ForceAttemptHTTP2:   true,
		},
	}
}

// getJSON fetches an https URL and decodes a JSON object into v; a non-200 status is an error naming it.
func getJSON(ctx context.Context, c *http.Client, raw string, v any) error {
	if _, err := CheckFetchURL(raw); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", raw, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxDoc)).Decode(v)
}

// postForm posts form to an https URL and returns the status and the body, at most maxDoc bytes.
func postForm(ctx context.Context, c *http.Client, raw string, form url.Values) (int, []byte, error) {
	if _, err := CheckFetchURL(raw); err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, raw, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDoc))
	return resp.StatusCode, b, err
}

// tokenResponse is a token endpoint's answer, success or error (RFC 6749 sections 5.1 and 5.2).
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
}

// ErrInvalidGrant is a token endpoint's invalid_grant: the refresh token or code is spent or revoked.
var ErrInvalidGrant = errors.New("the authorization server answered invalid_grant")

// tokenRequest posts a grant and checks the answer is a bearer token. An error never holds the response body, which
// may hold a token.
func tokenRequest(ctx context.Context, c *http.Client, endpoint string, form url.Values) (tokenResponse, error) {
	status, b, err := postForm(ctx, c, endpoint, form)
	if err != nil {
		return tokenResponse{}, err
	}
	var tr tokenResponse
	if json.Unmarshal(b, &tr) != nil {
		return tokenResponse{}, fmt.Errorf("token endpoint: HTTP %d with no JSON answer", status)
	}
	if tr.Error == "invalid_grant" {
		return tokenResponse{}, ErrInvalidGrant
	}
	if status != http.StatusOK || tr.Error != "" {
		return tokenResponse{}, fmt.Errorf("token endpoint: HTTP %d, error %q", status, safeCode(tr.Error))
	}
	if tr.AccessToken == "" || !strings.EqualFold(tr.TokenType, "bearer") {
		return tokenResponse{}, errors.New("token endpoint: the answer holds no bearer access token")
	}
	if err := keyproxy.CheckBearer(tr.AccessToken); err != nil {
		return tokenResponse{}, fmt.Errorf("token endpoint: access token: %w", err)
	}
	if tr.RefreshToken != "" {
		if err := keyproxy.CheckBearer(tr.RefreshToken); err != nil {
			return tokenResponse{}, fmt.Errorf("token endpoint: refresh token: %w", err)
		}
	}
	return tr, nil
}

// safeCode is an OAuth error code cut to its RFC 6749 character set, for printing.
func safeCode(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && b.Len() < 64 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// apply sets r's tokens from a token response; a refresh that returns no refresh token keeps the old one.
func (tr tokenResponse) apply(r *Record, now time.Time) {
	r.AccessToken = tr.AccessToken
	if tr.RefreshToken != "" {
		r.RefreshToken = tr.RefreshToken
	}
	r.Issued = now.UTC()
	r.Expiry = time.Time{}
	if tr.ExpiresIn > 0 {
		r.Expiry = now.Add(time.Duration(tr.ExpiresIn) * time.Second).UTC()
	}
	if tr.Scope != "" {
		r.Scopes = strings.Fields(tr.Scope)
	}
	r.NeedsLogin = false
}
