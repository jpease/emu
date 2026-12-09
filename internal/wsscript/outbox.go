package wsscript

import (
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/ghctx"
)

// OutboxScript writes the outbox's drafts to stdout as a tar: the regular *.md files directly in it, at most
// ghctx.MaxDraftBytes each and ghctx.MaxDrafts in all, never following a symlink. It reads the HOME volume mounted at
// /h, where the docker driver's helper container mounts it. It prints how many other *.md entries it left out on
// stderr (OutboxSkipped). head -c bounds the archive even if a running session grows a file meanwhile; the host parses
// what arrives and refuses anything but plain names and regular files.
func OutboxScript() string {
	return `
set -euo pipefail
d=/h/` + strings.TrimPrefix(ghctx.OutboxDir, "/home/agent/") + `
if [ -L "$d" ] || [ ! -d "$d" ]; then echo "emu-outbox-skipped 0" >&2; exit 0; fi
cd "$d"
mapfile -d '' ok < <(find -P . -mindepth 1 -maxdepth 1 -type f -name '*.md' -size -` + strconv.Itoa(ghctx.MaxDraftBytes+1) + `c -print0 | head -z -n ` + strconv.Itoa(ghctx.MaxDrafts) + `)
mapfile -d '' all < <(find -P . -mindepth 1 -maxdepth 1 -name '*.md' -print0)
echo "emu-outbox-skipped $(( ${#all[@]} - ${#ok[@]} ))" >&2
[ ${#ok[@]} -eq 0 ] || printf '%s\0' "${ok[@]}" | tar --null --no-recursion -T - -cf - | head -c ` + strconv.Itoa(2*ghctx.MaxDrafts*ghctx.MaxDraftBytes) + `
`
}

// OutboxSkipped reads OutboxScript's count line from its stderr.
func OutboxSkipped(stderr string) (int, bool) {
	for l := range strings.SplitSeq(stderr, "\n") {
		if v, ok := strings.CutPrefix(l, "emu-outbox-skipped "); ok {
			n, err := strconv.Atoi(v)
			return n, err == nil && n >= 0
		}
	}
	return 0, false
}

// HandoffScript writes the handoff note to stdout: the first ghctx.MaxHandoffBytes+1 bytes of ~/emu-handoff.md when
// it is a regular file directly in HOME (never a symlink), and nothing when there is none, so the host sees a note
// over the limit and cuts it. It reads the HOME volume mounted at /h, as OutboxScript does.
func HandoffScript() string {
	return `
set -euo pipefail
cd /h
find -P . -mindepth 1 -maxdepth 1 -type f -name '` + ghctx.HandoffName + `' -exec head -c ` + strconv.Itoa(ghctx.MaxHandoffBytes+1) + ` {} \;
`
}
