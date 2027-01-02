package driver

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/guide"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/service"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// StdoutOr is the writer for the tool's standard output: o.Stdout, or def (emu's own stdout) when it is nil.
func (o *RunOptions) StdoutOr(def io.Writer) io.Writer {
	if o.Stdout == nil {
		return def
	}
	return o.Stdout
}

// MemOr is the --mem cap, or def when the flag was not given.
func (o *RunOptions) MemOr(def sys.Mem) sys.Mem {
	if o.Mem == nil {
		return def
	}
	return *o.Mem
}

// ShmOr is the --shm size, or def when the flag was not given.
func (o *RunOptions) ShmOr(def sys.Mem) sys.Mem {
	if o.Shm == nil {
		return def
	}
	return *o.Shm
}

// webProxyEnv are the variables that point a session's programs at its web proxy.
var webProxyEnv = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy",
	"NO_PROXY", "no_proxy", "NODE_USE_ENV_PROXY"}

// reservedEnv are the variables a container session sets itself. The EMU_ prefix is reserved as a whole.
var reservedEnv = append([]string{"TERM", "LANG", "CARGO_BUILD_JOBS", "DISABLE_AUTOUPDATER",
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", tool.TrustWorkspaceEnv, "PI_CONFIG_FILES", "PI_CODEX_WEBSOCKET"}, webProxyEnv...)

// ReservedEnv reports whether name is one emu sets in every session, so policy env cannot set it.
func ReservedEnv(name string) bool {
	return strings.HasPrefix(name, "EMU_") || slices.Contains(reservedEnv, name)
}

// DefaultTimeout is how long a session runs when neither a flag nor the policy sets --timeout.
const DefaultTimeout = sys.Timeout(8 * time.Hour)

// deadlineLead is how long before the deadline a session at a terminal is warned.
const deadlineLead = 10 * time.Minute

// DeadlineWarning is the warning a session at a terminal gets lead before its deadline: deadlineLead, or halfway
// through a shorter timeout. text is called when the warning is shown, with the time of day the session ends at as it
// stands then (WallAt).
func DeadlineWarning(timeout sys.Timeout) (lead time.Duration, text func(end time.Time) string) {
	return min(deadlineLead, timeout.Duration()/2), func(end time.Time) string {
		return fmt.Sprintf("this session ends at %s (--timeout %s); its work is kept", end.Local().Format("15:04"), timeout)
	}
}

// WallAt is the time of day at which deadline falls, as far as the host has slept until now. deadline has a monotonic
// reading, as time.Now().Add gives it, and the monotonic clock stands still while the host sleeps, so each sleep moves
// that time of day on: --timeout counts the time the host is awake (DECISIONS D-800).
func WallAt(deadline time.Time) time.Time {
	now := time.Now()
	return now.Add(deadline.Sub(now)).Round(0)
}

// RunOptions is the parsed emu run command line.
type RunOptions struct {
	Tool      tool.Tool          // "" until the positional or the policy names one
	Workspace repo.WorkspaceName // --workspace: the named workspace to run in; zero for the repo's own
	RepoArg   string
	Net       proxy.NetProfile
	Mem       *sys.Mem // nil: the route's default
	// OOMCap is set when a session ended by its memory cap: the cap the backend applied. The caller reads it after the
	// run to name the cap, as o.Mem alone cannot when it was unset.
	OOMCap *MemCap
	// GuestOOM is set after a Linux VM session whose guest kernel killed processes for memory: the short fact (D-521).
	GuestOOM    string
	Shm         *sys.Mem          // /dev/shm size; nil: the route's default
	Env         map[string]string // the repo's policy env: non-secret literals for container sessions
	CPUs        string
	Timeout     sys.Timeout
	IdleTimeout sys.Timeout // --idle-timeout; 0 is off
	MinFree     sys.Size
	MaxBuild    sys.Size
	MaxHome     sys.Size // --max-home: warn when the stored home.tar is larger (macOS VM route); 0 is off
	// HomeExclude is the policy home_exclude: HOME-relative directories the macOS VM route leaves out of the stored
	// home.tar, besides BuiltinHomeExclude. The container route ignores it.
	HomeExclude []string
	Yolo, Fresh bool
	Force       bool             // --fresh discards unimported work
	Branch      *repo.BranchName // nil: the branch the host repo has checked out
	ForceLinux  bool
	Wait        bool           // --wait: queue for a VM slot instead of being refused
	Held        *slotfile.Held // what a task or a tick took for the session before it (Driver.Room); nil: the session takes its own
	Golden      string         // --golden: the trial golden a macOS VM session clones (emu vm golden provision --trial); "" is the newest golden
	Include     []string       // --include paths
	RepoInclude []string       // the repo's policy include, copied before the --include paths
	Siblings    []string       // the repo's policy siblings: host directories beside it, copied read-only into the session
	Docker      bool           // the repo's policy docker: in-session Docker, on the Linux VM route only (D-360, D-470)
	DockerMem   *sys.Mem       // the repo's policy docker_mem: the Docker engine's memory; nil is the session's mem
	// Services are the repo's policy services, which that engine runs before the tool starts (D-747).
	Services []service.Service
	Context  []string         // the repo's policy context: one-way copies refreshed every session (container and VM routes)
	HomeSeed []homeseed.Entry // the global policy home_seed: host files copied into HOME every session
	Base     *repo.BranchName // the repo's policy base: trunk seeded as refs/remotes/origin/<base>
	// Trunk is a task's default trunk (D-330): the branch origin/HEAD names (repo.DefaultTrunk), which its seed bundles
	// when the repo's policy sets no Base. nil for any other session, and for a task with no such branch.
	Trunk *repo.BranchName
	// HostGitIdentity is the repo's policy host_git_identity: a new clone commits as the host repo does (D-631).
	HostGitIdentity bool
	// Uncommitted is --uncommitted or the repo's policy seed_uncommitted: a new clone also gets the uncommitted changes to
	// tracked files (D-730). With Branch set it is false.
	Uncommitted bool
	// SeedDepth is the repo's policy seed_depth: how many commits of history a new clone gets; 0 is all of it (D-733).
	SeedDepth   int
	BuildOutput []string      // the repo's policy build_output patterns
	Image       imageext.Name // the repo's policy image extension: its container sessions run emu-<name>:latest
	IssuesRepo  ghctx.Repo    // the repo's policy issues_repo: the GitHub tracker the three below read
	// LLMRegistry is the repo's policy llm_registry: its llm sessions reach emu's registry proxy (HasRegistry).
	LLMRegistry bool
	// AllowPublicTracker is the repo's policy allow_public_tracker; GHHost the global gh_host ("" is github.com).
	AllowPublicTracker bool
	GHHost             string
	Issues             []int // --issue numbers, staged read-only with the host's gh (container and VM routes)
	// Task marks a task's session: its network is the policy's task_net, not a --net flag, and it has no terminal.
	Task        bool
	PRs         []int // --pr numbers
	IssueList   bool  // --issues: the open issues
	Publish     []int // --publish ports, added to RepoPublish
	RepoPublish []int // the repo's policy publish ports
	// ProviderTools is the repo's policy provider_tools: the provider-side tools a held key's forwarder lets through.
	ProviderTools []keyproxy.ProviderTool
	// AllowBetas is the repo's policy allow_betas: anthropic-beta values the forwarder lets through beyond its built-in list.
	AllowBetas []string
	// Credentials are the policy's [credential] tables the repo's table lists: the host credentials a dev session's
	// forwarder holds (SessionCredentials).
	Credentials []Credential
	// CommitHook and CommitMsgHook are the repo's policy commit_hook and commit_msg_hook: the commands emu's git hooks
	// run in the session at pre-commit and commit-msg (CommitHooks); "" when unset.
	CommitHook    string
	CommitMsgHook string
	// Verify is the repo's policy verify command, which the session's emu-verify runs on a clean clone of HEAD
	// (D-145); "" when unset. VerifyTimeout is its policy verify_timeout, the limit emu-verify stops it at (D-191);
	// 0 when unset, which is VerifyTimeout's default. VerifyAllow is its policy verify_allow (SessionVerifyEnv).
	Verify        string
	VerifyTimeout time.Duration
	VerifyAllow   []proxy.Host
	// ColorTerm is the host's COLORTERM as a session gets it (HostColorTerm); "" for none.
	ColorTerm string
	// ClaudeSettings is the --settings JSON a claude session gets: the host's commit-attribution keys
	// (tool.ClaudeAttribution, #214); "" when the host sets none, and for every other tool.
	ClaudeSettings string
	// RepoAllowLLM and RepoAllowDev are the repo's policy allow_llm and allow_dev: hosts the proxy allows to this
	// repo's sessions alone (D-182, D-188; RepoHosts).
	RepoAllowLLM []proxy.Host
	RepoAllowDev []proxy.Host
	// RepoPresets are the repo's policy allow_presets, whose hosts its dev sessions reach (D-745; RepoHosts).
	RepoPresets []proxy.Preset
	// AllowLLM and AllowDev are the global policy's allow_llm and allow_dev, which the proxy allows to every session of
	// the profile (AllowedHosts).
	AllowLLM []proxy.Host
	AllowDev []proxy.Host
	// MCPUnasked are the repo's policy mcp servers with read or auto tools, whose calls the gateway sends without asking
	// the owner.
	MCPUnasked []string
	// ClaudeLogin is the repo's policy claude_login: a claude session may run without a held key and use a login made
	// inside it, which can start work on the vendor's machines, outside the network rules.
	ClaudeLogin bool
	// OwnLogin says this session holds no claude key and uses the login made inside it: ClaudeLogin, in a session the
	// owner started with emu run.
	OwnLogin bool
	// RawTerminal is the repo's policy raw_terminal: the terminal relay passes the tool's output unfiltered (D-701).
	RawTerminal bool
	Extra       []string
	// Stdout is where the tool's standard output goes: nil is emu's own. A task's runner sets it to read the
	// conversation's id from the tool's structured output (tool.Capture), relaying the rest to its log.
	Stdout io.Writer
	Given  map[string]bool // valued flags and --uncommitted given on the command line, and "tool" for the tool positional
}

// RepoHosts are the repo's own hosts this session reaches (D-182): its allow_llm on either profile, and its allow_dev
// and allow_presets on dev.
func (o *RunOptions) RepoHosts() []proxy.Host {
	if o.Net != proxy.NetDev {
		return o.RepoAllowLLM
	}
	hosts := slices.Concat(o.RepoAllowLLM, o.RepoAllowDev)
	for _, p := range o.RepoPresets {
		hosts = append(hosts, p.Hosts()...)
	}
	return hosts
}

// AllowedHosts are the hosts the owner's policy allows this session beyond the shipped lists: the global ones of its
// profile (dev inherits llm's) and RepoHosts.
func (o *RunOptions) AllowedHosts() []proxy.Host {
	if o.Net != proxy.NetDev {
		return slices.Concat(o.AllowLLM, o.RepoHosts())
	}
	return slices.Concat(o.AllowLLM, o.AllowDev, o.RepoHosts())
}

// SessionStartFailed reports whether rc means the tool never ran, so no session ended. Container route: docker run
// exits 125 when it cannot create the container and 127 when the command cannot be started (passthrough also returns
// 127 when docker itself fails to start). macOS VM route: the guest's tool script exits 125 when it cannot enter the
// workspace and 127 when the tool is missing. A tool that exits 125 or 127 itself cannot be told apart and is treated
// the same way.
func SessionStartFailed(rc int) bool { return rc == 125 || rc == 127 }

// ToolArgs are the arguments the tool gets on every route. claude and omp get the pointer to the emu guide as an
// appended system prompt (guide.Prompt), codex as developer_instructions. claude also gets the host's commit-attribution
// keys as --settings (ClaudeSettings). codex runs in-process (--no-daemon): its background app-server copies a 426 MB
// binary into every repo's HOME. noCodexSandbox says the route cannot start codex's own sandbox, so a codex session
// that asks for approval is told to ask for it at once (guide.CodexNoSandbox).
func ToolArgs(o *RunOptions, noCodexSandbox bool) []string {
	var a []string
	switch o.Tool {
	case tool.ToolCodex:
		instructions := guide.Prompt
		if noCodexSandbox && !o.Yolo {
			instructions += guide.CodexNoSandbox
		}
		a = append(a, "--no-daemon", "-c", "developer_instructions="+strconv.Quote(instructions))
	case tool.ToolClaude, tool.ToolOmp: // both append to the system prompt; gemini has no such flag and finds the guide through HOME
		a = append(a, "--append-system-prompt", guide.Prompt)
	}
	if o.Tool == tool.ToolClaude && o.ClaudeSettings != "" {
		a = append(a, "--settings", o.ClaudeSettings)
	}
	if f := tool.YoloFlag(o.Tool); o.Yolo && f != "" {
		a = append(a, f)
	}
	return append(a, o.Extra...)
}
