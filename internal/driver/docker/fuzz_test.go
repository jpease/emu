package docker

import (
	"strconv"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/workspace"
)

// FuzzParseProbes: ParseProbes returns one run per job whatever the container printed; a job without a "== i rc"
// header takes the container's exit status (1 when that was 0) and no output, and so does every job when a header is
// repeated or names a job past the last.
func FuzzParseProbes(f *testing.F) {
	for _, s := range []string{
		"== 0 0\nabc\n== 1 3\n", "== 5 0\nx\n", "no header\n", "== 0 99999999999999999999\n", "== 0 0\n== 0 1\nz", "",
	} {
		f.Add(s, int8(2), 0)
	}
	f.Fuzz(func(t *testing.T, out string, n int8, rc int) {
		jobs := max(int(n)%17, 0)
		runs := ParseProbes(out, jobs, rc)
		if len(runs) != jobs {
			t.Fatalf("%d runs for %d jobs", len(runs), jobs)
		}
		hasHeader, forged := false, false
		seen := map[int]bool{}
		for _, l := range strings.Split(out, "\n") {
			m := probeHeader.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			hasHeader = true
			i, err := strconv.Atoi(m[1])
			forged = forged || err != nil || i >= jobs || seen[i]
			seen[i] = true
		}
		if hasHeader && !forged {
			return
		}
		lost := rc
		if lost == 0 {
			lost = 1
		}
		want := lost
		if forged {
			want = workspace.ProbeTampered
		}
		for i, r := range runs {
			if r.RC != want || r.Out != "" {
				t.Errorf("run %d = %+v without any header or with a forged one, want rc %d and no output", i, r, want)
			}
		}
	})
}
