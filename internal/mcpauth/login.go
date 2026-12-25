package mcpauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// ClientMetadataURL is emu's Client ID Metadata Document (docs/mcp-client.json, published from the public repo
// jpease/emu-client because jpease/emu is private; design section 4.4). It is the client_id when an authorization
// server supports such documents, and never changes between releases.
const ClientMetadataURL = "https://jpease.github.io/emu-client/mcp-client.json"

// callbackWait is how long login waits for the browser's redirect.
const callbackWait = 5 * time.Minute

// Login runs one server's authorization, with everything that talks to the owner or the network replaceable.
type Login struct {
	HTTP *http.Client
	// Confirm shows what the login will ask for before the browser opens; an error stops the login.
	Confirm func(authHost string, scopes []string) error
	// Open hands the authorization URL to a browser (production: /usr/bin/open).
	Open func(url string) error
	Now  func() time.Time
	// StateDir holds the per-server lock the record is saved under.
	StateDir string
	// NewIssuer lets the login accept an issuer other than the stored record's.
	NewIssuer bool
	// Wait bounds the wait for the callback; 0 is five minutes.
	Wait time.Duration
}

// resourceMeta is an RFC 9728 protected resource metadata document, the fields emu reads.
type resourceMeta struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
}

// asMeta is RFC 8414 or OpenID Connect discovery metadata, the fields emu reads.
type asMeta struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	RevocationEndpoint    string   `json:"revocation_endpoint"`
	CIMD                  bool     `json:"client_id_metadata_document_supported"`
	ISSParam              bool     `json:"authorization_response_iss_parameter_supported"`
	CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
}

// challenge is what a 401's WWW-Authenticate: Bearer header carries that login uses.
type challenge struct{ metadata, scope string }

// parseChallenge reads resource_metadata and scope from a Bearer challenge.
func parseChallenge(h string) challenge {
	var c challenge
	scheme, rest, _ := strings.Cut(strings.TrimSpace(h), " ")
	if !strings.EqualFold(scheme, "bearer") {
		return c
	}
	for rest != "" {
		rest = strings.TrimLeft(rest, " ,")
		k, v, ok := strings.Cut(rest, "=")
		if !ok {
			break
		}
		k = strings.TrimSpace(k)
		var val string
		if strings.HasPrefix(v, `"`) {
			end := strings.IndexByte(v[1:], '"')
			if end < 0 {
				break
			}
			val, rest = v[1:1+end], v[2+end:]
		} else {
			val, rest, _ = strings.Cut(v, ",")
		}
		switch strings.ToLower(k) {
		case "resource_metadata":
			c.metadata = val
		case "scope":
			c.scope = val
		}
	}
	return c
}

// wellKnown inserts a well-known suffix between the host and the path of u, as RFC 8414 and RFC 9728 derive it.
func wellKnown(u *url.URL, suffix string) string {
	w := *u
	w.Path = "/.well-known/" + suffix + strings.TrimSuffix(u.Path, "/")
	w.RawPath, w.RawQuery, w.Fragment = "", "", ""
	return w.String()
}

// discoverResource reads the server's protected resource metadata: through the 401's resource_metadata, else the
// well-known URIs. Its resource must be the policy url.
func (l *Login) discoverResource(ctx context.Context, s Server) (resourceMeta, challenge, error) {
	u, err := CheckFetchURL(s.URL)
	if err != nil {
		return resourceMeta{}, challenge{}, err
	}
	var ch challenge
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	req.Header.Set("Accept", "application/json, text/event-stream")
	if resp, err := l.HTTP.Do(req); err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDoc))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			ch = parseChallenge(resp.Header.Get("WWW-Authenticate"))
		}
	}
	var tries []string
	if ch.metadata != "" {
		tries = append(tries, ch.metadata)
	}
	root := *u
	root.Path = ""
	tries = append(tries, wellKnown(u, "oauth-protected-resource"), wellKnown(&root, "oauth-protected-resource"))
	var errs []error
	for _, t := range slices.Compact(tries) {
		var m resourceMeta
		if err := getJSON(ctx, l.HTTP, t, &m); err != nil {
			errs = append(errs, err)
			continue
		}
		if strings.TrimSuffix(m.Resource, "/") != strings.TrimSuffix(s.URL, "/") {
			return resourceMeta{}, ch, fmt.Errorf("the server's metadata names the resource %q, not the policy url %s", m.Resource, s.URL)
		}
		if len(m.AuthorizationServers) == 0 {
			return resourceMeta{}, ch, errors.New("the server's metadata names no authorization server")
		}
		return m, ch, nil
	}
	return resourceMeta{}, ch, fmt.Errorf("no protected resource metadata for %s: %w", s.URL, errors.Join(errs...))
}

