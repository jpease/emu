// Package policy reads policy.toml, the host's run defaults, and renders the proxy files that depend on it.
package policy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/ghctx"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/service"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// The policy file is the host's run defaults: global keys, then [repo."PATH"] tables that override them for one repo.
// It lives only in the config directory; nothing is ever read from a repo, so an untrusted repo cannot widen its own
// egress or caps. Precedence for each setting: emu run flag, then the repo's table, then the global keys, then the
// built-in default.
const PolicyFile = "policy.toml"

// policySettings are the keys both levels accept. Values stay as written until resolveSettings checks them, so an
// error can name the table and key.
type policySettings struct {
	Net      *string  `toml:"net"`
	Mem      *string  `toml:"mem"`
	CPUs     *float64 `toml:"cpus"`
	Timeout  *string  `toml:"timeout"`
	Idle     *string  `toml:"idle_timeout"`
	MinFree  *string  `toml:"min_free"`
	MaxBuild *string  `toml:"max_build"`
	MaxHome  *string  `toml:"max_home"`
	// HomeExclude: HOME-relative directories the macOS VM route leaves out of the stored home.tar (driver.ParseHomeExclude).
	HomeExclude []string `toml:"home_exclude"`
	Tool        *string  `toml:"tool"`
	// TaskNotify: notify the owner when a task's runner records a new state (policy_notify.go).
	TaskNotify *bool   `toml:"task_notify"`
	Shm        *string `toml:"shm"`
	// AllowDev and AllowLLM: extra allowlist hosts. Global ones reach every session of the profile; a repo table's reach
	// that repo's sessions alone (D-182, D-188).
	AllowDev []string `toml:"allow_dev"`
	AllowLLM []string `toml:"allow_llm"`
	// AllowPresets are the shipped host lists the repo's dev sessions reach (policy_presets.go); per repo only.
	AllowPresets []string `toml:"allow_presets"`
	// The rest are per repo only. Env: literal non-secret NAME = "value" pairs for that repo's container sessions.
	Env         map[string]string `toml:"env"`
	Include     []string          `toml:"include"`      // copied into the workspace like --include
	Context     []string          `toml:"context"`      // one-way untracked context, refreshed every session
	Base        *string           `toml:"base"`         // trunk branch seeded as refs/remotes/origin/<base>
	BuildOutput []string          `toml:"build_output"` // extra gitignore directory patterns of build output
	// HostGitIdentity gives a new clone the host repo's user.name and user.email (D-631).
	HostGitIdentity *bool `toml:"host_git_identity"`
	ClaudeLogin     *bool `toml:"claude_login"` // claude sessions may use a login made inside the session
	// SeedUncommitted gives a new clone the uncommitted changes to tracked files (D-730).
	SeedUncommitted *bool `toml:"seed_uncommitted"`
	// SeedDepth cuts the history of a new clone to this many commits (D-733).
	SeedDepth *int `toml:"seed_depth"`
	// LLMRegistry lets the repo's llm sessions reach emu's registry proxy (D-641).
	LLMRegistry *bool `toml:"llm_registry"`

	AcceptRisky []string `toml:"accept_risky_paths"` // risky paths whose changes emu import lets through
	BlockPaths  []string `toml:"block_paths"`        // extra paths whose changes block emu import
	// AcknowledgedSecrets are the secret findings the owner reviewed, which block neither emu import nor the history a
	// session is sent (policy_risky.go).
	AcknowledgedSecrets []string `toml:"acknowledged_secrets"`

	// PushRemote, PushRepo, PushAllowCI and CIPaths: where and what emu land --push may push (policy_push.go).
	PushRemote  *string  `toml:"push_remote"`
	PushRepo    *string  `toml:"push_repo"`
	PushAllowCI *bool    `toml:"push_allow_ci_changes"`
	CIPaths     []string `toml:"ci_paths"`

	IssuesRepo *string `toml:"issues_repo"` // the GitHub tracker of --issue, --pr, --issues and emu outbox
	// AllowPublicTracker lets a --yolo or scheduled run stage a public issues_repo's text outside --net llm (#211).
	AllowPublicTracker *bool `toml:"allow_public_tracker"`

	RawTerminal *bool `toml:"raw_terminal"` // the terminal relay passes the tool's output unfiltered (D-701)

	Image *string  `toml:"image"` // the image extension the repo's container sessions run (policy_image.go)
	Apt   []string `toml:"apt"`   // Debian packages emu builds into the image the repo's sessions run (policy_apt.go)

	Publish []int `toml:"publish"` // ports the repo's sessions publish, like --publish (policy_publish.go)

	Verify *string `toml:"verify"` // the command emu import runs against each imported branch (policy_verify.go)
	// VerifyReport: FORMAT:PATH of the test report verify writes, compared with the base's (policy_verify.go).
	VerifyReport *string `toml:"verify_report"`
	// VerifyTimeout and VerifyAllow: verify's time limit, and the hosts it reaches through the proxy (policy_verify.go).
	VerifyTimeout *string  `toml:"verify_timeout"`
	VerifyAllow   []string `toml:"verify_allow"`

	// CommitHook and CommitMsgHook: the commands emu's git hooks run in the session at pre-commit and commit-msg
	// (policy_commithook.go).
	CommitHook    *string `toml:"commit_hook"`
	CommitMsgHook *string `toml:"commit_msg_hook"`

	Route *string `toml:"route"` // container | macos: overrides Apple-repo detection (policy_route.go)

	// Docker, VerifyDocker and DockerMem: in-session Docker for the repo's sessions and its verify runs, and that
	// engine's memory; refused at run time until emu has its engine VM (policy_docker.go).
	Docker       *bool   `toml:"docker"`
	VerifyDocker *bool   `toml:"verify_docker"`
	DockerMem    *string `toml:"docker_mem"`
	// Services are the containers emu starts in that engine before the tool or the verify command (policy_services.go).
	Services map[string]serviceDoc `toml:"services"`

	Siblings []string `toml:"siblings"` // host directories beside the repo, copied read-only into the session (policy_siblings.go)

	// Unattended: security-gate overrides allowed without a terminal; values differ per level (policy_unattended.go).
	Unattended []string `toml:"unattended_overrides"`

	ProviderTools []string `toml:"provider_tools"` // provider-side tools the key forwarder lets through (policy_providertools.go)
	AllowBetas    []string `toml:"allow_betas"`    // extra anthropic-beta values the key forwarder lets through (policy_providertools.go)

	MCP     []string                       `toml:"mcp"`      // the [mcp_server] tables this repo's sessions get (policy_mcp.go)
	MCPDev  *bool                          `toml:"mcp_dev"`  // also for --net dev sessions
	MCPPins map[string]map[string][]string `toml:"mcp_pins"` // per server: argument name -> allowed values

	// Credentials lists the [credential] tables the repo's sessions get; CredentialPaths narrows one's paths
	// (policy_credential.go).
	Credentials     *[]string           `toml:"credentials"`
	CredentialPaths map[string][]string `toml:"credential_paths"`

	TaskNet  *string `toml:"task_net"`  // the profile the repo's tasks start on (policy_task.go)
	TaskYolo *bool   `toml:"task_yolo"` // whether the repo's tasks run the tool's no-prompt mode (policy_task.go)
	// TaskVerifyRetries is how many sessions a task's runner may resume on a failed verify (policy_task.go).
	TaskVerifyRetries *int `toml:"task_verify_retries"`
	// TaskTools lists, per tool, the models a task of the repo may pick with emu task start --tool/--model (policy_task.go);
	// any so a value that is not a table of lists is an error, not an empty table.
	TaskTools any `toml:"task_tools"`
}

