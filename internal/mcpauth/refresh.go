package mcpauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// RefreshMargin is the lifetime left under which a token is refreshed before a session starts.
const RefreshMargin = 5 * time.Minute

// ErrNeedsLogin is a server whose login is missing, void, or whose refresh token the authorization server refused.
var ErrNeedsLogin = errors.New("needs a login")

// Refresher refreshes access tokens under a per-server lock, so two emu processes never spend one refresh token
// twice.
type Refresher struct {
	HTTP     *http.Client
	Store    SecretStore
	StateDir string
	Now      func() time.Time
	// Audit, when set, is told of every refresh request: outcome refresh or refresh-failed.
	Audit func(server, outcome string)
}

func (f *Refresher) audit(server, outcome string) {
	if f.Audit != nil {
		f.Audit(server, outcome)
	}
}

// Fresh returns s's record with an access token that has more than RefreshMargin left, refreshing it under the lock
// when needed. stale, when set, is an access token the server refused: the record is refreshed unless another
// process already replaced that token. A login that is missing, void or refused is ErrNeedsLogin, wrapped with why.
func (f *Refresher) Fresh(ctx context.Context, s Server, stale string) (Record, error) {
	unlock, err := lockServer(f.StateDir, s.Name)
	if err != nil {
		return Record{}, err
	}
	defer unlock()
	r, ok, err := Load(f.Store, s.Name)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, fmt.Errorf("%s: no login: %w", s.Name, ErrNeedsLogin)
	}
	if why := Void(r, s); why != "" {
		return Record{}, fmt.Errorf("%s: %s: %w", s.Name, why, ErrNeedsLogin)
	}
	switch {
	case stale != "" && r.AccessToken != stale:
		return r, nil // another process refreshed it
	case stale == "" && (r.Expiry.IsZero() || r.Expiry.Sub(f.Now()) > RefreshMargin):
		return r, nil
	case r.RefreshToken == "":
		return Record{}, fmt.Errorf("%s: the access token expired and the server gave no refresh token: %w", s.Name, ErrNeedsLogin)
	}
	r, err = f.refresh(ctx, s.Name, r)
	if err != nil {
		f.audit(s.Name, "refresh-failed")
		return Record{}, err
	}
	f.audit(s.Name, "refresh")
	return r, nil
}

// refresh spends r's refresh token and stores the new record; the new refresh token is on disk before the new access
// token is used. A refused refresh token marks the login as needing a new one.
func (f *Refresher) refresh(ctx context.Context, name string, r Record) (Record, error) {
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {r.RefreshToken}, "client_id": {r.ClientID},
		"resource": {r.URL}}
	if r.ClientSecret != "" {
		form.Set("client_secret", r.ClientSecret)
	}
	tr, err := tokenRequest(ctx, f.HTTP, r.TokenEndpoint, form)
	if errors.Is(err, ErrInvalidGrant) {
		r.AccessToken, r.RefreshToken, r.NeedsLogin = "", "", true
		if serr := Save(f.Store, name, r); serr != nil {
			return Record{}, serr
		}
		return Record{}, fmt.Errorf("%s: the authorization server refused the refresh token: %w", name, ErrNeedsLogin)
	}
	if err != nil {
		return Record{}, fmt.Errorf("%s: refresh: %w", name, err)
	}
	tr.apply(&r, f.Now())
	return r, Save(f.Store, name, r)
}

// DueAt is when a running session should refresh r: when 80% of its lifetime has passed. Zero: never by time.
func DueAt(r Record) time.Time {
	if r.Expiry.IsZero() {
		return time.Time{}
	}
	return r.Issued.Add(r.Expiry.Sub(r.Issued) * 4 / 5)
}

// lockServer takes $EMU_STATE/mcp/tokens/NAME.lock, which every write of a server's record is made under: a
// refresh, a login's save and a logout.
func lockServer(stateDir, name string) (func(), error) {
	if stateDir == "" {
		return nil, errors.New("no state directory for the token lock")
	}
	p := lockPath(stateDir, name)
	if err := PrivateDir(filepath.Dir(p)); err != nil {
		return nil, err
	}
	fh, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(fh.Fd()), syscall.LOCK_EX); err != nil {
		_ = fh.Close()
		return nil, err
	}
	return func() { _ = syscall.Flock(int(fh.Fd()), syscall.LOCK_UN); _ = fh.Close() }, nil
}

// Logout revokes s's refresh token where the authorization server offers revocation (RFC 7009), then clears the
// record. A failed revocation is returned after the record is cleared, so the local login is gone either way. It
// holds the server's lock throughout, so a refresh already running finishes first and its token is the one revoked.
func Logout(ctx context.Context, c *http.Client, st SecretStore, stateDir, name string) (bool, error) {
	unlock, err := lockServer(stateDir, name)
	if err != nil {
		return false, err
	}
	defer unlock()
	r, ok, err := Load(st, name)
	if err != nil || !ok {
		return false, err
	}
	var revokeErr error
	if r.RevocationEndpoint != "" && r.RefreshToken != "" {
		form := url.Values{"token": {r.RefreshToken}, "token_type_hint": {"refresh_token"}, "client_id": {r.ClientID}}
		if r.ClientSecret != "" {
			form.Set("client_secret", r.ClientSecret)
		}
		status, _, err := postForm(ctx, c, r.RevocationEndpoint, form)
		switch {
		case err != nil:
			revokeErr = fmt.Errorf("revoking the refresh token: %w", err)
		case status != http.StatusOK:
			revokeErr = fmt.Errorf("revoking the refresh token: HTTP %d", status)
		}
	}
	if err := st.Set(VarName(name), ""); err != nil {
		return true, err
	}
	return true, revokeErr
}
