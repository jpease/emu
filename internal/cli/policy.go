package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

  repo     the git repository (default: the one containing the current directory)
  --json   print one JSON object instead of text

Print the settings emu run applies to repo when no flag overrides them, each with its source: default, policy (the
global keys) or policy [repo] (the repo's table; for a linked worktree with no table of its own, its main repo's,
named in a comment line), then the global extra allowlist hosts. The repo's own allow_llm and allow_dev are settings
with source policy [repo].

--json prints {"repo", "route", "policy" (the file), "settings": [{"key", "value", "source"}], "allow_dev": [host...],
"allow_llm": [host...], "worktree_of"}: the same settings and sources, the lists the global ones, empty when unset (so
no source); worktree_of, only for a linked worktree using its main repo's table, is that repo.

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
  vm_dir = "/Volumes/Images/emu-vm"   # the macOS VM images (an APFS volume); global only, no default
  quiet = "22:00-07:00"               # scheduled runs (emu schedule) skip their tick in this daily window, which may wrap past midnight; global only; read at each tick
  gh_host = "github.example.com"      # the GitHub host the host's gh is pinned to (GH_HOST); default github.com; global only
  machine_cap = 2                     # task sessions, schedule ticks and VMs running at once (1-16); global only
  linux_vm_mem = "24g"                # memory the Linux session VMs get at once, every instance's; global only; default half the host's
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

  [credential.github]                 # a read-only host credential --net dev sessions use via the key forwarder; global only
  host = "api.github.com"
  source = "EMU_GITHUB_READ_TOKEN"    # env-file variable holding the token
  paths = ["/repos/owner/"]           # default ["/"]; GET and HEAD only
  url_env = ["GITHUB_API_URL"]        # set to the forwarder's base URL; token_env gets emu-proxy-held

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
  allow_dev = ["repo.maven.apache.org"]   # this repo's dev sessions alone; no reload
  include = ["vendor"]                 # copied into the workspace at every emu run, like --include; a flag adds
  context = ["AGENTS.md", ".claude"]   # untracked context: refreshed every session, git-ignored, never exported
  base = "main"                        # seed trunk as refs/remotes/origin/main (first seed, --fresh, emu sync)
  build_output = ["/output/", "/.venv/"]   # extra build output: --max-build, emu clean, never work or exported
  accept_risky_paths = ["AGENTS.md", ".agents/", ".raven/"]   # emu import lets changes to these through
  block_paths = ["tools/agent-rules"]  # emu import blocks changes to these, like agent config
  issues_repo = "owner/name"           # GitHub tracker of emu run --issue/--pr/--issues and emu outbox (host gh)
  allow_public_tracker = true          # a --yolo or scheduled run may stage a public issues_repo's text outside --net llm
  image = "web-test"                   # container sessions run emu-web-test:latest (emu build web-test)
  publish = [3000]                     # container and VM sessions publish these at 127.0.0.N like emu run --publish
  siblings = ["../../org/scripts"]     # directories beside the repo, copied read-only into sessions at the same relative place
  route = "container"                  # container | macos: replaces Apple-repo detection (a mixed repo); --force-linux still wins
  docker = true                        # a Docker engine for the repo's sessions and tasks; Linux VM route only
  verify_docker = true                 # a Docker engine for its verify runs (needs verify, not docker); refused likewise
  docker_mem = "4g"                    # that engine's memory (default: the sessions' mem; needs docker or verify_docker)
  verify = "just check-repo"           # emu import runs it on each imported branch, registry proxy only (both routes)
  verify_report = "junit:build/junit.xml"   # the test report verify writes; import compares it with the base's, flags only new failures
  verify_timeout = "2h"                # verify's time limit, 5m to 4h (default 30m), on both routes and in emu-verify
  verify_allow = ["cdn.example.com"]   # hosts verify also reaches, through the proxy (default none)
  commit_hook = "just lint"            # git's pre-commit hook in the session (both routes); advice, not a gate
  commit_msg_hook = 'check-msg "$1"'   # git's commit-msg hook in the session; $1 is the message file
  unattended_overrides = ["accept-risky", "outbox"]   # import --accept-risky, outbox --file --yes without a terminal
  provider_tools = ["web_search"]      # provider-side tools the key forwarder lets through for this repo
  allow_betas = ["name-2026-01-01"]    # extra anthropic-beta values the key forwarder lets through for this repo
  mcp = ["tracker"]                    # the [mcp_server] tables this repo's sessions get; mcp_dev = true: --net dev too
  credentials = ["github"]             # narrows the [credential] tables (default all; [] none); credential_paths narrows paths
  task_net = "dev"                     # the profile the repo's tasks (emu task start) run on; default llm
  task_yolo = false                    # the repo's tasks run the tool without its no-prompt mode; default true
  push_remote = "origin"               # the remote emu land --push pushes to (with push_repo; --push is off unless both are set)
  push_repo = "owner/name"             # the GitHub repository (on gh_host) that remote's effective fetch and push URLs must name
  push_allow_ci_changes = true         # emu land --push may push changes to .github/workflows, .github/actions and ci_paths
  ci_paths = [".gitlab-ci.yml"]        # more CI configuration paths for that check and the window's CI list
  [repo."/abs/path/to/repo".task_tools]  # the tools and models emu task start --tool/--model may pick
  claude = ["opus", "sonnet"]          # a tool with [] runs only on its default model

  [repo."/abs/path/to/repo".env]    # that repo's container sessions only; non-secret literals
  DATABASE_URL = "postgresql://postgres:password@localhost:5433/app_test"

