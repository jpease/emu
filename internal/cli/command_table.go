package cli

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/login"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// hintKind says what a flag value or operand completes to.
type hintKind int

const (
	hintNone   hintKind = iota // a flag that takes no value
	hintText                   // free text; nothing to offer
	hintFile                   // a file or directory
	hintDir                    // a directory
	hintChoice                 // one of choices
)

// valueHint describes a flag value or an operand for completion.
type valueHint struct {
	kind    hintKind
	meta    string // placeholder shown with the candidates, e.g. SIZE
	choices []string
}

func text(meta string) valueHint { return valueHint{kind: hintText, meta: meta} }
func file(meta string) valueHint { return valueHint{kind: hintFile, meta: meta} }
func dir(meta string) valueHint  { return valueHint{kind: hintDir, meta: meta} }
func choice(meta string, choices ...string) valueHint {
	return valueHint{kind: hintChoice, meta: meta, choices: choices}
}

// flagSpec is one option of a command. A flag whose value has kind hintNone takes no value.
type flagSpec struct {
	name  string // with the leading "--"
	value valueHint
	desc  string
}

// commandSpec is one row of the command table, the single description of the command-line surface: ParseCommand
// walks it, and the completion scripts are generated from it. A command with sub is a group that only dispatches.
// hidden holds commands ParseCommand accepts that no listing or completion shows: emu starts them itself. advanced
// marks a command the run, import, review and land loop does not need: the listings and completions show those in a
// group of their own (D-622).
type commandSpec struct {
	name     string
	summary  string
	advanced bool
	usage    string
	flags    []flagSpec  // besides -h/--help, which every command takes
	operands []valueHint // in order
	parse    func([]string) (Command, error)
	sub      []commandSpec
	hidden   []commandSpec
}

// noInputFlag is the global flag every command takes: no prompt anywhere; a command that would ask fails instead and
// prints the command to run. ParseCommand strips it before the table is consulted.
const noInputFlag = "--no-input"

