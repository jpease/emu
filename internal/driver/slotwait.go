package driver

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// SlotJitter is the most a queued session's retry is put off past its second.
const SlotJitter = 500 * time.Millisecond

// AwaitSlot calls try until it takes what a session needs of the host: until why is "". Without wait the first why is
// the refusal, which hint ends. With wait it says once why it waits and until what, and tries again a jittered second
// apart (after is the clock), so that queued sessions do not retry in step. The wait is the trace's slot.wait queue,
// one probe a try.
func AwaitSlot(ctx context.Context, after func(time.Duration) <-chan time.Time, wait bool, hint string,
	try func() (why, until string, err error)) (err error) {
	_, poll := sys.StartPoll(ctx, "slot.wait", sys.WithKind(sys.KindQueue))
	defer func() { poll.End(err) }()
	said := ""
	for {
		poll.Probe()
		why, until, err := try()
		poll.Probed(err == nil && why == "")
		if err != nil || why == "" {
			return err
		}
		if !wait {
			return sys.Errorf("%s; run again when %s%s", why, until, hint)
		}
		if said != until {
			sys.Info("%s; waiting until %s", why, until)
			said = until
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-after(time.Second + rand.N(SlotJitter)):
		}
	}
}
