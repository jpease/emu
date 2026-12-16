// Package registry is emu's client of OCI registries (DECISIONS D-510). It fetches by digest over https, answering a
// registry's bearer challenge anonymously or with a login, and pulls container images into a cache of blobs that
// are each checked against their digest (Store), which it writes as an archive `docker load` takes (WriteArchive).
// emu's Linux guest image (internal/linuximage) and the images the Linux VMs run come through it; nothing here needs
// a Docker daemon.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// Client fetches from OCI registries over https. A registry that answers 401 is asked for a bearer token at the realm
// its challenge names, anonymously unless Username is set.
type Client struct {
	HTTP               *http.Client
	Username, Password string
}

// Session is a run of requests to one repository: the bearer token the first 401 led to is kept for the rest.
type Session struct {
	c     Client
	token string
}

// Session starts a run of requests to one repository.
func (c Client) Session() *Session { return &Session{c: c} }

func (s *Session) client() *http.Client {
	hc := http.DefaultClient
	if s.c.HTTP != nil {
		hc = s.c.HTTP
	}
	// Redirects (a blob served from a CDN) stay on https; Go drops the Authorization header on another host.
	c := *hc
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("refusing a redirect to %s", req.URL.Redacted())
		}
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return &c
}

// Get GETs u and returns the body of a 200 answer, answering one 401 challenge with a bearer token. accept, when not
// "", is the request's Accept header.
func (s *Session) Get(ctx context.Context, u, accept string) (io.ReadCloser, error) {
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if s.token != "" {
			req.Header.Set("Authorization", "Bearer "+s.token)
		}
		resp, err := s.client().Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK {
			return resp.Body, nil
		}
		challenge := resp.Header.Get("Www-Authenticate")
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || try > 0 {
			return nil, fmt.Errorf("GET %s: %s", u, resp.Status)
		}
		if s.token, err = s.fetchToken(ctx, challenge); err != nil {
			return nil, fmt.Errorf("GET %s: %w", u, err)
		}
	}
}

// fetchToken answers a `Bearer realm=...,service=...,scope=...` challenge with the token its realm gives.
func (s *Session) fetchToken(ctx context.Context, challenge string) (string, error) {
	params, err := bearerParams(challenge)
	if err != nil {
		return "", err
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" || realm.Host == "" {
		return "", fmt.Errorf("the registry's token realm %q is not an https URL", params["realm"])
	}
	q := realm.Query()
	for _, k := range []string{"service", "scope"} {
		if v := params[k]; v != "" {
			q.Set(k, v)
		}
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", err
	}
	if s.c.Username != "" {
		req.SetBasicAuth(s.c.Username, s.c.Password)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the registry's token service answered %s (a private package needs credentials)", resp.Status)
	}
	var t struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&t); err != nil {
		return "", fmt.Errorf("the registry's token: %w", err)
	}
	if t.Token == "" {
		t.Token = t.AccessToken
	}
	if t.Token == "" {
		return "", errors.New("the registry's token service sent no token")
	}
	return t.Token, nil
}

// bearerParams parses a Bearer challenge's comma-separated key="value" parameters.
func bearerParams(challenge string) (map[string]string, error) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(challenge), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return nil, fmt.Errorf("the registry asks for %q authentication, not a bearer token", scheme)
	}
	// mime's parameter syntax is the challenge's, once the commas between parameters are semicolons.
	_, params, err := mime.ParseMediaType("x/x; " + splitParams(rest))
	if err != nil {
		return nil, fmt.Errorf("the registry's challenge %q: %w", challenge, err)
	}
	return params, nil
}

// splitParams replaces the commas between a challenge's parameters, outside quotes, with semicolons.
func splitParams(s string) string {
	b := []byte(s)
	quoted := false
	for i, c := range b {
		switch {
		case c == '"':
			quoted = !quoted
		case c == ',' && !quoted:
			b[i] = ';'
		}
	}
	return string(b)
}
