package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/secretstore"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/term"
	"github.com/jpease/emu/internal/tool"
)

const setupUsage = `usage: emu setup

Take this host from an unpacked release or a build to a first session. Run it from the directory that holds the
binaries. It takes these steps in order and skips each one that is done, so after a failure run it again:

  1. copy the binaries into ~/.local/bin and, on macOS, load the reaper (emu install)
  2. print the line that puts ~/.local/bin on PATH, and add it to your shell's startup file if you say yes
  3. make the images sessions need (emu vm golden linux on macOS, emu build refresh)
  4. ask for a Claude token or Anthropic API key, without showing it, and store it in ~/.config/emu/env (mode 600)
  5. check the host (emu doctor)

It never uses sudo. The macOS VM route for Apple-platform repos has a setup of its own, which does.
With --no-input or without a terminal it stops where it needs the key.

Docs: {docs}/install.md#setting-up-emu-setup
`

type setupCommand struct{}

// RootRefusal is why emu setup does not run as root; Execute refuses before it writes anything.
func (setupCommand) RootRefusal() string {
	return "run it as yourself: it sets up your own account\n" + sys.TryLine("emu setup")
}

func (setupCommand) Exec(c *config.Config) error {
	steps, err := newHostSteps(c, "emu setup")
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return hostSetup{hostSteps: steps, envFile: filepath.Join(c.ConfigDir, "env"),
		startup:     startupFile(steps.env.GOOS, os.Getenv("SHELL"), home, os.Getenv("ZDOTDIR")),
		credentials: func() ([]string, error) { return heldCredentials(c) },
		setupToken:  func() error { return runOnTerminal("claude", "setup-token") },
		secret:      func() (string, error) { return term.ReadSecret(os.Stdin) },
	}.run(context.Background())
}

// hostSetup is emu setup.
type hostSetup struct {
	hostSteps
	envFile string
	startup string // the shell's startup file, "" for a shell emu does not know
	// credentials names the tools a session could log in for: a key in the env file or a shared login.
	credentials func() ([]string, error)
	setupToken  func() error           // runs claude setup-token on the terminal
	secret      func() (string, error) // reads a line without showing it
}

func (s hostSetup) run(ctx context.Context) error {
	if _, err := s.install(ctx); err != nil {
		return err
	}
	if err := s.path(); err != nil {
		return err
	}
	if _, err := s.images(ctx); err != nil {
		return err
	}
	tools, err := s.key()
	if err != nil {
		return err
	}
	if err := s.step("doctor"); err != nil {
		return err
	}
	emu := "emu"
	if !onPath(s.inst.dstDir, s.inst.path) {
		emu = filepath.Join(s.inst.dstDir, "emu")
	}
	first := string(tool.ToolClaude)
	if len(tools) > 0 {
		first = tools[0]
	}
	sys.Section(s.w, "emu is set up; to start a session, run this in a git repository\n%s", sys.TryLine(emu+" run "+first))
	return nil
}

// startupFile is the file the login shell named by shell reads at the start of each terminal; "" for a shell whose
// syntax pathLine does not fit. macOS terminals start login shells, for which bash reads .bash_profile alone.
func startupFile(goos, shell, home, zdotdir string) string {
	switch filepath.Base(shell) {
	case "zsh":
		if zdotdir != "" {
			return filepath.Join(zdotdir, ".zshrc")
		}
		return filepath.Join(home, ".zshrc")
	case "bash":
		if goos == "darwin" {
			return filepath.Join(home, ".bash_profile")
		}
		return filepath.Join(home, ".bashrc")
	}
	return ""
}

// path prints the line that puts the installed emu on PATH and adds it to the startup file after a yes. Nothing is
// asked or written when PATH has the directory or the file has the line.
func (s hostSetup) path() error {
	if onPath(s.inst.dstDir, s.inst.path) {
		return nil
	}
	line := pathLine(s.inst.dstDir)
	var have []byte
	if s.startup != "" {
		var err error
		if have, err = os.ReadFile(s.startup); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if slices.Contains(strings.Split(string(have), "\n"), line) {
		sys.Say(s.w, sys.NoteLine, "%s puts emu on PATH in new terminals; for this one\n%s", s.startup, sys.TryLine(line))
		return nil
	}
	sys.Say(s.w, sys.NoteLine, "%s is not on PATH; this line in your shell's startup file puts it there\n%s", s.inst.dstDir, sys.TryLine(line))
	if s.startup == "" || !s.con.CanAsk() {
		return nil
	}
	yes, err := s.con.Ask("Add it to " + s.startup + "?")
	if err != nil || !yes {
		return err
	}
	if len(have) > 0 && have[len(have)-1] != '\n' {
		line = "\n" + line
	}
	if err := appendTo(s.startup, line+"\n", 0o644, false); err != nil {
		return err
	}
	sys.Say(s.w, sys.StepLine, "added it to %s; new terminals have it", s.startup)
	return nil
}

// appendTo appends text to path, making the file with mode. With private it sets mode on an existing file too, before
// it writes.
func appendTo(path, text string, mode os.FileMode, private bool) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, mode)
	if err != nil {
		return err
	}
	if private {
		err = f.Chmod(mode)
	}
	if err == nil {
		_, err = f.WriteString(text)
	}
	return errors.Join(err, f.Close())
}

