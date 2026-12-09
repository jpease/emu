// Package ghctx is the host-brokered GitHub context of emu run --issue, --pr and --issues, and the outbox emu outbox
// files from. Every GitHub call runs the host's gh with the host's credentials through a Runner; nothing here hands a
// token or a GitHub host to a session. What gh returns is rendered as Markdown delimited as untrusted input, and
// drafts read back from a session are parsed as data, never executed.
package ghctx

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// SessionDir is where a container session sees the staged context: a read-only bind of a host directory, outside the
// workspace and HOME volumes, so it is never exported and the session cannot change the host's copy.
const SessionDir = "/emu-context"

// OutboxDir is where a session's agent writes issue drafts, in its HOME volume (never exported).
const OutboxDir = "/home/agent/emu-outbox"

// Repo is a GitHub repository, owner/name: the policy's issues_repo.
type Repo struct{ Owner, Name string }

var (
	repoOwner = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	repoName  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// ParseRepo reads "owner/name". Hosts, URLs and anything else are refused: the repo is passed to gh -R as data.
func ParseRepo(s string) (Repo, error) {
	owner, name, ok := strings.Cut(s, "/")
	if !ok || !repoOwner.MatchString(owner) || !repoName.MatchString(name) || name == "." || name == ".." {
		return Repo{}, sys.Errorf("%q is not a GitHub repository as owner/name", s)
	}
	return Repo{Owner: owner, Name: name}, nil
}

func (r Repo) String() string { return r.Owner + "/" + r.Name }

// IsZero reports an unset repo.
func (r Repo) IsZero() bool { return r == Repo{} }

// Same reports whether r and o name the same repository; GitHub compares owner and name without case.
func (r Repo) Same(o Repo) bool {
	return strings.EqualFold(r.Owner, o.Owner) && strings.EqualFold(r.Name, o.Name)
}

// ParseNumber reads an issue or pull request number for flag.
func ParseNumber(flag, v string) (int, error) {
	n, err := strconv.ParseUint(v, 10, 31)
	if err != nil || n == 0 {
		return 0, sys.Errorf("%s needs an issue or pull request number, got %q", flag, v)
	}
	return int(n), nil
}
