package vm

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/siblings"
	"github.com/jpease/emu/internal/sys"
)

// The store's siblings files.
const (
	siblingsTar  = "siblings.tar"     // pending: the copies, named "<index>/<path>" (siblings.Seed)
	siblingsList = "siblings"         // pending: the guest paths of the copies, one per line; present when a refresh is due
	siblingsDone = "siblings.applied" // the guest paths the last refresh installed (the host's record)
)

// guestHomeReserved are the top-level names in the agent's home that are emu's or the system's; a sibling never
// lands on or below one. Dot names (shell startup files, ssh, tool state) are refused too.
var guestHomeReserved = []string{"Library", "Desktop", "Documents", "Downloads", "emu-outbox", "emu-handoff.md"}

// siblingRefusal is why a sibling cannot be installed at the guest path p, or "". It is installed as root, read-only,
// below the layout's users (beside the agent's home or in it); never on the agent's startup files, workspace or emu's
// files.
func (l layout) siblingRefusal(p string) string {
	rest, ok := strings.CutPrefix(p, l.users+"/")
	if !ok || rest == "" {
		return "a guest sibling lands below " + l.users + " (the repo's root sits at " + l.repo + ", so ../../NAME is " + l.home + "/NAME and ../../../NAME is " + l.users + "/NAME)"
	}
	user, inside, _ := strings.Cut(rest, "/")
	if user == "Shared" && !l.linux {
		return l.users + "/Shared is writable by every account"
	}
	if user != agentUser {
		return ""
	}
	if inside == "" {
		return "it is the agent's home"
	}
	top, _, _ := strings.Cut(inside, "/")
	if strings.EqualFold(top, "work") {
		// ~/work is the agent's workspace: only ~/work/NAME, directly beside the repo, is open (D-184), unless emu
		// uses NAME there.
		name, ok := siblings.WorkChild(p, l.work)
		if !ok {
			return "only ~/work/NAME, directly beside the repo, is open in ~/work (use ../NAME)"
		}
		return siblings.WorkRefusal(name)
	}
	if strings.HasPrefix(top, ".") {
		return "~/" + top + " is the agent's own"
	}
	for _, r := range guestHomeReserved {
		if strings.EqualFold(top, r) {
			return "~/" + top + " is the agent's own or emu's"
		}
	}
	return ""
}

// siblingPaths are where rels land in the guest.
func (l layout) siblingPaths(rels []string) ([]string, error) {
	return siblings.SessionPaths(l.repo, rels, l.siblingRefusal)
}

// siblingsScript runs as root, through the guest admin's sudo: its arguments are the paths to install, "--" and the
// paths the last refresh installed; the tar on stdin holds the copies as "<index>/...". Each path is walked one
// component at a time from /Users with cd -P: a component that is a symlink, or that lies below the agent's home and
// is not owned by root, stops the refresh with the path named (the agent owns its home and can swap anything it owns
// for a link before the refresh). Missing parents are created as root. Every named path is then deleted and each copy
// moved to its leaf owned by root and read-only (a=rX drops every write and set-id bit), relative to that directory,
// so nothing is deleted or written through a link. The agent can still hide a copy by renaming a parent it owns; the
// next refresh puts it back. The one agent-owned component it accepts is ~/work, for a copy directly in it
// (~/work/NAME, beside the repo).
func (l layout) siblingsScript() string {
	return strings.NewReplacer("@USERS@", l.users, "@VARDIR@", l.varDir, "@CHOWN@", l.chown+" -R root:"+l.rootGroup).
		Replace(siblingsTemplate)
}