// heldCredentials are the tools a session of this host could log in for: those with a shared login and those the env
// file holds a key for. An encrypted env file counts as holding claude's: emu secrets set looks after that one.
func heldCredentials(c *config.Config) ([]string, error) {
	path := filepath.Join(c.ConfigDir, "env")
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if secretstore.IsEncrypted(b) {
		return []string{string(tool.ToolClaude)}, nil
	}
	held := sharedLogins(c.StateDir)
	if len(b) == 0 {
		return held, nil
	}
	for _, t := range []tool.Tool{tool.ToolClaude, tool.ToolCodex, tool.ToolGemini} {
		has, err := tool.WouldHoldKey(c, t)
		if err != nil {
			return nil, err
		}
		if has {
			held = append(held, string(t))
		}
	}
	return held, nil
}

// key asks for a model key when no tool has a credential, and stores it in the env file. It returns the tools that have
// one afterwards. An empty answer leaves the host without.
func (s hostSetup) key() ([]string, error) {
	if err := s.closeEnvFile(); err != nil {
		return nil, err
	}
	tools, err := s.credentials()
	if err != nil || len(tools) > 0 {
		return tools, err
	}
	if !s.con.CanAsk() {
		return nil, sys.Refuse("no model key in "+s.envFile+", and nothing here can ask for one\n"+
			"  every step before it is done; at a terminal, run:", "emu setup")
	}
	sys.Section(s.w, "a session needs a model key, which stays on this host\n"+
		"  with a Claude subscription, claude setup-token prints a token for it\n"+
		"  an Anthropic API key works too; for the other agents see docs/guides/credentials.md")
	if err := s.offerSetupToken(); err != nil {
		return nil, err
	}
	name, value, err := s.askKey()
	if err != nil {
		return nil, err
	}
	if value == "" {
		sys.Say(s.w, sys.NoteLine, "no key stored: until %s has one, emu run claude is refused and other agents stop at their login prompt", s.envFile)
		return nil, nil
	}
	if err := storeKey(s.envFile, name, value); err != nil {
		return nil, err
	}
	if tools, err = s.credentials(); err != nil {
		return nil, err
	}
	if len(tools) == 0 {
		return nil, sys.Errorf("%s has another %s line, which hides the one just added\n  fix: delete the line that has no value", s.envFile, name)
	}
	sys.Say(s.w, sys.StepLine, "stored %s in %s", name, s.envFile)
	return tools, nil
}

// closeEnvFile makes an env file others can read owner-only: a session refuses one that is not.
func (s hostSetup) closeEnvFile() error {
	st, err := os.Stat(s.envFile)
	if errors.Is(err, fs.ErrNotExist) || err == nil && st.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if err == nil {
		err = os.Chmod(s.envFile, 0o600)
	}
	if err != nil {
		return err
	}
	sys.Say(s.w, sys.StepLine, "made %s readable by you alone", s.envFile)
	return nil
}

// offerSetupToken offers to run claude setup-token where the host has claude. A failure leaves the question for the
// key.
func (s hostSetup) offerSetupToken() error {
	if _, err := s.env.Look("claude"); err != nil {
		return nil
	}
	yes, err := s.con.Ask("Run claude setup-token now?")
	if err != nil || !yes {
		return err
	}
	if err := s.setupToken(); err != nil {
		sys.Say(s.w, sys.WarnLine, "claude setup-token failed: %v", err)
	}
	return nil
}

// askKey reads a credential until it is one of Anthropic's, with the variable it belongs in, or is empty.
func (s hostSetup) askKey() (name, value string, err error) {
	for {
		_, _ = fmt.Fprint(s.con.Out, "Paste the token or key (it is not shown; Enter skips): ")
		value, err = s.secret()
		_, _ = fmt.Fprintln(s.con.Out)
		if errors.Is(err, term.ErrInterrupted) {
			return "", "", sys.ExitError{Code: 130}
		}
		if err != nil {
			return "", "", err
		}
		value = strings.TrimSpace(value)
		if name = keyName(value); name != "" || value == "" {
			return name, value, nil
		}
		sys.Say(s.w, sys.WarnLine, "that is neither a Claude token (sk-ant-oat...) nor an Anthropic API key (sk-ant-api...)")
	}
}

// keyName is the env file variable the credential value belongs in, "" when it is not one of Anthropic's.
func keyName(value string) string {
	if strings.ContainsFunc(value, func(r rune) bool { return r > unicode.MaxASCII || !unicode.IsGraphic(r) || r == ' ' }) {
		return ""
	}
	switch {
	case strings.HasPrefix(value, "sk-ant-oat"):
		return "CLAUDE_CODE_OAUTH_TOKEN"
	case strings.HasPrefix(value, "sk-ant-api"):
		return "ANTHROPIC_API_KEY"
	}
	return ""
}

// storeKey appends NAME=value to the env file at path. The file is owner-only before the value is written to it.
func storeKey(path, name, value string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	have, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	line := name + "=" + value + "\n"
	if len(have) > 0 && have[len(have)-1] != '\n' {
		line = "\n" + line
	}
	return appendTo(path, line, 0o600, true)
}
