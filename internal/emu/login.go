package emu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// loginClient is the host's client for the providers' auth servers; tests replace it.
var loginClient = login.HTTPClient

// stagedLogin is what stageLogin gives a session: the directory its login files are staged in, the login's access
// token when the key forwarder holds it instead of the session (omp), and when that token ends.
type stagedLogin struct {
	dir     string        // "" for none
	key     *tool.HeldKey // nil for none
	expires time.Time     // zero for no login, or one the provider ends
}

// stageLogin gives a session of a tool with a shared login its private login files: it refreshes the host's
// store when the access token would not outlive the session's deadline, and writes the session's files (an access
// token, never the refresh token) into a fresh temp directory the route delivers read-only. A login the key forwarder
// holds (omp's) gives the session no token: the token goes to the forwarder, and the directory is left for the files
// the route writes that point the tool at the forwarder. It returns the staged login and its removal; nothing when
// the tool has no shared login, none is stored, or the env file holds a key the forwarder will hold for the session
// in the login's place (one credential per provider: the key wins).
func stageLogin(c *config.Config, ctx context.Context, o *driver.RunOptions, now time.Time) (stagedLogin, func(), error) {
	p, ok := login.For(string(o.Tool))
	if !ok {
		return stagedLogin{}, func() {}, nil
	}
	s := login.Open(c.StateDir, p.Tool())
	if !p.Held() {
		held, err := tool.WouldHoldKey(c, o.Tool)
		if err != nil {
			return stagedLogin{}, nil, err
		}
		if held {
			if has, _ := s.Exists(); has {
				sys.Info("the env file holds a %s key, which the key forwarder holds; the shared %s login is not staged", o.Tool, p.Tool())
			}
			return stagedLogin{}, func() {}, nil
		}
	}
	prep, ok, err := login.Prepare(ctx, s, p, loginClient(), now, now.Add(o.Timeout.Duration()))
	if err != nil || !ok {
		return stagedLogin{}, func() {}, err
	}
	for _, n := range prep.Notes {
		fmt.Fprintf(os.Stderr, "warning: %s\n", n)
	}
	dir, err := c.MkTemp(config.TempLogin, 0o755)
	if err != nil {
		return stagedLogin{}, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	if err := login.Stage(dir, prep.Files); err != nil {
		cleanup()
		return stagedLogin{}, nil, err
	}
	st := stagedLogin{dir: dir, expires: prep.Cred.Expires}
	if p.Held() {
		k, ok := tool.LoginKey(o.Tool, prep.Token)
		if !ok {
			cleanup()
			return stagedLogin{}, nil, sys.Errorf("the key forwarder cannot hold the %s login", p.Tool())
		}
		st.key = &k
		sys.Info("the shared %s login%s is held by the key forwarder: its access token is valid until %s; the session gets none",
			p.Tool(), forEmail(prep.Cred.Email), expiry(prep.Cred.Expires))
		return st, cleanup, nil
	}
	sys.Info("the shared %s login%s is staged read-only in the session: an access token valid until %s, no refresh token",
		p.Tool(), forEmail(prep.Cred.Email), expiry(prep.Cred.Expires))
	return st, cleanup, nil
}

func forEmail(e string) string {
	if e == "" {
		return ""
	}
	return " of " + e
}

func expiry(t time.Time) string {
	if t.IsZero() {
		return "the provider ends it"
	}
	return t.Local().Format("2006-01-02 15:04 MST")
}

// loginProvider is tool's provider, or a usage error naming the tools with a shared login.
func loginProvider(t string) (login.Provider, error) {
	p, ok := login.For(t)
	if !ok {
		return nil, sys.UsageError{Msg: fmt.Sprintf("no shared login for %q; tools with one: %v", t, login.Tools())}
	}
	return p, nil
}

// LoginAdd runs tool's login from the host and stores it as the login every session of the tool gets. A login
// over a stored one asks first; force skips the question.
func LoginAdd(c *config.Config, t string, force bool) error {
	p, err := loginProvider(t)
	if err != nil {
		return err
	}
	s := login.Open(c.StateDir, p.Tool())
	has, err := s.Exists()
	if err != nil {
		return err
	}
	if has {
		ok, err := console().Confirm(force, fmt.Sprintf("Replace the stored %s login?", p.Tool()),
			fmt.Sprintf("emu login add replaces the %s login in %s", p.Tool(), s.Dir()), sys.Rerun("--force"))
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("cancelled; the stored login is unchanged")
		}
	}
	// A login the forwarder holds is for another provider than the env file's key (omp: ChatGPT beside Anthropic), so
	// the two never displace each other.
	if !p.Held() {
		if held, err := tool.WouldHoldKey(c, tool.Tool(p.Tool())); err == nil && held {
			fmt.Fprintf(os.Stderr, "warning: the env file holds a %s key; while it does, the key forwarder holds it and this login is not staged\n", p.Tool())
		}
	}
	cred, err := login.Add(context.Background(), s, p, loginClient(), os.Stdout, time.Now())
	if err != nil {
		return err
	}
	fmt.Printf("stored the %s login%s (account %s) in %s; every %s session of every repo gets an access token from it\n",
		p.Tool(), forEmail(cred.Email), cred.Account, s.Dir(), p.Tool())
	return nil
}

