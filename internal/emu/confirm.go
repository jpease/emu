package emu

import (
	"errors"

	"github.com/jpease/emu/internal/sys"
)

// console is where the destructive commands ask. Tests replace it.
var console = sys.StdConsole

// confirmDestroy settles a deletion before anything is deleted. --force (force) accepts it unasked, and also
// discards unimported work where the command checks for it, so one flag covers both. Otherwise a person
// must answer; under --no-input or without a terminal it refuses, naming the command that has --force.
func confirmDestroy(force bool, question, what string) error {
	ok, err := console().Confirm(force, question, what, sys.Rerun("--force"))
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("cancelled; nothing deleted")
	}
	return nil
}
