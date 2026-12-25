package login

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// Margin is how long past a session's deadline the access token it gets must stay valid: it covers the time between
// the refresh and the tool's start (seeding, booting a VM).
const Margin = 10 * time.Minute

// staleAfter is when a login whose access token states no expiry is refreshed anyway, as codex itself does (its
// TOKEN_REFRESH_INTERVAL, 8 days).
const staleAfter = 8 * 24 * time.Hour

// NeedsRefresh reports whether c must be refreshed before a session that needs its access token until until: the
// token expires before then or, when it states no expiry, the last refresh is older than staleAfter.
func NeedsRefresh(c Credential, now, until time.Time) bool {
	if !c.Expires.IsZero() {
		return c.Expires.Before(until)
	}
	return c.Refreshed.Before(now.Add(-staleAfter))
}

// Prepared is what one session start gets from a store.
type Prepared struct {
	Files []SessionFile
	// Token is the access token the key forwarder holds for the session, for a provider whose login it holds (Held);
	// "" otherwise.
	Token string
	Cred  Credential // what the files or the token carry
	// Notes are for the owner: a refresh that failed while the old token still serves, or a token that ends before
	// the session's deadline.
	Notes []string
}

// Prepare is the helper's step at a session's start. Under the store's lock it reads the login, checks it against
// the pinned account, refreshes it when its access token would expire before deadline plus Margin, writes the
// refreshed login back, and returns the session's files. ok is false when the store holds no login. A refresh that
// fails leaves the store as it was; the session still starts on the old token when that outlives now plus Margin,
// with a note, and is refused otherwise.
func Prepare(ctx context.Context, s Store, p Provider, c Doer, now, deadline time.Time) (prep Prepared, ok bool, err error) {
	if has, err := s.Exists(); err != nil || !has {
		return Prepared{}, false, err
	}
	unlock, err := s.lock()
	if err != nil {
		return Prepared{}, false, err
	}
	defer unlock()
	b, err := s.Read()
	if errors.Is(err, fs.ErrNotExist) {
		return Prepared{}, false, nil
	}
	if err != nil {
		return Prepared{}, false, err
	}
	pin, cred, err := checkPinned(s, p, b)
	if err != nil {
		return Prepared{}, false, sys.Refuse(err.Error(), "emu login add "+string(p.Tool()))
	}
	if NeedsRefresh(cred, now, deadline.Add(Margin)) {
		b, cred, err = refresh(ctx, s, p, c, b, cred, pin, now, &prep)
		if err != nil {
			return Prepared{}, false, err
		}
	}
	if !cred.Expires.IsZero() && cred.Expires.Before(deadline) {
		prep.Notes = append(prep.Notes, fmt.Sprintf("the %s login's access token expires at %s, before this session's deadline (%s); %s then fails with an authorization error and the session must be started again",
			p.Tool(), stamp(cred.Expires), stamp(deadline), p.Tool()))
	}
	if prep.Files, err = p.Session(b, now); err != nil {
		return Prepared{}, false, err
	}
	if p.Held() {
		if prep.Token, err = p.Token(b); err != nil {
			return Prepared{}, false, err
		}
	}
	prep.Cred = cred
	return prep, true, nil
}

// checkPinned parses b and refuses it unless its account is the pinned one.
func checkPinned(s Store, p Provider, b []byte) (string, Credential, error) {
	pin, err := s.Pin()
	if err != nil {
		return "", Credential{}, sys.Errorf("the %s login store has no readable account record (%v)", p.Tool(), err)
	}
	cred, err := p.Parse(b)
	if err != nil {
		return "", Credential{}, sys.Errorf("the %s login store cannot be read (%v)", p.Tool(), err)
	}
	if pin == "" || cred.Account != pin {
		return "", Credential{}, sys.Errorf("the %s login in %s is for another account than the one recorded at login", p.Tool(), s.Dir())
	}
	return pin, cred, nil
}

// refresh refreshes b and writes the result back. A failed request or an answer for another account keeps b, and is
// an error only when b's token does not outlive now plus Margin; a failed write keeps the new token for this session
// and says the stored one may be spent.
func refresh(ctx context.Context, s Store, p Provider, c Doer, b []byte, cred Credential, pin string, now time.Time, prep *Prepared) ([]byte, Credential, error) {
	nb, ncred, err := exchange(ctx, p, c, s.Dir(), b, pin, now)
	if err != nil {
		if !cred.Expires.IsZero() && cred.Expires.After(now.Add(Margin)) {
			prep.Notes = append(prep.Notes, fmt.Sprintf("could not refresh the %s login (%v); the session gets the current access token, valid until %s", p.Tool(), err, stamp(cred.Expires)))
			return b, cred, nil
		}
		return nil, Credential{}, sys.Refuse(fmt.Sprintf("could not refresh the %s login (%v), and its access token has expired", p.Tool(), err), "emu login add "+string(p.Tool()))
	}
	if err := s.writeCred(nb); err != nil {
		prep.Notes = append(prep.Notes, fmt.Sprintf("refreshed the %s login but could not save it (%v); the stored refresh token may now be spent, and if the next session's refresh fails, log in again\n%s", p.Tool(), err, sys.TryLine("emu login add "+string(p.Tool()))))
	}
	return nb, ncred, nil
}

