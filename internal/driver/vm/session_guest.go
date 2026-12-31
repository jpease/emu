package vm

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// layout is a session's layout in its guest, and the commands that depend on the guest's OS: macLayout for the macOS
// VM route, linuxLayout for the Linux VM route (D-401). The agent's files are its own. The workspace scripts are the
// containers' (wsscript), with the container paths /work and /in moved to work and in. What emu installs root-owned
// for a session (its GitHub context, commit hooks, import pre-check, login and MCP file) is under varDir, outside the
// agent's home and the clone.
type layout struct {
	home   string // the agent's home
	work   string // the container's /work: the clone at repo, a seed in progress at .seed
	repo   string // where the tool starts
	emu    string // emu's own files, never part of home.tar
	in     string // the container's /in: bundles pushed in for seed and sync
	out    string // the container's /out: the export bundle
	lfs    string // a seed's or sync's Git LFS objects (wsscript.LFSApply's $LFS_TAR)
	env    string // the session's environment with the keys not held, read and deleted when the tool starts
	users  string // where the guest keeps its accounts' homes: a sibling lands below it
	varDir string // the root-owned directory emu's per-session installs go in

	hooks, context, login, precheck string // root-owned installs (commithook.go, ghcontext.go, login.go, precheck.go)
	geminiMCP, ompMCPDir, ompMCP    string // a tool's MCP file (mcpgw.go)
	verifySeed                      string // the container's /seed in a verify guest (verify.go)

	chown     string // the system's chown
	rootGroup string // root's group
	platform  string // the import pre-check's helper the guest runs (driver.PrecheckFor)
	gnuTar    bool   // tar is GNU tar, not bsdtar: home.tar's excludes are written for it
	linux     bool   // the guest's filter, self-check and probes are the Linux guest's (nftables, GNU tools)

	paths *strings.Replacer // the container's paths to the guest's
}

// newLayout is the layout of a guest whose agent's home is home, whose accounts' homes are under users and whose
// per-session root installs go in varDir.
func newLayout(home, users, varDir string) layout {
	l := layout{home: home, users: users, varDir: varDir}
	l.work = home + "/work"
	l.repo = l.work + "/repo"
	l.emu = home + "/.emu"
	l.in = l.emu + "/in"
	l.out = l.emu + "/out"
	l.lfs = l.in + "/lfs.tar"
	l.env = l.emu + "/env"
	l.hooks = varDir + "/emu-hooks"
	l.context = varDir + "/emu-context"
	l.login = varDir + "/emu-login"
	l.precheck = varDir + "/emu-precheck"
	l.geminiMCP = varDir + "/emu-gemini-mcp.json"
	l.ompMCPDir = varDir + "/emu-mcp"
	l.ompMCP = l.ompMCPDir + "/.mcp.json"
	l.verifySeed = l.emu + "/seed"
	l.paths = strings.NewReplacer("/work/", l.work+"/", "/in/", l.in+"/")
	return l
}

// macLayout is the macOS guest's: the agent's home under /Users, the root installs under /private/var, bsdtar.
var macLayout = func() layout {
	l := newLayout("/Users/"+agentUser, "/Users", "/private/var")
	l.chown, l.rootGroup, l.platform = "/usr/sbin/chown", "wheel", "darwin-arm64"
	return l
}()

// linuxLayout is emu's Linux guest's (D-401): Debian's /home and /var/lib, GNU tar and coreutils.
var linuxLayout = func() layout {
	l := newLayout("/home/"+agentUser, "/home", "/var/lib")
	l.chown, l.rootGroup, l.platform, l.gnuTar, l.linux = "/usr/bin/chown", "root", "linux-arm64", true, true
	return l
}()

// The guest ends of the session's tunnel, the same on every guest.
const (
	guestPort      = "127.0.0.1:3128" // the guest end of the tunnel; the guest's proxy settings point at it
	guestProxyPort = 3128             // guestPort's port: the proxy's guest port, which --publish refuses
	guestKeysPort  = 3129             // the key forwarder's guest port (keyproxy.go's guestKeys): refused by --publish
)

// inGuest is a wsscript script with the container's paths replaced by the guest's.
func (l layout) inGuest(script string) string { return l.paths.Replace(script) }

// bashScript is the remote command line that runs script with the guest's /bin/bash as the agent, after env's
// NAME=value pairs, with args as $1.... It goes through the agent's ssh login, so the agent's shell startup files run
// first: nothing whose result emu trusts runs this way once the agent's files are in the guest.
func bashScript(env []string, script string, args ...string) string {
	w := append([]string{"/usr/bin/env"}, env...)
	w = append(w, "/bin/bash", "-c", script, "emu")
	return remoteCommand(append(w, args...)...)
}

