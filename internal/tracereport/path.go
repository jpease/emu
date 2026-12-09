package main

import (
	"fmt"
	"sort"
)

// The span the report analyses: a session run's start phase. A run without one (a trace of another command) is
// analysed from its root, emu.run.
const (
	startName = "session.start"
	rootName  = "emu.run"
)

// keySep joins the names of a span's ancestors into its key; names never hold it (their alphabet has no '>').
const keySep = " > "

// node is a span in its run's tree.
type node struct {
	*span
	parent *node
	kids   []*node // latest end first; at equal ends, earliest start first
	start  int64   // Start, raised to the parent's start: a span placed on another clock can start before its parent
	key    string  // the names from the analysed root down to this span; "" outside its subtree
}

func (n *node) dur() int64 { return n.End - n.start }

// under reports whether n is root or one of its descendants.
func (n *node) under(root *node) bool {
	for ; n != nil; n = n.parent {
		if n == root {
			return true
		}
	}
	return false
}

// tree is a run's spans, linked to their parents, with the analysed root's subtree keyed.
type tree struct {
	root  *node
	byID  map[int64]*node
	nodes []*node // the root's subtree, each parent before its children
}

// buildTree links a run's spans. The root is nil when the run has neither a session.start nor an emu.run line.
func buildTree(r *run) (*tree, error) {
	t := &tree{byID: make(map[int64]*node, len(r.spans))}
	for _, s := range r.spans {
		if t.byID[s.ID] != nil {
			return nil, fmt.Errorf("%s: span id %d appears twice (two emu processes traced to one file at once?)", r.source, s.ID)
		}
		t.byID[s.ID] = &node{span: s}
	}
	var start, root *node
	for _, s := range r.spans {
		n := t.byID[s.ID]
		if p := t.byID[s.Parent]; p != nil && s.Parent != 0 {
			n.parent = p
			p.kids = append(p.kids, n)
		}
		switch {
		case s.Name == startName && start == nil:
			start = n
		case s.Name == rootName && s.Parent == 0:
			root = n
		}
	}
	if start != nil {
		root = start
	}
	for _, n := range t.byID {
		sort.Slice(n.kids, func(i, j int) bool {
			a, b := n.kids[i], n.kids[j]
			if a.End != b.End {
				return a.End > b.End
			}
			return a.Start < b.Start
		})
	}
	if root != nil {
		t.root = root
		t.key(root, root.Start, root.Name)
	}
	return t, nil
}

// key keys n and its subtree and raises their starts to their parents'.
func (t *tree) key(n *node, floor int64, key string) {
	n.key, n.start = key, max(n.Start, floor)
	t.nodes = append(t.nodes, n)
	for _, k := range n.kids {
		t.key(k, n.start, key+keySep+k.Name)
	}
}

// walk is a critical path through a subtree, found by walking back from its root's end. At each span the cursor
// moves to the child that finished last before it, which the walk enters; time between that child's end and the
// cursor is charged to the span itself. waits_on overrides that choice: a span entered while a span it waits on was
// still running is charged only from that span's end, and the walk continues in the span it waited on instead of in
// the sibling that finished last before it. The cursor never moves forward, so the charged intervals are
// disjoint and sum to the root's length.
type walk struct {
	t       *tree
	root    *node
	visited map[*node]bool  // the spans on the path
	order   []*node         // in the order the walk entered them
	hi, lo  map[*node]int64 // the window of each span the path passes through
	jump    map[*node]*node // the span a span waited on, where the walk continues after it
	next    map[*node]int   // index of a span's first child not yet ruled out (ended after the cursor)
	self    map[*node]int64 // path time charged to a span and not to any of its children
}

func criticalPath(t *tree, root *node) *walk {
	w := &walk{t: t, root: root, visited: map[*node]bool{}, hi: map[*node]int64{}, lo: map[*node]int64{},
		jump: map[*node]*node{}, next: map[*node]int{}, self: map[*node]int64{}}
	cur, at := root, root.End
	w.enter(root, at, root.start)
	for {
		if c := w.pick(cur, at); c != nil {
			w.charge(cur, at-c.End)
			at = c.End
			w.enter(c, at, w.lo[cur])
			cur = c
			continue
		}
		w.charge(cur, at-w.lo[cur])
		at = min(at, w.lo[cur])
		if x := w.jump[cur]; x != nil && !w.visited[x] {
			at = min(at, x.End)
			w.enter(x, at, x.start)
			cur = x
			continue
		}
		if cur == root {
			return w
		}
		p := cur.parent
		if !w.visited[p] { // reached through a waits_on jump into its subtree
			w.enter(p, at, p.start)
		}
		cur = p
	}
}

func (w *walk) charge(n *node, d int64) {
	if d > 0 {
		w.self[n] += d
	}
}

// enter puts n on the path with the cursor at hi. floor is the lowest time its parent's window reaches.
func (w *walk) enter(n *node, hi, floor int64) {
	w.visited[n] = true
	w.order = append(w.order, n)
	w.hi[n] = hi
	lo := min(max(n.start, floor), hi)
	if x := w.dependency(n, lo); x != nil {
		lo = min(x.End, hi)
		w.jump[n] = x
	}
	w.lo[n] = lo
}

// dependency is the span of n's waits_on, inside the walk's subtree and not yet on the path, that ended last after
// lo: n could not finish before it, so the path goes through it rather than through n's earlier time.
func (w *walk) dependency(n *node, lo int64) *node {
	var dep *node
	for _, id := range n.WaitsOn {
		x := w.t.byID[id]
		if x == nil || w.visited[x] || !x.under(w.root) || x.under(n) || n.under(x) || x.End <= lo {
			continue
		}
		if dep == nil || x.End > dep.End {
			dep = x
		}
	}
	return dep
}

// pick is the child of p the walk enters next with the cursor at at: the one not yet on the path that ended last at
// or before at, and after p's window starts.
func (w *walk) pick(p *node, at int64) *node {
	i := w.next[p]
	for i < len(p.kids) && p.kids[i].End > at {
		i++
	}
	w.next[p] = i
	for _, c := range p.kids[i:] {
		if c.End <= w.lo[p] {
			return nil
		}
		if !w.visited[c] {
			return c
		}
	}
	return nil
}

// slackOf is how much later c, a child of a span on the path but not on it, could end before the walk would enter
// it: up to the end of the first sibling on the path that ends at or after it, or to the low end of its parent's
// window when none does. ok is false when c ends after the path's time in its parent (a proc.exit or another span
// that outlasts its parent's step), where slack has no meaning.
func (w *walk) slackOf(c *node) (slack int64, ok bool) {
	p := c.parent
	if c.End > w.hi[p] {
		return 0, false
	}
	ref := w.lo[p]
	for _, s := range p.kids { // latest end first, so the last match ends soonest
		if w.visited[s] && s.End >= c.End {
			ref = s.End
		}
	}
	return max(0, ref-c.End), true
}