// siblingsTemplate is siblingsScript with the layout's accounts' homes, root install directory and chown as
// placeholders.
const siblingsTemplate = `set -eo pipefail
umask 022
set -f
users=@USERS@
rootuid=0
new=(); prev=()
while [ $# -gt 0 ] && [ "$1" != -- ]; do new+=("$1"); shift; done
[ $# -eq 0 ] || shift
while [ $# -gt 0 ]; do prev+=("$1"); shift; done
bad() { echo "emu: error: siblings path $p: $1" >&2; exit 2; }
for p in "${new[@]}" "${prev[@]}"; do
  case "$p" in
    "$users"/?*) ;;
    *) bad "not below $users" ;;
  esac
  case "$p" in
    */../*|*/..|*/./*|*/.|*//*|"$users"/agent|"$users"/Shared|"$users"/Shared/*) bad "not a sibling path" ;;
    "$users"/agent/work|"$users"/agent/work/*/*) bad "only ~/work/NAME is a sibling path" ;;
  esac
done
cd -P -- "$users"
users=$PWD
agent=$users/agent
# walk p's parent from $users without following a link; leaves the cwd there and $leaf set. With $1 = 0 a missing
# component returns 1 (nothing to delete); with 1 it is created.
walk() {
  local dir=${p%/*} c uid
  leaf=${p##*/}
  cd -P -- "$users"
  dir=${dir#"$users"}
  dir=${dir#/}
  local IFS=/
  for c in $dir; do
    if [ -L "$c" ]; then bad "$c is a symbolic link"; fi
    if [ ! -e "$c" ]; then
      if [ "$1" = 0 ]; then return 1; fi
      /bin/mkdir -- "$c"
    fi
    if [ ! -d "$c" ]; then bad "$c is not a directory"; fi
    case "$PWD" in
      "$agent"|"$agent"/*)
        IFS=" " read -r _ _ uid _ <<<"$(/bin/ls -ldn -- "$c")"
        # ~/work is the agent's own workspace; the leaf in it is a root-owned copy
        if [ "$uid" != "$rootuid" ] && [ "$PWD/$c" != "$agent/work" ]; then bad "$c is not owned by root"; fi ;;
    esac
    cd -P -- "$c"
  done
}
for p in "${prev[@]}" "${new[@]}"; do
  if walk 0; then /bin/rm -rf -- "./$leaf"; fi
done
[ ${#new[@]} -gt 0 ] || exit 0
stage=$(/usr/bin/mktemp -d @VARDIR@/emu-siblings.XXXXXX)
trap '/bin/rm -rf "$stage"' EXIT
/usr/bin/tar -xf - -C "$stage" --no-same-owner
i=0
for p in "${new[@]}"; do
  /bin/mkdir -p "$stage/$i"
  @CHOWN@ "$stage/$i"
  /bin/chmod -R a=rX "$stage/$i"
  walk 1
  if [ -e "./$leaf" ] || [ -L "./$leaf" ]; then bad "$leaf appeared after it was deleted"; fi
  /bin/mv -- "$stage/$i" "./$leaf"
  i=$((i + 1))
done`

// siblingsCommand installs the tar on stdin at paths and deletes prev. It runs as the guest admin, the only
// account with sudo.
func (l layout) siblingsCommand(paths, prev []string) string {
	words := append([]string{"/usr/bin/sudo", "-n", "/bin/bash", "-c", l.siblingsScript(), "emu"}, paths...)
	return remoteCommand(append(append(words, "--"), prev...)...)
}

// readSiblingRecord reads the host's record of the guest paths the last refresh installed. A line that is not a path
// a refresh could have installed is dropped: a record emu did not write must never name what the guest deletes.
func (l layout) readSiblingRecord(file string) ([]string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		if line != "" && path.Clean(line) == line && l.siblingRefusal(line) == "" {
			out = append(out, line)
		}
	}
	return out, nil
}

func writeSiblingRecord(file string, paths []string) error {
	if len(paths) == 0 {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return config.WriteAtomic(file, []byte(strings.Join(paths, "\n")+"\n"), 0o600)
}

// queueSiblings stages the siblings refresh for the session's start, replacing any staged before: the copies' tar
// and their guest paths. A repo with no siblings now and none in the guest's record queues nothing.
func (l layout) queueSiblings(w wsDir, plan siblings.Plan) error {
	paths, err := l.siblingPaths(plan.Rels)
	if err != nil {
		return err
	}
	for _, f := range []string{siblingsTar, siblingsList} {
		if err := os.Remove(w.pending(f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	prev, err := l.readSiblingRecord(w.path(siblingsDone))
	if err != nil {
		return err
	}
	if plan.Empty() && len(prev) == 0 {
		return nil
	}
	if !plan.Empty() {
		sys.Info("copying siblings read-only into the guest at the session's start: %s", strings.Join(plan.Rels, " "))
		if err := writeSiblingTar(w.pending(siblingsTar), plan); err != nil {
			return sys.Errorf("siblings copy failed: %v", err)
		}
	}
	return config.WriteAtomic(w.pending(siblingsList), []byte(strings.Join(append(paths, ""), "\n")), 0o600)
}

func writeSiblingTar(file string, plan siblings.Plan) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := plan.Seed.WriteTar(f); err != nil {
		_ = f.Close()
		_ = os.Remove(file)
		return err
	}
	return f.Close()
}

// refreshSiblings applies the queued refresh in the guest as root and records what it installed.
func (s *session) refreshSiblings(ctx context.Context) error {
	w := s.w
	if !w.has(w.pending(siblingsList)) {
		return nil
	}
	b, err := os.ReadFile(w.pending(siblingsList))
	if err != nil {
		return err
	}
	var paths []string
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" {
			if s.lay().siblingRefusal(l) != "" || path.Clean(l) != l {
				return sys.Errorf("the queued siblings list names %q, which is not a sibling path", l)
			}
			paths = append(paths, l)
		}
	}
	prev, err := s.lay().readSiblingRecord(w.path(siblingsDone))
	if err != nil {
		return err
	}
	admin, err := s.d.admin()
	if err != nil {
		return err
	}
	in := io.Reader(strings.NewReader(""))
	if tar := w.pending(siblingsTar); len(paths) > 0 && w.has(tar) {
		f, err := os.Open(tar)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		in = f
	}
	if err := s.push.ssh(ctx, admin, s.lay().siblingsCommand(paths, prev), cmdIO{stdin: in}); err != nil {
		return sys.Errorf("the siblings refresh failed in the guest: %v", err)
	}
	return writeSiblingRecord(w.path(siblingsDone), paths)
}