// repoOnlyKeys names the repo-only keys s sets, for refusing them outside a [repo] table. Keep the list in step with
// the `emu policy show --help` line (internal/cli/policy.go) and the repo-only bullet in docs/reference/policy-file.md.
func repoOnlyKeys(s policySettings) []string {
	var out []string
	for _, k := range []struct {
		name string
		set  bool
	}{{"env", len(s.Env) > 0}, {"include", s.Include != nil}, {"context", s.Context != nil}, {"base", s.Base != nil}, {"host_git_identity", s.HostGitIdentity != nil},
		{"claude_login", s.ClaudeLogin != nil},
		{"allow_presets", s.AllowPresets != nil},
		{"seed_uncommitted", s.SeedUncommitted != nil}, {"seed_depth", s.SeedDepth != nil},
		{"llm_registry", s.LLMRegistry != nil}, {"raw_terminal", s.RawTerminal != nil},
		{"build_output", s.BuildOutput != nil}, {"accept_risky_paths", s.AcceptRisky != nil}, {"block_paths", s.BlockPaths != nil}, {"acknowledged_secrets", s.AcknowledgedSecrets != nil},
		{"issues_repo", s.IssuesRepo != nil}, {"allow_public_tracker", s.AllowPublicTracker != nil}, {"image", s.Image != nil}, {"apt", s.Apt != nil}, {"publish", s.Publish != nil},
		{"verify", s.Verify != nil}, {"verify_report", s.VerifyReport != nil}, {"verify_timeout", s.VerifyTimeout != nil}, {"verify_allow", s.VerifyAllow != nil},
		{"commit_hook", s.CommitHook != nil}, {"commit_msg_hook", s.CommitMsgHook != nil},
		{"route", s.Route != nil}, {"siblings", s.Siblings != nil},
		{"docker", s.Docker != nil}, {"verify_docker", s.VerifyDocker != nil}, {"docker_mem", s.DockerMem != nil}, {"services", s.Services != nil},
		{"provider_tools", s.ProviderTools != nil}, {"allow_betas", s.AllowBetas != nil}, {"mcp", s.MCP != nil}, {"mcp_dev", s.MCPDev != nil}, {"mcp_pins", s.MCPPins != nil},
		{"credentials", s.Credentials != nil}, {"credential_paths", s.CredentialPaths != nil}, {"task_net", s.TaskNet != nil},
		{"task_yolo", s.TaskYolo != nil}, {"task_verify_retries", s.TaskVerifyRetries != nil}, {"task_tools", s.TaskTools != nil}, {"push_remote", s.PushRemote != nil}, {"push_repo", s.PushRepo != nil},
		{"push_allow_ci_changes", s.PushAllowCI != nil}, {"ci_paths", s.CIPaths != nil}} {
		if k.set {
			out = append(out, k.name)
		}
	}
	return out
}

// policyDoc is the file as decoded. vm_dir, vm_runtimes and vm_tools are global only: one host holds the macOS VM
// images (policy_vm.go). So is home_seed: what of the owner's home a session gets is never a repo's choice
// (policy_homeseed.go). So are mcp_server and credential: which accounts the owner's tokens reach is never a repo's
// choice (policy_mcp.go, policy_credential.go).
type policyDoc struct {
	policySettings
	vmDoc
	VMDir      *string                   `toml:"vm_dir"`
	Quiet      *string                   `toml:"quiet"`
	CLIMatch   *string                   `toml:"cli_match"`
	GHHost     *string                   `toml:"gh_host"`
	HomeSeed   []homeSeedDoc             `toml:"home_seed"`
	MCPServer  map[string]mcpServerDoc   `toml:"mcp_server"`
	Credential map[string]credentialDoc  `toml:"credential"`
	MachineCap *int                      `toml:"machine_cap"`
	Runtime    *string                   `toml:"container_runtime"`
	Repo       map[string]toml.Primitive `toml:"repo"` // each decoded by itself (decodeRepoTables)
	// TranscriptMaxAge is global only: how long the host keeps evidence is never a repo's choice.
	TranscriptMaxAge *string `toml:"transcript_max_age"`
}

// Policy is the parsed, validated policy file.
type Policy struct {
	global   settings
	repos    map[string]settings // by cleaned absolute path
	file     string              // the policy file it was read from (PolicyPath); "" when built by hand
	wtMu     sync.Mutex          // guards wtMatch
	wtMatch  map[string]string   // repo root -> the table key it matched as a linked worktree, "" for none (policy_worktree.go)
	AllowDev []proxy.Host
	AllowLLM []proxy.Host
	VMDir    string // the VM images' directory, cleaned; DefaultVMDir when unset
	vmDirSet bool   // the file sets vm_dir
	// VMMem is vm_mem, the memory all VMs may be given at once, over every emu instance (D-402); 0: unset.
	VMMem sys.Mem
	// Quiet is the daily window in which scheduled runs skip their tick; global only, as one host runs them all.
	Quiet sys.QuietWindow
	// TranscriptMaxAge is transcript_max_age: emu gc --delete deletes the files of archived transcripts older than it;
	// 0, unset, keeps them forever.
	TranscriptMaxAge  sys.Age
	transcriptAgeText string // the key as written
	// KeepCLIs is cli_match = "keep": emu run does not compare the host's agent CLI with the session's. Global only, as
	// a match serves every repo (policy_climatch.go).
	KeepCLIs    bool
	cliMatchSet bool // the file sets cli_match
	// GHHost is the GitHub host the host's gh is pinned to; "" is github.com. Global only (policy_issues.go).
	GHHost string
	// VMRuntimes are the simulator runtimes the golden carries, "27.2" (iOS) or "watchOS 27.2"; none: the host's newest ready iOS one.
	VMRuntimes []string
	VMTools    []VMTool // the golden's pinned guest tool set
	// HomeSeed are the host files and directories copied into the session's HOME at every session start.
	HomeSeed    []homeseed.Entry
	HomeSeedSet bool // the file sets home_seed, maybe to an empty list
	// MCPServers are the [mcp_server.NAME] tables by name; a repo's mcp key picks from them (MCP).
	MCPServers map[string]MCPServer
	// credentials are the [credential.NAME] tables by name; a repo gets those its credentials key lists (Credentials).
	credentials map[string]driver.Credential
	machineCap  int // machine_cap; 0: unset (policy_task.go)
	// ContainerRuntime is container_runtime, the Docker runtime of a Linux host's container route; "" is Docker's
	// default. Global only: which isolation a session gets is never a repo's choice (policy_runtime.go).
	ContainerRuntime string
}

