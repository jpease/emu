package main

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// minP95 is the fewest samples a p95 is printed for; below it the p95 is the max or close to it.
const minP95 = 20

// stats is one key's samples over the analysed runs.
type stats struct {
	key, name string
	depth     int
	starts    []int64 // offset from the root's start of the key's first span, per run
	dur       []int64 // every finished span of the key
	open, err int
	present   int     // runs that have the key
	onPath    int     // runs where it is on the critical path
	self      []int64 // per on-path run: path time charged to the key itself
	incl      []int64 // per on-path run: path time inside the key's spans
	split     []split // per on-path run
	slack     []int64 // every off-path span of the key with a slack
	polls     map[string][]int64
	user, sys []int64
}

type report struct {
	results []*result
	runs    int // analysed runs
	keys    map[string]*stats
	phases  map[string][]int64
}

// loadReport reads trace files and analyses every run in them.
func loadReport(files []string) (*report, error) {
	rep := &report{keys: map[string]*stats{}, phases: map[string][]int64{}}
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			return nil, err
		}
		runs, err := readRuns(fh, filepath.Base(f))
		_ = fh.Close() // read-only; a close error loses nothing
		if err != nil {
			return nil, err
		}
		for _, r := range runs {
			res, err := analyse(r)
			if err != nil {
				return nil, err
			}
			rep.add(res)
		}
	}
	return rep, nil
}

func (rep *report) add(res *result) {
	rep.results = append(rep.results, res)
	if res.skip != "" {
		return
	}
	rep.runs++
	for p, d := range res.phases {
		rep.phases[p] = append(rep.phases[p], d)
	}
	first := map[string]int64{}
	onPath := map[string]bool{}
	self, incl, sp := map[string]int64{}, map[string]int64{}, map[string]split{}
	for _, n := range res.t.nodes {
		k := rep.stat(n)
		if s, ok := first[n.key]; !ok || n.start < s {
			first[n.key] = n.start
		}
		rep.sample(k, n, res)
		if res.path.visited[n] {
			onPath[n.key] = true
			self[n.key] += res.path.self[n]
			incl[n.key] += res.incl[n]
			sp[n.key] = sp[n.key].add(res.split[n])
		}
	}
	for key, s := range first {
		k := rep.keys[key]
		k.present++
		k.starts = append(k.starts, s-res.t.root.start)
	}
	for key := range onPath {
		k := rep.keys[key]
		k.onPath++
		k.self = append(k.self, self[key])
		k.incl = append(k.incl, incl[key])
		k.split = append(k.split, sp[key])
	}
}

func (rep *report) stat(n *node) *stats {
	k := rep.keys[n.key]
	if k == nil {
		k = &stats{key: n.key, name: n.Name, depth: strings.Count(n.key, keySep), polls: map[string][]int64{}}
		rep.keys[n.key] = k
	}
	return k
}

// pollAttrs are the poll fields the report summarises; "window" is ready_hi_ns - ready_lo_ns.
var pollAttrs = []string{"polls", "probe_ns", "sleep_ns", "window"}

func (rep *report) sample(k *stats, n *node, res *result) {
	if n.Error {
		k.err++
	}
	if n.Open {
		k.open++
	} else {
		k.dur = append(k.dur, n.dur())
	}
	if s, ok := res.slack[n]; ok {
		k.slack = append(k.slack, s)
	}
	a := n.Attrs
	if _, ok := a["polls"]; ok {
		for _, f := range pollAttrs[:3] {
			k.polls[f] = append(k.polls[f], a[f])
		}
		if hi, ok := a["ready_hi_ns"]; ok {
			k.polls["window"] = append(k.polls["window"], hi-a["ready_lo_ns"])
		}
	}
	if _, ok := a["user_ns"]; ok {
		k.user, k.sys = append(k.user, a["user_ns"]), append(k.sys, a["sys_ns"])
	}
}

// ordered is the keys as a tree: each key's children after it, by their median start.
func (rep *report) ordered() []*stats {
	kids := map[string][]*stats{}
	var roots []*stats
	for _, k := range rep.keys {
		if i := strings.LastIndex(k.key, keySep); i >= 0 {
			kids[k.key[:i]] = append(kids[k.key[:i]], k)
		} else {
			roots = append(roots, k)
		}
	}
	byStart := func(s []*stats) {
		sort.Slice(s, func(i, j int) bool {
			a, b := quantile(s[i].starts, 50), quantile(s[j].starts, 50)
			if a != b {
				return a < b
			}
			return s[i].key < s[j].key
		})
	}
	var out []*stats
	var visit func([]*stats)
	visit = func(s []*stats) {
		byStart(s)
		for _, k := range s {
			out = append(out, k)
			visit(kids[k.key])
		}
	}
	visit(roots)
	return out
}

// quantile is the nearest-rank p-th percentile of v; 0 for no samples.
func quantile(v []int64, p float64) int64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	slices.Sort(s)
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	return s[min(max(i, 0), len(s)-1)]
}

// dist formats p50, p90, p95 (only with minP95 samples) and max of v in ms.
func dist(v []int64) []string {
	if len(v) == 0 {
		return []string{"-", "-", "-", "-"}
	}
	p95 := "-"
	if len(v) >= minP95 {
		p95 = msCell(quantile(v, 95))
	}
	return []string{msCell(quantile(v, 50)), msCell(quantile(v, 90)), p95, msCell(slices.Max(v))}
}

func msCell(ns int64) string { return fmt.Sprintf("%.1f", float64(ns)/1e6) }

func p50Cell(v []int64) string {
	if len(v) == 0 {
		return "-"
	}
	return msCell(quantile(v, 50))
}

// table prints rows with the first column left-aligned and the rest right-aligned.
type table struct{ rows [][]string }

func (t *table) add(cells ...string) { t.rows = append(t.rows, cells) }

func (t *table) print(w *bytes.Buffer) {
	var width []int
	for _, r := range t.rows {
		for i, c := range r {
			if i == len(width) {
				width = append(width, 0)
			}
			width[i] = max(width[i], len(c))
		}
	}
	for _, r := range t.rows {
		var b strings.Builder
		for i, c := range r {
			if i == 0 {
				fmt.Fprintf(&b, "%-*s", width[i], c)
			} else {
				fmt.Fprintf(&b, "  %*s", width[i], c)
			}
		}
		w.WriteString(strings.TrimRight(b.String(), " ") + "\n")
	}
}

func indent(k *stats) string { return strings.Repeat("  ", k.depth) + k.name }

// relKey is k's key without the root's name: its ancestors under the root, then its name.
func relKey(k *stats) string {
	if _, rest, ok := strings.Cut(k.key, keySep); ok {
		return rest
	}
	return k.key
}
