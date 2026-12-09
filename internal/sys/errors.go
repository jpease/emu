package sys

import (
	"fmt"
)

// ExitError carries a child's exit status up to main without printing anything.
type ExitError struct{ Code int }

func (e ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// Errorf builds an error that main prints as "error: ...".
func Errorf(format string, a ...any) error { return fmt.Errorf(format, a...) }

// UsageError makes main print usage text instead of an "error:" line (exit 2, or 0 for an explicit --help).
type UsageError struct {
	Msg   string
	Help  bool   // the user asked for help: print usage and exit 0
	Usage string // the text for the command line that was parsed; ParseCommand fills it in
}

func (e UsageError) Error() string { return e.Msg }