// commandRoot is `emu`; its flags are the ones every command takes besides -h/--help, which the completion scripts
// add to each command instead of each row repeating them. Never written after initialisation.
var commandRoot = commandSpec{name: "emu", usage: shortUsage, flags: []flagSpec{
	{noInputFlag, valueHint{}, "never prompt: a command that would ask fails and prints the command to run"},
}, sub: []commandSpec{
	{
		name: "run", summary: "run an agent on a clone of the repo", usage: emu.RunUsage, parse: parseRunCommand,
		operands: []valueHint{choice("tool", tool.ToolNames()...), dir("repo")},
		flags: []flagSpec{
			{"--net", choice("profile", string(proxy.NetLLM), string(proxy.NetDev)), "egress profile; llm allows model APIs only"},
			{"--mem", text("SIZE"), "memory and swap cap"},
			{"--shm", text("SIZE"), "/dev/shm size (container route)"},
			{"--cpus", text("N"), "CPU cap"},
			{"--timeout", text("DUR"), "stop the session after DUR of awake time"},
			{"--idle-timeout", text("DUR"), "stop the session when the tool writes no output for DUR (off at a terminal; \"off\" disables)"},
			{"--min-free", text("SIZE"), "stop the session when free disk space drops below SIZE"},
			{"--max-build", text("SIZE"), "warn when build output and caches exceed SIZE"},
			{"--max-home", text("SIZE"), "macOS VM route: warn at session end when the stored HOME exceeds SIZE (0 is off)"},
			{"--branch", text("NAME"), "seed the workspace from this branch"},
			{"--uncommitted", valueHint{}, "seed the workspace with the uncommitted changes to tracked files too"},
			{"--include", file("PATH"), "copy an untracked or ignored path into the workspace"},
			{"--workspace", text("NAME"), "run in this workspace of the repo, with a clone and a HOME of its own, instead of the repo's own"},
			{"--yolo", valueHint{}, "skip the tool's permission prompts"},
			{"--fresh", valueHint{}, "discard the workspace and re-clone"},
			{"--force", valueHint{}, "with --fresh, discard unimported work too, and do not ask (required without a terminal)"},
			{"--force-linux", valueHint{}, "run Apple-platform repos in the Linux container instead of a macOS VM"},
			{"--wait", valueHint{}, "queue instead of refusing when the host has no VM slot or memory for the session"},
			{"--golden", text("NAME"), "macOS VM route: clone the trial golden NAME instead of the newest golden"},
			{"--issue", text("N"), "stage this GitHub issue of the repo's issues_repo, read-only"},
			{"--pr", text("N"), "stage this pull request of the repo's issues_repo, read-only"},
			{"--issues", valueHint{}, "stage the open issues of the repo's issues_repo, read-only"},
			{"--publish", text("PORT"), "publish the session's PORT at its own address 127.0.0.N (container and macOS VM routes)"},
		},
	},
	{
		name: "import", summary: "bring the agent's work back", usage: importer.ImportUsage, parse: parseImportCommand,
		operands: []valueHint{dir("repo")},
		flags: []flagSpec{
			{"--accept-risky", valueHint{}, "import despite changes to hooks or agent config (needs a terminal unless policy allows it)"},
			{"--accept-secrets", valueHint{}, "import despite a secret finding or a failed secret scan (always needs a terminal)"},
			{"--workspace", text("NAME"), "import this named workspace of the repo instead of the repo's own"},
			{"--task", text("NAME"), "import the workspace of the repo's task NAME instead of the repo's own"},
			{"--json", valueHint{}, "print the imported branches as one JSON object instead of the text report"},
		},
	},
	{
		name: "review", summary: "show imported branches and their diffs without running repo code", usage: reviewUsage, parse: parseReviewCommand,
		operands: []valueHint{dir("repo")},
		flags: []flagSpec{
			{"--branch", text("NAME"), "show this imported branch's commits and diff"},
			{"--workspace", text("NAME"), "review the branches imported from this named workspace instead of the repo's own"},
			{"--task", text("NAME"), "review the branches imported from the repo's task NAME instead of the repo's own"},
			{"--json", valueHint{}, "print the branches, files and commits as JSON (no patch)"},
		},
	},
	{
		name: "diff", summary: "show what a running session has changed so far", usage: diffUsage, parse: parseDiffCommand,
		operands: []valueHint{dir("repo")},
		flags: []flagSpec{
			{"--workspace", text("NAME"), "show the session in this named workspace instead of the repo's own"},
			{"--task", text("NAME"), "show the session of the repo's task NAME instead of the repo's own"},
		},
	},
	{
		name: "land", summary: "bring reviewed commits into the checked-out branch, or push one, after the owner's confirmation", usage: importer.LandUsage,
		parse: parseLandCommand, operands: []valueHint{dir("repo")},
		flags: []flagSpec{
			{"--branch", text("NAME"), "an imported branch whose reviewed tip lands; repeat it to land a series behind one confirmation; " +
				"without it, every branch that is ready lands as one series"},
			{"--import", valueHint{}, "import the repo's workspace and print each ready branch's diff first"},
			{"--workspace", text("NAME"), "the --branch after it, or what --import imports, is this named workspace's instead of the repo's own"},
			{"--task", text("NAME"), "the --branch after it is one of the repo's task NAME instead of the repo's own"},
			{"--new-branch", valueHint{}, "land into a new branch land/<issue numbers> made at the checked-out commit"},
			{"--apply", valueHint{}, "stage the commit's changes for you to commit instead of merging it"},
			{"--push", valueHint{}, "push the commit to a branch emu names on the policy's push_remote instead of landing it"},
			{"--abort", valueHint{}, "undo a landing that was interrupted"},
			{"--json", valueHint{}, "print what landed as one JSON object instead of text"},
		},
	},
	{
		name: "outbox", advanced: true, summary: "list, show or file the session's issue drafts", usage: outboxUsage, parse: parseOutboxCommand,
		operands: []valueHint{dir("repo")},
		flags: []flagSpec{
			{"--workspace", text("NAME"), "the drafts of this named workspace instead of the repo's own"},
			{"--task", text("NAME"), "the drafts of the repo's task NAME instead of the repo's own"},
			{"--lead", valueHint{}, "the drafts the repo's lead agent wrote, instead of the repo's own"},
			{"--json", valueHint{}, "list the drafts as a JSON array"},
			{"--show", text("NAME"), "print one draft"},
			{"--file", valueHint{}, "file the drafts with the host's gh, confirming each"},
			{"--yes", valueHint{}, "with --file, do not ask (needs a terminal unless policy allows it)"},
			{"--sum", text("NAME=SHA256"), "with --file --yes, send this draft if its checksum matches (repeatable)"},
			{"--reviewed", text("DIGEST"), "with --file --yes, send the ready drafts if their digest matches the list's last line"},
			{"--accept-secret", text("NAME"), "with --file, send draft NAME although the secret scan flagged it (terminal only; repeatable)"},
		},
	},
	{
		name: "sync", summary: "fetch the host's branch into the workspace", usage: syncUsage, parse: parseSyncCommand,
		operands: []valueHint{dir("repo")},
		flags: []flagSpec{{"--branch", text("NAME"), "fetch NAME instead of the checked-out branch"},
			{"--workspace", text("NAME"), "fetch into this named workspace instead of the repo's own"}},
	},
	{
		name: "verify", summary: "run the policy verify command without an import", usage: verifyUsage, parse: parseVerifyCommand,
		operands: []valueHint{dir("repo")},
		flags: []flagSpec{{"--branch", text("NAME"), "verify this imported branch instead of HEAD"}, {"--task", text("NAME"), "with --branch: the branch imported from this task"},
			{"--workspace", text("NAME"), "with --branch: the branch imported from this named workspace"},
			{"--json", valueHint{}, "print the result as one JSON object; exit 1 when it flags the commit"},
			{"--suggest", valueHint{}, "run nothing: print a verify line for policy.toml from the repo's justfile"}},
	},
	{
		name: "build", summary: "build or refresh the agent image and its image extensions", usage: buildUsage, parse: parseBuildCommand,
		operands: []valueHint{choice("target", imageext.TargetRefresh, imageext.TargetAll, imageext.TargetBase)},
		flags: []flagSpec{{"--local", valueHint{}, "build the base image here instead of pulling the published one"},
			{"--print", valueHint{}, "print an image extension's Dockerfile and build nothing"}},
	},
	{name: "pins", summary: "the agent CLI versions builds use on this host: undo a match emu run made", usage: pinsUsage, sub: []commandSpec{
		{
			name: "reset", summary: "remove the agent CLI overrides a match wrote, of the tools named or every tool", usage: pinsResetUsage,
			parse: parsePinsReset, operands: []valueHint{choice("tool", "claude", "codex", "gemini", "omp")},
		},
	}},
	{name: "up", summary: "start the egress proxy", usage: upUsage, parse: bare(upCommand{})},
	{name: "down", summary: "stop the egress proxy", usage: downUsage, parse: parseDown,
		flags: []flagSpec{{"--purge", valueHint{}, "also delete the named instance's (EMU_INSTANCE) Docker objects, after asking (needs a terminal)"}}},
	{name: "reload", summary: "restart the proxy after editing the allowlists", usage: reloadUsage, parse: bare(reloadCommand{})},
	{
		name: "denied", summary: "show the last denied proxy requests", usage: deniedUsage, parse: parseDenied,
		operands: []valueHint{text("N")},
		flags: []flagSpec{
			{"--allow", text("HOST"), "add HOST to allow_dev (allow_llm with --net llm) in policy.toml after confirmation"},
			{"--session", text("NAME"), "only the requests of session NAME"},
			{"--repo", dir("PATH"), "only the requests of the sessions of the repo at PATH; with --allow: add HOST to that repo's [repo] table"},
			{"--all", valueHint{}, "include the macOS VM's background traffic (vm-background), hidden by default"},
			{"--net", choice("profile", string(proxy.NetLLM), string(proxy.NetDev)), "with --allow: the profile whose list gets HOST (default dev)"},
			{"--yes", valueHint{}, "with --allow: add without asking (needs a terminal unless policy allows it)"},
			{"--json", valueHint{}, "print the entries as a JSON array (not with --allow)"},
		},
	},
	{
		name: "allowed", summary: "show the last allowed proxy requests", usage: allowedUsage, parse: parseProxyLog("TCP_TUNNEL"),
		operands: []valueHint{text("N")},
		flags:    []flagSpec{{"--json", valueHint{}, "print the entries as a JSON array"}},
	},
	{
		name: "ls", summary: "list workspaces on both routes", usage: lsUsage, parse: parseLs,
		flags: []flagSpec{{"--json", valueHint{}, "print the workspaces as JSON"}},
	},
	{name: "disk", summary: "show what takes disk space and the command that frees it", usage: diskUsage, parse: bare(diskCommand{})},
	{
		name: "rm", summary: "delete a repo's workspaces and HOMEs", usage: rmUsage, parse: parseRmCommand,
		operands: []valueHint{dir("repo|workspace")},
		flags: []flagSpec{
			{"--workspace", text("NAME"), "delete this named workspace of the repo instead of the repo's own"},
			{"--force", valueHint{}, "delete even if unimported work is lost, and do not ask (required without a terminal)"},
			{"--archive", dir("DIR"), "first save each workspace's branches, its tasks' too, as a git bundle in DIR; then delete as --force does"},
		},
	},
	{
		name: "gc", summary: "list or delete idle workspaces", usage: gcUsage, parse: parseGCCommand,
		flags: []flagSpec{
			{"--older-than", text("AGE"), "idle for at least AGE, e.g. 30d"},
			{"--larger-than", text("SIZE"), "at least SIZE, e.g. 2g"},
			{"--delete", valueHint{}, "delete what matches, after asking"},
			{"--force", valueHint{}, "with --delete, do not ask (required without a terminal)"},
			{"--json", valueHint{}, "print the workspaces and what became of them as one JSON object"},
		},
	},
	{
		name: "clean", summary: "delete a repo's build output", usage: cleanUsage, parse: parseCleanCommand,
		operands: []valueHint{dir("repo|workspace")},
		flags: []flagSpec{
			{"--home", valueHint{}, "delete the repo's HOME instead; the clone stays"},
			{"--workspace", text("NAME"), "clean this named workspace of the repo instead of the repo's own"},
			{"--caches", valueHint{}, "also delete dependency caches"},
			{"--lang", text("NAME[,NAME]..."), "languages to clean"},
			{"--force", valueHint{}, "do not ask before deleting (required without a terminal)"},
		},
	},
	{
		name: "log", summary: "print a repo's session record: sessions, imports, filed drafts", usage: logUsage, parse: parseLogCommand,
		operands: []valueHint{dir("repo")},
		flags:    []flagSpec{{"--json", valueHint{}, "print the events as a JSON array"}},
	},
	{
		name: "quarantine", summary: "stop a repo's sessions and freeze its workspaces for inspection", usage: quarantineUsage,
		parse: parseQuarantineCommand, operands: []valueHint{dir("repo")},
		flags: []flagSpec{{"--lift", valueHint{}, "remove the quarantine, after asking (needs a terminal)"}},
	},
	{name: "transcripts", summary: "the transcripts of ended sessions emu copied out of their HOMEs", usage: transcriptsUsage, sub: []commandSpec{
		{
			name: "ls", summary: "list the archived repos, or one repo's snapshots and their files", usage: transcriptsLsUsage,
			parse: parseTranscriptsLs, operands: []valueHint{dir("repo|workspace")},
			flags: []flagSpec{{"--json", valueHint{}, "print a JSON array"}},
		},
		{
			name: "rm", summary: "delete a repo's archived transcripts", usage: transcriptsRmUsage, parse: parseTranscriptsRm,
			operands: []valueHint{dir("repo|workspace")},
			flags:    []flagSpec{{"--force", valueHint{}, "do not ask (required without a terminal)"}},
		},
	}},
	{name: "reap", summary: "clean up what ended sessions left: containers, forwarders, VM clones", usage: reapUsage, parse: bare(reapCommand{})},
	{name: "setup", summary: "take this host from an unpacked release to a first session: install, images, key", usage: setupUsage, parse: bare(setupCommand{})},
	{name: "upgrade", summary: "bring this host up to date with this emu: binaries, images, goldens, proxy", usage: upgradeUsage, parse: parseUpgrade,
		flags: []flagSpec{{"--dry-run", valueHint{}, "list the stale steps and what is in the way, and change nothing"}}},
	{name: "install", summary: "copy emu and its binaries into ~/.local/bin and, on macOS, load the reap LaunchAgent", usage: installUsage, parse: parseInstall,
		flags: []flagSpec{{"--dry-run", valueHint{}, "print what would be copied and, on macOS, the LaunchAgent, and change nothing"}}},
	{name: "doctor", summary: "check what each route needs on this host (Docker, buildx, compose, the image, srt, vm-pf; optional Xcode) and print the fix for each missing one", usage: doctorUsage, parse: parseDoctor,
		flags: []flagSpec{{"--json", valueHint{}, "print the checks as JSON"}, {"--legacy", valueHint{}, "report the old container route's workspace volumes (read-only)"}, {"--task", dir("REPO"), "also check what that repo's tasks need: tool, task_net per language, caps, verify, commit hooks, proxy"}, {"--hooks", valueHint{}, "with --task: try the repo's commit_hook and commit_msg_hook in a session (nothing imported)"}}},
	{name: "version", summary: "print the version, commit and asset digest", usage: versionUsage, parse: bare(versionCommand{})},
	{name: "policy", summary: "the run defaults in ~/.config/emu/policy.toml", usage: policyUsage, sub: []commandSpec{
		{name: "init", summary: "write a starter policy.toml with every default commented out", usage: policyInitUsage, parse: bare(policyInitCommand{})},
		{
			name: "show", summary: "print the settings emu run applies to a repo", usage: policyShowUsage, parse: parsePolicyShow,
			operands: []valueHint{dir("repo")},
			flags:    []flagSpec{{"--json", valueHint{}, "print the settings and their sources as JSON"}},
		},
		{
			name: "check", summary: "whether the proxy allows a host, and which entry decides it", usage: policyCheckUsage, parse: parsePolicyCheck,
			operands: []valueHint{text("HOST")},
			flags: []flagSpec{
				{"--net", choice("profile", string(proxy.NetLLM), string(proxy.NetDev)), "check only this profile (default: both)"},
				{"--tool", choice("tool", tool.ToolNames()...), "check only this tool's sessions (default: every tool)"},
				{"--repo", dir("PATH"), "count the allow_llm / allow_dev of that repo's [repo] table too"},
				{"--json", valueHint{}, "print the results as JSON"},
			},
		},
	}},
	{name: "login", summary: "the shared logins every session of a tool uses through its key forwarder", usage: loginUsage, sub: []commandSpec{
		{
			name: "add", summary: "log in from the host and store the login", usage: loginAddUsage, parse: parseLoginAdd,
			operands: []valueHint{choice("tool", login.Tools()...)},
			flags:    []flagSpec{{"--force", valueHint{}, "replace a stored login without asking (required without a terminal)"}},
		},
		{
			name: "ls", summary: "list the stored logins", usage: loginLsUsage, parse: parseLoginLs,
			flags: []flagSpec{{"--json", valueHint{}, "print the logins as a JSON array"}},
		},
		{
			name: "rm", summary: "revoke and delete a stored login", usage: loginRmUsage, parse: parseLoginRm,
			operands: []valueHint{choice("tool", login.Tools()...)},
			flags:    []flagSpec{{"--force", valueHint{}, "do not ask (required without a terminal)"}},
		},
	}},
	{name: "secrets", summary: "encrypt the env file at rest with dotenvx, key in the login Keychain", usage: secretsUsage, sub: []commandSpec{
		{name: "encrypt", summary: "encrypt ~/.config/emu/env once", usage: secretsEncryptUsage, parse: parseSecretsEncrypt},
		{
			name: "set", summary: "set one secret in the encrypted env file from standard input", usage: secretsSetUsage,
			parse: parseSecretsSet, operands: []valueHint{text("NAME")},
		},
	}},
	{name: "mcp", advanced: true, summary: "remote MCP servers through emu's gateway: login, tools, queued writes", usage: mcpUsage, sub: []commandSpec{
		{
			name: "login", summary: "log in to a policy MCP server with OAuth in the host's browser", usage: mcpLoginUsage,
			parse: parseMCPLogin, operands: []valueHint{text("NAME")},
			flags: []flagSpec{{"--new-issuer", valueHint{}, "accept an authorization server other than the stored login's"}},
		},
		{
			name: "logout", summary: "revoke and delete a server's login", usage: mcpLogoutUsage,
			parse: parseMCPLogout, operands: []valueHint{text("NAME")},
		},
		{name: "status", summary: "list the policy's MCP servers and their logins", usage: mcpStatusUsage, parse: bare(mcpStatusCommand{})},
		{
			name: "tools", summary: "list a server's tools with their policy class, and approve their definitions", usage: mcpToolsUsage,
			parse: parseMCPTools, operands: []valueHint{text("NAME")},
			flags: []flagSpec{{"--approve", valueHint{}, "approve the current definitions (needs a terminal)"}},
		},
		{
			name: "log", summary: "print the gateway's audit log of a repo", usage: mcpLogUsage,
			parse: parseMCPLog, operands: []valueHint{dir("repo")},
			flags: []flagSpec{{"--workspace", text("NAME"), "the log of this named workspace instead of the repo's own"},
				{"--task", text("NAME"), "the log of the repo's task NAME instead of the repo's own"}, {"--json", valueHint{}, "print the entries as a JSON array"}},
		},
		{
			name: "queue", summary: "list the write calls sessions queued for you to confirm", usage: mcpQueueUsage,
			parse: parseMCPQueue, operands: []valueHint{dir("repo")},
			flags: []flagSpec{{"--workspace", text("NAME"), "the queue of this named workspace instead of the repo's own"},
				{"--task", text("NAME"), "the queue of the repo's task NAME instead of the repo's own"}, {"--json", valueHint{}, "print the calls as a JSON array"}},
		},
		{
			name: "show", summary: "print one queued call with its arguments as stored", usage: mcpShowUsage,
			parse: parseMCPShow, operands: []valueHint{text("ID"), dir("repo")},
			flags: []flagSpec{{"--workspace", text("NAME"), "the queue of this named workspace instead of the repo's own"},
				{"--task", text("NAME"), "the queue of the repo's task NAME instead of the repo's own"}},
		},
		{
			name: "file", summary: "run queued calls on the host after confirming each", usage: mcpFileUsage,
			parse: parseMCPFile, operands: []valueHint{dir("repo")}, // then queued call IDs, which completion cannot offer
			flags: []flagSpec{{"--workspace", text("NAME"), "the queue of this named workspace instead of the repo's own"},
				{"--task", text("NAME"), "the queue of the repo's task NAME instead of the repo's own"}, {"--yes", valueHint{}, "answer yes for queued calls whose tool and definition are unchanged"}},
		},
		{
			name: "drop", summary: "delete one queued call without running it", usage: mcpDropUsage,
			parse: parseMCPDrop, operands: []valueHint{text("ID"), dir("repo")},
			flags: []flagSpec{{"--workspace", text("NAME"), "the queue of this named workspace instead of the repo's own"},
				{"--task", text("NAME"), "the queue of the repo's task NAME instead of the repo's own"}},
		},
	}},
	{name: "schedule", advanced: true, summary: "unattended emu runs on a timer (macOS launchd)", usage: scheduleUsage, sub: []commandSpec{
		{
			name: "add", summary: "install a LaunchAgent that runs emu run, then emu import", usage: scheduleAddUsage,
			parse: parseScheduleAdd, operands: []valueHint{text("NAME")},
			flags: []flagSpec{
				{"--every", text("DUR"), "run every DUR, at least 15m"},
				{"--at", text("HH:MM"), "run daily at HH:MM, local time"},
				{"--repo", dir("DIR"), "the repo to run on (default: the current one)"},
				{"--yes", valueHint{}, "add without asking (required without a terminal)"},
				{"--notify", valueHint{}, "show a macOS notification for every result: imported branches, a failure, a skip"},
				{"--max-load", text("N"), "skip a tick when the 1-minute load average is above N (default: the core count)"},
				{"--quiet", text("HH:MM-HH:MM"), "skip ticks inside this daily window, which may wrap past midnight; wins over policy's quiet"},
			},
		},
		{
			name: "ls", summary: "list schedules and their last results", usage: scheduleLsUsage, parse: parseScheduleLs,
			flags: []flagSpec{{"--json", valueHint{}, "print the schedules as a JSON array"}},
		},
		{
			name: "rm", summary: "unload and delete a schedule", usage: scheduleRmUsage, parse: parseScheduleRm,
			operands: []valueHint{text("NAME")},
			flags:    []flagSpec{{"--force", valueHint{}, "stop a running session without asking (required without a terminal)"}},
		},
		{
			name: "resume", summary: "run a schedule again after a refused import paused it", usage: scheduleResumeUsage, parse: parseScheduleResume,
			operands: []valueHint{text("NAME")},
		},
	}, hidden: []commandSpec{
		{name: "tick", summary: "one timer firing of a schedule (the LaunchAgent runs it)", usage: scheduleTickUsage, parse: parseScheduleTick, operands: []valueHint{text("NAME")}},
	}},
	{name: "task", advanced: true, summary: "delegated tasks: a session that runs without its caller and imports its own work", usage: taskUsage, sub: []commandSpec{
		{
			name: "start", summary: "start a task detached on the repo's policy tool, caps and --net llm", usage: taskStartUsage,
			parse: parseTaskStart, operands: []valueHint{text("NAME"), dir("repo")},
			flags: []flagSpec{
				{"--prompt", text("TEXT"), "what the agent is asked to do (required)"},
				{"--base", text("BRANCH"), "seed the task's workspace from this branch (default: the checked-out one)"},
				{"--tool", choice("tool", string(tool.ToolClaude), string(tool.ToolCodex), string(tool.ToolGemini), string(tool.ToolOmp)),
					"run this tool, if the repo's task_tools lists it (default: the policy tool)"},
				{"--model", text("MODEL"), "run the tool on this model, if the repo's task_tools lists it (default: the tool's own)"},
				{"--issue", text("N"), "stage issue N of the repo's policy issues_repo for the task's sessions (repeatable; untrusted input)"},
				{"--wait", valueHint{}, "queue the task while the host has no room instead of refusing the start"},
			},
		},
		{
			name: "ls", summary: "list the repo's tasks: state, times, branch count, verify result and conflicts", usage: taskLsUsage,
			parse: parseTaskLs, operands: []valueHint{dir("repo")},
			flags: []flagSpec{
				{"--json", valueHint{}, "print the list as one JSON object"},
				{"--state", choice("STATE", "queued", "running", "waiting", "ended", "imported", "refused"), "list only the tasks in this state"},
				{"--names", text("NAMES"), "list only these tasks (names separated by commas or spaces)"},
				{"--wait", text("DUR"), "first wait up to DUR until one of the listed tasks that was queued or running is neither"},
				{"--all", valueHint{}, "also list finished tasks over 14 days old whose work the conflict check cannot place"},
			},
		},
		{
			name: "conflicts", summary: "which finished tasks' branches conflict with the checked-out branch or each other", usage: taskConflictsUsage,
			parse: parseTaskConflicts, operands: []valueHint{dir("repo")},
			flags: []flagSpec{{"--json", valueHint{}, "print the check as one JSON object"}},
		},
		{
			name: "status", summary: "where a task stands: its state, its branches' states and the next steps", usage: taskStatusUsage,
			parse: parseTaskStatus, operands: []valueHint{text("NAME"), dir("repo")},
			flags: []flagSpec{{"--json", valueHint{}, "print the status as one JSON object"}},
		},
		{
			name: "result", summary: "what a task produced: branches, import report, verify state and the agent's handoff note", usage: taskResultUsage,
			parse: parseTaskResult, operands: []valueHint{text("NAME"), dir("repo")},
			flags: []flagSpec{{"--json", valueHint{}, "print the result as one JSON object"}},
		},
		{
			name: "send", summary: "answer a waiting task, or follow up on an imported one, by resuming its conversation", usage: taskSendUsage,
			parse: parseTaskSend, operands: []valueHint{text("NAME"), dir("repo")},
			flags: []flagSpec{{"--text", text("TEXT"), "what to send to the task's agent (required)"},
				{"--base", text("BRANCH"), "reset the task workspace's checked-out branch to this host branch first"}},
		},
		{
			name: "cancel", summary: "stop a task's session and keep its workspace", usage: taskCancelUsage,
			parse: parseTaskCancel, operands: []valueHint{text("NAME"), dir("repo")},
		},
		{
			name: "forget", summary: "retire finished tasks: their workspace, record and, once their work landed, imported refs", usage: taskForgetUsage,
			parse: parseTaskForget, operands: []valueHint{text("NAME"), dir("repo")},
			flags: []flagSpec{{"--names", text("NAMES"), "forget these tasks (names separated by commas or spaces)"},
				{"--landed", valueHint{}, "forget every task whose work landed"}},
		},
	}, hidden: []commandSpec{
		{name: "runner", summary: "the detached process emu task start leaves running", usage: taskRunnerUsage, parse: parseTaskRunner},
	}},
	{name: "host", advanced: true, summary: "what a lead agent reaches emu through: the task control surface", usage: hostUsage, sub: []commandSpec{
		{
			name: "serve", summary: "serve the repo's task tools to a lead agent on an owner-only socket", usage: hostServeUsage,
			parse: parseHostServe, operands: []valueHint{dir("repo")},
		},
		{
			name: "setup", summary: "write a lead tool's lock-down profile: its configuration and the srt settings that confine it", usage: hostSetupUsage,
			parse: parseHostSetup, operands: []valueHint{choice("tool", "claude", "codex", "omp"), dir("repo")},
			flags: []flagSpec{
				{"--print", valueHint{}, "write nothing; print each file and where it would go"},
				{"--web", valueHint{}, "leave the tool's server-side web search on"},
				{"--domain", text("HOST"), "let the sandbox reach HOST too (repeatable)"},
				{"--mcp-config", file("FILE"), "keep the local MCP servers FILE lists"},
				{"--refresh", valueHint{}, "write the profile again from the saved options"},
			},
		},
		{
			name: "check", summary: "check each lead tool's profile, whether it runs under srt, and what the profile cannot restrict", usage: hostCheckUsage,
			parse: parseHostCheck, operands: []valueHint{dir("repo")},
		},
	}},
	{
		name: "lead", advanced: true, summary: "start a lead agent: it plans and hands work to sandboxed workers, and cannot edit or run anything itself", usage: leadUsage,
		parse: parseLead, operands: []valueHint{choice("tool", "claude", "codex", "omp"), dir("repo")},
	},
	{
		name: "completion", summary: "print a shell completion script", usage: completionUsage, parse: parseCompletionCommand,
		operands: []valueHint{choice("shell", shellNames()...)},
	},
	{name: "vm", summary: "the macOS VM route's host setup and golden image", usage: vmUsage, sub: []commandSpec{
		{name: "install", summary: "install the pf helper vm-pf and its sudoers rule", usage: vmInstallUsage, parse: bare(vm.InstallCommand{})},
		{name: "uninstall", summary: "remove vm-pf and its sudoers rule", usage: vmUninstallUsage, parse: bare(vm.UninstallCommand{})},
		{name: "doctor", summary: "verify vm-pf, its sudoers rule, the pf state, emu-vm and the golden image", usage: vmDoctorUsage, parse: bare(vm.DoctorCommand{})},
		{
			name: "open", summary: "open a throwaway clone of the newest golden in a window", usage: vmOpenUsage, parse: parseVMOpen,
			flags: []flagSpec{
				{"--allow-host", text("HOST"), "allow HOST too, for this run (repeatable)"},
				{"--admin", valueHint{}, "make the desktop user an administrator of the clone, with a printed password"},
				{"--share", dir("DIR"), "let the VM read a host directory"},
				{"--mem", text("SIZE"), "the VM's memory (default: the policy's mem)"},
				{"--cpus", text("N"), "the VM's CPUs (default: the policy's cpus)"},
			},
		},
		{name: "proxy", summary: "the VM routes' proxy VM: Squid, the Go module proxy and the key forwarders", usage: vmProxyUsage, sub: []commandSpec{
			{name: "status", summary: "show whether this instance's proxy VM runs, where, and what it holds", usage: vmProxyStatusUsage, parse: bare(vm.ProxyStatusCommand{})},
			{name: "stop", summary: "shut this instance's proxy VM down; the next VM session starts it again", usage: vmProxyStopUsage, parse: bare(vm.ProxyStopCommand{})},
		}, hidden: []commandSpec{
			{name: "serve", summary: "the proxy VM's supervisor, which a VM session starts detached", usage: vmProxyServeUsage, parse: parseProxyServe},
		}},
		{name: "golden", summary: "the golden image sessions clone", usage: vmGoldenUsage, sub: []commandSpec{
			{
				name: "create", summary: "install macOS into the base image and set up its admin account", usage: vmGoldenCreateUsage,
				parse: parseGoldenCreate, operands: []valueHint{file("IPSW")},
				flags: []flagSpec{
					{"--manual", valueHint{}, "do the Setup Assistant step by hand in a window"},
					{"--ui-automation", choice("state", string(vm.UIAutomationOn), string(vm.UIAutomationOff)), "let macOS UI tests run in sessions"},
				},
			},
			{
				name: "provision", summary: "provision a clone of the base and publish it as the newest golden (--trial NAME: build a trial golden instead)",
				usage: vmGoldenProvisionUsage, parse: parseGoldenProvision,
				flags: []flagSpec{{"--trial", text("NAME"), "build the trial golden NAME: not the newest, nothing pruned; use it with emu run --golden NAME"}},
			},
			{name: "rm", summary: "delete a trial golden, or an older golden", usage: vmGoldenRmUsage, parse: parseGoldenRm, operands: []valueHint{text("name")}},
			{name: "ls", summary: "list the golden images and mark the one sessions clone", usage: vmGoldenLsUsage, parse: bare(vm.GoldenLsCommand{})},
			{
				name: "linux", summary: "pull and verify the pinned Linux guest image and make the Linux golden from it", usage: vmGoldenLinuxUsage,
				parse: parseGoldenLinux,
				flags: []flagSpec{
					{"--file", file("ARCHIVE"), "use a locally built disk archive instead of the published image (no pin checks it)"},
					{"--disk-gb", text("N"), "the golden's disk size in GB (default: the current golden's, else 32)"},
				},
			},
		}},
	}},
}, hidden: []commandSpec{
	{name: "watch", summary: "enforce a container session's deadline and disk floor after emu run dies", usage: watchUsage, parse: parseWatchCommand},
}}

