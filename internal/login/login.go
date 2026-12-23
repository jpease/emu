// Package login holds the shared logins: one store per tool on the host, which emu alone reads and writes.
// No session mounts a store or receives one. emu logs in from the host, refreshes ahead of expiry under the store's
// lock, and gives each session private files that carry an access token and never a refresh token
// (docs/design/omp-and-shared-logins.md 6.1).
package login

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Provider is one tool's login: how the owner logs in, how the store's credential is refreshed, which account it
// belongs to, and what a session of the tool receives. codex and omp are the two; the store, its lock, the
// pin, the write-back and both routes' delivery are shared. dir is the store's directory, which a provider that keeps
// its own files there (omp's agent directory) runs its tool against.
type Provider interface {
	// Tool is the tool's name, which names its store.
	Tool() string
	// Login runs the owner's login on the host, prompting on w, and returns the store's new content.
	Login(ctx context.Context, c Doer, dir string, w io.Writer, now time.Time) ([]byte, error)
	// Parse checks the store's content and reads what the helper decides on.
	Parse(b []byte) (Credential, error)
	// Refresh exchanges the stored credential with the provider and returns the store's new content.
	Refresh(ctx context.Context, c Doer, dir string, b []byte, now time.Time) ([]byte, error)
	// Session is what one session receives: files carrying an access token, never a refresh token, one per Links
	// entry.
	Session(b []byte, now time.Time) ([]SessionFile, error)
	// Held reports whether the key forwarder holds the access token (Token) instead of the session: such a login
	// gives the session no token at all, and serves beside a key the env file holds for another provider.
	Held() bool
	// Token is the access token b holds.
	Token(b []byte) (string, error)
	// Revoke asks the provider to revoke the stored login; best effort. b is the store's content, nil when there is
	// none: a login that did not finish may still have left a token in the provider's own files under dir.
	Revoke(ctx context.Context, c Doer, dir string, b []byte) error
	// Links are where the session's files appear in its HOME, also when none are staged: a link left by an earlier
	// session is removed then.
	Links() []Link
}

// Credential is what the helper reads from a store's content.
type Credential struct {
	Account   string    // the provider account the login belongs to: the pin
	Email     string    // for display; "" when unknown
	Expires   time.Time // when the access token a session gets expires; zero when it does not say
	Refreshed time.Time // the login or the last refresh; zero when unknown
}

// Link places one staged file in a session's HOME: ~/Home is a symlink to Name in the directory the session's files
// are staged in.
type Link struct {
	Home string // relative to HOME, slash-separated
	Name string // a plain file name in the staged directory
}

// Arg is the link step's argument for l (wsscript.LoginLinkScript): HOME-PATH=NAME.
func (l Link) Arg() string { return l.Home + "=" + l.Name }

// SessionFile is one file a session receives.
type SessionFile struct {
	Link
	Data []byte
}

// Doer sends an HTTP request: an *http.Client, or a fake in tests.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// requestTimeout bounds one request to a provider's auth server, as codex's own refresh does (45 s).
const requestTimeout = 45 * time.Second

// HTTPClient is the host's client for a provider's auth server: the host's own network and proxy settings, never a
// session's.
func HTTPClient() Doer { return &http.Client{Timeout: requestTimeout} }

var providers = map[string]Provider{"codex": newCodex(), "omp": newOmp()}

// For is tool's login provider, and false for a tool without a shared login.
func For(tool string) (Provider, bool) {
	p, ok := providers[tool]
	return p, ok
}

// Tools are the tools with a shared login, sorted.
func Tools() []string {
	out := make([]string, 0, len(providers))
	for t := range providers {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

// LinkArgs are the link step's arguments for tool's session, one per file; nil for a tool without a shared login.
func LinkArgs(tool string) []string {
	p, ok := For(tool)
	if !ok {
		return nil
	}
	var out []string
	for _, l := range p.Links() {
		out = append(out, l.Arg())
	}
	return out
}

// Stage writes files into dir, a fresh directory the session's route delivers read-only: each file created there
// exclusively, readable by the session's user, named by its Name only.
func Stage(dir string, files []SessionFile) error {
	for _, f := range files {
		if f.Name == "" || strings.ContainsAny(f.Name, "/\\") || f.Name == "." || f.Name == ".." {
			return os.ErrInvalid
		}
		p := filepath.Join(dir, f.Name)
		w, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		_, werr := w.Write(f.Data)
		if err := errors.Join(werr, w.Close(), os.Chmod(p, 0o644)); err != nil {
			return err
		}
	}
	return nil
}
