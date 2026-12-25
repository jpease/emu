package login

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// codex is the ChatGPT login of codex 0.172.0, the image's pin. The requests are codex's own
// (codex-rs/login/src: device_code_auth.rs, server.rs, auth/manager.rs, auth/revoke.rs at rust-v0.172.0), sent from
// the host. The store holds codex's auth.json format with "auth_mode": "chatgpt"; a session gets the same format with
// "auth_mode": "chatgptAuthTokens", which codex treats as tokens an external host manages: it never refreshes or
// writes them (docs/design/omp-and-shared-logins.md section 3).
type codex struct {
	issuer string
	// sleep waits between device-login polls; tests replace it.
	sleep func(context.Context, time.Duration) error
}

func newCodex() codex { return codex{issuer: "https://auth.openai.com", sleep: sleepCtx} }

const (
	codexClientID = "app_EMoamEEZ73f0CkXaXp7hrann"
	// codexDeviceWait is how long the device code stays valid (codex: "expires in 15 minutes").
	codexDeviceWait = 15 * time.Minute
	// maxAnswer bounds what is read from the auth server, as codex's own OAuth client bounds it (64 KiB).
	maxAnswer = 64 << 10
)

// codexAuth is codex's auth.json. OPENAI_API_KEY is always written (null), as codex writes it.
type codexAuth struct {
	AuthMode    string      `json:"auth_mode"`
	APIKey      *string     `json:"OPENAI_API_KEY"`
	Tokens      codexTokens `json:"tokens"`
	LastRefresh time.Time   `json:"last_refresh"`
}

type codexTokens struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	AccountID    string `json:"account_id"`
}

// jwtClaims are the claims emu reads, unverified: the token came from the auth server over TLS to the host, and only
// the host ever held it.
type jwtClaims struct {
	Exp     float64 `json:"exp"`
	Email   string  `json:"email"`
	Profile struct {
		Email string `json:"email"`
	} `json:"https://api.openai.com/profile"`
	Auth struct {
		AccountID string `json:"chatgpt_account_id"`
	} `json:"https://api.openai.com/auth"`
}

func (codex) Tool() string { return "codex" }

// Links: codex reads $CODEX_HOME/auth.json, and CODEX_HOME is ~/.codex in every session; it follows a symlinked
// auth.json when it reads (storage.rs, File::open).
func (codex) Links() []Link { return []Link{{Home: ".codex/auth.json", Name: "codex-auth.json"}} }

// Held: the session gets codex's access token in its auth.json.
func (codex) Held() bool { return false }

func (codex) Token(b []byte) (string, error) {
	var a codexAuth
	if err := json.Unmarshal(b, &a); err != nil {
		return "", err
	}
	return a.Tokens.AccessToken, nil
}

func decodeJWT(tok string) (jwtClaims, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return jwtClaims{}, errors.New("not a JWT")
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return jwtClaims{}, fmt.Errorf("JWT payload: %w", err)
	}
	var c jwtClaims
	if err := json.Unmarshal(b, &c); err != nil {
		return jwtClaims{}, fmt.Errorf("JWT payload: %w", err)
	}
	return c, nil
}

func (codex) Parse(b []byte) (Credential, error) {
	var a codexAuth
	if err := json.Unmarshal(b, &a); err != nil {
		return Credential{}, err
	}
	t := a.Tokens
	switch {
	case a.AuthMode != "chatgpt":
		return Credential{}, fmt.Errorf("auth_mode is %q, not a ChatGPT login", a.AuthMode)
	case t.AccessToken == "" || t.RefreshToken == "" || t.IDToken == "":
		return Credential{}, errors.New("the login lacks a token")
	}
	id, err := decodeJWT(t.IDToken)
	if err != nil {
		return Credential{}, fmt.Errorf("id_token: %w", err)
	}
	access, err := decodeJWT(t.AccessToken)
	if err != nil {
		return Credential{}, fmt.Errorf("access_token: %w", err)
	}
	account := t.AccountID
	if c := id.Auth.AccountID; c != "" {
		if account != "" && account != c {
			return Credential{}, errors.New("account_id differs from the id_token's account")
		}
		account = c
	}
	cred := Credential{Account: account, Email: id.Email, Refreshed: a.LastRefresh}
	if cred.Email == "" {
		cred.Email = id.Profile.Email
	}
	if access.Exp > 0 {
		cred.Expires = time.Unix(int64(access.Exp), 0)
	}
	return cred, nil
}

