package cli

// shortUsage is what `emu`, `emu --help` and `emu help` print: the loop commands, one line each. adminUsage, behind
// `emu help all`, is the full listing: the commands the table marks as advanced come last, under their own heading.
const shortUsage = `emu - enclosing mechanism for untrusted agents.

usage: emu <command> [args]

  run [tool] [repo]            run an agent on a clone of the repo
  import [repo]                bring the agent's work back
  review [repo]                show imported branches and their diffs without running repo code
  land [--branch NAME] [repo]  bring one reviewed commit into the checked-out branch, after your confirmation
  ls                           list workspaces
  disk                         show what takes disk space and the command that frees it
  gc (--older-than AGE)        list idle workspaces; --delete removes them
  setup                        take this host from an unpacked release to a first session
  doctor                       check what each route needs on this host
  version                      print the version (also emu --version)

  emu help all                 every command, with its options
  emu <command> --help         one command's options and docs link (emu help <command> is the same)
`

// unknownUsage is the one line printed with an unknown command's error and its suggestion.
const unknownUsage = "usage: emu <command>   ('emu help' lists the common ones, 'emu help all' every one)"

const adminUsage = `emu - enclosing mechanism for untrusted agents.

usage: emu <command>   ('emu <command> --help' describes one)
Every command takes --no-input: it never prompts, and a command that would ask fails with 'error:' and a 'try:' line naming the
command to run instead. Without a terminal on stdin the same holds. 'emu --no-input <command>' and 'emu <command> --no-input' are the same.
  run [tool] [repo]   run an agent on a clone of the repo; the tool may come from policy.toml (see emu run --help)
                      --workspace NAME runs a second session at once, in a workspace of its own; import, review, diff, land,
                      sync, verify, outbox, mcp, rm and clean take the flag too
  import [--json] [--accept-risky] [--accept-secrets] [--task NAME] [repo]   bring the agent's work back, or task NAME's (see emu import --help)
  review [--json] [--task NAME] [--branch NAME] [repo]   list imported branches (a task's with --task), or show one's commits and diff without running repo code
  diff [--workspace NAME | --task NAME] [repo]   show what the running session of the repo has changed since its seed, committed or not; the session keeps running
  land [--json] --branch NAME [--task NAME] [--apply] [repo]   merge (or with --apply stage) one imported commit into the checked-out branch after
                   your confirmation in emu's own window (Touch ID or login password); land --abort [repo] undoes an interrupted one
  land --import [--new-branch] [repo]   import, print each ready branch's diff, then land them behind one confirmation
  sync [--branch NAME] [repo]   fetch the host's branch into refs/host/ in the repo's workspace (refused while a session is live)
  verify [--json] [--branch NAME] [repo]   run the policy verify command now, as emu import does (registry proxy only), against HEAD or an imported branch; exits 1 when its result flags the commit
  verify --suggest [repo]   print the policy lines for a verify command, from the check or test recipe of the repo's justfile; runs and writes nothing
  build [--local] refresh | all | base [NAME ...] | NAME ...   rebuild what is out of date, or build the agent image (emu:latest) and its image extensions (see emu build --help)
  build --print NAME   print an image extension's Dockerfile
  pins reset [TOOL...]   remove the agent CLI overrides emu run wrote when you matched a host version, and say what to rebuild
  up | down        start / stop the egress proxy
  down --purge     with EMU_INSTANCE=NAME: also delete that instance's containers, networks, volumes and images, after asking at a
                   terminal; refused for the default instance and while a session is live; volumes with unimported work stay
  reload           restart the proxy after editing the global allow_dev / allow_llm in ~/.config/emu/policy.toml
  denied [--json] [--session NAME] [--repo PATH] [--all] [N]   show the last N (default 40) denied proxy requests; --all adds macOS VM background traffic
  denied --allow HOST [--net llm|dev] [--repo PATH] [--yes]   add HOST to allow_dev / allow_llm in policy.toml, globally or in the repo's table, after confirmation (see emu denied --help)
  allowed [--json] [N]   show the last N allowed proxy requests
  ls [--json]      list workspaces on both routes: size, last use, work emu import has not brought back, source repo
  disk             show what emu keeps on disk, its size and the command that frees it; deletes nothing
  rm [--force] [repo|workspace]   delete a repo's workspaces and HOMEs (logins, caches) on both routes after asking; refused while a
                   session is live, and while they hold unimported work unless --force (which also skips the question)
  gc [--json] (--older-than AGE | --larger-than SIZE)... [--delete [--force]]   list idle workspaces matching every criterion and holding no
                   unimported work (AGE e.g. 30d; SIZE e.g. 2g); --delete removes them after asking (--force: without asking)
  clean [--caches] [--lang NAME[,NAME]...] [--force] [repo|workspace]   delete a repo's build output (target/, node_modules/, .build/, _build/ ...)
                   on both routes after asking (--force: without asking); --caches also its HOME dependency caches; refused while a session is live
  log [--json] [repo]   print the repo's session record: each session's tool, profile, flags, start, end and why, imports, filed drafts
  quarantine [--lift] [repo]   stop the repo's sessions and freeze its workspaces for inspection: run, import, sync, clean and schedules refuse them
  transcripts ls [--json] [repo|workspace]   list the repos with archived agent transcripts, or one repo's snapshots and the files each holds
  transcripts rm [--force] REPO   delete a repo's archived transcripts, after asking; otherwise only gc --delete with transcript_max_age does
  secrets encrypt  encrypt the env file ~/.config/emu/env at rest with dotenvx, its private key in the login Keychain (once; see emu secrets encrypt --help)
  secrets set NAME set one secret in the encrypted env file from standard input
  reap             clean up what ended sessions left: stop containers past their --timeout deadline or below their --min-free floor, remove orphan key forwarders, delete exported VM clones and stray scratch bundles (a LaunchAgent from 'emu install' runs it every 10s)
  setup            take this host from an unpacked release to a first session: install, PATH, images, model key, doctor; skips what is done
  upgrade          run from the new build: every step an upgrade needs on this host; stops first at live sessions and unexported VM work
  install [--dry-run]   copy emu and the binaries beside it into ~/.local/bin; on macOS also load the reap LaunchAgent (just install runs this after building), on Linux print how to schedule emu reap
  doctor [--json] [--task REPO [--hooks]] [--legacy]  check what each route needs on this host (Docker with buildx and compose, the image; on macOS also emu-vm, vm-pf, srt, the reap LaunchAgent, and Xcode and Swift, which are optional: only a build from source needs them) and print the fix for each missing one; --task also checks that REPO's tasks can start and what their worker reaches, and --hooks tries its commit hooks in a session; exits 1 when a required check is missing
  completion <zsh|fish>   print a completion script (see emu completion --help)
  version          print the version, commit and embedded asset digest
  policy init      write a starter policy.toml in the config directory, every default commented out; refuses to overwrite a file (see emu policy init --help)
  policy show [--json] [repo]   print the run defaults policy.toml gives the repo, with their sources (see emu policy show --help)
  policy check [--json] HOST [--net llm|dev] [--repo PATH]   check whether the proxy allows HOST on each profile, and which entry decides it (see emu policy check --help)

Shared logins (held on the host; a session gets no token; see emu login add --help):
  login add [--force] codex|omp       log in from the host (codex's device code, or the host's omp); every session of that tool of every repo uses the login
  login ls [--json]                   list the stored logins: account, email, access token expiry, last refresh
  login rm [--force] codex|omp        revoke the stored login at the provider and delete it, after asking

macOS VM route (Apple-platform repos' sessions: host setup and golden image):
  vm install                          install the root-owned pf helper vm-pf and the sudoers rule that runs it (needs sudo; run once)
  vm uninstall                        remove them (refused while vm-pf's pf rules are loaded)
  vm doctor                           verify vm-pf and its sudoers rule match this emu binary, show the pf state, check emu-vm's entitlement, then check the golden image (boots a throwaway clone)
  vm open [--allow-host HOST] [--admin] [--share DIR]  open a throwaway clone of the newest golden in a window, to test by hand
  vm golden create [--manual] [--ui-automation on|off] [IPSW]  install macOS into vm_dir/base.bundle and set up its admin account (--manual: by hand in a window; --ui-automation: whether macOS UI tests can run in sessions)
  vm golden provision [--trial NAME]  provision a clone of the base over ssh and publish it as the newest golden (--trial: build a trial golden instead)
  vm golden rm NAME                   delete a trial golden, or an older golden
  vm golden ls                        list the golden images in vm_dir and mark the one sessions clone
  vm golden linux [--file ARCHIVE] [--disk-gb N]   pull and verify the pinned Linux guest image and make the Linux golden from it, with the session image
  vm proxy status                     show whether this instance's proxy VM (the VM routes' Squid, Go module proxy and key forwarders) runs
  vm proxy stop                       shut this instance's proxy VM down; the next VM session starts it again

Advanced commands, for lead agents, delegated tasks, schedules, MCP servers and issue drafts. The run, import, review and
land loop needs none of them.

Issue drafts (see emu outbox --help):
  outbox [--json | --show NAME | --file [--yes (--sum NAME=SHA256 ... | --reviewed DIGEST)] [--accept-secret NAME ...]] [repo]   list, show or send (with the host's gh to issues_repo, after confirmation; --yes needed without a terminal) the issue drafts a session wrote: create, comment, add-label, remove-label, close

Remote MCP servers (through emu's gateway; see emu mcp login --help):
  mcp login [--new-issuer] NAME   log in to a policy.toml MCP server with OAuth in the host's browser; the tokens stay on the host
  mcp logout NAME  revoke and delete an MCP server's login
  mcp status       list the policy's MCP servers and their logins, never a token
  mcp tools NAME [--approve [TOOL...]]   list an MCP server's tools, their policy class and approval; --approve approves the current definitions
  mcp log [repo] [--task NAME] [--json]   print the MCP gateway's audit log of the repo: requests, queued calls and their filing, never arguments or tokens
  mcp queue [repo] [--task NAME] [--json]   list the MCP write calls sessions queued for you to confirm
  mcp show ID [repo] [--task NAME]   print one queued MCP call with its arguments exactly as stored
  mcp file [repo] [ID...] [--task NAME] [--yes]   run queued MCP calls on the host after confirming each at a terminal
  mcp drop ID [repo] [--task NAME]   delete one queued MCP call without running it

Scheduled runs (macOS launchd; see emu schedule add --help):
  schedule add NAME (--every DUR | --at HH:MM) [--repo DIR] [--notify] [--max-load N] [--quiet HH:MM-HH:MM] [--yes] -- RUN_ARGS...   after showing the stored command lines and
                   asking, install a LaunchAgent that runs 'emu run RUN_ARGS' (no more often than every 15m), then, if it exited 0, emu import;
                   a tick skips, logging why, under load, in quiet hours (policy.toml quiet) or when the host has no room
  schedule ls [--json]                list schedules: timer, repo, stored emu run arguments, last result
  schedule rm [--force] NAME          unload a schedule's LaunchAgent and delete it (its log is kept)
  schedule resume NAME                run a schedule again after a refused import paused it

Delegated tasks (a lead agent's sessions; see emu task start --help and docs/design/host-tasks.md):
  task start NAME --prompt TEXT [--base BRANCH] [repo]   start task NAME detached in a workspace of its own on the repo's
                   policy tool and caps and --net llm (task_net in policy.toml may give dev); returns at once with its
                   state; a clean end imports to refs/agent/<task workspace>/*; refused when the host has no room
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
`

