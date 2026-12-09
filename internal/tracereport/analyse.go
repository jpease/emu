package main

import (
	"fmt"
	"sort"
)

// maxUntraced is the share of session.start that may be untraced before a run fails the coverage check.
const maxUntraced = 0.05

// The phases of a session run reported beside session.start; the path analysis stops at session.start's end.
var laterPhases = []string{"session.run", "session.end"}

// split divides path time by what the span was doing: on-CPU (a child's user and system time), probing and sleeping
// (a poll's), queued (a queue span), and other (a child's off-CPU time, or emu's own work, whose CPU time is not
// measured per span).
type split struct{ cpu, probe, sleep, queue, other int64 }

func (s split) add(o split) split {
	return split{s.cpu + o.cpu, s.probe + o.probe, s.sleep + o.sleep, s.queue + o.queue, s.other + o.other}
}

// result is one run analysed.
type result struct {
	source   string
	skip     string // why the run is left out of the distributions; "" when it is in
	failed   bool   // coverage check failed (skip says where)
	t        *tree
	untraced int64
	holder   *node // the span holding the largest untraced gap
	gap      int64 // that gap
	phases   map[string]int64
	path     *walk
	incl     map[*node]int64 // path time inside each span on the path
	split    map[*node]split // its self time on the path, split
	slack    map[*node]int64 // each off-path span's slack, where it has one
	covered  map[*node]int64 // time inside each span covered by its children
}

func analyse(r *run) (*result, error) {
	t, err := buildTree(r)
	if err != nil {
		return nil, err
	}
	res := &result{source: r.source, t: t, phases: map[string]int64{}}
	for _, s := range r.spans {
		for _, p := range append([]string{startName}, laterPhases...) {
			if s.Name == p && !s.Open {
				res.phases[p] = s.End - s.Start
			}
		}
	}
	switch root := t.root; {
	case root == nil:
		res.skip = "no session.start or emu.run line"
		return res, nil
	case root.Open:
		res.skip = root.Name + " did not end"
		return res, nil
	case root.Error:
		res.skip = root.Name + " failed"
		return res, nil
	}
	res.coverage()
	res.path = criticalPath(t, t.root)
	res.slack = map[*node]int64{}
	res.slacks(res.path, 0)
	res.attribute()
	return res, nil
}

// coverage sums the untraced time under the root: in the root and in every span with children, the time no child
// covers. Only emu's own work can be untraced, so a poll, queue or child-process span holds none: a poll's sleep is
// its sleep_ns, and a process's lifetime is its own (a tunnel's ssh child spawns it and its window is the wait for
// the first traffic, which the step that waits_on it covers). A proc.exit child (the lifetime of a process its step
// left running) is not a step of its parent and neither covers time nor makes its parent a span with children.
// Above maxUntraced of the root's length the run fails and names the span with the largest gap.
func (res *result) coverage() {
	res.covered = map[*node]int64{}
	for _, n := range res.t.nodes {
		c, steps := covered(n)
		res.covered[n] = c
		if n != res.t.root && (!steps || n.Kind != kindWork) {
			continue
		}
		g := n.dur() - c
		res.untraced += g
		if res.holder == nil || g > res.gap {
			res.holder, res.gap = n, g
		}
	}
	if d := res.t.root.dur(); d > 0 && float64(res.untraced) > maxUntraced*float64(d) {
		res.failed = true
		res.skip = fmt.Sprintf("untraced %.1f%% of %s; the largest gap, %s, is in %s",
			pct(res.untraced, d), res.t.root.Name, ms(res.gap), res.holder.key)
	}
}

// kindWork is the kind of a span of emu's own work, the only kind whose uncovered time is untraced.
const kindWork = "work"

// procExit is the span of a process's lifetime, which can outlast the step that started it.
const procExit = "proc.exit"

// covered is the time of n's window that the union of its children's spans (but proc.exit) covers, and whether it
// has such children.
func covered(n *node) (sum int64, steps bool) {
	type iv struct{ lo, hi int64 }
	ivs := make([]iv, 0, len(n.kids))
	for _, k := range n.kids {
		if k.Name == procExit {
			continue
		}
		steps = true
		lo, hi := max(k.start, n.start), min(k.End, n.End)
		if hi > lo {
			ivs = append(ivs, iv{lo, hi})
		}
	}
	sort.Slice(ivs, func(i, j int) bool { return ivs[i].lo < ivs[j].lo })
	end := n.start
	for _, v := range ivs {
		lo := max(v.lo, end)
		if v.hi > lo {
			sum += v.hi - lo
			end = v.hi
		}
	}
	return sum, steps
}

// slacks records the slack of each child of a span on w's path that is not on it, plus base, and recurses into
// each such child's own critical path with its slack as the new base.
func (res *result) slacks(w *walk, base int64) {
	for _, p := range w.order {
		for _, c := range p.kids {
			if w.visited[c] {
				continue
			}
			s, ok := w.slackOf(c)
			if !ok {
				continue
			}
			res.slack[c] = base + s
			if len(c.kids) > 0 {
				res.slacks(criticalPath(res.t, c), base+s)
			}
		}
	}
}

// attribute adds each span's path time to it and its ancestors and splits its self time.
func (res *result) attribute() {
	res.incl, res.split = map[*node]int64{}, map[*node]split{}
	for n, d := range res.path.self {
		res.split[n] = res.splitSelf(n, d)
		for a := n; a != nil; a = a.parent {
			res.incl[a] += d
			if a == res.t.root {
				break
			}
		}
	}
	for _, n := range res.path.order {
		if _, ok := res.incl[n]; !ok {
			res.incl[n] = 0 // on the path for no time (an instant)
		}
	}
}

// splitSelf splits d, path time charged to n itself, in the proportions of n's own time (its time outside its
// children): a child's CPU time, a poll's probing (less what its child spans cover) and sleeping, a queue's wait.
func (res *result) splitSelf(n *node, d int64) split {
	own := float64(n.dur() - res.covered[n])
	share := func(v int64) int64 {
		if own <= 0 || v <= 0 {
			return 0
		}
		return min(d, int64(float64(v)*float64(d)/own))
	}
	var s split
	switch n.Kind {
	case "child":
		s.cpu = share(n.Attrs["user_ns"] + n.Attrs["sys_ns"])
	case "poll":
		s.probe = share(n.Attrs["probe_ns"] - res.covered[n])
		s.sleep = min(d-s.probe, share(n.Attrs["sleep_ns"]))
	case "queue":
		s.queue = d
	}
	s.other = d - s.cpu - s.probe - s.sleep - s.queue
	return s
}

func pct(part, whole int64) float64 { return 100 * float64(part) / float64(whole) }

func ms(ns int64) string { return fmt.Sprintf("%.1f ms", float64(ns)/1e6) }
