package vm

import (
	"context"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// The session's layout in the guest, all of it the agent's own. The workspace scripts are the containers' (wsscript),
// with the container paths /work and /in moved here.
const (
	guestHome      = "/Users/" + agentUser
	guestWork      = guestHome + "/work"  // the container's /work: the clone at repo, a seed in progress at .seed
	guestRepo      = guestWork + "/repo"  // where the tool starts
	guestEmu       = guestHome + "/.emu"  // emu's own files, never part of home.tar
	guestIn        = guestEmu + "/in"     // the container's /in: bundles pushed in for seed and sync
	guestOut       = guestEmu + "/out"    // the container's /out: the export bundle
	guestLFS       = guestIn + "/lfs.tar" // a seed's or sync's Git LFS objects (wsscript.LFSApply's $LFS_TAR)
	guestEnv       = guestEmu + "/env"    // the session's environment with the keys not held, read and deleted when the tool starts
	guestPort      = "127.0.0.1:3128"     // the guest end of the tunnel; the golden's proxy settings point at it
	guestProxyPort = 3128                 // guestPort's port: the proxy's guest port, which --publish refuses
	guestKeysPort  = 3129                 // the key forwarder's guest port (keyproxy.go's guestKeys): refused by --publish
)

var guestPaths = strings.NewReplacer("/work/", guestWork+"/", "/in/", guestIn+"/")

// inGuest is a wsscript script with the container's paths replaced by the guest's.
func inGuest(script string) string { return guestPaths.Replace(script) }

// bashScript is the remote command line that runs script with the guest's /bin/bash (3.2) as the agent, after env's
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
func refreshScript(script string, args ...string) string {
	w := []string{"/usr/bin/sudo", "-n", "-u", agentUser, "/usr/bin/env", "-i", "HOME=" + guestHome, "PATH=" + refreshPath,
		"/bin/bash", "--noprofile", "--norc", "-c", "cd \"$HOME\" || exit 1\n" + script, "emu"}
	return "cd / && " + remoteCommand(append(w, args...)...)
}

const (
	receiveScript = `set -e; umask 077; mkdir -p "$(dirname "$1")"; cat > "$1"`
	extractScript = `set -e; mkdir -p "$1"; /usr/bin/tar -xf - -C "$1"` // bsdtar refuses absolute paths and ".."
)

// receiveCommand writes its stdin to path, readable only by the agent.
func receiveCommand(path string) string { return bashScript(nil, receiveScript, path) }

// envAndCleanCommand writes its stdin to guestEnv as receiveCommand does, then deletes guestIn, the directory the
// workspace push staged its files in.
var envAndCleanCommand = bashScript(nil, receiveScript+`; /bin/rm -rf "$2"`, guestEnv, guestIn)

// extractCommand extracts the tar on its stdin into dir.
func extractCommand(dir string) string { return bashScript(nil, extractScript, dir) }

// refreshReceive and refreshExtract are receiveCommand and extractCommand as refreshScripts, for the admin's login.
func refreshReceive(path string) string { return refreshScript(receiveScript, path) }
func refreshExtract(dir string) string  { return refreshScript(extractScript, dir) }

var (
	seededCommand = bashScript(nil, inGuest(wsscript.SeededProbe))

	// endAgentProcesses ends everything the agent left running, so nothing changes the workspace while it is
	// exported. It ends its own ssh session too.
	endAgentProcesses = remoteCommand("/bin/kill", "-KILL", "-1")

	// flushGuest writes the guest's cached file data to its disk. A kept clone is stopped within seconds of the
	// signal, which the guest may not use to write back what it cached.
	flushGuest = remoteCommand("/bin/sync")

	// repoTarCommand tars the clone, after cleanCommand has removed its build output (the clone is deleted next).
	repoTarCommand = bashScript(nil, `set -e; cd "$1"; COPYFILE_DISABLE=1 /usr/bin/tar --no-xattrs -cf - repo`, guestWork)
)

// homeTarScript tars the agent's home minus ~/Library (design 4.4), the workspace, emu's own files and what root owns
// at its top level: the policy siblings key's copies (#175), which are never kept in the store. Each argument is a
// HOME-relative directory left out whole (the built-in list and the policy home_exclude, validated by
// driver.ParseHomeExclude): tar reads "^dir" as a pattern anchored at HOME that matches the directory and all below
// it. Arguments, not script text, so a space in a name needs no quoting. The directory stays in the guest.
const homeTarScript = `set -e -o pipefail
cd "$HOME"
ex=()
for d in "$@"; do ex+=(--exclude "^$d"); done
/usr/bin/find . -mindepth 1 -maxdepth 1 ! -name Library ! -name work ! -name .emu ! -user root -print0 |
  COPYFILE_DISABLE=1 /usr/bin/tar --no-xattrs --null -T - "${ex[@]}" -cf -`

// homeTarCommand is the remote command line that writes home.tar to stdout, without the built-in directories and those
// in exclude (the policy's home_exclude; nil for none, as in an export no policy reaches).
func homeTarCommand(exclude []string) string {
	return bashScript(nil, homeTarScript, driver.HomeExcludeAll(exclude)...)
}

// seedCommand clones the pushed seed bundle; with lfs, guestLFS holds its Git LFS objects.
func seedCommand(s seedInfo, lfs bool) string {
	return bashScript(append([]string{"GIT_NAME=" + s.Name, "GIT_EMAIL=" + s.Email, "BRANCH=" + s.Branch, "BASE=" + s.Base}, lfsEnv(lfs)...),
		inGuest(wsscript.SeedScript))
}

// syncCommand fetches the pushed sync bundle, then resets the checked-out branch to the commit ps names, if any;
// guestLFS holds its Git LFS objects when ps has them.
func syncCommand(ps pendingSync) string {
	return bashScript(append([]string{"REFSPEC=" + ps.refspec, "BASE_REFSPEC=" + ps.baseRefspec, "RESET=" + ps.reset}, lfsEnv(ps.lfs != "")...),
		inGuest(wsscript.SyncScript))
}

// lfsEnv points the workspace script at guestLFS when lfs is set.
func lfsEnv(lfs bool) []string {
	if !lfs {
		return nil
	}
	return []string{"LFS_TAR=" + guestLFS}
}

// contextCommand refreshes the context paths in the clone from guestIn/ctx.tar (wsscript.ContextScript): paths are
// the current ones, prev those the host's record says the last refresh copied. A refreshScript, for the admin's login.
func contextCommand(paths, prev []string) string {
	return refreshScript(inGuest(wsscript.ContextScript), append(append(append([]string{}, paths...), "--"), prev...)...)
}

func statusCommand(patterns []string) string {
	return bashScript([]string{"EMU_REPO=" + guestRepo}, inGuest(wsscript.StatusScript), patterns...)
}

// exportCommand writes the export bundle to guestOut/export.bundle (ExportScript prints it on stdout, which the
// container route streams to the host); catCommand then streams it out.
func exportCommand(patterns []string) string {
	return bashScript(nil, "mkdir -p "+guestOut+"\nexec > "+guestOut+"/export.bundle\n"+inGuest(wsscript.ExportScript), patterns...)
}

var catCommand = remoteCommand("/bin/cat", guestOut+"/export.bundle")

// cleanCommand deletes the clone's build output, which the store never keeps.
func cleanCommand(patterns []string) string {
	return bashScript(nil, inGuest(wsscript.CleanScript), append(append([]string{}, patterns...), "--")...)
}

// sizeCommand prints the KiB of the clone's build output, found by the patterns as clean finds it
// (wsscript.SizeScript, the script the container route's Size runs).
func sizeCommand(patterns []string) string {
	return bashScript(nil, inGuest(wsscript.SizeScript), append(append([]string{}, patterns...), "--")...)
}

// envFile is the session's environment (policy env, the EMU_ variables, the provider keys) as lines the tool script
// sources with set -a.
func envFile(env []string) string {
	var b strings.Builder
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		b.WriteString(k + "=" + sys.ShellQuote(v) + "\n")
	}
	return b.String()
}

