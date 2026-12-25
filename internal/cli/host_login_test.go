package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/hostprofile"
	"github.com/jpease/emu/internal/sys"
)

// emu lead starts a tool that keeps a login of its own only once it has one: it offers the login, and otherwise starts
// nothing and names the command. Database files a session could have written are moved aside before the login, which
// runs unconfined.
func TestOfferLogin(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answer  string
		tty     bool
		logged  bool
		works   bool // the login the owner runs succeeds
		refused bool
		ran     bool
		broken  bool // the check fails for a reason of its own
	}{
		{name: "logged in", tty: true, logged: true},
		{name: "no terminal", refused: true},
		{name: "declined", tty: true, answer: "n\n", refused: true},
		{name: "accepted", tty: true, answer: "y\n", works: true, ran: true},
		{name: "accepted, login failed", tty: true, answer: "y\n", refused: true, ran: true},
		{name: "the check itself fails", tty: true, broken: true},
	} {
		agent, aside := t.TempDir(), t.TempDir()
		planted := filepath.Join(agent, "agent.db")
		if err := os.WriteFile(planted, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		logged, ran := tc.logged, false
		l := &hostprofile.Login{Run: []string{"omp", "login"}, Check: []string{"srt"}, Fresh: filepath.Join(agent, "*.db*"), Aside: aside}
		err := offerLogin(sys.Console{In: strings.NewReader(tc.answer), Out: &bytes.Buffer{}, TTY: tc.tty}, "omp", l,
			func() error {
				if tc.broken {
					return errors.New("crashed")
				}
				if logged {
					return nil
				}
				return errNoLogin
			},
			func() error {
				ran = true
				if _, err := os.Stat(planted); !os.IsNotExist(err) {
					t.Errorf("%s: the session's database was still there at login (%v)", tc.name, err)
				}
				logged = tc.works
				return nil
			})
		if (err != nil) != tc.refused || ran != tc.ran {
			t.Errorf("%s: err %v, login ran %v", tc.name, err, ran)
		}
		if err != nil && !strings.Contains(err.Error(), "try: omp login") {
			t.Errorf("%s: the refusal names no login command: %v", tc.name, err)
		}
	}
}