// exchange is one refresh, checked: the answer must parse and be for the pinned account.
func exchange(ctx context.Context, p Provider, c Doer, dir string, b []byte, pin string, now time.Time) ([]byte, Credential, error) {
	nb, err := p.Refresh(ctx, c, dir, b, now)
	if err != nil {
		return nil, Credential{}, err
	}
	ncred, err := p.Parse(nb)
	if err != nil {
		return nil, Credential{}, err
	}
	if ncred.Account != pin {
		return nil, Credential{}, errors.New("the provider answered for another account")
	}
	return nb, ncred, nil
}

// Add runs p's login from the host and stores it, with its account as the pin. The store is written only after the
// login succeeded, under the store's lock. A failure of a first login leaves nothing (abandon); one of a replacement
// deletes nothing, as the stored login may still serve.
func Add(ctx context.Context, s Store, p Provider, c Doer, w io.Writer, now time.Time) (Credential, error) {
	if err := s.ensureDir(); err != nil {
		return Credential{}, err
	}
	had, err := s.Exists()
	if err != nil {
		return Credential{}, err
	}
	cred, err := addLogin(ctx, s, p, c, w, now)
	if err == nil || had {
		return cred, err
	}
	if aerr := abandon(ctx, s, p, c); aerr != nil {
		err = fmt.Errorf("%w; the login %s made could not be removed cleanly (%v): sign out of it in ChatGPT's settings", err, p.Tool(), aerr)
	}
	return Credential{}, err
}

// addLogin is Add's login, its checks and the write. The lock is not held while the owner logs in, so sessions do
// not wait for them.
func addLogin(ctx context.Context, s Store, p Provider, c Doer, w io.Writer, now time.Time) (Credential, error) {
	b, err := p.Login(ctx, c, s.Dir(), w, now)
	if err != nil {
		return Credential{}, err
	}
	cred, err := p.Parse(b)
	if err != nil {
		return Credential{}, err
	}
	if cred.Account == "" {
		return Credential{}, sys.Errorf("the %s login names no account", p.Tool())
	}
	unlock, err := s.lock()
	if err != nil {
		return Credential{}, err
	}
	defer unlock()
	if err := s.writeCred(b); err != nil {
		return Credential{}, err
	}
	return cred, s.writePin(cred.Account)
}

// abandon revokes what a failed first login left and deletes the store, unless a login is stored by now (another
// emu login add finished meanwhile).
func abandon(ctx context.Context, s Store, p Provider, c Doer) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if has, err := s.Exists(); err != nil || has {
		return err
	}
	return errors.Join(p.Revoke(ctx, c, s.Dir(), nil), s.remove())
}

// Status is one store as emu login ls shows it.
type Status struct {
	Tool string
	Cred Credential
	Err  error // the store exists but cannot be read, does not match its pin, or wraps ErrUnfinished
}

// ErrUnfinished is the Status.Err of a login that was started and not finished (Store.Unfinished).
var ErrUnfinished = errors.New("a login was started and not finished")

// List is every store that exists under stateDir, in tool order.
func List(stateDir string) []Status {
	var out []Status
	for _, t := range Tools() {
		if st, ok := status(Open(stateDir, t), t); ok {
			out = append(out, st)
		}
	}
	return out
}

// status is tool's store s as List shows it; ok is false when there is neither a login nor an unfinished one.
func status(s Store, tool string) (st Status, ok bool) {
	st.Tool = tool
	has, err := s.Exists()
	switch {
	case err != nil:
		st.Err = err
	case has:
		p, _ := For(tool)
		var b []byte
		if b, err = s.Read(); err == nil {
			if _, st.Cred, err = checkPinned(s, p, b); err != nil {
				// The status is also emu login status --json's, so the command stays in the one line.
				err = fmt.Errorf("%w; run emu login add %s", err, tool)
			}
		}
		st.Err = err
	default:
		unfinished, err := s.Unfinished()
		switch {
		case err != nil:
			st.Err = err
		case unfinished:
			st.Err = fmt.Errorf("%w; run emu login add %s or emu login rm %s", ErrUnfinished, tool, tool)
		default:
			return Status{}, false
		}
	}
	return st, true
}

// Remove revokes the stored login at the provider, best effort, and deletes the store under its lock. revokeErr says
// why the revocation failed; the store is deleted either way.
func Remove(ctx context.Context, s Store, p Provider, c Doer) (revokeErr, err error) {
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	b, err := s.Read()
	if errors.Is(err, fs.ErrNotExist) {
		b, err = nil, nil // no credential.json: the provider may still have files to revoke from
	}
	if err == nil {
		err = p.Revoke(ctx, c, s.Dir(), b)
	}
	revokeErr = err
	return revokeErr, s.remove()
}

func stamp(t time.Time) string { return t.Local().Format("2006-01-02 15:04 MST") }
