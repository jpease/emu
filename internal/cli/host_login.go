package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/hostprofile"
	"github.com/jpease/emu/internal/sys"
)

// loginCheckLimit bounds a login check, which may refresh a token over the network.
const loginCheckLimit = 30 * time.Second

// ensureLogin makes sure the tool of profile p can log in before emu lead starts it, offering to log in when it keeps
// a login of its own and has none.
func ensureLogin(p hostprofile.Profile, repoDir string) error {
	l := p.Login
	if l == nil || slices.ContainsFunc(l.KeyVars, func(v string) bool { return os.Getenv(v) != "" }) {
		return nil
	}
	if l.Check == nil {
		sys.Note("%s", l.Note())
		return nil
	}
	check := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), loginCheckLimit)
		defer cancel()
		cmd := exec.CommandContext(ctx, l.Check[0], l.Check[1:]...)
		cmd.Dir, cmd.Env = repoDir, p.Environ(os.Environ())
		// Its stdout is the token: never shown or kept.
		var said bytes.Buffer
		cmd.Stderr = &said
		err := cmd.Run()
		switch {
		case err == nil:
			return nil
		case bytes.Contains(said.Bytes(), []byte(l.Missing)):
			return errNoLogin
		}
		return fmt.Errorf("%w: %s", err, sys.SanitizeLine(firstLine(strings.TrimSpace(said.String()))))
	}
	run := func() error {
		// Unconfined, so not in the repo, whose files the tool would read.
		dir, err := os.MkdirTemp("", "emu-login")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		cmd := exec.Command(l.Run[0], l.Run[1:]...)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), l.Env...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	return offerLogin(sys.StdConsole(), p.Tool.String(), l, check, run)
}

// errNoLogin is a login check's answer that there is no login.
var errNoLogin = errors.New("no login")

// offerLogin is ensureLogin's decision: check returns errNoLogin when there is no login, and run logs in at the
// terminal. A check that fails any other way stops nothing.
func offerLogin(con sys.Console, tool string, l *hostprofile.Login, check, run func() error) error {
	err := check()
	if err == nil {
		return nil
	}
	if !errors.Is(err, errNoLogin) {
		sys.Note("cannot tell whether %s is logged in: %v\n%s", tool, err, l.Note())
		return nil
	}
	what := tool + " has no login under this profile, so it was not started"
	if !con.CanAsk() {
		return sys.Refuse(what+"\n  "+l.Why, l.Command())
	}
	refusal := sys.Refuse(what, l.Command())
	sys.Say(con.Out, sys.NoteLine, "%s keeps a login of its own under this profile\n  %s", tool, l.Why)
	yes, err := con.Ask("Log in now?")
	if err != nil {
		return err
	}
	if !yes {
		return refusal
	}
	if err := moveAside(l.Fresh, l.Aside); err != nil {
		return err
	}
	if err := run(); err != nil {
		return sys.Errorf("the %s login failed: %v\n%s", tool, err, sys.TryLine(l.Command()))
	}
	if check() != nil {
		return refusal
	}
	return nil
}

// moveAside moves the files matching glob into dir, replacing what an earlier login left there. The sandboxed tool can
// write them and the login that follows runs unconfined, so it must not read them.
func moveAside(glob, dir string) error {
	if glob == "" {
		return nil
	}
	files, err := filepath.Glob(glob)
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := os.Rename(f, filepath.Join(dir, filepath.Base(f)+".before-login")); err != nil {
			return err
		}
	}
	return nil
}