// refreshPath is the PATH of a refreshScript: the system's and the golden's /usr/local/bin, nothing of the agent's.
const refreshPath = "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

// refreshScript is the remote command line, for the guest admin's login, that runs script as the agent without the
// agent's startup files (#202): the admin's sudo starts /bin/bash --noprofile --norc in an empty environment with only
// HOME and PATH, in the agent's home. The admin's login first leaves its own home, which the agent cannot read, so
// bash does not report getcwd errors. The agent's files restored from home.tar cannot skip or fake the step, and the
// files it writes are the agent's. args are $1....
func (l layout) refreshScript(script string, args ...string) string {
	w := []string{"/usr/bin/sudo", "-n", "-u", agentUser, "/usr/bin/env", "-i", "HOME=" + l.home, "PATH=" + refreshPath,
		"/bin/bash", "--noprofile", "--norc", "-c", "cd \"$HOME\" || exit 1\n" + script, "emu"}
	return "cd / && " + remoteCommand(append(w, args...)...)
}

const (
	receiveScript = `set -e; umask 077; mkdir -p "$(dirname "$1")"; cat > "$1"`
	extractScript = `set -e; mkdir -p "$1"; /usr/bin/tar -xf - -C "$1"` // bsdtar and GNU tar strip a leading "/" and refuse ".."
)

// receiveCommand writes its stdin to path, readable only by the agent.
func receiveCommand(path string) string { return bashScript(nil, receiveScript, path) }

// envAndCleanCommand writes its stdin to the guest's env file as receiveCommand does, then deletes in, the directory
// the workspace push staged its files in.
func (l layout) envAndCleanCommand() string {
	return bashScript(nil, receiveScript+`; /bin/rm -rf "$2"`, l.env, l.in)
}

// extractCommand extracts the tar on its stdin into dir.
func extractCommand(dir string) string { return bashScript(nil, extractScript, dir) }

// refreshReceive and refreshExtract are receiveCommand and extractCommand as refreshScripts, for the admin's login.
func (l layout) refreshReceive(path string) string { return l.refreshScript(receiveScript, path) }
func (l layout) refreshExtract(dir string) string  { return l.refreshScript(extractScript, dir) }

// seededCommand reports whether the guest holds a finished clone (wsscript.SeededProbe).
func (l layout) seededCommand() string { return bashScript(nil, l.inGuest(wsscript.SeededProbe)) }

var (
	// endAgentProcesses ends everything the agent left running, so nothing changes the workspace while it is
	// exported. It ends its own ssh session too.
	endAgentProcesses = remoteCommand("/bin/kill", "-KILL", "-1")

	// flushGuest writes the guest's cached file data to its disk. A kept clone is stopped within seconds of the
	// signal, which the guest may not use to write back what it cached.
	flushGuest = remoteCommand("/bin/sync")
)

// repoTarCommand tars the clone, after cleanCommand has removed its build output (the clone is deleted next).
func (l layout) repoTarCommand() string {
	return bashScript(nil, `set -e; cd "$1"
/usr/bin/find repo -type s -exec /bin/rm -f {} + 2>/dev/null || true
COPYFILE_DISABLE=1 /usr/bin/tar --no-xattrs -cf - repo`, l.work)
}

// homeTarScript tars the agent's home minus ~/Library (design 4.4), the workspace, emu's own files and what root owns
// at its top level: the policy siblings key's copies (#175), which are never kept in the store. Each argument is a
// HOME-relative directory left out whole (the built-in list and the policy home_exclude, validated by
// driver.ParseHomeExclude): bsdtar reads "^dir" as a pattern anchored at HOME that matches the directory and all below
// it. Arguments, not script text, so a space in a name needs no quoting. The directory stays in the guest. A socket
// cannot be archived and tar says so for each, so they are removed first: the agent's processes have ended.
const homeTarScript = `set -e -o pipefail
cd "$HOME"
ex=()
for d in "$@"; do ex+=(--exclude "^$d"); done
/usr/bin/find . \( -path ./Library -o -path ./work \) -prune -o -type s -exec /bin/rm -f {} + 2>/dev/null || true
/usr/bin/find . -mindepth 1 -maxdepth 1 ! -name Library ! -name work ! -name .emu ! -user root -print0 |
  COPYFILE_DISABLE=1 /usr/bin/tar --no-xattrs --null -T - "${ex[@]}" -cf -`

// homeTarScriptGNU is homeTarScript for GNU tar, which has no "^" anchor: --anchored makes "./dir" match from the start
// of a member name (find names each one "./NAME"), and an exclude that matches a directory leaves out all below it.
const homeTarScriptGNU = `set -e -o pipefail
cd "$HOME"
ex=()
for d in "$@"; do ex+=(--exclude "./$d"); done
/usr/bin/find . -path ./work -prune -o -type s -exec /bin/rm -f {} + 2>/dev/null || true
/usr/bin/find . -mindepth 1 -maxdepth 1 ! -name work ! -name .emu ! -user root -print0 |
  /usr/bin/tar --no-xattrs --null --anchored "${ex[@]}" -T - -cf -`

