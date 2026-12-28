package wsscript

// The files emu stages in a session's $EMU_CONTEXT when the repo's policy sets verify (#249, DECISIONS D-145): the
// script, the command it runs with its time limit and environment, and the policy's include paths and base it gives the
// clone as emu import's run has them.
const (
	VerifyExe         = "emu-verify"
	VerifyCommandFile = "verify-command" // the policy verify command line
	VerifyTimeoutFile = "verify-timeout" // the command's time limit in whole seconds: verify_timeout or the default (D-191)
	VerifyEnvFile     = "verify-env"     // changes to the command's environment, one a line: NAME=value sets, NAME unsets (#468)
	VerifyIncludeFile = "verify-include" // the include paths, NUL-terminated; absent when there are none
	VerifyBaseFile    = "verify-base"    // the policy base branch; absent when unset
	// VerifyNoRegistryFile is an empty file, there when the session does not reach emu's registry proxy.
	VerifyNoRegistryFile = "verify-no-registry"
)

// VerifySessionScript is emu-verify, the agent's in-session run of the repo's policy verify command (#249, DECISIONS
// D-145), on both routes. emu stages it read-only and executable in $EMU_CONTEXT beside VerifyCommandFile, so it ships
// with the emu binary rather than the image (D-121). It takes no arguments and reads the command from the file beside
// itself, found from its own path, never from the environment, an argument or the repo; bash -p keeps BASH_ENV and
// exported functions from running inside it.
//
// It verifies the repo of the working directory: it fetches that repo's HEAD into a new repository beside it
// (.emu-verify-repo in the repo's parent, the work volume, not /tmp, and at the repo's depth, so relative sibling
// paths resolve as they do from the repo), checks it out under the current branch's name, with the submodules the host
// seeded, adds the policy base as
// refs/remotes/origin/<base> and the host's tags (hosttags.go), and copies the include paths from the working copy over
// it, as VerifyScript does at import. When the repo has the Git LFS filter, the clone reads LFS objects from the repo's
// own store (lfs.storage, D-185), as emu import's run gets the host's. It runs the command there with bash -c, stdin
// closed, an empty HOME (.emu-verify-home), EMU_VERIFY=1 and the session's environment as VerifyEnvFile changes it
// (driver.SessionVerifyEnv: the import run's registry settings, and no web proxy without verify_allow), under the
// session's own caps, and removes both directories when it ends. A symlink lock (.emu-verify.lock, naming the holder's
// pid) allows one run at a time. The command runs in a process group of its own (job control), so that at
// the time limit beside the script (VerifyTimeoutFile, D-191) the script stops all of it, with SIGTERM and SIGKILL ten
// seconds later, as emu import's run is stopped at that limit. A watcher in a group of its own sleeps the limit, then
// creates .emu-verify.stopped beside the lock just before the SIGTERM; that marker, not the time taken, is what reports
// the run as stopped, so a command that ends just inside the limit keeps its own status. Whatever the command leaves
// running in its group is killed when it ends, with the watcher, before the clone goes. Its status is the command's;
// 124 means it was stopped at the time limit, 2 is a usage error and 125 means it could not start the command (no
// staged command, limit or environment, not in a repo, another run holds the lock, a step of the clone failed). Before
// and after the command it says that it is advisory and how it differs from emu import's run: the session's network
// stays reachable to a process that uses its proxy. Before the command it also says in a session without the registry
// proxy (VerifyNoRegistryFile) that the command cannot install dependencies. It runs under the macOS guest's bash 3.2
// too.
const VerifySessionScript = `#!/bin/bash -p
set -u -o pipefail
unset BASH_ENV ENV GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES
` + SubmoduleFuncs + `
say() { echo "emu-verify: $*" >&2; }
nostart() { say "error: could not start the verify command: $*"; exit 125; }
differs() {
  say "note: advisory only: emu import's verify run decides"
  say "  emu import's run reaches emu's registry proxy and the policy's verify_allow hosts only"
  say "  the command starts with that run's registry settings, and with no web proxy unless verify_allow is set"
  say "  the session's network stays reachable to a process that uses the session's proxy"
}
case $0 in */*) dir=${0%/*} ;; *) dir=. ;; esac
if [ $# -ne 0 ]; then
  say "error: takes no arguments: it runs the host policy's verify command, which nothing in the session can change"
  exit 2
fi
[ -f "$dir/verify-command" ] || nostart "no verify command beside $0"
cmd=$(<"$dir/verify-command") || nostart "cannot read $dir/verify-command"
[ -f "$dir/verify-timeout" ] || nostart "no time limit beside $0"
limit=$(<"$dir/verify-timeout") || nostart "cannot read $dir/verify-timeout"
case $limit in ''|0*|*[!0-9]*) nostart "the time limit beside $0 is not a number of seconds: $limit" ;; esac
[ -f "$dir/verify-env" ] || nostart "no environment beside $0"
top=$(git rev-parse --show-toplevel 2>/dev/null) || nostart "run it inside the repo's work tree"
head=$(git -C "$top" rev-parse -q --verify 'HEAD^{commit}') || nostart "$top has no commit to verify"
branch=$(git -C "$top" symbolic-ref -q HEAD) && branch=${branch#refs/heads/} || branch=
parent=${top%/*}
lock=$parent/.emu-verify.lock clone=$parent/.emu-verify-repo home=$parent/.emu-verify-home
if ! ln -s "$$" "$lock" 2>/dev/null; then
  holder=$(readlink "$lock" 2>/dev/null) || holder=
  if [ -n "$holder" ] && kill -0 "$holder" 2>/dev/null; then
    nostart "another emu-verify is running (pid $holder); one run at a time, wait for it to end"
  fi
  rm -f "$lock"
  ln -s "$$" "$lock" 2>/dev/null || nostart "cannot take the lock $lock"
fi
stopped=$parent/.emu-verify.stopped
scrub() { chmod -R u+w "$clone" "$home" 2>/dev/null; rm -rf "$clone" "$home"; rm -f "$stopped"; }
pid= watch=
trap '[ -z "$pid" ] || kill -KILL -- "-$pid" 2>/dev/null; [ -z "$watch" ] || kill -- "-$watch" 2>/dev/null; scrub; rm -f "$lock"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
scrub
mkdir "$home" || nostart "cannot make the scratch HOME $home"
git -c init.defaultBranch=emu-verify init -q "$clone" || nostart "cannot make the clone $clone"
cd "$clone" || nostart "cannot enter $clone"
git fetch -q --update-shallow --no-tags "$top" HEAD || nostart "cannot fetch HEAD from $top"
[ "$(git rev-parse FETCH_HEAD)" = "$head" ] || nostart "HEAD moved while it was fetched; run it again"
if [ -f "$dir/verify-base" ]; then
  base=$(<"$dir/verify-base")
  if git -C "$top" rev-parse -q --verify "refs/remotes/origin/$base" >/dev/null; then
    git fetch -q --update-shallow --no-tags "$top" "+refs/remotes/origin/$base:refs/remotes/origin/$base" || nostart "cannot fetch origin/$base from $top"
  else
    say "note: $top has no origin/$base, which emu import's run has from the host"
  fi
fi
sent=$(cd "$top" && cd "$(git rev-parse --git-common-dir)" && pwd -P)/emu-host-tags || nostart "cannot find the git directory of $top"
if [ -s "$sent" ]; then
  git -C "$top" for-each-ref --format='%(objectname) %(refname)' refs/tags |
    awk 'NR == FNR { sent[$0]; next } $0 in sent { print "+" $2 ":" $2 }' "$sent" - >.git/emu-tags || nostart "cannot list the tags of $top"
  if [ -s .git/emu-tags ]; then
    git fetch -q --update-shallow --no-tags --stdin "$top" <.git/emu-tags || say "warning: some of the host's tags are missing from the clone"
  fi
fi
if command -v git-lfs >/dev/null 2>&1 && git -C "$top" config --get filter.lfs.process >/dev/null 2>&1; then
  lfsdir=$(cd "$top" && cd "$(git rev-parse --git-common-dir)" && pwd -P)/lfs || nostart "cannot find the Git LFS store of $top"
  { git config lfs.storage "$lfsdir" && git config lfs.url ` + LFSOffURL + ` && git config lfs.locksverify false &&
    git lfs install --local --skip-repo --skip-smudge >/dev/null; } || nostart "cannot set up Git LFS in $clone"
fi
if [ -n "$branch" ]; then
  git checkout -q -B "$branch" "$head" || nostart "cannot check out $head"
else
  git checkout -q --detach "$head" || nostart "cannot check out $head"
fi
# As in emu import's run, only what the host sent is there: a commit made in a submodule is not.
if [ -d "${sent%/*}/modules" ]; then
  echo "${sent%/*}/objects" >>.git/objects/info/alternates
  find "${sent%/*}/modules" -name shallow -type f -exec cat {} + >.git/emu-shallow
  emu_submodules HEAD .git/emu-shallow 1 || say "warning: a submodule is missing from the clone"
fi
if [ -f "$dir/verify-include" ]; then
  while IFS= read -r -d '' p; do
    if [ -e "$top/$p" ] || [ -L "$top/$p" ]; then
      (cd "$top" && tar -cf - "./$p") | tar -xf - -C "$clone" || nostart "cannot copy the include path $p"
    else
      say "note: the include path $p is not in $top; emu import's run copies the host's"
    fi
  done <"$dir/verify-include"
fi
say "running the host policy's verify command on a clean clone of HEAD $head (uncommitted changes are not in it) with an empty HOME, stopped after ${limit}s: $cmd"
differs
if [ -e "$dir/verify-no-registry" ]; then
  say "note: the command cannot install dependencies in this llm session"
  say "  the session reaches no package registry; emu import's run does"
fi
while IFS= read -r kv; do
  case $kv in *=*) export "${kv?}" ;; *) unset "$kv" ;; esac
done <"$dir/verify-env"
set -m
HOME=$home EMU_VERIFY=1 bash -c "$cmd" </dev/null &
pid=$!
( sleep "$limit"
  : >"$stopped"
  kill -TERM -- "-$pid"
  sleep 10
  kill -KILL -- "-$pid" ) </dev/null >/dev/null 2>&1 &
watch=$!
set +m
wait "$pid"
rc=$?
kill -- "-$watch" 2>/dev/null
kill -KILL -- "-$pid" 2>/dev/null
pid= watch=
if [ -e "$stopped" ]; then
  say "error: stopped at the time limit of ${limit}s on HEAD $head (exit 124; the command's own status was $rc); emu import's run stops it at the same limit"
  rc=124
elif [ "$rc" -eq 0 ]; then
  say "passed (exit 0) on HEAD $head"
else
  say "error: failed (exit $rc) on HEAD $head; a file the command needs that is not committed is not in the clone"
fi
differs
exit "$rc"
`
