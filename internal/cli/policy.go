package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

const (
	policyUsage = `usage: emu policy init
       emu policy show [--json] [repo]
       emu policy check HOST [--net llm|dev] [--repo PATH]

The run defaults in ~/.config/emu/policy.toml. 'emu policy init' writes a starter file; 'emu policy show --help'
describes the file.
`
	policyShowUsage = `usage: emu policy show [--json] [repo]

Print the settings emu run applies to repo when no flag overrides them, each with its source: default, policy (the
global keys) or policy [repo] (the repo's table), then the global extra allowlist hosts.

  repo     the git repository (default: the one containing the current directory)
  --json   print one JSON object instead of text

~/.config/emu/policy.toml ($EMU_CONFIG/policy.toml); emu never reads policy from a repo:

  net = "dev"             # llm | dev; the values from net to max_home, idle_timeout and shm included, are the defaults
  mem = "6g"              # emu run --mem
  shm = "1g"              # emu run --shm
  cpus = 3                # a number
  timeout = "8h"
  idle_timeout = "off"    # emu run --idle-timeout; a duration such as "30m" turns it on (schedule ticks default to 20m)
  min_free = "10g"
  max_build = "5g"
  max_home = "1g"         # macOS VM route: warn at session end when the stored HOME is larger; "0" is off
  home_exclude = [".npm/_cacache"]   # macOS VM route: HOME directories left out of the stored home.tar (always Pictures/Photos Library.photoslibrary too); global or [repo]; default none
  tool = "claude"         # lets 'emu run' omit the tool; no default
  allow_dev = ["deb.debian.org"]   # extra hosts for dev (and the macOS route); global, or [repo] for that repo alone
  allow_llm = []              # extra hosts for llm, which dev inherits; global, or [repo] for that repo alone
  vm_dir = "/Volumes/Images/emu-vm"   # the VM images (an APFS volume); global only; default ~/.local/share/emu/vm
  quiet = "22:00-07:00"               # scheduled runs (emu schedule) skip their tick in this daily window, which may wrap past midnight; global only; read at each tick
  transcript_max_age = "90d"          # emu gc --delete deletes archived transcripts older than this (30d, 12h); global only; default: kept forever
  cli_match = "keep"                  # emu run does not compare the host's agent CLI version with the session's; default "ask"; global only
  task_notify = true                  # notify (macOS) when a task waits, imports, is refused or ends; global, or [repo], which wins; default false
  gh_host = "github.example.com"      # the GitHub host the host's gh is pinned to (GH_HOST); default github.com; global only
  machine_cap = 2                     # task sessions and schedule ticks running at once (1-16); global only
  vm_mem = "24g"                      # memory all VMs get at once, every instance's; global only; default half the host's
  container_runtime = "runsc"         # Linux host: the Docker runtime of sessions, verify runs and helpers; default Docker's; global only
  unattended_overrides = ["allow"]    # emu denied --allow --yes may run without a terminal; global only
  vm_runtimes = ["27.2", "27.1"]      # simulator runtimes the golden carries ("watchOS 27.2" for watch); global only; default: the newest iOS
  home_seed = [                       # copied into each session's HOME, fresh at every start; global only
    { from = "~/.claude/CLAUDE.md" },                               # lands at ~/.claude/CLAUDE.md
    { from = "/opt/team/AGENTS.md", to = ".omp/agent/AGENTS.md" },  # outside your home: to is required
  ]

  [mcp_server.tracker]                # a remote MCP server the gateway serves; global only (emu mcp login tracker)
  url = "https://mcp.example.com/mcp" # https, host name, port 443, no query
  read = ["get_issue"]                # forwarded unconfirmed
  auto = ["add_label"]                # writes forwarded unconfirmed, auto_budget (default 20) a session
  write = ["create_comment"]          # queued for emu mcp file
  # issuer, scopes, client_id, auto_budget, unattended_writes = true: optional

  [credential.github]                 # a read-only host credential, for --net dev sessions of the repos that list it; global only
  host = "api.github.com"
  source = "EMU_GITHUB_READ_TOKEN"    # env-file variable holding the token
  paths = ["/repos/owner/"]           # required; GET and HEAD only
  url_env = ["GITHUB_API_URL"]        # set to the forwarder's base URL; token_env gets emu-proxy-held

  [credential.private]                # kind = "git": sessions fetch these private repositories; a push is refused
  kind = "git"
  host = "github.com"
  source = "EMU_GIT_READ_TOKEN"
  paths = ["/owner/lib"]              # repositories; ending in / is every one below

  [credential.acme]                   # kind = "npm" or "pypi": sessions install from a private registry; publishing is refused
  kind = "npm"
  host = "npm.example.com"
  source = "EMU_NPM_READ_TOKEN"
  paths = ["/@acme/"]                 # where its packages and files are
  scopes = ["@acme"]                  # npm only; pypi takes url_env = ["UV_INDEX"]; index = "/simple/" is pypi's default

  [[vm_tools]]                  # the golden's pinned guest tool set, root-owned; global only; one table per tool
  name = "just"                 # kind = "archive" (default): the host downloads url and checks sha256
  version = "1.40.0"
  url = "https://github.com/casey/just/releases/download/1.40.0/just-1.40.0-aarch64-apple-darwin.tar.gz"
  sha256 = "<64 hex digits>"
  bin = ["just"]                # paths in the archive linked into /usr/local/bin
  # kind = "npm" or "pip": name and exact version only, bin names the commands; check = ["--version"] by default

  [repo."/abs/path/to/repo"]
  tool = "codex"
  timeout = "2h"
  allow_dev = ["repo.spring.io"]       # this repo's dev sessions alone; no reload
  allow_presets = ["docs"]             # hosts emu ships for this repo's dev sessions: documentation that takes no uploads; default none
  llm_registry = true                  # llm sessions and tasks install packages; the names they ask for leave; default false
  include = ["vendor"]                 # copied into the workspace at every emu run, like --include; a flag adds
  context = ["AGENTS.md", ".claude"]   # untracked context: refreshed every session, git-ignored, never exported
  base = "main"                        # seed trunk as refs/remotes/origin/main (first seed, --fresh, emu sync)
  seed_uncommitted = true              # a new clone also gets uncommitted changes to tracked files; default false
  seed_depth = 50                      # a new clone gets this many commits of history; default all of it
  host_git_identity = true             # a new clone commits as you; default false: agent <agent@localhost>
  claude_login = true                  # your emu run claude sessions use /login, not the env key; it reaches outside the sandbox; default false
  raw_terminal = true                  # pass the tool's terminal output unfiltered, clipboard copy included; default false
  build_output = ["/output/", "/.venv/"]   # extra build output: --max-build, emu clean, never work or exported
  accept_risky_paths = ["AGENTS.md", ".agents/", ".raven/"]   # emu import lets changes to these through
  block_paths = ["tools/agent-rules"]  # emu import blocks changes to these, like agent config
  # secret findings you reviewed, which no longer block: COMMIT:PATH:RULE:LINE, as the import report prints them
  acknowledged_secrets = ["<40 hex digits>:testdata/sample.pem:private-key:1"]
  issues_repo = "owner/name"           # GitHub tracker of emu run --issue/--pr/--issues and emu outbox (host gh)
  allow_public_tracker = true          # a --yolo or scheduled run may stage a public issues_repo's text outside --net llm, or on it with provider_tools web_search or web_fetch
  image = "web-test"                   # container sessions run emu-web-test:latest (emu build web-test)
  # apt = ["libasound2-dev"]           # instead of image: Debian packages emu run offers to build into the sessions' image
  publish = [3000]                     # container and VM sessions publish these at 127.0.0.N like emu run --publish
  siblings = ["../../org/scripts"]     # directories beside the repo, copied read-only into sessions at the same relative place
  route = "container"                  # container | macos: replaces Apple-repo detection (a mixed repo); --force-linux still wins
  docker = true                        # a Docker engine for the repo's sessions and tasks; Linux VM route only
  verify_docker = true                 # a Docker engine for its verify runs (needs verify, not docker); refused likewise
  docker_mem = "4g"                    # that engine's memory (default: the sessions' mem; needs docker or verify_docker)
  services.redis = { image = "redis:8", port = 6379, ready = "redis-cli ping" }   # runs in that engine before the tool; env = {...} is no place for a secret
  verify = "just check-repo"           # emu import runs it on each imported branch, registry proxy only (both routes)
  verify_report = "junit:build/junit.xml"   # the test report verify writes; import compares it with the base's, flags only new failures
  verify_timeout = "2h"                # verify's time limit, 5m to 4h (default 30m), on both routes and in emu-verify
  verify_allow = ["cdn.example.com"]   # hosts verify also reaches, through the proxy (default none)
  commit_hook = "just lint"            # git's pre-commit hook in the session (both routes); advice, not a gate
  commit_msg_hook = 'check-msg "$1"'   # git's commit-msg hook in the session; $1 is the message file
  unattended_overrides = ["accept-risky", "outbox"]   # import --accept-risky (never --accept-secrets), outbox --file --yes without a terminal
  provider_tools = ["web_search"]      # provider-side tools the key forwarder lets through for this repo
  allow_betas = ["name-2026-01-01"]    # extra anthropic-beta values the key forwarder lets through for this repo
  mcp = ["tracker"]                    # the [mcp_server] tables this repo's sessions get; mcp_dev = true: --net dev too
  credentials = ["github"]             # the [credential] tables this repo's sessions get (default none); credential_paths narrows paths
  task_net = "dev"                     # the profile the repo's tasks (emu task start) run on; default llm
  task_yolo = false                    # the repo's tasks run the tool without its no-prompt mode; default true
  task_verify_retries = 1              # sessions a task may resume to fix a failed verify (0 to 5; default 0; needs verify)
  push_remote = "origin"               # the remote emu land --push pushes to (with push_repo; --push is off unless both are set)
  push_repo = "owner/name"             # the GitHub repository (on gh_host) that remote's effective fetch and push URLs must name
  push_allow_ci_changes = true         # emu land --push may push changes to .github/workflows, .github/actions and ci_paths
  ci_paths = [".gitlab-ci.yml"]        # more CI configuration paths for that check and the window's CI list
  [repo."/abs/path/to/repo".task_tools]  # the tools and models emu task start --tool/--model may pick
  claude = ["opus", "sonnet"]          # a tool with [] runs only on its default model

  [repo."/abs/path/to/repo".env]    # that repo's container sessions only; non-secret literals
  DATABASE_URL = "postgresql://postgres:password@localhost:5433/app_test"

env, include, context, base, host_git_identity, seed_uncommitted, seed_depth, allow_presets, llm_registry, claude_login, raw_terminal, build_output, accept_risky_paths, block_paths, acknowledged_secrets, issues_repo, allow_public_tracker, image,
apt, publish, verify, verify_report, verify_timeout, verify_allow, commit_hook, commit_msg_hook, route, siblings, docker, verify_docker, docker_mem, services,
provider_tools, allow_betas, mcp, mcp_dev, mcp_pins, credentials, credential_paths, task_net, task_yolo, task_verify_retries, task_tools, push_remote,
push_repo, push_allow_ci_changes, ci_paths:
repo-only; must come before a [repo."PATH".env] table.

Docs: {docs}/reference/policy-file.md#checking-the-result-emu-policy-show
`
)