// settings holds the values one level sets; nil is "not set here".
type settings struct {
	net           *proxy.NetProfile
	mem           *sys.Mem
	cpus          *string
	timeout       *sys.Timeout
	idle          *sys.Timeout // idle_timeout; 0 is off
	minFree       *sys.Size
	maxBuild      *sys.Size
	maxHome       *sys.Size
	homeExclude   []string // home_exclude, checked; nil: unset
	tool          *tool.Tool
	shm           *sys.Mem
	env           map[string]string
	include       []string
	context       []string
	base          *repo.BranchName
	hostIdentity  bool // host_git_identity
	claudeLogin   bool // claude_login
	uncommitted   bool // seed_uncommitted
	seedDepth     int  // seed_depth; 0 when unset
	llmRegistry   bool // llm_registry
	rawTerminal   bool // raw_terminal
	buildOut      []string
	accept        []string // accept_risky_paths, cleaned
	block         []string // block_paths, cleaned
	acknowledged  []string // acknowledged_secrets, checked
	issues        ghctx.Repo
	image         imageext.Name                  // "" is the base image
	apt           []string                       // apt, sorted; image is then the extension made of it
	publish       []int                          // ports to publish, checked
	verify        string                         // "" when unset
	verifyReport  importer.ReportSpec            // verify_report; zero when unset
	verifyTimeout sys.Timeout                    // verify_timeout; 0 when unset (driver.VerifyTimeout)
	verifyAllow   []proxy.Host                   // verify_allow, checked; nil when unset
	commitHook    string                         // commit_hook; "" when unset
	commitMsgHook string                         // commit_msg_hook; "" when unset
	route         *repo.Route                    // nil: detect from the repo
	docker        bool                           // docker = true (policy_docker.go)
	verifyDocker  bool                           // verify_docker = true
	dockerMem     *sys.Mem                       // docker_mem; nil when unset
	services      []service.Service              // services, checked, by name
	siblings      []string                       // cleaned, relative to the repo root
	unattended    []string                       // unattended_overrides, checked for the level
	tools         []keyproxy.ProviderTool        // provider_tools, in vocabulary order
	betas         []string                       // allow_betas, checked
	publicTracker bool                           // allow_public_tracker
	mcp           []string                       // mcp: server names, checked against [mcp_server] tables
	mcpDev        bool                           // mcp_dev
	mcpPins       map[string]map[string][]string // mcp_pins
	creds         []string                       // credentials; nil: not set
	credPaths     map[string][]string            // credential_paths
	taskNet       *proxy.NetProfile              // task_net; nil: llm
	taskYolo      *bool                          // task_yolo; nil: true
	taskRetries   int                            // task_verify_retries, checked
	taskNotify    *bool                          // task_notify; nil: not set at this level
	taskTools     map[string][]string            // task_tools, checked; nil: unset
	allowLLM      []proxy.Host                   // a [repo] table's allow_llm, checked (D-182); the global one is Policy.AllowLLM
	allowDev      []proxy.Host                   // a [repo] table's allow_dev, checked (D-182); the global one is Policy.AllowDev
	presets       []proxy.Preset                 // allow_presets, checked
	pushRemote    string                         // push_remote, checked; "" when unset
	pushRepo      ghctx.Repo                     // push_repo; zero when unset
	pushAllowCI   bool                           // push_allow_ci_changes
	ciPaths       []string                       // ci_paths, cleaned
}

// undecodedKeys are the keys that no field reads, of the [repo] table at path table, or of the rest of the file when
// table is "". The entries of a task_tools table are left out: its tool names are data, checked by resolveTaskTools.
func undecodedKeys(keys []toml.Key, table string) []toml.Key {
	var out []toml.Key
	for _, k := range keys {
		inRepo := k[0] == "repo"
		switch {
		case inRepo != (table != ""), inRepo && (len(k) < 3 || k[1] != table):
		case k[0] == "task_tools", inRepo && len(k) > 3 && k[2] == "task_tools":
		default:
			out = append(out, k)
		}
	}
	return out
}

// decodeRepoTables decodes each [repo."PATH"] table by itself, so that a fault stays with its table: one with a value
// of the wrong type or an unknown key is left out of repos, and reported, in errs or extra, only when concerns names it.
func decodeRepoTables(name string, md toml.MetaData, tables map[string]toml.Primitive, concerns func(k ...string) bool) (repos map[string]policySettings, extra []toml.Key, errs []error) {
	repos = map[string]policySettings{}
	for _, path := range slices.Sorted(maps.Keys(tables)) {
		var s policySettings
		err := md.PrimitiveDecode(tables[path], &s)
		unknown := undecodedKeys(md.Undecoded(), path)
		switch {
		case err == nil && len(unknown) == 0:
			repos[path] = s
		case !concerns(path):
		case err != nil:
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		default:
			extra = append(extra, unknown...)
		}
	}
	return repos, extra, errs
}

// renamedKeys are the keys that got another name, by the old one.
var renamedKeys = map[string]string{"linux_vm_mem": "vm_mem"}

// didYouMean is "; did you mean timeout?" for the unknown keys whose last name is one edit or two from a policy key, or
// "" when none is near. A key that is itself a policy key is in the wrong kind of table: the text says which. A renamed
// key names the new one.
func didYouMean(extra []toml.Key) string {
	var out, misplaced []string
	var msg string
	for _, k := range extra {
		last := k[len(k)-1]
		if now := renamedKeys[last]; now != "" {
			msg += "; " + last + " is now " + now
			continue
		}
		switch n := sys.Nearest(last, slices.Sorted(maps.Keys(policyKeyNames))); n {
		case "":
		case last:
			where := "inside"
			if k[0] == "repo" {
				where = "outside"
			}
			misplaced = append(misplaced, last+" only "+where+" [repo] tables")
		default:
			out = append(out, n)
		}
	}
	if len(out) > 0 {
		msg += "; did you mean " + strings.Join(out, ", ") + "?"
	}
	if len(misplaced) > 0 {
		msg += "; policy keys in the wrong place: " + strings.Join(misplaced, ", ")
	}
	return msg
}

// ParsePolicy reads a policy file's text; name is used in errors. Unknown keys are errors, so a typo never silently
// leaves a default in force.
func ParsePolicy(name, text string) (*Policy, error) {
	return parsePolicy(name, text, true, concernsRepo(""))
}

