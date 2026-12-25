package wsscript

// LoginLinkScript places the login files emu staged for the session (#181) in its HOME, as the agent, before the tool
// starts, on both routes. $1 is the read-only directory the files are delivered in (/emu-login in a container,
// /private/var/emu-login in a macOS guest); each further argument up to "--" is HOME-PATH=NAME: ~/HOME-PATH becomes a
// symlink to $1/NAME when that file exists. A symlink into $1 left by an earlier session is removed first, so a session
// without a staged login has no dangling link. A file or directory in the way (a login the repo's HOME held, refresh
// token included) is removed. Parents are created as needed; the step writes only inside HOME, as the agent, so a
// parent the agent made a symlink leads only where the agent can write anyway. After "--" the rest is the tool's
// command line, run with exec; without "--" the script ends there.
const LoginLinkScript = `
set -u
root=$1
shift
while [ $# -gt 0 ] && [ "$1" != -- ]; do
  p=${1%%=*}
  n=${1#*=}
  shift
  case "$p" in ''|/*|.|..|./*|../*|*/.|*/..|*/./*|*/../*) echo "emu: error: bad login path: $p" >&2; exit 2 ;; esac
  case "$n" in ''|*/*|.|..) echo "emu: error: bad login file: $n" >&2; exit 2 ;; esac
  d=$HOME/$p
  if [ -L "$d" ]; then
    case $(readlink "$d") in "$root"/*) rm -f -- "$d" ;; esac
  fi
  [ -f "$root/$n" ] || continue
  if ! { mkdir -p -- "$(dirname -- "$d")" && rm -rf -- "$d" && ln -s "$root/$n" "$d"; }; then
    echo "emu: error: cannot link ~/$p to the login emu staged" >&2
    exit 1
  fi
done
[ $# -eq 0 ] || shift
[ $# -eq 0 ] || exec "$@"
`