type policyShowCommand struct {
	repo string
	json bool // print a policyShowDoc
}

func parsePolicyShow(args []string) (Command, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	return policyShowCommand{repo: first(pos), json: asJSON}, nil
}

// showItem is one part of policy show's listing: settings with their sources, or an extra allowlist (global only).
type showItem struct {
	settings []policy.Effective
	allowKey string
	hosts    []string
}

// policyShowView is everything policy show reports about one repo, in the order it prints it.
type policyShowView struct {
	repo, route, file string
	noFile            bool // the policy file does not exist, so every setting is a default
	items             []showItem
	noTable           bool   // the file has [repo] tables and none applies to this repo
	worktreeOf        string // the main repo whose [repo] table applies, when this repo is a linked worktree of it
}

// with is v with items added.
func (p policyShowView) with(items ...showItem) policyShowView {
	p.items = append(p.items, items...)
	return p
}

func settingsItem(es ...policy.Effective) showItem { return showItem{settings: es} }

func allowItem(key string, hosts []proxy.Host) showItem {
	names := make([]string, len(hosts))
	for i, h := range hosts {
		names[i] = string(h)
	}
	return showItem{allowKey: key, hosts: names}
}

// buildPolicyShow collects the settings emu run applies to the repo at dir on the backend of kind, which has the
// defaults def; opts is where emu run would start, with no flag given.
func buildPolicyShow(c *config.Config, p *policy.Policy, opts *driver.RunOptions, dir string, kind workspace.Kind, def driver.Defaults) policyShowView {
	v := policyShowView{repo: dir, route: string(kind), file: filepath.Join(c.ConfigDir, policy.PolicyFile)}
	_, err := os.Stat(v.file)
	v.noFile = errors.Is(err, fs.ErrNotExist)
	table, ok := p.RepoTable(dir)
	v.noTable = p.HasRepoTables() && !ok
	if ok && table != filepath.Clean(dir) {
		v.worktreeOf = table
	}
	v = v.with(settingsItem(p.Apply(opts, dir, def)...), settingsItem(p.RouteSetting(dir, kind, opts.ForceLinux)), settingsItem(policy.ImageSetting(opts.Image, c.Image, kind.Linux())), settingsItem(p.AptSetting(dir)...))
	if pats := repo.BuildOf(context.Background(), dir, nil).Patterns(); len(pats) > 0 {
		v = v.with(settingsItem(policy.PathList("build_output", pats, policy.FromDefault)))
	}
	return v.with(settingsItem(p.AcceptRiskySetting(dir)...), settingsItem(p.BlockPathsSetting(dir)...), settingsItem(p.AcknowledgedSecretsSetting(dir)...), settingsItem(p.VerifySetting(dir)...),
		settingsItem(p.DockerSettings(dir, opts.MemOr(def.Mem), kind)...),
		settingsItem(p.PushSettings(dir)...),
		allowItem("allow_dev", p.AllowDev), allowItem("allow_llm", p.AllowLLM),
		settingsItem(p.VMSettings()...), settingsItem(p.VMMemSetting()), settingsItem(p.ContainerRuntimeSetting()), settingsItem(p.QuietSetting()), settingsItem(p.TranscriptMaxAgeSetting()), settingsItem(p.CLIMatchSetting()), settingsItem(p.TaskSettings(dir)...),
		settingsItem(p.TaskNotifySetting(dir, runtime.GOOS)),
		settingsItem(p.UnattendedSetting(dir)...))
}