env, include, context, base, build_output, accept_risky_paths, block_paths, issues_repo, allow_public_tracker, image, publish, verify,
verify_report, verify_timeout, verify_allow, commit_hook, commit_msg_hook, route, siblings, docker, verify_docker, docker_mem,
provider_tools, allow_betas, mcp, mcp_dev, mcp_pins, credentials, credential_paths, task_net, task_yolo, task_tools, push_remote,
push_repo, push_allow_ci_changes, ci_paths:
repo-only; must come before a [repo."PATH".env] table. env names containing KEY, TOKEN, SECRET, PASSWORD or
CREDENTIAL, GIT_CONFIG_* names (git's configuration channel, which emu uses for its hooks), token-shaped values,
and names emu sets or provider keys are refused, and so are names that would point a Docker client at an engine
(DOCKER_HOST, DOCKER_CONTEXT, DOCKER_CONFIG and every TESTCONTAINERS_* name).
accept_risky_paths entries are literal paths relative to the repo root (no globs, . or ..), each covering that path
and everything below it; hook and agent settings paths below a named directory (.raven/git-hooks/, .claude/hooks/,
.claude/settings.json, ...) stay blocked unless named themselves.
route (repo-only) is container or macos and replaces the detection of Apple-platform repos (Package.swift, Xcode
projects), for a repo that mixes them with other code; --force-linux still wins for one run. Every command that picks
a repo's route (run, sync, import, outbox) obeys it.
docker and verify_docker (repo-only, true or false, default false) ask for a Docker engine of the repo's own: docker
for its sessions and tasks, verify_docker (needs verify, not docker) for its verify runs. docker_mem (repo-only, a size
such as 4g, needs one of them on; default the sessions' mem) is that engine's memory. Neither goes with route =
"macos": the macOS VM route has no Docker engine. Only the Linux VM route (the Linux route on macOS) serves them,
with an engine in each session's VM; on a Linux host, where the engine VM does not run, an engine would share the
host's own kernel with no reaper to stop it, so a session or verify run that turns one on is refused there. emu
policy show marks them refused.
siblings (repo-only) lists directories relative to the repo root that resolve outside it. Each is copied read-only
into the session at the same position relative to the session's repo root, so the repo's relative symlinks into a
sibling checkout resolve; the copy is refreshed at every start, size-capped like home_seed and never exported.
issues_repo is owner/name and may differ from the code's repo; emu never derives it from the repo.
push_remote and push_repo (repo-only) enable emu land --push: the remote must exist in the host repo's .git/config and
its effective fetch and push URLs (after insteadOf and pushInsteadOf; exactly one each) must name push_repo on gh_host.
ci_paths entries are literal paths like block_paths; a commit changing one of them or .github/workflows or
.github/actions refuses emu land --push unless push_allow_ci_changes = true.
allow_dev and allow_llm in a [repo] table reach that repo's sessions alone (allow_llm on both profiles, allow_dev on
dev): each session gets an allow rule when it starts, for its own subnet in a container or its VM slot's listeners in
a macOS VM, applied with squid -k reconfigure, so no emu reload is needed. A registry host the read-only registry
proxy serves (registry.npmjs.org, pypi.org, crates.io and their file hosts) is refused there.
allow_public_tracker (repo-only, default false): emu run warns whenever a public issues_repo's text is staged outside
--net llm, and refuses when the run is --yolo or has no terminal to ask (a schedule); this key lets those through.
Without it, --issue N (and a task's issues) is still let through when every issue and comment fetched is by an owner,
member or collaborator; --pr and --issues never are.
gh_host (global only) pins the host's gh to one GitHub host; emu always sets GH_HOST, whatever the shell has.
image (repo-only) names an image extension defined in ~/.config/emu/images/NAME/ and built by emu build
NAME; the repo's container sessions run it instead of the base image, and refuse to start until it is built.
publish ports (1-65535) are each published at the same port of the session's own loopback address; --publish adds
to them.
verify is one command line (no newline or control characters) that emu import runs with bash -c against a checkout of
each imported branch, in a fresh container from the repo's session image whose only network reaches emu's read-only
registry proxy, with no HOME or workspace of the session's and no provider keys, as the agent user, capped at the
repo's cpus and mem, 2048 processes and 30 minutes. On the macOS VM route it runs in a throwaway clone of the newest
golden, in a VM slot of its own (no free slot: not run, never waited for), reaching the registry proxy alone; its 30
minutes start once the VM is up. A failure, a timeout or a run that could not start flags the branch in the import
summary and emu review; it never blocks the import. emu verify runs the same command now, on HEAD or with --branch on an imported branch. A session's emu-verify runs
it on a clean clone of HEAD as feedback. Only import's run counts.
verify_timeout (repo-only, needs verify) replaces the 30 minutes with a limit from 5m to 4h, for import's run, emu
verify and the session's emu-verify, on both routes. verify_allow (repo-only, needs verify) lists hosts the run also
reaches through emu's proxy, as allow_dev hosts reach a session: a container run's own network gets the proxy, a macOS
VM run its slot's verify listener, and either allows those hosts alone (no GitHub unless listed). The registry hosts
allow_dev refuses are refused here too. The import summary, emu review and --json name the hosts a run reached.
verify_report (repo-only, needs verify) is FORMAT:PATH: the test report the verify command writes, PATH relative to
the checkout and inside it. The one format is junit (JUnit XML); other formats can be added. With it, emu import
compares the branch's report with the same command's on the branch's base (cached beside the base result) and
the summary lists the failures that are new, fixed and unchanged and the base's failing tests that disappeared
(deleted, skipped or renamed). A failing branch whose report has no new failure and no disappeared failing test is
not flagged, the only way a flag goes away; a branch that exited 0 is flagged for a new failure or a disappeared
one. Without a usable report on both runs (missing, over 4 MiB, malformed, no tests, a failing exit its report does
not show) there is no comparison: both exit statuses are shown and a failing branch stays flagged. A run that timed
out or could not start is always flagged. The report is the command's own file and test names are untrusted, shown
sanitized and fenced; emu verify applies the same rule.
commit_hook and commit_msg_hook (repo-only) are one command line each, like verify, that run with bash -c in the
session, in its image and workspace, on both routes: commit_hook from git's pre-commit hook in the work tree's top
directory, commit_msg_hook from commit-msg with the message file as $1. A failure refuses the commit with the
command's output. When the repo sets commit_hook and the session has the import pre-check ($EMU_PRECHECK), the
pre-commit hook runs the pre-check first, and a commit emu import would refuse is refused too. emu installs the hooks
read-only outside the workspace and HOME and selects them with GIT_CONFIG_COUNT in the session's environment, so
editing the clone's .git/config or the repo does not change them; the repo's own hooks do not run. They are advice:
git commit --no-verify skips them, nothing records a passing run, and import's checks and the owner's review stay the
gate.
provider_tools (repo-only) names provider-side tools a held key's forwarder lets through: web_search, web_fetch and
code_execution; anything else is a policy error. Without it every provider-side tool is refused, and remote MCP
servers and stored objects (files, stored responses, cached content, containers) are refused always. A session
whose login is in HOME, not held by the forwarder, talks to the provider directly and is not filtered.
allow_betas (repo-only) lists extra anthropic-beta values (each name-YYYY-MM-DD) the forwarder lets through for this
repo's Claude sessions beyond its built-in list, so a new Claude Code beta needs no emu release; a beta that turns on
a provider-side tool is refused here (use provider_tools). Without it a beta not on the built-in list gets a 403.
home_seed (global only) copies each host file or directory into the session's HOME at every session start (container
and macOS VM routes), replacing what the last start placed; a session's edits never persist or reach the host,
and nothing emu did not place is deleted or overwritten. Credential, token, key and session stores (auth.json,
.credentials.json, .netrc, .ssh, .env*, ~/.config/emu, ...) and symlinks that leave a listed directory are refused
before anything is copied, as is a seed over 64 MiB; docs/reference/owner-config.md lists the full deny list.
mcp_server.NAME (global only; NAME is 1-32 of a-z, 0-9, -) defines a remote MCP server: url, and the exact tool names
in read, auto and write (one list each; any other tool is hidden). mcp (repo-only) names the servers a repo's
sessions get; [repo."PATH".mcp_pins.NAME] ties an argument to 1-32 allowed values. A repo's own MCP files enable nothing.
unattended_overrides lets a security-gate override run when stdin or stdout is not a terminal or --no-input is set,
as a lead agent or script runs emu: allow (emu denied --allow --yes) globally; accept-risky (emu import
--accept-risky) and outbox (emu outbox --file --yes) per repo. Any other value is an error. Unset, each override
refuses without a person at a terminal.
task_net (repo-only, llm or dev, default llm) is the egress profile of the repo's tasks (emu task start); the
repo's net key does not apply to them and no caller can choose either. task_yolo (repo-only, default true) runs the
repo's tasks in the tool's no-prompt mode, the one --yolo maps to, as a schedule's RUN_ARGS may; false opts the repo
out, and no caller can set it. It is the one place policy gives --yolo, and only to tasks. task_tools (repo-only, a
table of tool = [models]) lists the tools, and per tool the models, that emu task start --tool/--model may pick; with
no list neither is accepted, and the model reaches the tool through its own --model flag. machine_cap (global
only, 1-16, default 2) is how many task sessions, schedule ticks and macOS VMs (any session's) run at once: a task
start beyond it is refused (emu task start --wait queues it instead) and a tick skipped, never queued; interactive
emu run is not refused, but its macOS VMs count.
Precedence: emu run flag, then the repo's table, then the global keys, then the built-in default.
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
	v = v.with(settingsItem(p.Apply(opts, dir, def)...), settingsItem(p.RouteSetting(dir, kind, opts.ForceLinux)), settingsItem(policy.ImageSetting(opts.Image, c.Image, kind.Linux())))
	if pats := repo.BuildOf(context.Background(), dir, nil).Patterns(); len(pats) > 0 {
		v = v.with(settingsItem(policy.Effective{Key: "build_output", Value: strings.Join(pats, " "), Source: policy.FromDefault}))
	}
	return v.with(settingsItem(p.AcceptRiskySetting(dir)...), settingsItem(p.BlockPathsSetting(dir)...), settingsItem(p.VerifySetting(dir)...),
		settingsItem(p.DockerSettings(dir, opts.MemOr(def.Mem), kind)...),
		settingsItem(p.PushSettings(dir)...),
		allowItem("allow_dev", p.AllowDev), allowItem("allow_llm", p.AllowLLM),
		settingsItem(p.VMSettings()...), settingsItem(p.LinuxSettings()...), settingsItem(p.QuietSetting()), settingsItem(p.TaskSettings(dir)...),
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
	Value  string `json:"value"`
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
			d.Settings = append(d.Settings, settingDoc{e.Key, e.Value, string(e.Source)})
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
	p, err := policy.LoadPolicy(c.ConfigDir)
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
	defer warnStaleProxy(os.Stderr, c, func() (string, bool) { return proxy.RunningDigest(context.Background()) })
	if o.json {
		return sys.WriteJSON(os.Stdout, v.doc())
	}
	fmt.Print(v.text())
	return nil
}