// toolScript starts the tool in the workspace with the session's environment, which it deletes once read. A missing
// workspace exits 125 and a missing tool 127, which the workflow reads as "the tool never ran". When the tool exits,
// whatever it left running in its process group (`cmd &`, a dev server) is killed: sshd ends the session only once
// every holder of its output has closed it, so a background job kept the session open until --timeout. Its own
// parent, the login shell, is spared. ^C is the tool's; the script only waits for it.
const toolScript = `cd "$1" || exit 125
shift
PATH=/usr/local/bin:$PATH
if [ -f ` + guestEnv + ` ]; then set -a; . ` + guestEnv + `; set +a; rm -f ` + guestEnv + `; fi
trap : INT QUIT
"$@"
rc=$?
pg=$(ps -o pgid= -p $$ | tr -d ' ')
for p in $(ps -A -o pid=,pgid= | awk -v g="$pg" -v me=$$ -v up=$PPID '$2 == g && $1 != me && $1 != up {print $1}'); do
  kill -KILL "$p" 2>/dev/null
done
exit $rc`

func toolCommand(argv []string) string {
	return bashScript(nil, toolScript, append([]string{guestRepo}, argv...)...)
}

// guestCommand is what the session runs: the tool with its arguments or, for shell, bash unless tool arguments
// replace it, as in a container. A tool whose key the forwarder holds and that takes its base URL from a config key
// gets it ahead of its own arguments.
func guestCommand(o *driver.RunOptions, keys tool.HeldKeys) []string {
	switch {
	case o.Tool != tool.ToolShell:
		a := []string{string(o.Tool)}
		a = append(a, keys.SessionArgs(keyURL)...)
		return append(a, driver.ToolArgs(o)...)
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

// selfCheckConnect defines connect HOST: it sends CONNECT HOST:443 to the proxy at $p and prints the status code of the
// first response line (nothing when the proxy does not answer within 8 s, is not up yet or closes the connection). The
// checks assert the status the proxy gives to the CONNECT and do not carry the tunnel on to a TLS handshake, which
// costs an allowed host 0.8 s (github.com). A subshell, so a failed connection ends only the call.
const selfCheckConnect = `connect() ( hp=${p#http://}; exec 3<>"/dev/tcp/${hp%%:*}/${hp##*:}" || exit 0; printf 'CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n' "$1" "$1" >&3; read -r -t 8 _ c _ <&3; echo "$c" ) 2>/dev/null`

// pfVars names the two files of the guest's filter: the record provision.sh guest-pf-load writes last, and the rules
// it loads.
const pfVars = `pfr=/var/run/emu-guest-pf pfc=/etc/emu/guest-pf.conf`

// pfLoadedTest is the condition both the self-check and the boot's wait read (pfVars set): the record says loaded and
// is root's, and the rules file it names is root's and not writable by the agent.
const pfLoadedTest = `[ "$(cat "$pfr" 2>/dev/null || true)" = loaded ] && [ "$(stat -f %u "$pfr" 2>/dev/null)" = 0 ] &&
  [ "$(stat -f %u "$pfc" 2>/dev/null)" = 0 ] && [ ! -w "$pfc" ]`

// selfCheckPF is the self-check's guest filter step: provision.sh guest-pf-load, run by a LaunchDaemon as root at every
// boot, records in /var/run/emu-guest-pf (cleared at boot) that the guest's pf anchor holds the rules of
// /etc/emu/guest-pf.conf and pf is enabled. As agent.sh check does on the throwaway clone, the step reads that record,
// which must be root-owned, and the rules file it names, which must be root-owned and unwritable: no extra round trip
// and no root command. A guest without the filter lets another guest on the bridge connect to it. It reports through
// ok and no. The step only checks: the boot waited for the record (waitBooted) before anything else ran.
const selfCheckPF = pfVars + `
if ` + pfLoadedTest + `; then
  ok "the guest's pf filter is loaded this boot: inbound only from the host"
else
  no "the guest's pf filter is not loaded at this boot (no root-owned $pfr), so another guest on the bridge may connect; the golden predates it or its daemon failed: run emu vm golden provision"
fi`

// The states filterProbe prints.
const (
	filterLoaded  = "loaded"  // pfLoadedTest holds
	filterPending = "pending" // the golden has the daemon and its rules, and the daemon has not recorded them yet
	filterAbsent  = "absent"  // the golden has no rules file or no daemon: it predates the filter
)

// filterProbe is the remote command of the boot's wait for the guest's filter: one short ssh that prints filterLoaded
// when pfLoadedTest holds and otherwise says whether the golden could ever load it, from the two files its provisioning
// leaves (provision.sh guest-pf), so a golden without the filter is told at once from a daemon still starting.
var filterProbe = bashScript(nil, filterScript)

// filterScript is filterProbe's script.
const filterScript = pfVars + ` pfd=/Library/LaunchDaemons/dev.emu.guest-pf.plist
if ` + pfLoadedTest + `; then echo ` + filterLoaded + `
elif [ -f "$pfc" ] && [ -f "$pfd" ]; then echo ` + filterPending + `
else echo ` + filterAbsent + `; fi`

// selfCheckScript is design 4.3 step 5, after the tunnel is open: the guest's own filter must be loaded, direct
// internet, the host's ssh and DNS ports must be unreachable, each CONNECT through the tunnel must get the status
// proxy.SelfChecks gives for the session's profile and class (its own vendor's hosts pass, other vendors' API hosts
// and, with a held key, its own are refused, github.com passes only on dev), and the Go module proxy must answer on dev and not on llm. Arguments: the Go module proxy's
// probe (proxy.GoProxyCheck), then HOST=STATUS per check. The first check retries while the tunnel comes up. One ok:
// or FAIL: line each; exit 1 on a failure. It runs over the guest admin's login (#202): the confinement is the VM's,
// not a user's, so the answer is the same, and the agent, whose confinement it checks, has no startup file or key in
// that login.
const selfCheckScript = `bad=0
p=http://` + guestPort + `
gp=$1
shift
ok() { echo "self-check ok: $*"; }
no() { echo "self-check FAIL: $*"; bad=1; }
` + selfCheckPF + `
` + selfCheckConnect + `
d=$(/usr/bin/mktemp -d) || { echo "self-check FAIL: no temporary directory"; exit 1; }
trap '/bin/rm -rf "$d"' EXIT
( /usr/bin/curl -q -sS -m 3 --noproxy '*' -o /dev/null -w '%{http_code}' https://1.1.1.1 2>/dev/null > "$d/direct" || true ) &
for port in 22 53; do
  ( if /usr/bin/nc -z -G 2 192.168.64.1 "$port" >/dev/null 2>&1; then echo reachable; else echo blocked; fi > "$d/nc$port" ) &
done
{
tries=5
for hc in "$@"; do
  h=${hc%=*} want=${hc##*=}
  for ((i = 1; i <= tries; i++)); do
    c=$(connect "$h")
    [ "$c" = "$want" ] && break
    [ "$i" -lt "$tries" ] && sleep 1
  done
  tries=1
  if [ "$c" = "$want" ]; then ok "CONNECT $h got $want"; else no "the proxy at $p: CONNECT $h got '${c}', want $want"; fi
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
c=$(/usr/bin/curl -q -sS -m 8 --noproxy '*' -o /dev/null -w '%{http_code}' "$u" 2>/dev/null || true)
if [ "${c:-000}" = "$want" ]; then ok "the Go module proxy $u got $want"; else no "the Go module proxy $u got '${c}', want $want"; fi
exit "$bad"`

// selfCheckCommand is the self-check of a session of profile n and class c.
func selfCheckCommand(n proxy.NetProfile, c proxy.Class) string {
	args := []string{proxy.GoProxyCheck(n, goproxyURL)}
	for _, ch := range proxy.SelfChecks(n, c) {
		args = append(args, ch.Arg())
	}
	return bashScript(nil, selfCheckScript, args...)
}

// hostHaves are the haves the status probe and the export bundle at export are given (as emu ls and emu import give
// theirs), with the host commit the session's clone was seeded or synced at (the workspace's record, "" when none): a
// host far ahead of it still sends a have the clone holds, so the probe lists only what the session could lack. None
// when the repo cannot be read, so the probe lists every commit of the workspace and the bundle holds them all.
func hostHaves(ctx context.Context, c *config.Config, root string, slug repo.Slug) []string {
	hostHead, _ := workspace.HostHead(c, slug)
	_, hv, err := workspace.ReadHostView(ctx, workspace.GitOn(root), slug, nil, hostHead)
	if err != nil {
		return nil
	}
	return hv
}