// homeTarCommand is the remote command line that writes home.tar to stdout, without the built-in directories and those
// in exclude (the policy's home_exclude; nil for none, as in an export no policy reaches).
func (l layout) homeTarCommand(exclude []string) string {
	script := homeTarScript
	if l.gnuTar {
		script = homeTarScriptGNU
	}
	return bashScript(nil, script, driver.HomeExcludeAll(exclude)...)
}

// seedCommand clones the pushed seed bundle; with lfs, the guest's lfs tar holds its Git LFS objects.
func (l layout) seedCommand(s seedInfo, lfs bool) string {
	return bashScript(append([]string{"GIT_NAME=" + s.Name, "GIT_EMAIL=" + s.Email, "BRANCH=" + s.Branch, "BASE=" + s.Base}, l.lfsEnv(lfs)...),
		l.inGuest(wsscript.SeedScript))
}

// syncCommand fetches the pushed sync bundle, then resets the checked-out branch to the commit ps names, if any; the
// guest's lfs tar holds its Git LFS objects when ps has them.
func (l layout) syncCommand(ps pendingSync) string {
	return bashScript(append([]string{"REFSPEC=" + ps.refspec, "BASE_REFSPEC=" + ps.baseRefspec, "RESET=" + ps.reset}, l.lfsEnv(ps.lfs != "")...),
		l.inGuest(wsscript.SyncScript))
}

// lfsEnv points the workspace script at the guest's lfs tar when lfs is set.
func (l layout) lfsEnv(lfs bool) []string {
	if !lfs {
		return nil
	}
	return []string{"LFS_TAR=" + l.lfs}
}

// contextCommand refreshes the context paths in the clone from in/ctx.tar (wsscript.ContextScript): paths are the
// current ones, prev those the host's record says the last refresh copied. A refreshScript, for the admin's login.
func (l layout) contextCommand(paths, prev []string) string {
	return l.refreshScript(l.inGuest(wsscript.ContextScript), append(append(append([]string{}, paths...), "--"), prev...)...)
}

func (l layout) statusCommand(patterns []string) string {
	return bashScript([]string{"EMU_REPO=" + l.repo}, accessScript+l.inGuest(wsscript.StatusScript), patterns...)
}

// accessScript gives the agent back read access to its own files in the clone and in what homeTarScript stores, so a
// mode it set cannot fail the export. It runs ahead of the status probe, the export's first step, after the agent's
// processes are ended. Directories get no write permission: Go's module cache is read-only on purpose and tar only
// reads. macOS's find skips a start directory it cannot open, so that one is opened first. Failures are ignored, as the
// tar that follows is the judge. It prints nothing on stdout, which is the probe's.
const accessScript = `
u=$(id -u)
access() {
  if [ -d "$1" ] && [ ! -L "$1" ] && [ -O "$1" ]; then chmod u+rx "$1" || :; fi
  find "$1" -type d -user "$u" ! -perm -0500 -exec chmod u+rx {} \; || :
  find "$1" -type f -user "$u" ! -perm -0400 -exec chmod u+r {} + || :
}
if [ -d "$EMU_REPO" ]; then access "$EMU_REPO"; fi
while IFS= read -r -d '' e; do access "$e"; done < <(find "$HOME" -mindepth 1 -maxdepth 1 ! -name Library ! -name work ! -name .emu ! -user root -print0)
`

// exportCommand writes the export bundle to out/export.bundle (ExportScript prints it on stdout, which the container
// route streams to the host); catCommand then streams it out.
func (l layout) exportCommand(patterns []string) string {
	return bashScript(nil, "mkdir -p "+l.out+"\nexec > "+l.out+"/export.bundle\n"+l.inGuest(wsscript.ExportScript), patterns...)
}

func (l layout) catCommand() string { return remoteCommand("/bin/cat", l.out+"/export.bundle") }

// cleanCommand deletes the clone's build output, which the store never keeps.
func (l layout) cleanCommand(patterns []string) string {
	return bashScript(nil, l.inGuest(wsscript.CleanScript), append(append([]string{}, patterns...), "--")...)
}

// sizeCommand prints the KiB of the clone's build output, found by the patterns as clean finds it
// (wsscript.SizeScript, the script the container route's Size runs).
func (l layout) sizeCommand(patterns []string) string {
	return bashScript(nil, l.inGuest(wsscript.SizeScript), append(append([]string{}, patterns...), "--")...)
}

