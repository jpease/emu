// Command emu (enclosing mechanism for untrusted agents) runs AI coding agents in a Linux container or a
// per-session macOS VM and imports their work back as untrusted refs.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/jpease/emu/internal/cli"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run parses the command line first: help and usage errors need neither the config nor Docker.
func run(args []string, stdout, stderr io.Writer) int {
	if err := repo.DropGitEnv(); err != nil {
		return fail(stderr, err)
	}
	roots := sessionRoots()
	defer sys.StartTrace(roots...)()
	defer sys.StartProfile(roots...)()
	cmd, err := cli.ParseCommand(args)
	if err == nil {
		err = cli.Execute(context.Background(), cmd)
	}
	var ue sys.UsageError
	var ee sys.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ue):
		switch {
		case ue.Msg == "":
		case ue.Help:
			_, _ = fmt.Fprintln(stderr, ue.Msg)
		default:
			sys.Say(stderr, sys.ErrorLine, "%s", ue.Msg)
		}
		if ue.Help {
			_, _ = fmt.Fprint(stdout, cli.ExpandDocs(ue.Usage))
			return 0
		}
		_, _ = fmt.Fprint(stderr, cli.ExpandDocs(ue.Usage))
		return 2
	case errors.As(err, &ee):
		return ee.Code
	}
	return fail(stderr, err)
}

func fail(stderr io.Writer, err error) int {
	sys.Say(stderr, sys.ErrorLine, "%v", err)
	return 1
}

// sessionRoots are the directories emu mounts into sessions: its state and temp directories hold every bind mount's
// source. A trace file is refused inside them.
func sessionRoots() []string {
	if os.Getenv(sys.TraceEnv) == "" && os.Getenv(sys.PprofEnv) == "" {
		return nil
	}
	home, _ := os.UserHomeDir()
	env := config.EmuEnv(home, os.Getenv)
	return []string{env["EMU_STATE"], env["EMU_TMP"]}
}
