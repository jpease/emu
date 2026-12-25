package ghctx

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/sys"
)

// Runner runs the host's gh with args, feeding it stdin, and returns its standard output. Tests use a fake; nothing
// else may reach GitHub.
type Runner interface {
	Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error)
}

// HostGH runs gh from the host's PATH with the host's own login (its keyring or GH_TOKEN). Every call names the
// repository with -R, and runs in emu's temp directory, never the repo, so gh reads no repo configuration.
type HostGH struct {
	Dir  string
	Host string // the GitHub host gh talks to; "" is DefaultHost
}

// DefaultHost is the GitHub host gh is pinned to unless the policy's gh_host names another (a GitHub Enterprise one).
const DefaultHost = "github.com"

// ghDropped are the variables of the owner's shell that redirect gh (the repo, the host's editor or browser) or
// change how it runs (a forced terminal, debug output); none may reach it.
var ghDropped = []string{"GH_REPO", "GH_FORCE_TTY", "GH_DEBUG", "GH_BROWSER", "BROWSER", "GH_EDITOR", "GH_HOST"}

// ghEnv is the environment gh runs with: environ without ghDropped, then GH_HOST pinned to host ("" is DefaultHost)
// and gh's prompts, pager, colour and update checks off. Pure, so a test can read it.
func ghEnv(environ []string, host string) []string {
	if host == "" {
		host = DefaultHost
	}
	out := make([]string, 0, len(environ)+5)
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(ghDropped, name) {
			out = append(out, kv)
		}
	}
	return append(out, "GH_HOST="+host, "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1", "GH_PAGER=cat")
}

var hostName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// ParseHost checks a gh_host value: a bare host name, no scheme, port or path.
func ParseHost(s string) (string, error) {
	if !hostName.MatchString(s) || !strings.Contains(s, ".") {
		return "", sys.Errorf("%q is not a GitHub host name such as github.com", s)
	}
	return strings.ToLower(s), nil
}

// Run runs gh without prompts, pager, colour or update checks. Its error carries gh's first error line, sanitized.
func (h HostGH) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, sys.Errorf("gh not found on the host's PATH: emu runs the host's gh with the host's login; install it, then log in\n%s\n%s",
			sys.TryLine("brew install gh"), sys.TryLine("gh auth login"))
	}
	// gh is killed once its output passes MaxOutput, so one enormous thread cannot stall or fill emu.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = h.Dir
	cmd.Env = ghEnv(os.Environ(), h.Host)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out := &limitBuffer{max: MaxOutput, cancel: cancel}
	cmd.Stdout = out
	if err := sys.RunCmd(ctx, cmd); err != nil {
		if out.over {
			return nil, errors.New(ghError(args, "", err).Error() + " (output over " + sys.Size(MaxOutput).Short() + ")")
		}
		return nil, ghError(args, stderr.String(), err)
	}
	return out.buf.Bytes(), nil
}

// MaxOutput bounds what Run keeps of gh's standard output.
const MaxOutput = 32 << 20

// limitBuffer collects up to max bytes; past that it calls cancel and fails the write.
type limitBuffer struct {
	buf    bytes.Buffer
	max    int
	over   bool
	cancel func()
}

func (l *limitBuffer) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.max {
		l.over = true
		l.cancel()
		return 0, errors.New("gh output too large")
	}
	return l.buf.Write(p)
}

// ghError names the gh subcommand and its first non-empty stderr line, sanitized and bounded.
func ghError(args []string, stderr string, err error) error {
	what := "gh"
	if len(args) >= 2 {
		what += " " + args[0] + " " + args[1]
	}
	for l := range strings.SplitSeq(stderr, "\n") {
		if l = strings.TrimSpace(sys.SanitizeLine(l)); l != "" {
			if len(l) > 300 {
				l = l[:300] + "..."
			}
			return errors.New(what + " failed: " + l)
		}
	}
	return errors.New(what + " failed: " + err.Error())
}