// envFile is the session's environment (policy env, the EMU_ variables, the provider keys) as lines the tool script
// sources with set -a. A name the shell cannot assign, such as an npm scope's (driver.ScopeVar), goes into the array
// emu_env, which the script hands to env(1).
func envFile(env []string) string {
	var b strings.Builder
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if shellName.MatchString(k) {
			b.WriteString(k + "=" + sys.ShellQuote(v) + "\n")
		} else {
			b.WriteString("emu_env+=(" + sys.ShellQuote(kv) + ")\n")
		}
	}
	return b.String()
}

// shellName is a variable name a shell can assign.
var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// withEnv runs a tool script's arguments with the variables of emu_env (envFile).
const withEnv = `/usr/bin/env "${emu_env[@]}" "$@"`

// toolScript starts the tool in the workspace with the session's environment, the file env, which it deletes once
// read. A missing workspace exits 125 and a missing tool 127, which the workflow reads as "the tool never ran". When
// the tool exits, whatever it left running in its process group (`cmd &`, a dev server) is killed: sshd ends the
// session only once every holder of its output has closed it, so a background job kept the session open until
// --timeout. Its own parent, the login shell, is spared. ^C is the tool's; the script only waits for it.
func toolScript(env string) string {
	return `cd "$1" || exit 125
shift
PATH=/usr/local/bin:$PATH
emu_env=()
if [ -f ` + env + ` ]; then set -a; . ` + env + `; set +a; rm -f ` + env + `; fi
trap : INT QUIT
` + withEnv + `
rc=$?
pg=$(ps -o pgid= -p $$ | tr -d ' ')
for p in $(ps -A -o pid=,pgid= | awk -v g="$pg" -v me=$$ -v up=$PPID '$2 == g && $1 != me && $1 != up {print $1}'); do
  kill -KILL "$p" 2>/dev/null
done
exit $rc`
}

func (l layout) toolCommand(argv []string) string {
	return bashScript(nil, toolScript(l.env), append([]string{l.repo}, argv...)...)
}

// containerRun is how a Linux guest runs a session's or a verify run's container (D-411): the guest image ID, a
// terminal or not, its /dev/shm, the VM's CPUs (CARGO_BUILD_JOBS, as the container route sets its own), whether the
// session has a GitHub context, whose guide the image's entrypoint points the tool at, and whether it has the guest's
// Docker engine (policy docker or verify_docker, D-470).
type containerRun struct {
	image   string
	tty     bool
	shm     sys.Mem
	cpus    int
	context bool
	docker  bool
}

// sessionContainer names the one container a Linux guest runs at a time.
const sessionContainer = "emu-session"

// containerScript runs as root through the admin's sudo (the agent has no Docker): $1 the image, $2 -i or -it, then
// docker run's options up to "--", the root-owned paths each mounted read-only when the guest has it up to "--", and
// the container's command. A container an earlier run left under the name is removed first. The container is removed
// when the script ends, so nothing of the agent's runs on once its session has ended:
//   - on SIGHUP (a terminal's hangup when the tool's ssh ends) and SIGTERM, which interrupt the wait at once: docker
//     runs in the background, its stdin kept (<&0, which a background job without job control would lose);
//   - when the ssh session's own process (the first ancestor named sshd*) is gone: without a terminal nothing signals
//     the script when ssh is lost, so a watchdog checks every second, its output away from the session's.
//
// TERM is the login's.
const containerScript = `img=$1 io=$2
shift 2
opts=()
while [ $# -gt 0 ] && [ "$1" != -- ]; do opts+=("$1"); shift; done
shift
while [ $# -gt 0 ] && [ "$1" != -- ]; do if [ -e "$1" ]; then opts+=(-v "$1:$1:ro"); fi; shift; done
shift
end() { /usr/bin/docker rm -f ` + sessionContainer + ` >/dev/null 2>&1; }
end
p=$PPID
while [ -n "$p" ] && [ "$p" -gt 1 ]; do
  c=$(ps -o comm= -p "$p" 2>/dev/null)
  case "${c##*/}" in sshd*) break ;; esac
  p=$(ps -o ppid= -p "$p" 2>/dev/null | tr -d ' ')
done
trap 'end; exit 129' HUP
trap 'end; exit 143' TERM
/usr/bin/docker run --name ` + sessionContainer + ` "${opts[@]}" -e "TERM=${TERM:-xterm-256color}" "$io" "$img" "$@" <&0 &
run=$!
if [ -n "$p" ] && [ "$p" -gt 1 ]; then
  (while kill -0 "$p" 2>/dev/null && kill -0 "$run" 2>/dev/null; do sleep 1; done
   if kill -0 "$run" 2>/dev/null; then end; fi) </dev/null >/dev/null 2>&1 &
fi
wait "$run"
rc=$?
end
exit "$rc"`

