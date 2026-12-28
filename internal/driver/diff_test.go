package driver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/jpease/emu/internal/wsscript"
)

type exited int

func (e exited) Error() string { return "exited" }

func exitStatus(err error) int {
	var e exited
	if errors.As(err, &e) {
		return int(e)
	}
	return 0
}

// A session that prints without end is stopped, and the host keeps the limit's worth.
func TestReadDiffStopsAFloodingSession(t *testing.T) {
	chunk := bytes.Repeat([]byte("x"), 1<<20)
	d, err := ReadDiff(context.Background(), func(ctx context.Context, out io.Writer) error {
		for ctx.Err() == nil {
			_, _ = out.Write(chunk)
		}
		return exited(255)
	}, exitStatus)
	if err != nil || !d.Cut || d.Late || len(d.Text) != int(DiffLimit) {
		t.Errorf("cut %v, late %v, %d bytes, %v; want %d bytes, cut", d.Cut, d.Late, len(d.Text), err, DiffLimit)
	}
}

// What was read before the time limit is kept; a script that found nothing to read is an error.
func TestReadDiffStatus(t *testing.T) {
	read := func(rc int) (Diff, error) {
		return ReadDiff(context.Background(), func(_ context.Context, out io.Writer) error {
			_, _ = io.WriteString(out, "some\n")
			if rc == 0 {
				return nil
			}
			return exited(rc)
		}, exitStatus)
	}
	if d, err := read(0); err != nil || d.Late || d.Cut || string(d.Text) != "some\n" {
		t.Errorf("status 0: %+v, %v", d, err)
	}
	if d, err := read(wsscript.DiffLate); err != nil || !d.Late || string(d.Text) != "some\n" {
		t.Errorf("late: %+v, %v; want the text read so far", d, err)
	}
	for _, rc := range []int{wsscript.DiffNoClone, wsscript.DiffNoSeed, 1, 255} {
		if d, err := read(rc); err == nil || d.Text != nil {
			t.Errorf("status %d: %+v, %v; want an error", rc, d, err)
		}
	}
}