// parseProxyServe parses `emu vm proxy serve [--idle DURATION]`.
func parseProxyServe(args []string) (Command, error) {
	var o vm.ProxyServeCommand
	switch {
	case len(args) == 0:
	case len(args) == 2 && args[0] == "--idle":
		d, err := time.ParseDuration(args[1])
		if err != nil || d <= 0 {
			return nil, sys.UsageError{Msg: "--idle wants a positive duration such as 10m, got " + args[1]}
		}
		o.Idle = d
	default:
		return nil, sys.UsageError{Msg: "usage: emu vm proxy serve [--idle DURATION]"}
	}
	return o, nil
}

// parseGoldenProvision parses `emu vm golden provision [--trial NAME]`.
func parseGoldenProvision(args []string) (Command, error) {
	var trial string
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] != "--trial" {
			rest = append(rest, args[i])
			continue
		}
		if i+1 >= len(args) {
			return nil, sys.UsageError{Msg: "--trial needs a value"}
		}
		i++
		trial = args[i]
		if err := driver.CheckTrialName("--trial", trial); err != nil {
			return nil, err
		}
	}
	if _, err := operands(rest, 0); err != nil {
		return nil, err
	}
	return vm.GoldenProvisionCommand{Trial: trial}, nil
}

// parseGoldenLinux parses `emu vm golden linux [--file ARCHIVE] [--disk-gb N]`.
func parseGoldenLinux(args []string) (Command, error) {
	var o vm.GoldenLinuxCommand
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] != "--file" && args[i] != "--disk-gb" {
			rest = append(rest, args[i])
			continue
		}
		if i+1 >= len(args) {
			return nil, sys.UsageError{Msg: args[i] + " needs a value"}
		}
		if args[i] == "--file" {
			o.File = args[i+1]
		} else {
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < 4 || n > 2048 {
				return nil, sys.UsageError{Msg: "--disk-gb wants a whole number of GB from 4 to 2048, got " + args[i+1]}
			}
			o.DiskGB = n
		}
		i++
	}
	if _, err := operands(rest, 0); err != nil {
		return nil, err
	}
	return o, nil
}