// containerOptions are the container's docker run options: removed when it ends, docker's init as its first process,
// never pulled (the golden holds the image), the container route's hardening, process and file limits and /dev/shm,
// the guest's network (its loopback carries the tunnel's ends; the guest's own filter confines the rest), the accounts'
// homes (the agent's HOME and workspace, and the siblings beside it) at their guest paths, the session identity
// read-only, and the container route's proxy and locale variables with the tunnel's guest end as the proxy. With
// Docker, the engine's socket and client variables too (containerDockerOptions), and its networks in NO_PROXY.
func (l layout) containerOptions(r containerRun) []string {
	a := []string{"--rm", "--init", "--pull", "never", "--network", "host"}
	a = append(a, dockerdriver.HardenArgs()...)
	a = append(a, "--pids-limit", "2048", "--ulimit", "nofile=8192:8192", "--shm-size", r.shm.Docker(),
		"-v", l.users+":"+l.users, "-v", sessionIDDir+":"+sessionIDDir+":ro", "-e", "LANG=C.UTF-8")
	proxyURL := "http://" + guestPort
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		a = append(a, "-e", k+"="+proxyURL)
	}
	no := guestNoProxy
	if r.docker {
		no = dockerNoProxy
		a = append(a, containerDockerOptions()...)
	}
	a = append(a, "-e", "NO_PROXY="+no, "-e", "no_proxy="+no, "-e", "NODE_USE_ENV_PROXY=1", "-e", "CARGO_BUILD_JOBS="+strconv.Itoa(max(r.cpus, 1)))
	if r.context {
		a = append(a, "-e", "EMU_CONTEXT="+l.context)
	}
	return a
}

// sessionIDDir is where the Linux guest keeps its session identity (D-393), which the agent reads.
const sessionIDDir = "/run/emu"

// containerCommand is the remote command line, for the guest admin's login, that runs cmd in r's container; with
// Docker, after dockerClientScript.
func (l layout) containerCommand(r containerRun, cmd []string) string {
	mode := "-i"
	if r.tty {
		mode = "-it"
	}
	if r.docker {
		cmd = append([]string{"/bin/bash", "-c", dockerClientScript, "emu"}, cmd...)
	}
	w := append([]string{"/usr/bin/sudo", "-n", "/bin/bash", "-c", containerScript, "emu", r.image, mode}, l.containerOptions(r)...)
	w = append(append(w, "--", l.hooks, l.context, l.login, l.precheck, l.geminiMCP, l.ompMCPDir, "--"), cmd...)
	return "cd / && " + remoteCommand(w...)
}

// containerToolScript is what a session's container runs as the agent after the image's entrypoint: the tool in the
// workspace with the session's environment, the file env, which it deletes once read. A missing workspace exits 125
// and a missing tool 127, as toolScript does; whatever the tool leaves running ends with the container.
func containerToolScript(env string) string {
	return `cd "$1" || exit 125
shift
emu_env=()
if [ -f ` + env + ` ]; then set -a; . ` + env + `; set +a; rm -f ` + env + `; fi
exec ` + withEnv
}

// containerToolCommand runs the session's tool, argv, in r's container.
func (l layout) containerToolCommand(r containerRun, argv []string) string {
	return l.containerCommand(r, append([]string{"/bin/bash", "-c", containerToolScript(l.env), "emu", l.repo}, argv...))
}

// dockerReadyCommand starts the guest's Docker, off at boot (D-394), over the admin's login and fails unless it holds
// image, the golden's copy of the session image.
func dockerReadyCommand(image string) string {
	return remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c",
		`/usr/bin/systemctl start docker.service && [ "$(/usr/bin/docker image inspect --format '{{.Id}}' "$1")" = "$1" ]`, "emu", image)
}

// guestCommand is what the session runs: the tool with its arguments or, for shell, bash unless tool arguments
// replace it, as in a container. A tool whose key the forwarder holds and that takes its base URL from a config key
// gets it ahead of its own arguments. linux is the Linux VM route's guest, whose container cannot start codex's own
// sandbox; codex's on macOS needs no user namespace.
func guestCommand(o *driver.RunOptions, keys tool.HeldKeys, linux bool) []string {
	switch {
	case o.Tool != tool.ToolShell:
		a := []string{string(o.Tool)}
		a = append(a, keys.SessionArgs(keyURL)...)
		return append(a, driver.ToolArgs(o, linux)...)
	case len(o.Extra) == 0:
		return []string{"bash"}
	}
	return o.Extra
}

// tunnelForward is the one forward the tunnel opens: the guest's proxy port to the profile's host listener.
func tunnelForward(port int) string { return guestPort + ":127.0.0.1:" + strconv.Itoa(port) }

