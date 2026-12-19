package cli

// shortUsage is what `emu`, `emu --help` and `emu help` print: the loop commands, one line each. adminUsage, behind
// `emu help all`, is the full listing.
const shortUsage = `emu: enclosing mechanism for untrusted agents.

usage: emu <command> [args]

  run [tool] [repo]            run an agent on a clone of the repo
  import [repo]                bring the agent's work back
  review [repo]                show imported branches and their diffs without running repo code
  land --branch NAME [repo]    bring one reviewed commit into the checked-out branch, after your confirmation
  ls                           list workspaces
  doctor                       check what each route needs on this host
  version                      print the version (also emu --version)

  emu help all                 every command, with its options
  emu <command> --help         one command in full (emu help <command> is the same)
`

// unknownUsage is the one line printed with an unknown command's error and its suggestion.
const unknownUsage = "usage: emu <command>   ('emu help' lists the common ones, 'emu help all' every one)"

const adminUsage = `emu: enclosing mechanism for untrusted agents.

usage: emu <command>   ('emu <command> --help' describes one)
Every command takes --no-input: it never prompts, and a command that would ask fails with 'error:' and a 'try:' line naming the
command to run instead. Without a terminal on stdin the same holds. 'emu --no-input <command>' and 'emu <command> --no-input' are the same.
  run [tool] [repo]   run an agent on a clone of the repo; the tool may come from policy.toml (see emu run --help)
  import [--json] [--accept-risky] [--task NAME] [repo]   bring the agent's work back, or task NAME's (see emu import --help)
  review [--json] [--task NAME] [--branch NAME] [repo]   list imported branches (a task's with --task), or show one's commits and diff without running repo code
  land [--json] --branch NAME [--task NAME] [--apply] [repo]   merge (or with --apply stage) one imported commit into the checked-out branch after
                   your confirmation in emu's own window (Touch ID or login password); land --abort [repo] undoes an interrupted one
  outbox [--json | --show NAME | --file [--yes (--sum NAME=SHA256 ... | --reviewed DIGEST)] [--accept-secret NAME ...]] [repo]   list, show or send (with the host's gh to issues_repo, after confirmation; --yes needed without a terminal) the issue drafts a session wrote: create, comment, add-label, remove-label, close
  sync [--branch NAME] [repo]   fetch the host's branch into refs/host/ in the repo's workspace (refused while a session is live)
  verify [--json] [--branch NAME] [repo]   run the policy verify command now, as emu import does (registry proxy only), against HEAD or an imported branch; exits 1 when its result flags the commit
  build [--local] refresh | all | base [NAME ...] | NAME ...   rebuild what is out of date, or build the agent image (emu:latest) and its image extensions (see emu build --help)
  up | down        start / stop the egress proxy
  reload           restart the proxy after editing the global allow_dev / allow_llm in ~/.config/emu/policy.toml
  denied [--json] [--session NAME] [--repo PATH] [--all] [N]   show the last N (default 40) denied proxy requests; --all adds macOS VM background traffic
  denied --allow HOST [--net llm|dev] [--repo PATH] [--yes]   add HOST to allow_dev / allow_llm in policy.toml, globally or in the repo's table, after confirmation (see emu denied --help)
  allowed [--json] [N]   show the last N allowed proxy requests
  ls [--json]      list workspaces on both routes: size, last use, work emu import has not brought back, source repo
  rm [--force] [repo|workspace]   delete a repo's workspaces and HOMEs (logins, caches) on both routes after asking; refused while a
                   session is live, and while they hold unimported work unless --force (which also skips the question)
  gc [--json] (--older-than AGE | --larger-than SIZE)... [--delete [--force]]   list idle workspaces matching every criterion and holding no
                   unimported work (AGE e.g. 30d; SIZE e.g. 2g); --delete removes them after asking (--force: without asking)
  clean [--caches] [--lang NAME[,NAME]...] [--force] [repo|workspace]   delete a repo's build output (target/, node_modules/, .build/, _build/ ...)
                   on both routes after asking (--force: without asking); --caches also its HOME dependency caches; refused while a session is live
  log [--json] [repo]   print the repo's session record: each session's tool, profile, flags, start, end and why, imports, filed drafts
  quarantine [--lift] [repo]   stop the repo's sessions and freeze its workspaces for inspection: run, import, sync, clean and schedules refuse them
  secrets encrypt  encrypt the env file ~/.config/emu/env at rest with dotenvx, its private key in the login Keychain (once; see emu secrets encrypt --help)
  secrets set NAME set one secret in the encrypted env file from standard input
  mcp login [--new-issuer] NAME   log in to a policy.toml MCP server with OAuth in the host's browser; the tokens stay on the host
  mcp logout NAME  revoke and delete an MCP server's login
  mcp status       list the policy's MCP servers and their logins, never a token
  mcp tools NAME [--approve [TOOL...]]   list an MCP server's tools, their policy class and approval; --approve approves the current definitions
  mcp log [repo] [--json]   print the MCP gateway's audit log of the repo: requests, queued calls and their filing, never arguments or tokens
  mcp queue [repo] [--json]   list the MCP write calls sessions queued for you to confirm
  mcp show ID [repo]   print one queued MCP call with its arguments exactly as stored
  mcp file [repo] [ID...] [--yes]   run queued MCP calls on the host after confirming each at a terminal
  mcp drop ID [repo]   delete one queued MCP call without running it
  reap             stop containers past their --timeout deadline or below their --min-free floor, remove orphan key forwarders, delete exported macOS VM clones (a LaunchAgent from 'emu install' runs it every 10s)
  install [--dry-run]   macOS: copy emu and the binaries beside it into ~/.local/bin and load the reap LaunchAgent (just install runs this after building)
  doctor [--json] [--task REPO [--hooks]] [--legacy]  check what each route needs on this host (Docker with buildx and compose, the image; on macOS also Xcode, Swift, emu-vm, vm-pf, srt, the reap LaunchAgent) and print the fix for each missing one; --task also checks that REPO's tasks can start and what their worker reaches, and --hooks tries its commit hooks in a session; exits 1 when a required check is missing
  completion <zsh|fish>   print a completion script (see emu completion --help)
  version          print the version, commit and embedded asset digest
  policy init      write a starter policy.toml in the config directory, every default commented out; refuses to overwrite a file (see emu policy init --help)
  policy show [--json] [repo]   print the run defaults policy.toml gives the repo, with their sources (see emu policy show --help)
  policy check [--json] HOST [--net llm|dev] [--repo PATH]   check whether the proxy allows HOST on each profile, and which entry decides it (see emu policy check --help)

Shared logins (held on the host; a session never gets the refresh token; see emu login add --help):
  login add [--force] codex|omp       log in from the host (codex's device code, or the host's omp); every session of that tool of every repo uses the login
  login ls [--json]                   list the stored logins: account, email, access token expiry, last refresh
  login rm [--force] codex|omp        revoke the stored login at the provider and delete it, after asking

Scheduled runs (macOS launchd; see emu schedule add --help):
  schedule add NAME (--every DUR | --at HH:MM) [--repo DIR] [--notify] [--max-load N] [--quiet HH:MM-HH:MM] [--yes] -- RUN_ARGS...   after showing the stored command lines and
                   asking, install a LaunchAgent that runs 'emu run RUN_ARGS' (no more often than every 15m), then, if it exited 0, emu import;
                   a tick skips, logging why, under load, in quiet hours (policy.toml quiet) or when the machine cap is full
  schedule ls [--json]                list schedules: timer, repo, stored emu run arguments, last result
  schedule rm [--force] NAME          unload a schedule's LaunchAgent and delete it (its log is kept)
  schedule resume NAME                run a schedule again after a refused import paused it

Delegated tasks (a lead agent's sessions; see emu task start --help and docs/design/host-tasks.md):
  task start NAME --prompt TEXT [--base BRANCH] [repo]   start task NAME detached in a workspace of its own on the repo's
                   policy tool and caps and --net llm (task_net in policy.toml may give dev); returns at once with its
                   state; a clean end imports to refs/agent/<task workspace>/*; refused when the machine cap is full
  task ls [--json] [--state STATE] [--names NAMES] [--wait DUR] [--all] [repo]   every task of the repo: state, start, deadline,
                   branch count, verify result and conflicts; --wait first blocks until one of the listed tasks stops running;
                   finished tasks over 14 days old whose work the conflict check cannot place are left out unless --all
  task conflicts [--json] [repo]      which finished tasks' branches conflict with the checked-out branch or each other, and on
                   which paths (git merge-tree as emu land works a merge out; writes no ref or work tree)
  task status [--json] NAME [repo]    where the task stands: state, exit status, each imported branch's state and the next steps
  task result [--json] NAME [repo]    what the task produced: branches, commits, import report flags, verify state, outbox drafts and the
                   agent's handoff note (session text: marked untrusted, fenced when stdout is not a terminal)
  task send NAME --text TEXT [repo]   answer a waiting task, or follow up on an imported one: resumes its conversation in a new
                   session on the same workspace; returns at once with the task's state (refused: text with a secret)
  task cancel NAME [repo]             stop the task's session (or end a waiting task) and keep its workspace (emu import --task NAME brings it back)
  task forget (NAME | --names NAMES | --landed) [repo]   retire finished tasks: their workspace and record go as emu rm removes them,
                   and their imported refs too once their work landed (--landed: every task whose work landed)
  lead claude|codex|omp [repo] [-- ARG ...]   start a lead agent: the tool under srt with its profile (written on first use),
                   the task control surface running outside the sandbox (confinement is required: srt is a dependency)
  host serve [repo]                   serve the repo's task tools to a lead agent (MCP, through the front emu-taskctl) on an
                   owner-only socket, bound to that repo; run it outside the lead tool's sandbox
  host setup claude|codex|omp [--print] [--web] [--domain HOST] [--mcp-config FILE] [repo]   write the lead tool's lock-down
                   profile: its configuration (no shell, edit, write or web tool; emu's tools as its only MCP server) and
                   the srt settings that confine the tool itself; edits no global tool configuration
  host check [repo]                   check the profiles, that each tool in the repo runs under srt, and list what a profile
                   cannot restrict; exits non-zero on a tool running unconfined or a profile that drifted

macOS VM route (Apple-platform repos' sessions: host setup and golden image):
  vm install                          install the root-owned pf helper vm-pf and the sudoers rule that runs it (needs sudo; run once)
  vm uninstall                        remove them (refused while vm-pf's pf rules are loaded)
  vm doctor                           verify vm-pf and its sudoers rule match this emu binary, show the pf state, check emu-vm's entitlement, then check the golden image (boots a throwaway clone)
  vm golden create [IPSW]             install macOS into vm_dir/base.bundle and boot it for the manual Setup Assistant step
  vm golden provision [--trial NAME]  provision a clone of the base over ssh and publish it as the newest golden (--trial: build a trial golden instead)
  vm golden rm NAME                   delete a trial golden, or an older golden
  vm golden ls                        list the golden images in vm_dir and mark the one sessions clone
  vm golden linux [--file ARCHIVE] [--disk-gb N]   pull and verify the pinned Linux guest image and make the Linux golden from it, with the session image
  vm proxy status                     show whether this instance's proxy VM (the VM routes' Squid, Go module proxy and key forwarders) runs
  vm proxy stop                       shut this instance's proxy VM down; the next VM session starts it again
`