// parseGoldenRm parses `emu vm golden rm NAME`.
func parseGoldenRm(args []string) (Command, error) {
	pos, err := operands(args, 1)
	if err != nil {
		return nil, err
	}
	if len(pos) != 1 {
		return nil, sys.UsageError{Msg: "emu vm golden rm needs the name of a trial golden or golden"}
	}
	return vm.GoldenRmCommand{Name: pos[0]}, nil
}

// parseVMOpen parses `emu vm open [--allow-host HOST]... [--admin] [--share DIR] [--mem SIZE] [--cpus N]`.
func parseVMOpen(args []string) (Command, error) {
	var o vm.OpenCommand
	var rest []string
	for i := 0; i < len(args); i++ {
		flag := args[i]
		switch flag {
		case "--admin":
			o.Admin = true
		case "--allow-host", "--share", "--mem", "--cpus":
			if i+1 >= len(args) || args[i+1] == "" {
				return nil, sys.UsageError{Msg: flag + " needs a value"}
			}
			i++
			switch v := args[i]; flag {
			case "--allow-host":
				o.AllowHosts = append(o.AllowHosts, v)
			case "--share":
				o.Share = v
			case "--cpus":
				o.CPUs = v
			default:
				m, err := sys.ParseMem(v)
				if err != nil {
					return nil, sys.UsageError{Msg: err.Error()}
				}
				o.Mem = &m
			}
		default:
			rest = append(rest, flag)
		}
	}
	if _, err := operands(rest, 0); err != nil {
		return nil, err
	}
	return o, nil
}