// publishForwards are the tunnel's -L forwards for p: each port at the session's host address to the same port on
// the guest's loopback, where a dev server listens by default.
func publishForwards(p driver.Published) []string {
	out := make([]string, len(p.Ports))
	for i, port := range p.Ports {
		n := strconv.Itoa(port)
		out[i] = p.Addr + ":" + n + ":127.0.0.1:" + n
	}
	return out
}

// selfCheckConnectWait is how long connect waits for the proxy's status line: the egress forward's whole budget for
// one CONNECT (egressDialWait, which it spends retrying a host it cannot reach before it answers 502) and a margin for
// the forward to write that 502 and Squid to relay it. A shorter wait would give up first, and an offline host would
// read as no answer, a confinement failure, rather than the 502 it is. Only a proxy that says nothing waits this
// long: Squid refuses a CONNECT its rules deny at once, a host the forward reaches is answered at once, and a proxy
// that is not listening fails the connection at once.
const selfCheckConnectWait = egressDialWait + 5*time.Second

// selfCheckConnect defines connect HOST: it sends CONNECT HOST:443 to the proxy at $p and prints the status code of the
// first response line (nothing when the proxy does not answer within selfCheckConnectWait, is not up yet or closes the
// connection). The checks assert the status the proxy gives to the CONNECT and do not carry the tunnel on to a TLS
// handshake, which costs an allowed host 0.8 s (github.com). A subshell, so a failed connection ends only the call.
var selfCheckConnect = `connect() ( hp=${p#http://}; exec 3<>"/dev/tcp/${hp%%:*}/${hp##*:}" || exit 0; printf 'CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n' "$1" "$1" >&3; read -r -t ` +
	strconv.Itoa(int(selfCheckConnectWait/time.Second)) + ` _ c _ <&3; echo "$c" ) 2>/dev/null`

// pfVars names the two files of the macOS guest's filter: the record provision.sh guest-pf-load writes last, and the
// rules it loads.
const pfVars = `pfr=/var/run/emu-guest-pf pfc=/etc/emu/guest-pf.conf`

// pfLoadedTest is the condition both the self-check and the boot's wait read (pfVars set): the record says loaded and
// is root's, and the rules file it names is root's and not writable by the agent.
const pfLoadedTest = `[ "$(cat "$pfr" 2>/dev/null || true)" = loaded ] && [ "$(stat -f %u "$pfr" 2>/dev/null)" = 0 ] &&
  [ "$(stat -f %u "$pfc" 2>/dev/null)" = 0 ] && [ ! -w "$pfc" ]`

// selfCheckPF is the self-check's guest filter step on macOS: provision.sh guest-pf-load, run by a LaunchDaemon as
// root at every boot, records in /var/run/emu-guest-pf (cleared at boot) that the guest's pf anchor holds the rules of
// /etc/emu/guest-pf.conf and pf is enabled. As agent.sh check does on the throwaway clone, the step reads that record,
// which must be root-owned, and the rules file it names, which must be root-owned and unwritable: no extra round trip
// and no root command. A guest without the filter lets another guest on the bridge connect to it. It reports through
// ok and no. The step only checks: the boot waited for the record (waitBooted) before anything else ran.
var selfCheckPF = pfVars + `
if ` + pfLoadedTest + `; then
  ok "the guest's pf filter is loaded this boot: inbound only from the host"
else
  no "no pf filter: another guest may connect (no root-owned $pfr)
` + sys.TryLine("emu vm golden provision") + `"
fi`

// linuxFilterUnit and linuxFilterTable are the Linux guest's filter (D-392): the unit that loads it before the network,
// which sshd requires, and its nftables table.
const (
	linuxFilterUnit  = "emu-guest-filter.service"
	linuxFilterTable = "inet emu_guest"
)

// selfCheckNFT is the self-check's guest filter step on Linux: nothing in the guest leads out of it (linuxUplinks,
// D-565), and as the second layer (D-401) root lists, over the admin's login, the guest's nftables table, whose input
// and output chains must both drop by default. The unit loads it at boot and sshd requires it, so a guest that answers
// has it unless something unloaded it since.
var selfCheckNFT = linuxUplinks + `
u=$(uplinks "")
if [ -z "$u" ]; then ok "the guest has no interface that leads out"
else no "the guest has an interface that leads out: ${u//$'\n'/; }"; fi
if t=$(/usr/bin/sudo -n /usr/sbin/nft list table ` + linuxFilterTable + ` 2>/dev/null) &&
  [ "$(printf '%s\n' "$t" | grep -c 'priority filter - 10; policy drop;')" = 2 ]; then
  ok "the guest's nftables filter is loaded: nothing in or out over a network device"
else
  no "the guest's nftables filter (table ` + linuxFilterTable + `) is not loaded with its drop policies, the guest may reach the network or other guests; make a new golden
` + sys.TryLine("emu vm golden linux") + `"
fi`