// loginJSON is one store in emu login ls --json.
type loginJSON struct {
	Tool      string  `json:"tool"`
	Account   string  `json:"account"`
	Email     string  `json:"email"`
	Expires   *string `json:"expires"`   // RFC 3339; null when unknown
	Refreshed *string `json:"refreshed"` // RFC 3339; null when unknown
	Error     string  `json:"error"`     // "" when the store reads and matches its pin
}

func rfc3339(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

// LoginList prints the stored shared logins: tool, account, email, access token expiry, last refresh. No token is
// printed.
func LoginList(c *config.Config, asJSON bool) error {
	return listLogins(os.Stdout, login.List(c.StateDir), asJSON)
}

func listLogins(w io.Writer, sts []login.Status, asJSON bool) error {
	if asJSON {
		out := make([]loginJSON, 0, len(sts))
		for _, st := range sts {
			j := loginJSON{Tool: st.Tool, Account: st.Cred.Account, Email: st.Cred.Email,
				Expires: rfc3339(st.Cred.Expires), Refreshed: rfc3339(st.Cred.Refreshed)}
			if st.Err != nil {
				j.Error = st.Err.Error()
			}
			out = append(out, j)
		}
		return sys.WriteJSON(w, out)
	}
	if len(sts) == 0 {
		_, err := fmt.Fprintf(w, "no shared logins; emu login add TOOL adds one (TOOL: %s)\n", strings.Join(login.Tools(), ", "))
		return err
	}
	var b strings.Builder
	for _, st := range sts {
		if st.Err != nil {
			fmt.Fprintf(&b, "%s\terror: %v\n", st.Tool, st.Err)
			continue
		}
		fmt.Fprintf(&b, "%s\taccount %s%s\taccess token until %s\trefreshed %s\n", st.Tool, st.Cred.Account,
			forEmail(st.Cred.Email), expiry(st.Cred.Expires), refreshed(st.Cred.Refreshed))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func refreshed(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.Local().Format("2006-01-02 15:04 MST")
}

// LoginRemove revokes tool's stored login at the provider, best effort, and deletes the store, after asking; force
// skips the question. Sessions already running keep the access token they got until it expires.
func LoginRemove(c *config.Config, t string, force bool) error {
	p, err := loginProvider(t)
	if err != nil {
		return err
	}
	s := login.Open(c.StateDir, p.Tool())
	has, err := s.Exists()
	if err == nil && !has {
		has, err = s.Unfinished()
	}
	if err != nil {
		return err
	}
	if !has {
		return sys.Errorf("no %s login is stored", p.Tool())
	}
	if err := confirmDestroy(force, fmt.Sprintf("Revoke and delete the stored %s login?", p.Tool()),
		fmt.Sprintf("emu login rm revokes the %s login and deletes %s", p.Tool(), s.Dir())); err != nil {
		return err
	}
	revokeErr, err := login.Remove(context.Background(), s, p, loginClient())
	if err != nil {
		return err
	}
	if revokeErr != nil {
		fmt.Fprintf(os.Stderr, "warning: could not revoke the %s login at the provider (%v); it was deleted here, sign out of its sessions in the provider's settings\n", p.Tool(), revokeErr)
	}
	fmt.Printf("deleted the %s login; running sessions keep their access token until it expires\n", p.Tool())
	return nil
}