// parsePolicy is ParsePolicy; withRepos false leaves the [repo] tables unread, so a table cannot fail it. A table
// whose path concerns does not name is dropped, not failed, when its content is invalid.
func parsePolicy(name, text string, withRepos bool, concerns func(k ...string) bool) (*Policy, error) {
	var doc policyDoc
	md, err := toml.Decode(text, &doc)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	var repos map[string]policySettings
	var repoExtra []toml.Key
	if withRepos {
		var errs []error
		repos, repoExtra, errs = decodeRepoTables(name, md, doc.Repo, concerns)
		if err := errors.Join(errs...); err != nil {
			return nil, err
		}
	}
	if extra := append(undecodedKeys(md.Undecoded(), ""), repoExtra...); len(extra) > 0 {
		keys := make([]string, len(extra))
		for i, k := range extra {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("%s: unknown key(s) %s%s\n%s",
			name, strings.Join(keys, ", "), didYouMean(extra), sys.TryLine("emu policy show --help"))
	}
	p := &Policy{repos: map[string]settings{}, file: name}
	var errs []error
	if p.global, err = resolveSettings(doc.policySettings, false); err != nil {
		errs = append(errs, fmt.Errorf("%s: %w", name, err))
	}
	for _, k := range repoOnlyKeys(doc.policySettings) {
		errs = append(errs, fmt.Errorf("%s: %s: only allowed inside a [repo.\"PATH\"] table, never globally", name, k))
	}
	errs = append(errs, p.parseRepoTables(name, repos, concerns)...)
	if p.AllowDev, err = proxy.ParseHosts(name+": allow_dev", strings.Join(doc.AllowDev, "\n")); err != nil {
		errs = append(errs, err)
	}
	if p.AllowLLM, err = proxy.ParseHosts(name+": allow_llm", strings.Join(doc.AllowLLM, "\n")); err != nil {
		errs = append(errs, err)
	}
	if doc.VMDir != nil {
		if !filepath.IsAbs(*doc.VMDir) {
			errs = append(errs, fmt.Errorf("%s: vm_dir: must be an absolute path, got %q", name, *doc.VMDir))
		}
		p.VMDir, p.vmDirSet = filepath.Clean(*doc.VMDir), true
	} else if p.VMDir, err = DefaultVMDir(); err != nil {
		errs = append(errs, fmt.Errorf("%s: vm_dir: %w", name, err))
	}
	errs = append(append(append(errs, p.parseVM(name, doc.vmDoc)...), p.parseHomeSeed(name, doc.HomeSeed)...), p.parseQuiet(name, doc.Quiet)...)
	errs = append(append(errs, p.parseGHHost(name, doc.GHHost)...), p.parseTranscriptMaxAge(name, doc.TranscriptMaxAge)...)
	errs = append(errs, p.parseCLIMatch(name, doc.CLIMatch)...)
	errs = append(append(errs, p.parseMachineCap(name, doc.MachineCap)...), p.parseContainerRuntime(name, doc.Runtime)...)
	errs = append(errs, p.parseMCPServers(name, doc.MCPServer)...)
	errs = append(append(errs, p.parseCredentials(name, doc.Credential)...), p.checkRepoNames(name, concerns)...)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return p, nil
}

// parseRepoTables resolves each [repo."PATH"] table of repos into p.repos, keyed by the cleaned path. A table that
// concerns does not name and that is faulty is skipped without an error.
func (p *Policy) parseRepoTables(name string, repos map[string]policySettings, concerns func(k ...string) bool) []error {
	var errs []error
	cleaned := map[string]string{} // cleaned path -> the key as written, to catch "/r" and "/r/"
	for _, path := range slices.Sorted(maps.Keys(repos)) {
		if !filepath.IsAbs(path) {
			if !concerns(path) {
				continue
			}
			errs = append(errs, fmt.Errorf("%s: [repo.%q]: the repo must be an absolute path", name, path))
			continue
		}
		r, err := resolveSettings(repos[path], true)
		if err != nil {
			if concerns(path) {
				errs = append(errs, fmt.Errorf("%s: [repo.%q]: %w", name, path, err))
			}
			continue
		}
		k := filepath.Clean(path)
		if other, ok := cleaned[k]; ok {
			if concerns(other, path) {
				errs = append(errs, fmt.Errorf(`%s: [repo.%q] and [repo.%q] name the same directory; merge them into one table`, name, other, path))
			}
			continue
		}
		cleaned[k] = path
		p.repos[k] = r
	}
	return errs
}

// checkRepoNames checks the names each [repo] table takes from the global tables. A faulty table that concerns does
// not name is dropped from p.repos without an error.
func (p *Policy) checkRepoNames(name string, concerns func(k ...string) bool) []error {
	var errs []error
	for _, path := range slices.Sorted(maps.Keys(p.repos)) {
		found := append(p.checkMCPNames(name, path), p.checkCredentialNames(name, path)...)
		switch {
		case len(found) == 0:
		case concerns(path):
			errs = append(errs, found...)
		default:
			delete(p.repos, path)
		}
	}
	return errs
}

// resolveSettings checks each value with the parser its emu run flag uses; inRepo is a [repo] table's settings.
func resolveSettings(s policySettings, inRepo bool) (settings, error) {
	var r settings
	var errs []error
	check := func(key string, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", key, err))
		}
	}
	if s.Net != nil {
		n, err := proxy.ParseNetProfile(*s.Net)
		check("net", err)
		r.net = &n
	}
	if s.Mem != nil {
		m, err := sys.ParseMem(*s.Mem)
		check("mem", err)
		r.mem = &m
	}
	if s.Shm != nil {
		m, err := sys.ParseMem(*s.Shm)
		check("shm", err)
		r.shm = &m
	}
	if len(s.Env) > 0 {
		check("env", validateEnv(s.Env))
		r.env = s.Env
	}
	for _, p := range s.Include {
		check("include", repo.CheckIncludeName("include", p))
	}
	r.include = s.Include
	for _, p := range s.Context {
		check("context", repo.CheckContextName(p))
	}
	r.context = s.Context
	if s.Base != nil {
		b, err := repo.ParseBranchName(*s.Base)
		check("base", err)
		r.base = &b
	}
	for _, p := range s.BuildOutput {
		check("build_output", repo.ParseOutputPattern(p))
	}
	r.buildOut = s.BuildOutput
	resolveRepoOnly(s, &r, check)
	resolveLimits(s, &r, check)
	r.unattended = resolveUnattended(s.Unattended, inRepo, check)
	if inRepo { // the global keys are Policy.AllowLLM and Policy.AllowDev, read by parsePolicy
		r.allowLLM = resolveRepoHosts("allow_llm", s.AllowLLM, check)
		r.allowDev = resolveRepoHosts("allow_dev", s.AllowDev, check)
	}
	return r, errors.Join(errs...)
}

// ParseRepoHosts checks hosts given for one run under the name key (emu vm open's --allow-host) as a [repo] table's
// allow_dev is checked.
func ParseRepoHosts(key string, entries []string) ([]proxy.Host, error) {
	var errs []error
	hosts := resolveRepoHosts(key, entries, func(key string, err error) { errs = append(errs, fmt.Errorf("%s: %w", key, err)) })
	return hosts, errors.Join(errs...)
}

// resolveRepoHosts checks a [repo] table's allow_llm or allow_dev entries (D-182) as the global keys are checked, and
// refuses a registry host that D-117 keeps off every session's list or an image registry host the image route serves
// (D-430): a session that reached it directly could publish or push there. A held key's provider API host is not
// refused here: the per-session rules come after the held-key refusals, so such a session still reaches it only
// through its forwarder.
func resolveRepoHosts(key string, entries []string, check func(key string, err error)) []proxy.Host {
	var out []proxy.Host
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		h, err := proxy.ParseHost(e)
		switch {
		case err != nil:
			check(key, fmt.Errorf("%q: %w", e, err))
		case proxy.RegistryHost(h):
			check(key, proxy.RegistryHostError(h))
		default:
			out = append(out, h)
		}
	}
	return out
}

// RepoAllow is the allow_llm and allow_dev of the [repo] table that applies to root, the repo's resolved root: hosts
// the proxy allows to that repo's sessions alone (D-182, D-188). Both are nil when no table sets them.
func (p *Policy) RepoAllow(root string) (llm, dev []proxy.Host) {
	t := p.table(root)
	return t.allowLLM, t.allowDev
}

