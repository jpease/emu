package cli

import (
	"cmp"
	"errors"
	"fmt"
	"os"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// afterSession is what emu run does once the session ended and its landing question was answered: it points at the
// drafts the session left in the outbox, and offers to start emu outbox --file on them. err is emu.Run's result, and
// only a session that started (its exit status is the tool's) leaves drafts to offer.
func afterSession(c *config.Config, repoArg string, name repo.WorkspaceName, err error, con sys.Console) {
	var ee sys.ExitError
	if !errors.As(err, &ee) || driver.SessionStartFailed(ee.Code) || !con.CanAsk() || !con.OutTTY {
		return
	}
	obs, lerr := loadOutboxes(c, cmp.Or(repoArg, "."), name, nil)
	if lerr != nil {
		sys.Note("cannot read the session's outbox: %v", lerr)
		return
	}
	ready, unset := outboxOffer(obs)
	switch {
	case ready == 0:
		return
	case unset:
		sys.Note("the session left %d outbox draft(s) that cannot be filed\n  issues_repo is unset for this repo in policy.toml\n%s", ready, sys.TryLine("emu outbox"+name.Flag()))
		return
	}
	ok, aerr := con.Ask(fmt.Sprintf("File %d outbox draft(s) now? Each is shown in full and confirmed first.", ready))
	if aerr != nil || !ok {
		return
	}
	if ferr := (outboxCommand{repo: repoArg, name: name, file: true}).Exec(c); ferr != nil {
		sys.Say(os.Stderr, sys.ErrorLine, "%v", ferr)
	}
}

// outboxOffer counts the drafts --file would offer across obs, and reports whether one of the routes that holds
// some has no issues_repo to file them to.
func outboxOffer(obs []outbox) (ready int, unset bool) {
	for _, ob := range obs {
		n := len(ob.ready())
		ready += n
		if n > 0 && ob.target.IsZero() {
			unset = true
		}
	}
	return ready, unset
}