// parseGoldenCreate parses `emu vm golden create [--manual] [--ui-automation on|off] [IPSW]`.
func parseGoldenCreate(args []string) (Command, error) {
	var o vm.GoldenCreateCommand
	var rest []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--manual":
			o.Manual = true
		case "--ui-automation":
			if i+1 >= len(args) {
				return nil, sys.UsageError{Msg: "--ui-automation needs a value"}
			}
			i++
			o.UIAutomation = vm.UIAutomation(args[i])
			if o.UIAutomation != vm.UIAutomationOn && o.UIAutomation != vm.UIAutomationOff {
				return nil, sys.UsageError{Msg: "--ui-automation wants on or off, got " + args[i]}
			}
		default:
			rest = append(rest, args[i])
		}
	}
	pos, err := operands(rest, 1)
	if err != nil {
		return nil, err
	}
	o.IPSW = first(pos)
	return o, nil
}

// find is the entry of g's sub commands, shown or hidden, called name, if any.
func (g commandSpec) find(name string) (commandSpec, bool) {
	for _, c := range slices.Concat(g.sub, g.hidden) {
		if c.name == name {
			return c, true
		}
	}
	return commandSpec{}, false
}

// suggest is the entry of g's shown sub commands nearest to name, or "" when none is close (see sys.Nearest).
func (g commandSpec) suggest(name string) string {
	names := make([]string, len(g.sub))
	for i, c := range g.sub {
		names[i] = c.name
	}
	return sys.Nearest(name, names)
}