// resolveRepoOnly validates the repo-only keys with their own checks into r.
func resolveRepoOnly(s policySettings, r *settings, check func(key string, err error)) {
	r.hostIdentity = s.HostGitIdentity != nil && *s.HostGitIdentity
	r.claudeLogin = s.ClaudeLogin != nil && *s.ClaudeLogin
	r.uncommitted = s.SeedUncommitted != nil && *s.SeedUncommitted
	r.seedDepth = resolveSeedDepth(s.SeedDepth, check)
	r.llmRegistry = s.LLMRegistry != nil && *s.LLMRegistry
	r.presets = resolvePresets(s.AllowPresets, check)
	r.rawTerminal = s.RawTerminal != nil && *s.RawTerminal
	r.accept = resolveRiskyPaths("accept_risky_paths", s.AcceptRisky, check)
	r.block = resolveRiskyPaths("block_paths", s.BlockPaths, check)
	r.acknowledged = resolveAcknowledged(s.AcknowledgedSecrets, check)
	r.issues = resolveIssuesRepo(s.IssuesRepo, check)
	r.publicTracker = s.AllowPublicTracker != nil && *s.AllowPublicTracker
	r.image = resolveImage(s.Image, check)
	resolveApt(s, r, check)
	r.publish = resolvePublish(s.Publish, check)
	r.verify = resolveVerify(s.Verify, check)
	r.verifyReport = resolveVerifyReport(s.VerifyReport, s.Verify != nil, check)
	r.verifyTimeout = resolveVerifyTimeout(s.VerifyTimeout, s.Verify != nil, check)
	r.verifyAllow = resolveVerifyAllow(s.VerifyAllow, s.Verify != nil, check)
	resolveCommitHooks(s, r, check)
	r.route = resolveRoute(s.Route, check)
	resolveDocker(s, r, check)
	r.siblings = resolveSiblings(s.Siblings, check)
	r.tools = resolveProviderTools(s.ProviderTools, check)
	r.betas = resolveAllowBetas(s.AllowBetas, check)
	resolveMCPRepo(s, r, check)
	resolveCredentialRepo(s, r, check)
	r.taskNet = resolveTaskNet(s.TaskNet, check)
	r.taskYolo = s.TaskYolo
	r.taskRetries = resolveTaskVerifyRetries(s.TaskVerifyRetries, s.Verify != nil, check)
	r.taskNotify = s.TaskNotify
	r.taskTools = resolveTaskTools(s.TaskTools, check)
	resolvePush(s, r, check)
}

// resolveLimits validates the cpus, timeout, size and tool settings, in that order, into r.
func resolveLimits(s policySettings, r *settings, check func(key string, err error)) {
	if s.CPUs != nil {
		if *s.CPUs <= 0 {
			check("cpus", errors.New("must be greater than zero"))
		}
		c := strconv.FormatFloat(*s.CPUs, 'f', -1, 64)
		r.cpus = &c
	}
	if s.Timeout != nil {
		t, err := sys.ParseTimeout(*s.Timeout)
		check("timeout", err)
		r.timeout = &t
	}
	if s.Idle != nil {
		t, err := driver.ParseIdleTimeout(*s.Idle)
		check("idle_timeout", err)
		r.idle = &t
	}
	if s.MinFree != nil {
		v, err := sys.ParseSize(*s.MinFree)
		check("min_free", err)
		r.minFree = &v
	}
	if s.MaxBuild != nil {
		v, err := sys.ParseSize(*s.MaxBuild)
		check("max_build", err)
		r.maxBuild = &v
	}
	if s.MaxHome != nil {
		v, err := sys.ParseSizeOrOff(*s.MaxHome)
		check("max_home", err)
		r.maxHome = &v
	}
	for _, e := range s.HomeExclude {
		_, err := driver.ParseHomeExclude(e)
		check("home_exclude", err)
	}
	r.homeExclude = s.HomeExclude
	if s.Tool != nil {
		t, err := tool.ParseTool(*s.Tool)
		check("tool", err)
		r.tool = &t
	}
}

// LoadGlobalPolicy is LoadPolicy for a caller that needs only the global keys (vm_dir): it does not read the [repo]
// tables, so one whose path is gone, or that has a bad value, an unknown key or a wrong type, cannot fail it. The unattended reaper uses it, so the
// enforcement that outlives a killed emu run does not depend on an unrelated table (#368).
func LoadGlobalPolicy(dir string) (*Policy, error) {
	path := filepath.Join(dir, PolicyFile)
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return parsePolicy(path, string(b), false, concernsRepo(""))
}

// LoadPolicy reads <dir>/policy.toml; a missing file is an empty policy. [repo] keys are matched against resolved repo
// roots, so each is resolved too.
func LoadPolicy(dir string) (*Policy, error) { return loadPolicy(dir, "") }

// LoadPolicyFor is LoadPolicy for the unattended schedule agent, which acts for the repo at root: a [repo] table of
// another repo whose path is gone, is not a directory, duplicates another or holds an unknown key or an invalid setting
// is skipped rather than failing the load, so one repo's table cannot break another's schedule: root never reads it,
// and the interactive commands still fail on it. A fault of root's own table, or of its main repo's when root is a
// linked worktree, still fails (#368). A file that is not valid TOML, or that has a bad global key, fails for every
// repo.
func LoadPolicyFor(dir, root string) (*Policy, error) { return loadPolicy(dir, filepath.Clean(root)) }

// Load is LoadPolicy of c's policy file, scoped to c.PolicyRepo (LoadPolicyFor) when that is set. The first load of a
// file in a process prints its warnings.
func Load(c *config.Config) (*Policy, error) {
	only := ""
	if c.PolicyRepo != "" {
		only = filepath.Clean(c.PolicyRepo)
	}
	p, err := loadPolicy(c.ConfigDir, only)
	if err == nil {
		p.warnOnce()
	}
	return p, err
}

// concernsRepo returns a test for whether any of the given [repo] paths is the repo at only, or the main repo of the
// linked worktree at only; every path is when only is empty.
func concernsRepo(only string) func(k ...string) bool {
	if only == "" {
		return func(...string) bool { return true }
	}
	real, rerr := filepath.EvalSymlinks(only)
	ctx := context.Background()
	common, linked := repo.LinkedCommonDir(ctx, only)
	return func(k ...string) bool {
		for _, x := range k {
			if x = filepath.Clean(x); x == only || (rerr == nil && x == real) {
				return true
			}
			if e, err := filepath.EvalSymlinks(x); err == nil && rerr == nil && e == real {
				return true
			}
			if linked && rerr == nil && filepath.IsAbs(x) && hasWorktree(ctx, x, common, real) {
				return true
			}
		}
		return false
	}
}

// repoDir is the directory k of a [repo] table of the policy at path.
func repoDir(path, k string) (os.FileInfo, error) {
	fi, err := os.Stat(k)
	switch {
	case err != nil:
		return nil, fmt.Errorf(`%s: [repo.%q]: the path does not exist; fix the path or remove the table`, path, k)
	case !fi.IsDir():
		return nil, fmt.Errorf(`%s: [repo.%q]: the path is not a directory; name the repo's root directory`, path, k)
	}
	return fi, nil
}

// diskPath is path, absolute and free of symlinks, with each part spelled as its parent directory lists it, which can
// differ in letter case on a case-insensitive volume. A part whose parent cannot be listed stays as written.
func diskPath(path string) string {
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	parent = diskPath(parent)
	return filepath.Join(parent, diskName(parent, filepath.Base(path)))
}