// text is the listing `emu policy show` prints.
func (v policyShowView) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s, %s route, policy %s\n", v.repo, v.route, v.file)
	if v.noFile {
		b.WriteString("# no policy file; defaults (emu policy init writes a starter)\n")
	}
	if v.noTable {
		fmt.Fprintf(&b, "# no [repo] table of the policy file matches %s; only the global keys apply\n", v.repo)
	}
	if v.worktreeOf != "" {
		fmt.Fprintf(&b, "# policy [repo] settings come from [repo.%q] (via worktree of %s)\n", v.worktreeOf, v.worktreeOf)
	}
	for _, it := range v.items {
		if it.allowKey != "" {
			fmt.Fprintf(&b, "%-10s %s\n", it.allowKey, strings.Join(it.hosts, " "))
			continue
		}
		b.WriteString(policy.FormatEffective(it.settings))
	}
	return b.String()
}

// settingDoc is one setting of `emu policy show --json`: Source is default, policy, policy [repo] or flag.
type settingDoc struct {
	Key    string `json:"key"`
	Value  any    `json:"value"` // a string, or an array for include, context, siblings, build_output and acknowledged_secrets
	Source string `json:"source"`
}

// policyShowDoc is `emu policy show --json`. AllowDev and AllowLLM are the extra hosts of the global policy.
type policyShowDoc struct {
	Repo     string       `json:"repo"`
	Route    string       `json:"route"`
	Policy   string       `json:"policy"` // the policy file
	Settings []settingDoc `json:"settings"`
	AllowDev []string     `json:"allow_dev"`
	AllowLLM []string     `json:"allow_llm"`
	// WorktreeOf is the main repo whose [repo] table applies when the repo is its linked worktree; absent otherwise.
	WorktreeOf string `json:"worktree_of,omitempty"`
}

