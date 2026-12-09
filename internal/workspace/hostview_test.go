package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/repo"
)

func oid(n int) string { return fmt.Sprintf("%040x", n) }

// fakeHostGit answers the git calls of ReadHostView and lackingOn from a host of history (newest first) and the
// commits its refs reach, and logs each call.
type fakeHostGit struct {
	tips    []string
	history []string
	reached map[string]bool // commits a ref reaches, by id
	calls   []string
}

func (f *fakeHostGit) run(_ context.Context, stdin string, args ...string) (string, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	lines := func(in string) []string { return strings.Fields(in) }
	switch args[0] {
	case "rev-parse":
		if len(f.history) == 0 {
			return "", errors.New("unborn HEAD")
		}
		return f.history[0] + "\n", nil
	case "for-each-ref":
		if strings.Contains(strings.Join(args, " "), "%(tree)") {
			return "tree1\n", nil
		}
		return strings.Join(f.tips, "\n") + "\n", nil
	case "rev-list":
		switch args[1] {
		default:
			n := len(f.history)
			var max int
			if _, err := fmt.Sscanf(args[1], "--max-count=%d", &max); err != nil {
				return "", errors.New("rev-list without --max-count")
			}
			return strings.Join(f.history[:min(n, max)], "\n") + "\n", nil
		case "-n1":
			if !slices.Contains(f.history, args[2]) {
				return "", errors.New("bad object")
			}
			if f.reached[args[2]] {
				return "", nil
			}
			return args[2] + "\n", nil
		case "--stdin":
			var out []string
			for _, c := range lines(stdin) {
				if !f.reached[c] {
					out = append(out, c)
				}
			}
			return strings.Join(out, "\n") + "\n", nil
		}
	case "cat-file":
		var out []string
		for _, c := range lines(stdin) {
			typ := "missing"
			if slices.Contains(f.history, c) {
				typ = "commit"
			}
			out = append(out, c+" "+typ)
		}
		return strings.Join(out, "\n") + "\n", nil
	}
	return "", fmt.Errorf("unexpected git %v", args)
}

// ReadHostView never lists the whole history, however long it is, and adds the recorded host head as a have only
// while the host still reaches it.
func TestReadHostViewBoundsTheHistoryRead(t *testing.T) {
	f := &fakeHostGit{tips: []string{oid(1_000_000)}, reached: map[string]bool{}}
	for i := 3 * recentCommits; i > 0; i-- {
		f.history = append(f.history, oid(i))
		f.reached[oid(i)] = true
	}
	_, hv, err := ReadHostView(context.Background(), f.run, repo.Slug{S: "s"}, []string{"refs/agent/s/emu-wip-export"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := 1 + 15; len(hv) != want { // the tip and the samples (HEAD is the first) at depth 1, 2, 4 ... 2^14
		t.Errorf("%d haves, want %d (%v)", len(hv), want, hv)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "rev-list") && !strings.Contains(c, "-n1") && !strings.Contains(c, "--max-count=") {
			t.Errorf("unbounded %q", c)
		}
	}

	head := oid(5) // deep in the history, beyond the sampled window
	_, hv, err = ReadHostView(context.Background(), f.run, repo.Slug{S: "s"}, nil, head)
	if err != nil || !slices.Contains(hv, head) {
		t.Errorf("haves %v, err %v; want the host head, which the host reaches", hv, err)
	}
	f.reached[head] = false // history rewritten: the host no longer reaches it
	if _, hv, _ = ReadHostView(context.Background(), f.run, repo.Slug{S: "s"}, nil, head); slices.Contains(hv, head) {
		t.Errorf("haves %v hold a host head no ref reaches", hv)
	}
	if _, hv, _ = ReadHostView(context.Background(), f.run, repo.Slug{S: "s"}, nil, oid(7_000_000)); len(hv) != 16 {
		t.Errorf("an object the host lacks changed the haves: %v", hv)
	}
}

// The commits a probe lists count as work unless a ref or HEAD of the host reaches them; one the host lacks, or that
// is no commit there, counts without a walk.
func TestLackingOn(t *testing.T) {
	f := &fakeHostGit{history: []string{oid(3), oid(2), oid(1)}, reached: map[string]bool{oid(1): true, oid(2): true}}
	got, err := lackingOn(context.Background(), f.run, []string{oid(1), oid(2), oid(3), oid(99)})
	if err != nil || got != 2 { // oid(3) is unreached, oid(99) is missing
		t.Errorf("lacking = %d, %v; want 2", got, err)
	}
	if len(f.calls) != 2 {
		t.Errorf("git ran %d times (%q), want one cat-file and one rev-list", len(f.calls), f.calls)
	}
	f = &fakeHostGit{}
	if got, err := lackingOn(context.Background(), f.run, []string{oid(1)}); err != nil || got != 1 || len(f.calls) != 1 {
		t.Errorf("a commit the host lacks: %d, %v after %q; want 1 with no walk", got, err, f.calls)
	}
}