// diskName is dir's own spelling of its entry name.
func diskName(dir, name string) string {
	f, err := os.Open(dir)
	if err != nil {
		return name
	}
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(-1)
	if err != nil || slices.Contains(names, name) {
		return name
	}
	fi, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return name
	}
	for _, n := range names {
		if !strings.EqualFold(n, name) {
			continue
		}
		if other, err := os.Lstat(filepath.Join(dir, n)); err == nil && os.SameFile(fi, other) {
			return n
		}
	}
	return name
}

// loadPolicy does LoadPolicy's work; a non-empty only names the one repo whose table faults are reported.
func loadPolicy(dir, only string) (*Policy, error) {
	path := filepath.Join(dir, PolicyFile)
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	concerns := concernsRepo(only)
	p, err := parsePolicy(path, string(b), true, concerns)
	if err != nil {
		return nil, err
	}
	resolved := make(map[string]settings, len(p.repos))
	var errs []error
	seen := map[string]os.FileInfo{} // resolved path -> its info, to catch two tables naming one directory
	for _, k := range slices.Sorted(maps.Keys(p.repos)) {
		fi, err := repoDir(path, k)
		if err != nil {
			if concerns(k) {
				errs = append(errs, err)
			}
			continue
		}
		dup := ""
		for other, ofi := range seen {
			if os.SameFile(fi, ofi) {
				dup = other
			}
		}
		if dup != "" {
			if concerns(dup, k) {
				errs = append(errs, fmt.Errorf(`%s: [repo.%q] and [repo.%q] name the same directory; merge them into one table`, path, dup, k))
			}
			continue
		}
		seen[k] = fi
		r := k
		if e, err := filepath.EvalSymlinks(k); err == nil {
			r = e
		}
		// git reports a repo's root as the directory is listed, and the tables are looked up by that string.
		if disk := diskPath(r); disk != r {
			if concerns(k, disk) {
				errs = append(errs, fmt.Errorf(`%s: [repo.%q]: the directory is %q on disk; use that spelling`, path, k, disk))
			}
			continue
		}
		resolved[r] = p.repos[k]
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	p.repos = resolved
	return p, nil
}

// HasRepoTables reports whether the file has any [repo] table; RepoTable (policy_worktree.go) is the one that applies
// to a repo.
func (p *Policy) HasRepoTables() bool { return len(p.repos) > 0 }

// policyKeyNames are every key a policy file may set, from the toml tags of the decoded document.
var policyKeyNames = func() map[string]bool {
	m := map[string]bool{}
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for i := range t.NumField() {
			f := t.Field(i)
			if f.Anonymous {
				walk(f.Type)
				continue
			}
			if name, _, _ := strings.Cut(f.Tag.Get("toml"), ","); name != "" && name != "-" {
				m[strings.ToLower(name)] = true
			}
		}
	}
	walk(reflect.TypeOf(policyDoc{}))
	return m
}()

// policySource names where an effective setting came from.
type policySource string

const (
	FromDefault policySource = "default"
	FromGlobal  policySource = "policy"
	FromRepo    policySource = "policy [repo]"
	FromFlag    policySource = "flag"
)

// Effective is one setting's value and where it came from, as `emu policy show` prints it.
type Effective struct {
	Key, Value string
	Source     policySource
}

// policyKey ties a policy key to its emu run flag. set returns nil when s does not set the key, else a function that
// applies s's value to o. show prints o's current value, falling back to the backend's defaults.
type policyKey struct {
	key, flag string
	set       func(s settings) func(o *driver.RunOptions)
	show      func(o *driver.RunOptions, def driver.Defaults) string
}

var policyKeys = []policyKey{
	{"tool", "tool", func(s settings) func(*driver.RunOptions) {
		if s.tool == nil {
			return nil
		}
		return func(o *driver.RunOptions) { o.Tool = *s.tool }
	}, func(o *driver.RunOptions, _ driver.Defaults) string { return string(o.Tool) }},
	{"net", "--net", func(s settings) func(*driver.RunOptions) {
		if s.net == nil {
			return nil
		}
		return func(o *driver.RunOptions) { o.Net = *s.net }
	}, func(o *driver.RunOptions, _ driver.Defaults) string { return string(o.Net) }},
	{"mem", "--mem", func(s settings) func(*driver.RunOptions) {
		if s.mem == nil {
			return nil
		}
		return func(o *driver.RunOptions) { m := *s.mem; o.Mem = &m }
	}, func(o *driver.RunOptions, def driver.Defaults) string { return o.MemOr(def.Mem).String() }},
	{"shm", "--shm", func(s settings) func(*driver.RunOptions) {
		if s.shm == nil {
			return nil
		}
		return func(o *driver.RunOptions) { m := *s.shm; o.Shm = &m }
	}, func(o *driver.RunOptions, def driver.Defaults) string {
		if o.Shm == nil && def.Shm == 0 {
			return "(not enforced on this route)"
		}
		return o.ShmOr(def.Shm).String()
	}},
	{"cpus", "--cpus", func(s settings) func(*driver.RunOptions) {
		if s.cpus == nil {
			return nil
		}
		return func(o *driver.RunOptions) { o.CPUs = *s.cpus }
	}, func(o *driver.RunOptions, _ driver.Defaults) string { return o.CPUs }},
	{"timeout", "--timeout", func(s settings) func(*driver.RunOptions) {
		if s.timeout == nil {
			return nil
		}
		return func(o *driver.RunOptions) { o.Timeout = *s.timeout }
	}, func(o *driver.RunOptions, _ driver.Defaults) string { return o.Timeout.String() }},
	{"idle_timeout", "--idle-timeout", func(s settings) func(*driver.RunOptions) {
		if s.idle == nil {
			return nil
		}
		return func(o *driver.RunOptions) { o.IdleTimeout = *s.idle }
	}, func(o *driver.RunOptions, _ driver.Defaults) string { return driver.IdleTimeoutString(o.IdleTimeout) }},
	{"min_free", "--min-free", func(s settings) func(*driver.RunOptions) {
		if s.minFree == nil {
			return nil
		}
		return func(o *driver.RunOptions) { o.MinFree = *s.minFree }
	}, func(o *driver.RunOptions, _ driver.Defaults) string { return o.MinFree.String() }},
	{"max_build", "--max-build", func(s settings) func(*driver.RunOptions) {
		if s.maxBuild == nil {
			return nil
		}
		return func(o *driver.RunOptions) { o.MaxBuild = *s.maxBuild }
	}, func(o *driver.RunOptions, _ driver.Defaults) string { return o.MaxBuild.String() }},
	{"max_home", "--max-home", func(s settings) func(*driver.RunOptions) {
		if s.maxHome == nil {
			return nil
		}
		return func(o *driver.RunOptions) { o.MaxHome = *s.maxHome }
	}, func(o *driver.RunOptions, _ driver.Defaults) string { return o.MaxHome.String() }},
	{"home_exclude", "", func(s settings) func(*driver.RunOptions) {
		if s.homeExclude == nil {
			return nil
		}
		return func(o *driver.RunOptions) { o.HomeExclude = s.homeExclude }
	}, func(o *driver.RunOptions, _ driver.Defaults) string {
		if len(o.HomeExclude) == 0 {
			return "(none; macOS VM route only)"
		}
		return strings.Join(o.HomeExclude, ", ") + " (macOS VM route only)"
	}},
}