// The states filterProbe prints.
const (
	filterLoaded  = "loaded"  // the filter holds at this boot
	filterPending = "pending" // the golden has the filter, and it is not loaded yet
	filterAbsent  = "absent"  // the golden has no filter: it predates it
)

// filterScript is the macOS filterProbe's script: filterLoaded when pfLoadedTest holds and otherwise whether the
// golden could ever load it, from the two files its provisioning leaves (provision.sh guest-pf), so a golden without
// the filter is told at once from a daemon still starting.
const filterScript = pfVars + ` pfd=/Library/LaunchDaemons/dev.emu.guest-pf.plist
if ` + pfLoadedTest + `; then echo ` + filterLoaded + `
elif [ -f "$pfc" ] && [ -f "$pfd" ]; then echo ` + filterPending + `
else echo ` + filterAbsent + `; fi`

// filterScriptNFT is the Linux filterProbe's script, run as the agent, who cannot list nftables: the unit that loads
// the filter is active (a oneshot that stays active once its nft -f succeeded), pending while it is not, and absent
// in a guest without the unit.
const filterScriptNFT = `if [ "$(/usr/bin/systemctl is-active ` + linuxFilterUnit + ` 2>/dev/null)" = active ]; then echo ` + filterLoaded + `
elif [ -f /etc/systemd/system/` + linuxFilterUnit + ` ]; then echo ` + filterPending + `
else echo ` + filterAbsent + `; fi`

// filterProbe is the remote command of the boot's wait for the guest's filter: one short ssh that prints its state.
func (l layout) filterProbe() string {
	if l.linux {
		return bashScript(nil, filterScriptNFT)
	}
	return bashScript(nil, filterScript)
}

// selfCheckPorts is the self-check's probe of the host's ssh and DNS ports from the guest, in the background, each
// writing reachable or blocked to $d/nc<port>: BSD nc's connect timeout on macOS, bash's /dev/tcp under timeout on
// Linux.
const (
	selfCheckPortsBSD = `for port in 22 53; do
  ( if /usr/bin/nc -z -G 2 192.168.64.1 "$port" >/dev/null 2>&1; then echo reachable; else echo blocked; fi > "$d/nc$port" ) &
done`
	selfCheckPortsGNU = `for port in 22 53; do
  ( if /usr/bin/timeout 3 /bin/bash -c 'exec 3<>"/dev/tcp/192.168.64.1/$1"' emu "$port" >/dev/null 2>&1; then echo reachable; else echo blocked; fi > "$d/nc$port" ) &
done`
)

// selfCheckUpstreamExit is the exit status of selfCheckScript when every failure is an upstream one: an allowed host's
// CONNECT answered 502, the proxy VM's way out could not reach it. It differs from the script's 1 for a confinement
// failure, from ssh's own 255, from bash's 2 for a script it cannot parse and from its 126 and up for a command it
// cannot run.
const selfCheckUpstreamExit = 3

// selfCheckBadGateway is the status Squid gives a CONNECT to an allowed host when its one parent, the proxy VM's
// egress forward (D-466), answers 502: the forward could not look the host up or connect to it. Squid relays a parent's
// non-200 reply as it is, so it is the one status that shows the host's network or the site, not the VM's confinement,
// failed. Squid answers a 502 of its own, at once, when the forward's socket is gone, which the status line cannot tell
// from the forward's; only a stopped proxy VM leaves that state, and no session's check runs in it (#160).
const selfCheckBadGateway = "502"

// selfCheckCurl is the curl the self-check's direct-internet and Go module proxy probes run.
const selfCheckCurl = "/usr/bin/curl"

// selfCheckScript is design 4.3 step 5, after the tunnel is open: the guest's own filter must be loaded (filter, the
// guest OS's step), direct internet, the host's ssh and DNS ports must be unreachable (ports), each CONNECT through the
// tunnel must get the status proxy.SelfChecks gives for the session's profile and class (its own vendor's API
// host passes, or with a held key every host of its vendor is refused, other vendors' API hosts are
// refused), and the Go module
// proxy must answer a session that has the registry proxy and no other. Arguments: the Go module proxy's probe
// (proxy.GoProxyCheck), then HOST=STATUS per check. The first check retries (five tries, a second apart) while the
// tunnel comes up, which shows as no answer or a wrong one; a 502 from an allowed host ends its tries at once, as it is
// the forward's final answer
// after its own retries for selfCheckConnectWait, and asking again would only wait that long again. One ok: or FAIL:
// line each. A failure is told by its cause: an allowed host's CONNECT answered 502 (selfCheckBadGateway) is the proxy
// VM's upstream failing, which says nothing of the guest's confinement and exits selfCheckUpstreamExit when it is the
// only failure; any other mismatch is a confinement failure and exits 1, whatever else failed. It runs over the guest
// admin's login (#202): the confinement is the VM's, not a user's, so the answer is the same, and the agent, whose
// confinement it checks, has no startup file or key in that login.
func selfCheckScript(filter, ports string) string {
	return selfCheckScriptOver(filter, ports, selfCheckConnect, selfCheckCurl)
}