func (v policyShowView) doc() policyShowDoc {
	d := policyShowDoc{Repo: v.repo, Route: v.route, Policy: v.file, Settings: []settingDoc{}, AllowDev: []string{}, AllowLLM: []string{}, WorktreeOf: v.worktreeOf}
	for _, it := range v.items {
		for _, e := range it.settings {
			var value any = e.Value
			if paths, ok := e.Paths(); ok {
				value = paths
			}
			d.Settings = append(d.Settings, settingDoc{e.Key, value, string(e.Source)})
		}
		switch it.allowKey {
		case "allow_dev":
			d.AllowDev = append(d.AllowDev, it.hosts...)
		case "allow_llm":
			d.AllowLLM = append(d.AllowLLM, it.hosts...)
		}
	}
	return d
}

func (o policyShowCommand) Exec(c *config.Config) error {
	arg := o.repo
	if arg == "" {
		arg = "."
	}
	root, err := repo.ResolveRepo(context.Background(), arg)
	if err != nil {
		return err
	}
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	opts, _, err := emu.ScanRunArgs(nil)
	if err != nil {
		return err
	}
	d, err := emu.Drivers(c).For(context.Background(), root, opts.ForceLinux)
	if err != nil {
		return err
	}
	v := buildPolicyShow(c, p, &opts, root.String(), d.Kind(), d.Defaults())
	defer warnStaleProxy(os.Stderr, c, func() (string, bool) { return runningProxyDigest(context.Background(), c) })
	if o.json {
		return sys.WriteJSON(os.Stdout, v.doc())
	}
	fmt.Print(v.text())
	return nil
}