// Session is the session's auth.json: the access token alone (also in id_token, as codex's own constructor for
// external tokens does, so the real id_token, which OpenAI's token exchange takes for an API key, never leaves the
// host), an empty refresh token, and the account.
func (p codex) Session(b []byte, now time.Time) ([]SessionFile, error) {
	cred, err := p.Parse(b)
	if err != nil {
		return nil, err
	}
	var a codexAuth
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(codexAuth{
		AuthMode: "chatgptAuthTokens",
		Tokens: codexTokens{IDToken: a.Tokens.AccessToken, AccessToken: a.Tokens.AccessToken, RefreshToken: "",
			AccountID: cred.Account},
		LastRefresh: now.UTC(),
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return []SessionFile{{Link: p.Links()[0], Data: append(out, '\n')}}, nil
}

// tokenAnswer is the token endpoint's answer; a refresh may leave any of them out.
type tokenAnswer struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

func (p codex) Refresh(ctx context.Context, c Doer, _ string, b []byte, now time.Time) ([]byte, error) {
	var a codexAuth
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{"client_id": codexClientID, "grant_type": "refresh_token",
		"refresh_token": a.Tokens.RefreshToken})
	var ans tokenAnswer
	if err := p.post(ctx, c, "/oauth/token", "application/json", body, &ans); err != nil {
		return nil, err
	}
	if ans.AccessToken == "" {
		return nil, errors.New("the refresh answer has no access token")
	}
	a.Tokens.AccessToken = ans.AccessToken
	if ans.IDToken != "" {
		a.Tokens.IDToken = ans.IDToken
	}
	if ans.RefreshToken != "" {
		a.Tokens.RefreshToken = ans.RefreshToken
	}
	a.LastRefresh = now.UTC()
	return json.MarshalIndent(a, "", "  ")
}

// Login is codex's device-code login: the owner enters a one-time code at the issuer's page in a browser on the
// host, emu polls until it is approved (15 minutes at most), then exchanges the authorization code for tokens.
func (p codex) Login(ctx context.Context, c Doer, _ string, w io.Writer, now time.Time) ([]byte, error) {
	var uc struct {
		DeviceAuthID string          `json:"device_auth_id"`
		UserCode     string          `json:"user_code"`
		UserCodeAlt  string          `json:"usercode"`
		Interval     json.RawMessage `json:"interval"`
	}
	body, _ := json.Marshal(map[string]string{"client_id": codexClientID})
	if err := p.post(ctx, c, "/api/accounts/deviceauth/usercode", "application/json", body, &uc); err != nil {
		var st statusError
		if errors.As(err, &st) && st.status == http.StatusNotFound {
			return nil, errors.New("device code sign-in is not enabled\n  fix: turn on \"device code sign-in for Codex\" in ChatGPT Settings > Security")
		}
		return nil, err
	}
	if uc.UserCode == "" {
		uc.UserCode = uc.UserCodeAlt
	}
	if uc.DeviceAuthID == "" || uc.UserCode == "" {
		return nil, errors.New("the device code answer has no code")
	}
	if _, err := fmt.Fprintf(w, "Open %s/codex/device in a browser on this Mac, sign in to ChatGPT and enter this one-time code:\n\n    %s\n\n"+
		"The code expires in 15 minutes. Enter it only for a login you started here with emu login add codex.\n",
		p.issuer, uc.UserCode); err != nil {
		return nil, err
	}
	code, err := p.pollDevice(ctx, c, uc.DeviceAuthID, uc.UserCode, interval(uc.Interval))
	if err != nil {
		return nil, err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {codexClientID}, "code": {code.AuthorizationCode},
		"redirect_uri": {p.issuer + "/deviceauth/callback"}, "code_verifier": {code.CodeVerifier}}
	var ans tokenAnswer
	if err := p.post(ctx, c, "/oauth/token", "application/x-www-form-urlencoded", []byte(form.Encode()), &ans); err != nil {
		return nil, fmt.Errorf("device code exchange: %w", err)
	}
	if ans.IDToken == "" || ans.AccessToken == "" || ans.RefreshToken == "" {
		return nil, errors.New("the token answer lacks a token")
	}
	id, err := decodeJWT(ans.IDToken)
	if err != nil {
		return nil, fmt.Errorf("id_token: %w", err)
	}
	return json.MarshalIndent(codexAuth{AuthMode: "chatgpt", Tokens: codexTokens{IDToken: ans.IDToken,
		AccessToken: ans.AccessToken, RefreshToken: ans.RefreshToken, AccountID: id.Auth.AccountID}, LastRefresh: now.UTC()}, "", "  ")
}

// deviceCode is the device-login poll's answer once the owner has approved it.
type deviceCode struct {
	AuthorizationCode string `json:"authorization_code"`
	CodeVerifier      string `json:"code_verifier"`
}

// pollDevice asks every interval whether the owner has entered the code: 403 and 404 mean not yet.
func (p codex) pollDevice(ctx context.Context, c Doer, id, userCode string, every time.Duration) (deviceCode, error) {
	ctx, cancel := context.WithTimeout(ctx, codexDeviceWait)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"device_auth_id": id, "user_code": userCode})
	for {
		var code deviceCode
		err := p.post(ctx, c, "/api/accounts/deviceauth/token", "application/json", body, &code)
		var st statusError
		switch {
		case err == nil && code.AuthorizationCode != "" && code.CodeVerifier != "":
			return code, nil
		case err == nil:
			return deviceCode{}, errors.New("the device login answer has no authorization code")
		case ctx.Err() != nil:
			return deviceCode{}, sys.Refuse("the device code expired before it was entered", "emu login add codex")
		case !errors.As(err, &st) || (st.status != http.StatusForbidden && st.status != http.StatusNotFound):
			return deviceCode{}, err
		}
		if err := p.sleep(ctx, every); err != nil {
			return deviceCode{}, sys.RefuseNoTry("the device code expired before it was entered; log in again for a new one")
		}
	}
}