// Usage text for one command, printed with a UsageError instead of the whole list above.
const (
	syncUsage = `usage: emu sync [--branch NAME] [repo]

  repo             the git repository (default: the one containing the current directory)
  --branch NAME    fetch NAME instead of the branch the host has checked out

Fetches the host's branch into refs/host/ in the repo's workspace. Refused while a session is live.
`
	verifyUsage = `usage: emu verify [--json] [--task NAME] [--branch NAME] [repo]

  repo             the git repository (default: the one containing the current directory)
  --branch NAME    verify the imported branch refs/agent/<slug>/NAME instead of the commit HEAD points at
  --task NAME      with --branch: the branch imported from the task NAME's workspace (refs/agent/<task slug>/BRANCH)
  --json           print one JSON object instead of text: {"repo", "branch", "imported", "commit", "flagged", "verify",
                   "allowed_actions", "untrusted"}, where verify is the object emu review --json prints for a branch's
                   verify result: state (passed, failed, timed_out or could_not_start), exit (the command's own
                   status, null when it did not run), duration_ms, the whole kept output, the base's result

Runs the repo's policy verify command exactly as emu import does: a container from the repo's session image whose only
network reaches emu's registry proxy, a writable copy of the commit, 2048 processes and a 30-minute limit; on the macOS VM
route a throwaway clone of the newest golden in a VM slot of its own, refused while both slots are in use. It gets what a session of the repo gets from
the host's policy: include paths, the [repo.env] table, siblings, the base branch as origin/<base> and shm. Uncommitted
changes are not in it.
Prints the result and all the kept output (the last 8 KiB), and records it in $EMU_STATE/verify/<slug>.json as a
manual run, which emu review shows for that commit and an import does not reuse. A run that flags the commit (the
command failed or timed out, or it could not start: docker or ssh did not start the run, or a step of emu's own failed) exits
1, whatever the command's own exit status was: the result shows that status (exit in --json), so it cannot be taken for emu's
own exit 1 (refused) or 2 (usage). It exits 0 when the result is not flagged. During a long run emu says on stderr once a
minute that it is still running. Refused when the policy sets no verify key, Docker is not running or the image extension is not built; on the
macOS VM route when the route is not set up, both VM slots are in use, or the VM does not come up.

It also shows the same command's result on the commit's base, for comparison only: a failing commit stays flagged
whatever the base did. The base is the merge base with the host's HEAD for --branch, and with the policy base branch
(or origin/HEAD) for HEAD. Each base and run key (command, image and the policy inputs) runs once; the result is cached in $EMU_STATE/verify/base/.
`
	upUsage     = "usage: emu up\n\nOn macOS, start this instance's proxy VM (Squid, the Go module proxy and the sessions' key forwarders and MCP\ngateways), which every session leaves through; it stops again after 10 minutes without a session. On a Linux host,\nstart the egress proxy and the Go module proxy (building its image when it is missing), and build the provider key\nforwarder and MCP gateway images when they are missing.\n"
	downUsage   = "usage: emu down\n\nOn macOS, stop this instance's proxy VM; running sessions' watches do not start it again, the next emu run or\nemu up does. On a Linux host, stop the egress proxy and the Go module proxy.\n"
	reloadUsage = "usage: emu reload\n\nApply an edit of the global allow_dev or allow_llm in policy.toml in the config directory. A [repo] table's allow_dev\nand allow_llm need no reload: each session of the repo gets them when it starts. On macOS the proxy VM is stopped,\nwhich renders its files at each boot: a running session boots it again at once with the current policy, the next one\notherwise. On a Linux host the proxy and the Go module proxy restart.\n"
	// denied and allowed take the same arguments.
	deniedUsage  = deniedAllowText
	allowedUsage = "usage: emu allowed [--json] [N]\n\nShow the last N (default 40) allowed proxy requests: time, client address, the session that had the address\n(from the session record; - when unknown), result, url.\n\n  --json  print a JSON array, one object per request: time (RFC 3339), client, result, status, bytes, method, url,\n          untrusted (always true), session (\"\" when unknown)\n"
	lsUsage      = "usage: emu ls [--json]\n\nList workspaces on both routes: size, last use, work emu import has not brought back, source repo; then the running\ncontainers and macOS VM sessions.\n\n  --json  print one JSON object instead of text: workspaces [{route, workspace, size_bytes, last_used, unimported {commits, dirty, unknown}, repo,\n          allowed_actions [{action, command}]}], images [{workspace, image, state}], other_volumes, containers [{name, status}],\n          sessions [{route, workspace, name}], complete, notes; size_bytes and last_used are null when unknown; the lists are [] when empty;\n          allowed_actions are the next valid commands (import, review, verify, land), never an override\n"
	rmUsage      = `usage: emu rm [--force] [--archive DIR] [repo|workspace]

Delete a repo's workspaces and HOMEs (logins, caches) on both routes, after asking. Refused while a session is live,
and while they hold unimported work unless --force, which also skips the question. Without a terminal, or with
--no-input, it refuses unless --force is given. The repo's task workspaces go too; a task's unimported work refuses
the removal even with --force.

  --archive DIR  first write each workspace's branches, the repo's own and its tasks', as a git bundle into DIR
                 (made when missing), <workspace>.<route>.bundle, imported nowhere; then delete them as --force
                 does, tasks with unimported work included. A repo path is not checked against the workspace's
                 recorded repository, so it also takes the workspaces of a repo whose history was rewritten.
                 Exit status 5: all was archived and removed, but a bundle (named in a note) needs commits it
                 does not hold, so git fetch reads it only in a clone that holds them.
`
	logUsage = `usage: emu log [--json] [repo]

Print the session record of the repo, oldest first, from $EMU_STATE/sessions.jsonl (kept forever): each session's start
(id, tool, route, --net, --yolo, --issue/--pr/--issues, --publish, its subnet or guest address, image) and end (exit
status and why: exited, deadline, disk-floor, oom, signal, egress-lost, vm-exited); each emu import (branches, commits,
the paths accept_risky_paths accepted, the blocking paths, the secret scan, whether --accept-risky was given and whether
it imported); each emu outbox --file (draft name, checksum, issue); emu quarantine and its lift. Prompts, keys and draft
text are never recorded. A session whose emu run was killed has a start and no end.

  --json  print the events as a JSON array of the record's objects; branch and draft names are the agent's
          (untrusted: true); [] when there are none
`
	quarantineUsage = `usage: emu quarantine [--lift] [repo]

After a suspected compromise: mark the repo's workspaces, its task workspaces included, quarantined, so emu run, emu
import, emu sync, emu clean and scheduled runs refuse them, emu gc passes them over and no new task starts; stop the
emu command using each (a session's emu run gets SIGTERM, as on a logout) and any session container left running.
Nothing is deleted: the workspace and HOME volumes (or the macOS VM store) stay. It prints a read-only, network-less
docker command to inspect the volumes, where the macOS VM store is, and how to lift or discard the quarantine. emu rm
--force discards it.

  --lift  remove the mark, after asking; it needs a person at a terminal (stdin and stdout) and no --no-input
`
	gcUsage = `usage: emu gc [--json] (--older-than AGE | --larger-than SIZE)... [--delete [--force]]

List idle workspaces matching every criterion and holding no unimported work (AGE e.g. 30d; SIZE e.g. 2g);
--delete removes them after asking. --force skips the question (it never deletes unimported work here); without a
terminal, or with --no-input, --delete refuses unless --force is given. --delete also prunes the Go module proxy's
cache ($EMU_STATE/gomod) to 10 GiB, least recently used first.

--json prints one JSON object instead of the lines: {"delete", "workspaces": [{route, workspace, action, reason,
size_bytes, last_used, repo, untrusted}], "reclaimed_bytes", "reclaimed_exact", "go_mod_cache"}. action is would_remove,
removed, keep (reason says why) or failed; size_bytes and last_used are null when unknown. Exit status: 0, or 1 when a
workspace could not be removed or the question was declined; 2 for a usage error.
`
	cleanUsage = `usage: emu clean [--home | --caches | --lang NAME[,NAME]...] [--force] [repo|workspace]

Delete a repo's build output (target/, node_modules/, .build/, _build/ ...) on both routes, after asking; --caches
also its HOME dependency caches. --home deletes the repo's HOME instead (logins, tool settings, shell history, caches:
everything an earlier session may have left for the next one) and keeps the clone. Refused while a session is live.
--force skips the question; without a terminal, or with --no-input, it is required.
`
	reapUsage  = "usage: emu reap\n\nStop containers past their --timeout deadline, and containers whose --min-free floor is above Docker's free disk\nspace; remove orphan key forwarders (emu.session containers whose session container is gone or has ended); delete macOS VM clones whose export was recorded, and unload the vm-pf rules when no emu VM of any instance runs (a\nLaunchAgent from 'just install' runs it every 10s). It touches only containers and networks of its own emu instance (the\nhash of $EMU_STATE in their emu.instance label) or with no such label. A run starts no docker or sudo command unless a\nmarker (reap/active in $EMU_STATE, vm/pf.loaded in $EMU_HOST_STATE) says that an emu process may have made something it acts on; it looks\nanyway once a day.\n"
	watchUsage = `usage: emu watch --pid PID --pid-start USEC --session ID --deadline UNIX --min-free BYTES

Started by emu run, not by hand. Waits for emu run (PID, which started at USEC microseconds after the Unix epoch;
any other process with that pid is refused) to exit, touching nothing while it lives. Then, until the session
container ID ends, stops it at the deadline UNIX (seconds) and kills it when Docker's free disk space drops below
BYTES (0: no floor), polling once a second; then removes the containers labelled emu.session=ID and the session's
network. Exits at once if the container ends first. One watcher per session.
`

	doctorUsage = `usage: emu doctor [--json] [--task REPO]
       emu doctor --task REPO --hooks
       emu doctor --legacy

  --json       print one JSON object instead of the report: {"ok", "failed", "checks": [{route, name, state, detail,
               fix, required}]}, the checks in report order. state is ok, missing or skipped; fix is "" unless the check
               is missing; ok is false (and failed counts them) when a required check is missing. Exit status as below.
  --task REPO  also check what the tasks of REPO (emu task start) need, from the policy and the repo's tracked files.
  --hooks      with --task, after the checks: try the repo's commit_hook and commit_msg_hook in a shell session of REPO.
               It commits a one-line change with an AI attribution trailer in a scratch clone inside the session and
               prints each hook's exit status, time and last output lines, and the message as committed. Nothing is
               imported and the workspace keeps no commit. Takes no --json; exits 1 when a hook refuses the commit.
  --legacy     instead of the checks, report each workspace volume (emu-ws-*) of the old container route: its repo, the
               commits it holds that the host repo lacks, and its uncommitted files. Read-only: short containers with no
               network and the volume mounted read-only. Takes no --json or --task.

Check what this host has of what emu needs, and print the command that fixes each missing piece. It changes nothing.

container route (every platform): the docker CLI, the daemon, docker buildx (BuildKit), docker compose, and the image
  built from this binary's assets (emu build refresh).
macOS only: Xcode and Swift 6 (build emu-vm), emu-vm beside emu and signed, vm-pf and its sudoers rule against the copy
  this binary ships (emu vm install), srt for emu host, and the com.emu.reap LaunchAgent (emu install). The golden
  image is not checked here: emu vm doctor boots a clone of it.
tasks (--task): whether emu task start can start a task of REPO (the policy tool, else task_tools; required), what its
  worker reaches on task_net (llm: the model API only; dev: GitHub and emu's registry proxy), with one line per
  language the repo uses (go modules, npm, python, rust, hex and swift packages): its registry on dev, none on llm,
  the caps it runs under (mem, cpus, timeout, min_free, machine_cap), whether verify checks its imported branches, and
  whether the running proxy serves the current allowlist (a stale one refuses every start while a session runs). Each
  missing line names the policy key or command that changes it. A commit hooks line names the host's pre-commit and
  commit-msg hooks (.git/hooks or core.hooksPath) whose commit_hook or commit_msg_hook is unset, with the lines that
  run them in a session, commit_msg_hook first; a hook runs there with the session image's tools. It reads the hooks'
  paths and text and runs none.

Exits 1 when a container route check, or with --task the task start check, fails (a required check is missing); the
other checks are reported but do not decide the exit status.
`

	vmUsage = `usage: emu vm <install|uninstall|doctor|proxy|golden>

The VMs' host setup: the root-owned pf helper vm-pf and the sudoers rule that runs it, the golden images every
session clones (the macOS golden for Apple-platform repos, the Linux golden for the others), and the proxy VM. 'emu vm
<command> --help' describes one.
`
	vmProxyUsage = `usage: emu vm proxy <status|stop>

The VM routes' proxy VM: one Linux VM per emu instance that holds Squid, the Go module proxy and each macOS or Linux
VM session's key forwarder and MCP gateway, cloned from the newest Linux golden (emu vm golden linux) into
vm_dir/linux-proxy/ with those services' images loaded. The first VM session starts it, it is booted again when it
stops while sessions use it, and it stops after 10 minutes without one; emu down stops it too.
`
	vmProxyStatusUsage = `usage: emu vm proxy status

Show whether this instance's proxy VM runs (its address, boot and slot), why its last boot ended, its bundle and the
service images it holds, and its supervisor's log.
`
	vmProxyStopUsage = `usage: emu vm proxy stop

Shut this instance's proxy VM down and end its supervisor; a VM session that runs or starts boots it again.
`
	vmProxyServeUsage = `usage: emu vm proxy serve [--idle DURATION]

The proxy VM's supervisor, which a VM session starts detached; it exits at once when one runs. --idle is how
long it runs without a session before it stops the proxy VM (default 10m).
`
	vmInstallUsage = `usage: emu vm install

Install the root-owned pf helper /usr/local/libexec/emu-vm/vm-pf and /etc/sudoers.d/emu-vm, which lets you run
exactly 'vm-pf up', 'vm-pf down', 'vm-pf check' and 'vm-pf neighbours' (read-only) as root without a password (needs
sudo; run once, and again after an emu update changes vm-pf). vm-pf loads its pf rules only while an emu VM runs;
installing loads none.
`
	vmUninstallUsage = "usage: emu vm uninstall\n\nRemove vm-pf and its sudoers rule (needs sudo). Refused while vm-pf's pf rules are loaded.\n"
	vmDoctorUsage    = `usage: emu vm doctor

Verify that vm-pf is installed root-owned and matches this emu binary, that sudo allows exactly its four commands,
show whether its pf rules are loaded, and check that emu-vm beside emu carries the virtualization entitlement. Then
check the newest golden image in vm_dir: present, not running, its base not running, and, in a throwaway clone booted
for the purpose (it takes a VM slot), that the guest user agent cannot list the admin's home, scutil --dns shows no
inherited search domain, agent is neither staff-primary nor admin, the proxy and ad-hoc signing variables are set,
agent's simulator device exists, loginwindow logs agent in to the desktop, the guest's own pf filter (inbound only from
the host) is loaded, and testmanagerd (which a macOS-destination xcodebuild test
needs) comes up in that desktop session within 60 seconds.
`
	vmGoldenUsage = `usage: emu vm golden <create|provision|ls|rm|linux>

The golden image every macOS VM session clones, under vm_dir in policy.toml (an APFS directory; no default).
The global mem and cpus in policy.toml size the VMs create and provision boot. 'emu vm golden <command> --help'
describes one.
`
	vmGoldenCreateUsage = `usage: emu vm golden create [IPSW]

Make the base image vm_dir/base.bundle: install macOS from IPSW (a restore image file, or an https URL downloaded
into vm_dir/ipsw; 'emu-vm ipsw-url' prints the newest), then boot it in a window for the one manual step: Setup
Assistant, Remote Login on, and admin-setup.sh run in the guest's Terminal, which gives the admin account emu's key
and passwordless sudo, replaces the admin password typed in Setup Assistant with one nobody keeps (it asks for it
once), and reports the guest's SSH host key. emu pins that key in ~/.config/emu/vm/known_hosts, waits
for ssh as the admin, and shuts the guest down. A run that stopped after the install resumes without IPSW. Takes a
VM slot.
`
	vmGoldenProvisionUsage = `usage: emu vm golden provision [--trial NAME]

Clone the base image, boot the clone and provision it over ssh as the admin: chmod 700 on the admin's home, the
search domain and proxy settings, ad-hoc signing, the unprivileged user agent with its own key and simulator device,
the host's Xcode and iOS simulator runtime; then check it as agent, shut it down and publish it as
vm_dir/golden-<time>-<digest>.bundle, deleting older goldens. Nothing happens when a golden of the same scripts, agent
key, Xcode and runtime exists. Takes a VM slot.

  --trial NAME   build the trial golden vm_dir/trial-NAME.bundle instead: it is not published as the newest golden,
                 no golden is deleted, and an existing golden of the same inputs does not stop it. Only a session
                 started with emu run --golden NAME clones it; emu vm golden rm NAME deletes it. NAME is lower-case
                 letters, digits and hyphens.
`
	vmGoldenLsUsage = `usage: emu vm golden ls

List the golden images in vm_dir, oldest first: name, publication time (UTC), the digest of what provisioning put in
them, and state; then the trial goldens (emu vm golden provision --trial). The newest golden is the one every session
clones; an older one is deleted by the next provision. Then the Linux goldens (emu vm golden linux; MACOS column
linux, DIGEST that of their disk archive and session images), the newest marked as the one Linux VM sessions clone.
Then the scratch bundles of a provision, doctor, verify or Linux golden run (provision-PID.bundle, doctor-PID.bundle,
verify-PID.bundle, linux-PID.bundle): one whose process is gone and whose lock is free is marked stray, and the next
emu reap, emu vm golden provision or emu vm doctor deletes it. Boots nothing.
`
	vmGoldenLinuxUsage = `usage: emu vm golden linux [--file ARCHIVE] [--disk-gb N]

Make the Linux golden image from emu's published Linux guest image: pull the image linux-image.pin names for this
emu's image sources by its manifest digest, refuse it unless its manifest, its assets annotation and its disk match,
and create vm_dir/linux-golden-<digest>.bundle from it with emu-vm linux-create. The golden's first boot gets a seed
with a host key made here (pinned beside the golden in linux-golden-<digest>.bundle.known_hosts) and the admin's and
agent's keys (~/.config/emu/vm/linux/); cloud-init installs them, disables itself, and the guest powers off. A
second boot loads this host's session image (emu:latest, which must be built from this emu's sources: emu build
refresh) and every image extension built on it into the guest's Docker, recorded in
linux-golden-<digest>.bundle.images; Linux VM sessions run their tool in a container of it. The digest covers the
archive and those images. Nothing happens when that golden exists; a new one replaces the older Linux goldens.
Run it again after emu build refresh or emu build NAME: sessions refuse a golden without this emu's session image.

  --file ARCHIVE   use a disk archive built locally (just linux-image OUT makes OUT/disk.tar.xz) instead of the
                   published image; no pin checks it
  --disk-gb N      the golden's disk size, sparse (default 32); every clone has it
`
	vmGoldenRmUsage = `usage: emu vm golden rm NAME

Delete the trial golden NAME (vm_dir/trial-NAME.bundle), or the golden bundle called NAME (golden-<time>-<digest>.bundle)
when it is not the newest: the newest is the one every session clones. A bundle a VM is running stays.
`
)
