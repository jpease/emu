package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/sys"
)

// Only an origin on the policy's GitHub host names a tracker to suggest.
func TestOriginTracker(t *testing.T) {
	for _, tc := range []struct{ url, host, want string }{
		{"git@github.com:acme/app.git\n", "", "acme/app"},
		{"https://github.com/acme/app\n", "", "acme/app"},
		{"https://ghe.example.com/acme/app.git\n", "ghe.example.com", "acme/app"},
		{"https://ghe.example.com/acme/app.git\n", "", ""},
		{"https://github.com/acme/app.git\n", "ghe.example.com", ""},
		{"git@gitlab.com:acme/app.git\n", "", ""},
		{"/srv/git/app.git\n", "", ""},
	} {
		got := ""
		if r, ok := originTracker(tc.url, tc.host); ok {
			got = r.String()
		}
		if got != tc.want {
			t.Errorf("%q on %q: %q, want %q", tc.url, tc.host, got, tc.want)
		}
	}
}

// The offer writes the policy only on a yes, shows the exact line and file first, and a no is remembered.
func TestOfferTracker(t *testing.T) {
	broken := errors.New("read-only")
	for _, tc := range []struct {
		name, answer string
		fail         error
		set, marked  bool
	}{
		{"accepted", "y\n", nil, true, false},
		{"declined", "n\n", nil, false, true},
		{"no answer", "\n", nil, false, true},
		{"the edit fails", "y\n", broken, true, false},
	} {
		asked := filepath.Join(t.TempDir(), "host", "app.no-tracker")
		var out bytes.Buffer
		wrote := false
		set, err := offerTracker(sys.Console{In: strings.NewReader(tc.answer), Out: &out, TTY: true}, ghctx.Repo{Owner: "acme", Name: "app"},
			"/cfg/policy.toml", asked, func() error { wrote = true; return tc.fail })
		if set != tc.set || wrote != tc.set || !errors.Is(err, tc.fail) {
			t.Errorf("%s: set %v, wrote %v, err %v", tc.name, set, wrote, err)
		}
		if _, err := os.Stat(asked); (err == nil) != tc.marked {
			t.Errorf("%s: marker: %v, want marked %v", tc.name, err, tc.marked)
		}
		if !strings.Contains(out.String(), `issues_repo = "acme/app" in /cfg/policy.toml`) {
			t.Errorf("%s: the question lacks the line and file:\n%s", tc.name, out.String())
		}
	}
}