// Usage text for one command, printed with a UsageError instead of the whole list above.
const (
	syncUsage = `usage: emu sync [--workspace NAME] [--branch NAME] [repo]

Fetch the host's checked-out branch into refs/host/ in the repo's workspace. Refused while a session is live.

  repo           the git repository (default: the one containing the current directory)
  --branch NAME  fetch NAME instead of the branch the host has checked out
  --workspace NAME  fetch into the workspace emu run --workspace NAME made, instead of the repo's own

Docs: {docs}/guides/iterating-on-a-repo.md
`
	verifyUsage = `usage: emu verify [--json] [--workspace NAME | --task NAME] [--branch NAME] [repo]
       emu verify --suggest [repo]

Run the repo's policy verify command now, as emu import does, on the commit HEAD points at or on an imported branch,
and show its result beside the base's. Exits 1 when the result flags the commit. With --suggest, print the policy lines
that set a verify command, from the check or test recipe of the justfile at HEAD; exits 1 when there is neither.

  repo           the git repository (default: the one containing the current directory)
  --branch NAME  verify the imported branch refs/agent/<slug>/NAME instead of HEAD
  --workspace NAME  with --branch: the branch imported from the workspace emu run --workspace NAME made
  --task NAME    with --branch: the branch imported from task NAME's workspace
  --json         print one JSON object instead of text
  --suggest      run nothing and write nothing; you paste the lines into policy.toml

Docs: {docs}/reference/verify.md#verifying-imported-branches
`
	upUsage = `usage: emu up

Start the egress proxy: on macOS this instance's proxy VM, on a Linux host the proxy and the Go module proxy.

Docs: {docs}/reference/allowlist.md#reloading-the-proxy
`
	downUsage = `usage: emu down [--purge]

Stop the egress proxy: on macOS this instance's proxy VM, on a Linux host the proxy and the Go module proxy.

  --purge  also delete the Docker containers, networks, volumes and images of the named instance EMU_INSTANCE selects:
           list them, then ask. It needs a person at a terminal and no --no-input. Refused for the default instance
           and while a session of the instance is live. A workspace volume with work emu import has not brought back,
           or whose work cannot be measured, stays with its HOME. The instance's directories are named and left alone.
           Details: {docs}/reference/environment.md#deleting-an-instance-emu-down---purge

Docs: {docs}/reference/allowlist.md#reloading-the-proxy
`
	reloadUsage = `usage: emu reload

Restart the egress proxy after an edit of the global allow_dev or allow_llm in policy.toml.

Docs: {docs}/reference/allowlist.md#reloading-the-proxy
`
	// denied and allowed take the same arguments.
	deniedUsage  = deniedAllowText
	allowedUsage = `usage: emu allowed [--json] [N]

Show the last N (default 40) allowed proxy requests and the session that made each.

  --json  print a JSON array, one object per request

Docs: {docs}/reference/allowlist.md#reading-the-proxy-log
`
	diskUsage = `usage: emu disk

Show what emu keeps on disk, its size and the command that frees it: workspaces (those whose source repo is gone one by
one), the images in vm_dir, the Go module cache and the archived transcripts. Deletes nothing and boots nothing.

Docs: {docs}/reference/workspaces.md#disk-use-emu-disk
`
	lsUsage = `usage: emu ls [--json]

List workspaces on both routes (size, last use, work emu import has not brought back, source repo), then the running
containers and VM sessions, and the use of each limit: machine_cap, the VM slots, vm_mem or container_mem and free disk.

  --json  print one JSON object instead of text

Docs: {docs}/reference/workspaces.md#listing-workspaces
`
	rmUsage = `usage: emu rm [--force] [--archive DIR] [--workspace NAME] [repo|workspace]

Delete a repo's workspaces and HOMEs (logins, caches) on both routes, its task workspaces included, after asking.
Workspaces that emu run --workspace made stay: each goes with its own emu rm.
Refused while a session is live, and while they hold unimported work unless --force.

  repo|workspace  a repo path, a workspace name from emu ls, or a repo's basename
  --workspace NAME  delete the repo's workspace NAME instead of its own
  --force         skip the question and delete unimported work too (never a task's)
  --archive DIR   first save each workspace's branches as a git bundle in DIR, then delete them as --force does

The archived transcripts of its sessions stay, and it says so: emu transcripts rm deletes them.

Docs: {docs}/reference/workspaces.md#removing-workspaces
`
	logUsage = `usage: emu log [--json] [repo]

Print the repo's session record, oldest first: each session's start and end, imports, filed drafts and quarantines.
Prompts, keys and draft text are never recorded.

  --json  print the events as a JSON array

Docs: {docs}/reference/session-record.md#reading-the-record
`
	quarantineUsage = `usage: emu quarantine [--lift] [repo]

After a suspected compromise: stop the repo's sessions and mark its workspaces, its tasks' and named ones included, so
that emu run, import, sync, clean, outbox --file, mcp file and scheduled runs refuse them. Nothing is deleted; it prints
how to inspect them.

  --lift  remove the mark, after asking; it needs a person at a terminal and no --no-input

Docs: {docs}/reference/session-record.md#quarantine
`
	gcUsage = `usage: emu gc [--json] (--older-than AGE | --larger-than SIZE)... [--delete [--force]]

List idle workspaces that match every criterion and hold no unimported work; --delete removes them after asking.
With transcript_max_age in the policy file, it also lists, and --delete deletes, the files of archived transcripts
older than that, whatever the criteria; a quarantined repo's are kept.

  --older-than AGE    last used longer ago than AGE (e.g. 30d, 12h)
  --larger-than SIZE  larger than SIZE (e.g. 2g)
  --delete            remove them after asking, and prune the Go module proxy's cache to 10 GiB
  --force             with --delete: skip the question (it never deletes unimported work)
  --json              print one JSON object instead of the lines

Docs: {docs}/reference/workspaces.md#removing-old-workspaces-emu-gc
`
	cleanUsage = `usage: emu clean [--home | --caches | --lang NAME[,NAME]...] [--force] [--workspace NAME] [repo|workspace]

Delete a repo's build output (target/, node_modules/, ...) on both routes, after asking. Refused while a session is
live.

  --workspace NAME  clean the repo's workspace NAME instead of its own
  --caches         also delete its HOME dependency caches
  --lang NAME,...  the languages whose build output goes (default: those of the repo's tracked files)
  --home           delete the repo's HOME instead (logins, tool settings, shell history, caches); the clone stays
  --force          skip the question; required without a terminal or with --no-input

Docs: {docs}/reference/build-output.md#cleaning-build-output-and-home
`
	reapUsage = `usage: emu reap

Clean up what ended sessions and runs left: stop containers past their deadline or below their free-space floor,
remove orphan key forwarders and leftover networks, and delete exported VM clones and stray scratch bundles. Runs
every 10s on macOS.

Docs: {docs}/reference/environment.md#session-watchers
`
	watchUsage = `usage: emu watch --pid PID --pid-start USEC --session ID --deadline UNIX --min-free BYTES
                 [--awake-deadline BOOT:NS]

Started by emu run, not by hand. Waits for emu run (PID, which started at USEC microseconds after the Unix epoch;
any other process with that pid is refused) to exit, touching nothing while it lives. Then, until the session
container ID ends, stops it at the deadline UNIX (seconds; in the boot BOOT of a Linux host, instead once its monotonic
clock reads NS) and kills it when Docker's free disk space drops below
BYTES (0: no floor), polling once a second; then removes the containers labelled emu.session=ID and the session's
network. Exits at once if the container ends first. One watcher per session.
`

	doctorUsage = `usage: emu doctor [--json] [--task REPO]
       emu doctor --task REPO --hooks
       emu doctor --legacy

Check what each route needs on this host and print the command that fixes each missing piece. It changes nothing,
and exits 1 when a required check is missing.

  --json       print one JSON object instead of the report
  --task REPO  also check whether emu task start can start tasks of REPO, and what they need
  --hooks      with --task: try the repo's commit hooks in a shell session of REPO; takes no --json
  --legacy     instead of the checks, report the old container route's workspace volumes (read-only); takes no
               --json or --task

Docs: {docs}/reference/doctor.md
`

	vmUsage = `usage: emu vm <install|uninstall|doctor|open|proxy|golden>

The VMs' host setup: the macOS VMs' root-owned pf helper vm-pf and the sudoers rule that runs it, the golden images every
session clones (the macOS golden for Apple-platform repos, the Linux golden for the others), the proxy VM, and emu vm
open for a VM to test by hand. 'emu vm <command> --help' describes one.
`
	vmOpenUsage = `usage: emu vm open [--allow-host HOST]... [--admin] [--share DIR] [--mem SIZE] [--cpus N]

Open a throwaway clone of the newest macOS golden in a window, to test by hand. It returns when the VM ends: close the
window, press ^C or shut the guest down. The clone is then deleted. It reaches the network as a dev session does,
through emu's proxy, and takes a VM slot.

  --allow-host HOST  allow HOST too, for this run (repeatable)
  --admin            make the desktop user agent an administrator of the clone; emu prints its password
  --share DIR        the VM reads DIR, in /Volumes/My Shared Files
  --mem SIZE         the VM's memory (default: mem in policy.toml)
  --cpus N           the VM's CPUs (default: cpus in policy.toml)

Docs: {docs}/apple.md#opening-a-vm-by-hand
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

Docs: {docs}/reference/linux-vm-route.md#the-proxy-vm
`
	vmProxyStopUsage = `usage: emu vm proxy stop

Shut this instance's proxy VM down and end its supervisor; a VM session that runs or starts boots it again.

Docs: {docs}/reference/linux-vm-route.md#the-proxy-vm
`
	vmProxyServeUsage = `usage: emu vm proxy serve [--idle DURATION]

The proxy VM's supervisor, which a VM session starts detached; it exits at once when one runs. --idle is how
long it runs without a session before it stops the proxy VM (default 10m).
`
	vmInstallUsage = `usage: emu vm install

Install the root-owned pf helper vm-pf and the sudoers rule that lets you run its four commands as root without a
password (needs sudo; run once, and again after an emu update changes vm-pf). macOS VM sessions need it; Linux VMs
have no network device and do not.

Docs: {docs}/apple.md#setup
`
	vmUninstallUsage = `usage: emu vm uninstall

Remove vm-pf and its sudoers rule (needs sudo). Refused while vm-pf's pf rules are loaded.

Docs: {docs}/install.md#uninstalling
`
	vmDoctorUsage = `usage: emu vm doctor

Verify vm-pf and its sudoers rule against this binary, show the pf state and check emu-vm's entitlement; then check
the newest golden image, in a throwaway clone booted for the purpose (it takes a VM slot).

Docs: {docs}/apple.md#setup
`
	vmGoldenUsage = `usage: emu vm golden <create|provision|ls|rm|linux>

The golden image every macOS VM session clones, under vm_dir in policy.toml (an APFS directory;
default ~/.local/share/emu/vm, made by the first golden command).
The global mem and cpus in policy.toml size the VMs create and provision boot. 'emu vm golden <command> --help'
describes one.
`
	vmGoldenCreateUsage = `usage: emu vm golden create [--manual] [--ui-automation on|off] [IPSW]

Install macOS into the base image vm_dir/base.bundle and set up its admin account with emu's key. With macOS 27 on the
host and in IPSW, and an emu-vm built with the macOS 27 SDK, no window opens and nothing is typed. Otherwise emu says
why, and boots the image in a window for the one manual Setup Assistant step. Takes a VM slot.

  IPSW  a restore image file, or an https URL to download ('emu-vm ipsw-url' prints the newest); a run that stopped
        after the install resumes without it

  --manual  do the Setup Assistant step by hand where emu could do it
  --ui-automation on|off
            whether macOS UI tests (XCUITest) can run in sessions (default: off). With 'on', every session of the
            golden can control its guest's desktop, and in the manual step you approve one macOS dialog. After a base
            made with 'on', the next one needs the flag

Docs: {docs}/apple.md#setup
`
	vmGoldenProvisionUsage = `usage: emu vm golden provision [--trial NAME]

Provision a clone of the base image over ssh and publish it as the newest golden, the one sessions clone, deleting
the older ones. Nothing happens when a golden of the same inputs exists. Takes a VM slot.

  --trial NAME  build the trial golden vm_dir/trial-NAME.bundle instead, which only emu run --golden NAME clones

Docs: {docs}/apple.md#trying-a-golden-without-replacing-the-current-one
`
	vmGoldenLsUsage = `usage: emu vm golden ls

List the golden images in vm_dir, the trials, the Linux goldens and leftover scratch bundles, marking the goldens
sessions clone and the stray bundles. Boots nothing.

Docs: {docs}/apple.md#trying-a-golden-without-replacing-the-current-one
`
	vmGoldenLinuxUsage = `usage: emu vm golden linux [--file ARCHIVE] [--disk-gb N]

Pull and verify the pinned Linux guest image and make the Linux golden from it, with this host's session image and
image extensions loaded. Run it again after emu build refresh or emu build NAME.

  --file ARCHIVE  use a disk archive built locally (just linux-image OUT makes OUT/disk.tar.xz); no pin checks it
  --disk-gb N     the golden's disk size in GB, sparse (default: the current golden's, else 32)

Docs: {docs}/reference/linux-vm-route.md#linux-guest-image
`
	vmGoldenRmUsage = `usage: emu vm golden rm NAME

Delete the trial golden NAME, or the older golden bundle called NAME; the newest golden, which sessions clone, and a
bundle a VM is running stay.

Docs: {docs}/apple.md#trying-a-golden-without-replacing-the-current-one
`
)