// interval is the poll interval the device code answer gives, a string in codex's server (a number accepted too);
// 5 seconds when it gives none.
func interval(raw json.RawMessage) time.Duration {
	s := strings.Trim(string(raw), `"`)
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return 5 * time.Second
}

// Revoke revokes the refresh token, as codex's logout does.
func (p codex) Revoke(ctx context.Context, c Doer, _ string, b []byte) error {
	if len(b) == 0 {
		return nil // codex's login stores nothing until it has finished
	}
	var a codexAuth
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	if a.Tokens.RefreshToken == "" {
		return nil
	}
	body, _ := json.Marshal(map[string]string{"token": a.Tokens.RefreshToken, "token_type_hint": "refresh_token",
		"client_id": codexClientID})
	return p.post(ctx, c, "/oauth/revoke", "application/json", body, nil)
}

// statusError is an auth server's refusal. Its text names the status and the server's error code only: the body may
// echo a credential, so it is never shown.
type statusError struct {
	status int
	code   string
}

func (e statusError) Error() string {
	switch e.code {
	case "refresh_token_expired":
		return "the refresh token has expired"
	case "refresh_token_reused":
		return "the refresh token was already used elsewhere"
	case "refresh_token_invalidated":
		return "the refresh token was revoked"
	case "":
		return "the auth server answered " + strconv.Itoa(e.status)
	}
	return fmt.Sprintf("the auth server answered %d (%s)", e.status, e.code)
}

// post sends body to the issuer's path and decodes a 2xx answer into out (nil: ignored).
func (p codex) post(ctx context.Context, c Doer, path, contentType string, body []byte, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.issuer+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return statusError{status: resp.StatusCode, code: errorCode(b)}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// errorCode is an OAuth error answer's code: "error" as a string, or "error.code" as an object; "" when neither, or
// when it is not a plain identifier (it is shown to the owner).
func errorCode(b []byte) string {
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(b, &e) != nil || len(e.Error) == 0 {
		return ""
	}
	var code string
	if json.Unmarshal(e.Error, &code) != nil {
		var obj struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(e.Error, &obj) != nil {
			return ""
		}
		code = obj.Code
	}
	if len(code) > 64 || strings.IndexFunc(code, notIdent) >= 0 {
		return ""
	}
	return code
}

// notIdent reports whether r is outside the characters of an OAuth error code: ASCII letters, digits, _ - and '.'.
func notIdent(r rune) bool {
	return r != '_' && r != '-' && r != '.' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