// discoverAS reads the authorization server's metadata by RFC 8414, then OpenID Connect discovery, and checks its
// issuer is the authorization server URL.
func (l *Login) discoverAS(ctx context.Context, issuer string) (asMeta, error) {
	u, err := CheckFetchURL(issuer)
	if err != nil {
		return asMeta{}, err
	}
	tries := []string{wellKnown(u, "oauth-authorization-server"), wellKnown(u, "openid-configuration")}
	if p := strings.TrimSuffix(u.Path, "/"); p != "" {
		tries = append(tries, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration")
	}
	var errs []error
	for _, t := range tries {
		var m asMeta
		if err := getJSON(ctx, l.HTTP, t, &m); err != nil {
			errs = append(errs, err)
			continue
		}
		if m.Issuer != issuer {
			return asMeta{}, fmt.Errorf("the authorization server's metadata names the issuer %q, not %s", m.Issuer, issuer)
		}
		for _, e := range []string{m.AuthorizationEndpoint, m.TokenEndpoint} {
			if _, err := CheckFetchURL(e); err != nil {
				return asMeta{}, fmt.Errorf("authorization server metadata: %w", err)
			}
		}
		if len(m.CodeChallengeMethods) > 0 && !slices.Contains(m.CodeChallengeMethods, "S256") {
			return asMeta{}, errors.New("the authorization server does not offer PKCE with S256")
		}
		return m, nil
	}
	return asMeta{}, fmt.Errorf("no authorization server metadata for %s: %w", issuer, errors.Join(errs...))
}

// register picks the client: a Client ID Metadata Document, else Dynamic Client Registration, else the policy
// client_id. A registration is made anew at each login: it names this login's callback URL, and a client the server
// has deleted is not used again.
func (l *Login) register(ctx context.Context, s Server, m asMeta, redirect string) (client, error) {
	if m.CIMD {
		return client{ID: ClientMetadataURL}, nil
	}
	if m.RegistrationEndpoint != "" {
		return l.dcr(ctx, m.RegistrationEndpoint, redirect)
	}
	if s.ClientID != "" {
		return client{ID: s.ClientID}, nil
	}
	return client{}, fmt.Errorf("the authorization server %s offers neither Client ID Metadata Documents nor Dynamic Client "+
		"Registration, and policy sets no client_id for %s: register a client there by hand and set client_id in "+
		"[mcp_server.%s]", m.Issuer, s.Name, s.Name)
}

// dcr registers emu as a native public client with a loopback redirect (RFC 7591).
func (l *Login) dcr(ctx context.Context, endpoint, redirect string) (client, error) {
	if _, err := CheckFetchURL(endpoint); err != nil {
		return client{}, err
	}
	body, _ := json.Marshal(map[string]any{
		"client_name": "emu", "client_uri": "https://github.com/jpease/emu", "redirect_uris": []string{redirect},
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none", "application_type": "native",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return client{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := l.HTTP.Do(req)
	if err != nil {
		return client{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var c client
	if resp.StatusCode/100 != 2 || json.NewDecoder(io.LimitReader(resp.Body, maxDoc)).Decode(&c) != nil || c.ID == "" {
		return client{}, fmt.Errorf("dynamic client registration: HTTP %d without a client_id", resp.StatusCode)
	}
	return c, nil
}

// randomString is n random bytes, base64url.
func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // crypto/rand never fails on supported platforms
	return base64.RawURLEncoding.EncodeToString(b)
}

// Run logs s in and stores its record. It prints nothing; the caller reports the returned record without its tokens.
func (l *Login) Run(ctx context.Context, st SecretStore, s Server) (Record, error) {
	rm, ch, err := l.discoverResource(ctx, s)
	if err != nil {
		return Record{}, err
	}
	issuer := rm.AuthorizationServers[0]
	if err := l.checkIssuer(st, s, issuer); err != nil {
		return Record{}, err
	}
	m, err := l.discoverAS(ctx, issuer)
	if err != nil {
		return Record{}, err
	}
	scopes := s.Scopes
	if scopes == nil && ch.scope != "" {
		scopes = strings.Fields(ch.scope)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = ln.Close() }()
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port)
	c, err := l.register(ctx, s, m, redirect)
	if err != nil {
		return Record{}, err
	}
	au, _ := url.Parse(m.AuthorizationEndpoint)
	if err := l.Confirm(au.Host, scopes); err != nil {
		return Record{}, err
	}
	verifier, state := randomString(32), randomString(24)
	authURL := authorizationURL(au, c.ID, redirect, state, verifier, s.URL, scopes)
	code, err := l.awaitCode(ctx, ln, authURL, state, m)
	if err != nil {
		return Record{}, err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"client_id": {c.ID}, "code_verifier": {verifier}, "resource": {s.URL}}
	if c.Secret != "" {
		form.Set("client_secret", c.Secret)
	}
	tr, err := tokenRequest(ctx, l.HTTP, m.TokenEndpoint, form)
	if err != nil {
		return Record{}, err
	}
	r := Record{URL: s.URL, Issuer: m.Issuer, TokenEndpoint: m.TokenEndpoint, RevocationEndpoint: m.RevocationEndpoint,
		ClientID: c.ID, ClientSecret: c.Secret, Scopes: scopes}
	if _, err := CheckFetchURL(r.RevocationEndpoint); err != nil {
		r.RevocationEndpoint = ""
	}
	tr.apply(&r, l.Now())
	return r, l.save(st, s.Name, r)
}

// save stores a login's record under the server's lock, which is not held while the owner is in the browser. A
// refresh of the old login that is running finishes first and is overwritten.
func (l *Login) save(st SecretStore, name string, r Record) error {
	unlock, err := lockServer(l.StateDir, name)
	if err != nil {
		return err
	}
	defer unlock()
	return Save(st, name, r)
}

// checkIssuer refuses an authorization server other than the policy issuer, or, without NewIssuer, other than the
// stored login's.
func (l *Login) checkIssuer(st SecretStore, s Server, issuer string) error {
	if s.Issuer != "" && issuer != s.Issuer {
		return fmt.Errorf("the server names the authorization server %s, not the policy issuer %s", issuer, s.Issuer)
	}
	if old, ok, err := Load(st, s.Name); err == nil && ok && old.Issuer != "" && old.Issuer != issuer && !l.NewIssuer {
		return fmt.Errorf("the server now names the authorization server %s, not %s of the stored login; "+
			"log in again only if that change is expected\n%s", issuer, old.Issuer, sys.TryLine("emu mcp login --new-issuer "+s.Name))
	}
	return nil
}

// authorizationURL is the authorization request: PKCE with S256, state, the resource and the scopes.
func authorizationURL(au *url.URL, clientID, redirect, state, verifier, resource string, scopes []string) string {
	sum := sha256.Sum256([]byte(verifier))
	u := *au
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
	q.Set("code_challenge_method", "S256")
	q.Set("resource", resource)
	if len(scopes) > 0 {
		q.Set("scope", strings.Join(scopes, " "))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// callback is what the browser's redirect carried.
type callback struct {
	code string
	err  error
}

// awaitCode serves the loopback callback, opens the browser, and returns the code once state and iss check out. On
// an issuer mismatch it neither returns the code nor shows the server's error text.
func (l *Login) awaitCode(ctx context.Context, ln net.Listener, authURL, state string, m asMeta) (string, error) {
	got := make(chan callback, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		var cb callback
		switch iss := q.Get("iss"); {
		case q.Get("state") != state:
			cb.err = errors.New("the callback's state does not match this login")
		case iss != "" && iss != m.Issuer, iss == "" && m.ISSParam:
			cb.err = errors.New("the callback's iss is not the authorization server's issuer; the code was not redeemed")
		case q.Get("error") != "":
			cb.err = fmt.Errorf("the authorization server refused: %s", safeCode(q.Get("error")))
		case q.Get("code") == "":
			cb.err = errors.New("the callback carries no code")
		default:
			cb.code = q.Get("code")
		}
		if cb.err != nil {
			http.Error(w, "emu: the login failed; see the terminal.", http.StatusBadRequest)
		} else {
			_, _ = io.WriteString(w, "emu: logged in. You can close this tab.\n")
		}
		select {
		case got <- cb:
		default:
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	if err := l.Open(authURL); err != nil {
		return "", fmt.Errorf("opening the browser: %w", err)
	}
	wait := l.Wait
	if wait == 0 {
		wait = callbackWait
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case cb := <-got:
		return cb.code, cb.err
	case <-t.C:
		return "", fmt.Errorf("no answer from the browser within %s", wait)
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