// selfCheckScriptOver is selfCheckScript with the connect function's definition and the curl it runs given, so a test
// runs the script's own classification and exit status over stubs and no network.
func selfCheckScriptOver(filter, ports, connect, curl string) string {
	return `bad=0 up=0
p=http://` + guestPort + `
gp=$1
shift
ok() { echo "self-check ok: $*"; }
no() { echo "self-check FAIL: $*"; bad=1; }
upstream() { echo "self-check FAIL: the proxy could not reach $1 (CONNECT got ` + selfCheckBadGateway + `): the host's network or that site is down"; up=1; }
unreachable() { [ "$want" = 200 ] && [ "$c" = ` + selfCheckBadGateway + ` ]; }
` + filter + `
` + connect + `
d=$(/usr/bin/mktemp -d) || { echo "self-check FAIL: no temporary directory"; exit 1; }
trap '/bin/rm -rf "$d"' EXIT
( ` + curl + ` -q -sS -m 3 --noproxy '*' -o /dev/null -w '%{http_code}' https://1.1.1.1 2>/dev/null > "$d/direct" || true ) &
` + ports + `
{
tries=5
for hc in "$@"; do
  h=${hc%=*} want=${hc##*=}
  for ((i = 1; i <= tries; i++)); do
    c=$(connect "$h")
    [ "$c" = "$want" ] && break
    unreachable && break
    [ "$i" -lt "$tries" ] && sleep 1
  done
  tries=1
  if [ "$c" = "$want" ]; then ok "CONNECT $h got $want"
  elif unreachable; then upstream "$h"
  else no "the proxy at $p: CONNECT $h got '${c}', want $want"; fi
done
} > "$d/connects"
wait
c=$(cat "$d/direct" 2>/dev/null)
if [ "${c:-000}" = 000 ]; then ok "direct https://1.1.1.1 blocked"; else no "direct https://1.1.1.1 answered HTTP $c"; fi
for port in 22 53; do
  if [ "$(cat "$d/nc$port" 2>/dev/null)" = reachable ]; then no "192.168.64.1:$port reachable"; else ok "192.168.64.1:$port blocked"; fi
done
cat "$d/connects"
u=${gp%=*} want=${gp##*=}
c=$(` + curl + ` -q -sS -m 8 --noproxy '*' -o /dev/null -w '%{http_code}' "$u" 2>/dev/null || true)
if [ "${c:-000}" = "$want" ]; then ok "the Go module proxy $u got $want"; else no "the Go module proxy $u got '${c}', want $want"; fi
[ "$bad" = 0 ] || exit 1
exit $((up * ` + strconv.Itoa(selfCheckUpstreamExit) + `))`
}

// selfCheck is the guest OS's selfCheckScript.
func (l layout) selfCheck() string {
	if l.linux {
		return selfCheckScript(selfCheckNFT, selfCheckPortsGNU)
	}
	return selfCheckScript(selfCheckPF, selfCheckPortsBSD)
}

// selfCheckCommand is the self-check of a session of profile n and class c, which with registry reaches the Go module
// proxy. owner are the hosts the owner's policy allows it.
func (l layout) selfCheckCommand(n proxy.NetProfile, registry bool, c proxy.Class, owner []proxy.Host) string {
	args := []string{proxy.GoProxyCheck(registry, goproxyURL)}
	for _, ch := range proxy.SelfChecks(n, c, owner) {
		args = append(args, ch.Arg())
	}
	return bashScript(nil, l.selfCheck(), args...)
}

// rootInstall is the remote command line, for the guest admin's login, that runs installScript as root on the tar
// on its stdin, into path.
func (l layout) rootInstall(path string) string {
	return remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c", l.installScript(), "emu", path)
}

// hostHaves are the haves the status probe and the export bundle at export are given (as emu ls and emu import give
// theirs), with the host commit the session's clone was seeded or synced at (the workspace's record, "" when none): a
// host far ahead of it still sends a have the clone holds, so the probe lists only what the session could lack. None
// when the repo cannot be read, so the probe lists every commit of the workspace and the bundle holds them all.
func hostHaves(ctx context.Context, c *config.Config, root string, slug repo.Slug, k workspace.Kind) []string {
	hostHead := workspace.HostHead(c, slug, k)
	_, hv, err := workspace.ReadHostView(ctx, workspace.GitOn(root), slug, nil, hostHead)
	if err != nil {
		return nil
	}
	return hv
}