// parseGroup parses args as one of g's sub commands. path names the groups above g (none for the root); it only
// words the error for an unknown name. At the root, `help` names a command (`emu help run` is `emu run --help`) or
// `all`, and --version is `emu version`.
func parseGroup(path []string, g commandSpec, args []string) (Command, error) {
	root := len(path) == 0
	if len(args) == 0 {
		return nil, sys.UsageError{Usage: g.usage}
	}
	name, rest := args[0], args[1:]
	switch {
	case root && name == "--version" && len(rest) == 0:
		return versionCommand{}, nil
	case isHelpTopic(root, name, rest):
		if rest[0] == "all" && len(rest) == 1 {
			return nil, sys.UsageError{Help: true, Usage: adminUsage}
		}
		return parseGroup(path, g, append(slices.Clone(rest), "--help"))
	case sys.IsHelp(name) || (root && name == "help"):
		return nil, sys.UsageError{Help: true, Usage: g.usage}
	}
	c, ok := g.find(name)
	switch {
	case !ok:
		return nil, unknownCommand(path, g, name)
	case len(c.sub) > 0:
		return parseGroup(append(append([]string{}, path...), c.name), c, rest)
	}
	words := append(append([]string{}, path...), c.name)
	sys.SetInvocation(words, rest)
	return parseUsing(words, c.usage, rest, c.parse)
}

// unknownCommand is the usage error for a name that matches no command of group g.
func unknownCommand(path []string, g commandSpec, name string) error {
	what := strings.Join(append(append([]string{}, path...), "command"), " ")
	msg := "unknown " + what + ": " + name
	usage := g.usage
	if len(path) == 0 {
		msg, usage = msg+"\n"+unknownUsage, ""
	}
	if s := g.suggest(name); s != "" {
		msg += "\ndid you mean: " + s + "?"
	}
	return sys.UsageError{Msg: msg, Usage: usage}
}

// isHelpTopic is whether args name a topic after `emu help`, as in `emu help run`.
func isHelpTopic(root bool, name string, rest []string) bool {
	return root && name == "help" && len(rest) > 0 && !sys.IsHelp(rest[0])
}