// Apply fills each setting of o that no flag gave from repo's table, else the global keys, and returns every
// setting with its source. repo is the repo's resolved root; def supplies the backend's defaults shown.
func (p *Policy) Apply(o *driver.RunOptions, repo string, def driver.Defaults) []Effective {
	table, _, hasTable := p.repoTable(repo)
	out := make([]Effective, 0, len(policyKeys))
	for _, k := range policyKeys {
		src := FromDefault
		switch {
		case o.Given[k.flag]:
			src = FromFlag
		case hasTable && k.set(table) != nil:
			k.set(table)(o)
			src = FromRepo
		case k.set(p.global) != nil:
			k.set(p.global)(o)
			src = FromGlobal
		}
		value := k.show(o, def)
		if k.key == "tool" && value == "" {
			value = "(none: emu run needs a tool)"
		}
		out = append(out, Effective{k.key, value, src})
	}
	if hasTable {
		out = append(out, applyRepoTable(o, table)...)
	}
	list := func(show func(string, []string, policySource) Effective, key string, vs []string, src policySource) {
		if len(vs) > 0 {
			out = append(out, show(key, vs, src))
		}
	}
	list(PathList, "include", o.RepoInclude, FromRepo)
	list(PathList, "include", o.Include, FromFlag)
	list(PathList, "context", o.Context, FromRepo)
	list(PathList, "siblings", o.Siblings, FromRepo)
	if hasTable {
		out = append(out, applyCommitHooks(o, table)...)
	}
	out = append(out, seedEffective(o)...)
	list(PathList, "build_output", o.BuildOutput, FromRepo)
	list(hostList, "allow_llm", hostNames(o.RepoAllowLLM), FromRepo)
	list(hostList, "allow_dev", hostNames(o.RepoAllowDev), FromRepo)
	out = append(out, presetEffective(o.RepoPresets)...)
	out = append(append(append(append(out, switchEffective(o)...), p.applyTracker(o)...), providerToolsEffective(o)...), allowBetasEffective(o)...)
	out = append(append(out, publishEffective(o)...), p.applyHomeSeed(o)...)
	out = append(out, p.mcpEffective(repo)...)
	o.AllowLLM, o.AllowDev = p.AllowLLM, p.AllowDev
	o.Credentials = p.Credentials(repo)
	out = append(out, p.credentialEffective(repo)...)
	return out
}

// switchEffective lists llm_registry, claude_login and raw_terminal, when on, as `emu policy show` prints them.
func switchEffective(o *driver.RunOptions) []Effective {
	var out []Effective
	if o.LLMRegistry {
		out = append(out, Effective{"llm_registry", "true", FromRepo})
	}
	if o.ClaudeLogin {
		out = append(out, Effective{"claude_login", "true", FromRepo})
	}
	if o.RawTerminal {
		out = append(out, Effective{"raw_terminal", "true", FromRepo})
	}
	return out
}

// resolveSeedDepth checks seed_depth: a number of commits, at least one. 0 stands for an unset key.
func resolveSeedDepth(v *int, check func(key string, err error)) int {
	if v == nil {
		return 0
	}
	if *v < 1 {
		check("seed_depth", fmt.Errorf("must be 1 or more commits, got %d", *v))
	}
	return *v
}

// seedEffective lists what shapes a new clone, base, host_git_identity, seed_uncommitted and seed_depth, as `emu policy show` prints it.
func seedEffective(o *driver.RunOptions) []Effective {
	var out []Effective
	if o.Base != nil {
		out = append(out, Effective{"base", o.Base.String(), FromRepo})
	}
	if o.HostGitIdentity {
		out = append(out, Effective{"host_git_identity", "true", FromRepo})
	}
	if o.Uncommitted {
		src := FromRepo
		if o.Given["--uncommitted"] {
			src = FromFlag
		}
		out = append(out, Effective{"seed_uncommitted", "true", src})
	}
	if o.SeedDepth > 0 {
		out = append(out, Effective{"seed_depth", strconv.Itoa(o.SeedDepth), FromRepo})
	}
	return out
}

// applyRepoTable sets o's repo-only settings from the repo's table and returns its env as applyEnv lists it.
func applyRepoTable(o *driver.RunOptions, table settings) []Effective {
	o.RepoInclude, o.Context, o.Base, o.BuildOutput = table.include, table.context, table.base, table.buildOut
	o.Uncommitted = o.Uncommitted || table.uncommitted && o.Branch == nil
	o.SeedDepth = table.seedDepth
	o.HostGitIdentity, o.LLMRegistry, o.RawTerminal = table.hostIdentity, table.llmRegistry, table.rawTerminal
	o.ClaudeLogin = table.claudeLogin
	o.IssuesRepo = table.issues
	o.AllowPublicTracker = table.publicTracker
	o.Image = table.image
	o.RepoPublish = table.publish
	o.Siblings = table.siblings
	o.Docker, o.DockerMem = table.docker, table.dockerMem
	if table.docker {
		o.Services = table.services
	}
	o.ProviderTools = table.tools
	o.AllowBetas = table.betas
	o.Verify, o.VerifyTimeout, o.VerifyAllow = table.verify, table.verifyTimeout.Duration(), table.verifyAllow
	o.RepoAllowLLM, o.RepoAllowDev, o.RepoPresets = table.allowLLM, table.allowDev, table.presets
	return applyEnv(o, table.env)
}

// hostNames are hs as strings.
func hostNames(hs []proxy.Host) []string {
	out := make([]string, len(hs))
	for i, h := range hs {
		out[i] = string(h)
	}
	return out
}

// applyEnv sets o's env from the repo's table and returns it, sorted by name, as `emu policy show` lists it.
func applyEnv(o *driver.RunOptions, env map[string]string) []Effective {
	names := make([]string, 0, len(env))
	for n := range env {
		names = append(names, n)
	}
	slices.Sort(names)
	out := make([]Effective, 0, len(names))
	for _, n := range names {
		out = append(out, Effective{"env." + n, env[n], FromRepo})
	}
	if len(names) > 0 {
		o.Env = maps.Clone(env)
	}
	return out
}

// RepoKeys are the repo-only keys the commands other than emu run read: import, ls, rm, gc and clean need context
// and build_output to tell work from copies and build output, emu sync needs base, import and review
// accept_risky_paths, acknowledged_secrets and verify.
type RepoKeys struct {
	SeedDepth        int // seed_depth; 0 when unset
	Context          []string
	Base             *repo.BranchName
	BuildOutput      []string
	AcceptRiskyPaths []string
	BlockPaths       []string
	IssuesRepo       ghctx.Repo
	PublicTracker    bool                    // allow_public_tracker
	ProviderTools    []keyproxy.ProviderTool // provider_tools
	Verify           string
	VerifyReport     importer.ReportSpec
	VerifyTimeout    sys.Timeout  // verify_timeout; 0 when unset (driver.VerifyTimeout)
	VerifyAllow      []proxy.Host // verify_allow: the hosts verify reaches through the proxy; nil for none
	PushRemote       string       // push_remote: the git remote emu land --push pushes to; "" when unset
	PushRepo         ghctx.Repo   // push_repo: the GitHub repository that remote must reach; zero when unset
	PushAllowCI      bool         // push_allow_ci_changes
	CIPaths          []string     // ci_paths: CI configuration besides .github/workflows and .github/actions
	VerifyDocker     bool         // verify_docker: the verify command asks for a Docker engine (the Linux VM route only, D-470)
	DockerMem        *sys.Mem     // docker_mem: that engine's memory; nil when unset (the repo's mem)
	// VerifyServices are services, when verify_docker gives the verify runs an engine to start them in.
	VerifyServices []service.Service
	// AcknowledgedSecrets are acknowledged_secrets: the secret findings that block neither an import nor a session's
	// history.
	AcknowledgedSecrets []string
}

