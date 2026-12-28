package emu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
)

// platformConfirmer is emu-confirm beside the running emu binary.
func platformConfirmer(c *config.Config) importer.Confirmer {
	return helperConfirmer{path: filepath.Join(c.ExeDir, "emu-confirm")}
}

// confirmTimeout is how long the confirmation window may stay unanswered before the landing is refused.
const confirmTimeout = 15 * time.Minute

// What emu reads of emu-confirm's answer is bounded by confirmAnswerFixed, plus confirmAnswerCommit for each landing
// of the document, whose commit id (at most 64 hex digits) the answer names.
const (
	confirmAnswerFixed  = 4 << 10
	confirmAnswerCommit = 128
)

// helperConfirmer runs emu-confirm (vm/Sources/emu-confirm): the confirmation document on its stdin, and on stdout,
// once the owner pressed Confirm and passed Touch ID or the login password, the commit it covered and how the owner
// authenticated. Exit status 1 is a cancel. There is no other way to a Confirmed.
type helperConfirmer struct{ path string }

func (h helperConfirmer) ConfirmLanding(doc importer.Confirmation) (importer.Confirmed, error) {
	in, err := json.Marshal(doc)
	if err != nil {
		return importer.Confirmed{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), confirmTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.path)
	var out bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(in), &out, os.Stderr
	cmd.WaitDelay = 5 * time.Second
	sys.Section(sys.Stderr(), "waiting for your confirmation in the emu-confirm window")
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return importer.Confirmed{}, sys.RefuseNoTry(fmt.Sprintf("the confirmation was not answered within %s; nothing landed", confirmTimeout))
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return importer.Confirmed{}, sys.RefuseNoTry("the landing was not confirmed; nothing landed")
	case errors.Is(err, os.ErrNotExist):
		return importer.Confirmed{}, sys.Errorf("emu-confirm beside emu: %v; nothing landed\n%s", err, sys.TryLine("just install"))
	case err != nil:
		return importer.Confirmed{}, sys.Errorf("emu-confirm: %v; nothing landed", err)
	}
	var ok importer.Confirmed
	dec := json.NewDecoder(io.LimitReader(&out, confirmAnswerFixed+int64(len(doc.Landings))*confirmAnswerCommit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ok); err != nil {
		return importer.Confirmed{}, sys.Errorf("emu-confirm's answer cannot be read (%v); nothing landed", err)
	}
	return ok, nil
}
