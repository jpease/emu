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

// ParseRepoURL reads a git URL that names a repository on a GitHub host, in one of the forms
// https://HOST/OWNER/NAME[.git], ssh://git@HOST/OWNER/NAME[.git] or git@HOST:OWNER/NAME[.git], and returns the host
// (lower case) and the repository. Anything else (another scheme or user, a port, a query, a path of another depth)
// is refused: emu land --push checks the URL a remote really reaches against the policy's push_repo.
func ParseRepoURL(s string) (string, Repo, error) {
	refuse := sys.Errorf("%s is not a GitHub repository URL (https://HOST/OWNER/NAME, ssh://git@HOST/OWNER/NAME or git@HOST:OWNER/NAME)", ShowURL(s))
	var hostPart, path string
	switch {
	case strings.HasPrefix(s, "https://"):
		hostPart, path, _ = strings.Cut(strings.TrimPrefix(s, "https://"), "/")
	case strings.HasPrefix(s, "ssh://git@"):
		hostPart, path, _ = strings.Cut(strings.TrimPrefix(s, "ssh://git@"), "/")
	case strings.HasPrefix(s, "git@"):
		hostPart, path, _ = strings.Cut(strings.TrimPrefix(s, "git@"), ":")
	default:
		return "", Repo{}, refuse
	}
	host, err := ParseHost(hostPart)
	if err != nil {
		return "", Repo{}, refuse
	}
	r, err := ParseRepo(strings.TrimSuffix(path, ".git"))
	if err != nil {
		return "", Repo{}, refuse
	}
	return host, r, nil
}

// ShowURL is a git URL as emu prints it: sanitized to one line, with the user part of a URL with a scheme, other than
// git, replaced by "***", so a token kept in a remote's URL is not printed.
func ShowURL(s string) string {
	if scheme, rest, ok := strings.Cut(s, "://"); ok {
		auth, _, _ := strings.Cut(rest, "/")
		if at := strings.LastIndex(auth, "@"); at >= 0 && auth[:at] != "git" {
			s = scheme + "://***" + rest[at:]
		}
	}
	return sys.SanitizeLine(s)
}

// MaxTaskIssues is how many issues one task names: every session of the task stages them all.
const MaxTaskIssues = 20

// ParseNumberList reads the issue numbers of flag from v, separated by commas or spaces ("187,197" or "187 197").
func ParseNumberList(flag, v string) ([]int, error) {
	var out []int
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
		n, err := ParseNumber(flag, f)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// CheckTaskIssues refuses the issue numbers (already parsed, so positive) a task names when there are more than
// MaxTaskIssues, or one twice.
func CheckTaskIssues(nums []int) error {
	if len(nums) > MaxTaskIssues {
		return sys.RefuseNoTry("a task names at most " + strconv.Itoa(MaxTaskIssues) + " issues, got " + strconv.Itoa(len(nums)))
	}
	seen := make(map[int]bool, len(nums))
	for _, n := range nums {
		if seen[n] {
			return sys.RefuseNoTry("issue " + strconv.Itoa(n) + " is named twice; a task names each issue once")
		}
		seen[n] = true
	}
	return nil
}

// ParseNumber reads an issue or pull request number for flag.
func ParseNumber(flag, v string) (int, error) {
	n, err := strconv.ParseUint(v, 10, 31)
	if err != nil || n == 0 {
		return 0, sys.Errorf("%s needs an issue or pull request number, got %q", flag, v)
	}
	return int(n), nil
}