// Repo is root's repo-only keys; root is the repo's resolved root.
func (p *Policy) Repo(root string) RepoKeys {
	t := p.table(root)
	var services []service.Service
	if t.verifyDocker {
		services = t.services
	}
	return RepoKeys{SeedDepth: t.seedDepth, Context: t.context, Base: t.base, BuildOutput: t.buildOut, AcceptRiskyPaths: t.accept, BlockPaths: t.block, AcknowledgedSecrets: t.acknowledged, IssuesRepo: t.issues, PublicTracker: t.publicTracker, ProviderTools: t.tools,
		Verify: t.verify, VerifyReport: t.verifyReport, VerifyTimeout: t.verifyTimeout, VerifyAllow: t.verifyAllow, VerifyDocker: t.verifyDocker, DockerMem: t.dockerMem, VerifyServices: services,
		PushRemote: t.pushRemote, PushRepo: t.pushRepo, PushAllowCI: t.pushAllowCI, CIPaths: t.ciPaths}
}

// DefaultVMDir is vm_dir when the file does not set it. Each instance has its own, since a golden admits only the keys
// in the config directory of the instance that made it (D-705).
func DefaultVMDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", strings.TrimSuffix(instance.Object(""), "-"), "vm"), nil
}

// VMDirSetting is vm_dir as `emu policy show` prints it.
func (p *Policy) VMDirSetting() Effective {
	if !p.vmDirSet {
		return Effective{"vm_dir", p.VMDir, FromDefault}
	}
	return Effective{"vm_dir", p.VMDir, FromGlobal}
}

// hostList is the host-list setting key as `emu policy show` prints it: the hosts joined by spaces.
func hostList(key string, hosts []string, src policySource) Effective {
	return Effective{key, strings.Join(hosts, " "), src}
}

// pathListKeys are the settings whose value is a list of paths, or of entries that hold one, shown as a TOML array so a
// path with a space stays one entry.
var pathListKeys = map[string]bool{"include": true, "context": true, "siblings": true, "build_output": true, "acknowledged_secrets": true}

// PathList is the path-list setting key as `emu policy show` prints it: a TOML array of quoted strings, the form
// the policy file uses.
func PathList(key string, paths []string, src policySource) Effective {
	var b strings.Builder
	b.WriteByte('[')
	for i, p := range paths {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(sys.TOMLString(p))
	}
	b.WriteByte(']')
	return Effective{key, b.String(), src}
}

// Paths is e's paths when e is a path-list setting made by PathList, and false for any other setting.
func (e Effective) Paths() ([]string, bool) {
	if !pathListKeys[e.Key] {
		return nil, false
	}
	var doc struct{ Paths []string }
	if _, err := toml.Decode("paths = "+e.Value, &doc); err != nil {
		return nil, false
	}
	return doc.Paths, true
}

// FormatEffective renders settings for `emu policy show`, one aligned line per key.
func FormatEffective(es []Effective) string {
	var b strings.Builder
	for _, e := range es {
		fmt.Fprintf(&b, "%-10s %-28s # %s\n", e.Key, e.Value, e.Source)
	}
	return b.String()
}

// ApplyPolicy fills o from the policy for repo (the resolved root) and refuses a run that still has no tool. def is
// the defaults of the backend the session takes.
func ApplyPolicy(c *config.Config, o *driver.RunOptions, repo string, def driver.Defaults) error {
	p, err := Load(c)
	if err != nil {
		return err
	}
	p.Apply(o, repo, def)
	if o.Tool == "" {
		return sys.Refuse(fmt.Sprintf("no tool given, and %s sets no tool for this repo (one of %s)",
			filepath.Join(c.ConfigDir, PolicyFile), strings.Join(tool.ToolNames(), ", ")), "emu run "+string(tool.ToolClaude))
	}
	return nil
}

// secretNameWords are the substrings that make a variable name look like a credential.
var secretNameWords = []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "CREDENTIAL"}

// secretValueShapes are the shapes of common tokens: provider API keys, GitHub, Slack and AWS tokens, JWTs and PEM
// private keys.
var secretValueShapes = regexp.MustCompile(`(?:^|[^A-Za-z0-9])(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|(?:AKIA|ASIA)[A-Z0-9]{16}|AIza[A-Za-z0-9_-]{30,}|eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]+)|-----BEGIN [A-Z ]*PRIVATE KEY-----`)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// SecretLooking is the one rule for what a policy env entry may not carry: a name containing KEY, TOKEN, SECRET,
// PASSWORD or CREDENTIAL (any case), or a value shaped like a common token. It returns why the entry looks like a
// secret, or "".
func SecretLooking(name, value string) string {
	up := strings.ToUpper(name)
	for _, w := range secretNameWords {
		if strings.Contains(up, w) {
			return "the name contains " + w
		}
	}
	if secretValueShapes.MatchString(value) {
		return "the value looks like a token"
	}
	return ""
}

// validateEnv refuses names that are not variable names, that collide with emu's own or a provider's variables, and
// entries that look like secrets. Real secrets stay out of sessions; this is a host-side guard, not a scanner.
func validateEnv(env map[string]string) error {
	names := slices.Sorted(maps.Keys(env))
	var errs []error
	for _, n := range names {
		switch {
		case !envName.MatchString(n):
			errs = append(errs, fmt.Errorf("%q is not a variable name", n))
		case policyKeyNames[strings.ToLower(n)]:
			errs = append(errs, fmt.Errorf("%s is a policy key; it must come before the [..env] table", n))
		case n == "GIT_CONFIG" || strings.HasPrefix(n, "GIT_CONFIG_"):
			errs = append(errs, fmt.Errorf("%s is git's configuration channel; a policy cannot set it", n))
		case dockerClientVar(n):
			errs = append(errs, fmt.Errorf("%s would point a session's Docker client at an engine; a policy cannot set it", n))
		case driver.ReservedEnv(n):
			errs = append(errs, fmt.Errorf("%s is set by emu itself or is a provider key and cannot be overridden", n))
		case slices.ContainsFunc(tool.ToolTable(), func(s tool.ToolSpec) bool { return slices.Contains(s.Keys, n) }):
			errs = append(errs, fmt.Errorf("%s is a provider key; provider keys come only from the env file", n))
		default:
			if why := SecretLooking(n, env[n]); why != "" {
				errs = append(errs, fmt.Errorf("%s refused: %s; secrets stay out of sessions", n, why))
			}
		}
	}
	return errors.Join(errs...)
}
