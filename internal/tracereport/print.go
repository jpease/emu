package main

import (
	"bytes"
	"fmt"
	"io"
)

// write prints the report: the runs, the phases, the critical path, every span, the polls and the child processes.
// Times are ms. It names trace files by base name only and holds no path.
func (rep *report) write(out io.Writer) error {
	var w bytes.Buffer
	fmt.Fprintf(&w, "%d of %d runs analysed\n\n", rep.runs, len(rep.results))
	rep.writeRuns(&w)
	if rep.runs > 0 {
		rep.writePhases(&w)
		keys := rep.ordered()
		rep.writePath(&w, keys)
		rep.writeSpans(&w, keys)
		rep.writePolls(&w, keys)
		rep.writeChildren(&w, keys)
	}
	_, err := out.Write(w.Bytes())
	return err
}

func (rep *report) writeRuns(w *bytes.Buffer) {
	t := &table{}
	t.add("run", "start", "run", "end", "untraced", "%", "")
	for _, res := range rep.results {
		cells := []string{res.source}
		for _, p := range append([]string{startName}, laterPhases...) {
			cells = append(cells, phaseCell(res.phases, p))
		}
		untraced, share := "-", "-"
		if res.t.root != nil && !res.t.root.Open {
			untraced, share = msCell(res.untraced), fmt.Sprintf("%.2f", pct(res.untraced, max(res.t.root.dur(), 1)))
		}
		status := res.skip
		if res.failed {
			status = "FAILED: " + status
		}
		t.add(append(cells, untraced, share, status)...)
	}
	t.print(w)
	fmt.Fprintln(w)
}

func phaseCell(phases map[string]int64, p string) string {
	if d, ok := phases[p]; ok {
		return msCell(d)
	}
	return "-"
}

func (rep *report) writePhases(w *bytes.Buffer) {
	t := &table{}
	t.add("phase", "n", "p50", "p90", "p95", "max")
	for _, p := range append([]string{startName}, laterPhases...) {
		v := rep.phases[p]
		if len(v) > 0 {
			t.add(append([]string{p, fmt.Sprint(len(v))}, dist(v)...)...)
		}
	}
	t.print(w)
	fmt.Fprintln(w)
}

// writePath prints the spans on the critical path: in how many runs each is on it, the path time charged to it
// (self: not under one of its children on the path) and inside it (incl), and the medians of its self time split.
func (rep *report) writePath(w *bytes.Buffer, keys []*stats) {
	fmt.Fprintln(w, "critical path (self: path time in the span and in none of its children on the path)")
	t := &table{}
	t.add("span", "on path", "self p50", "p90", "p95", "max", "incl p50", "cpu", "probe", "sleep", "queue", "other")
	for _, k := range keys {
		if k.onPath == 0 {
			continue
		}
		cells := append([]string{indent(k), fmt.Sprintf("%d/%d", k.onPath, rep.runs)}, dist(k.self)...)
		cells = append(cells, p50Cell(k.incl))
		for _, f := range []func(split) int64{
			func(s split) int64 { return s.cpu }, func(s split) int64 { return s.probe },
			func(s split) int64 { return s.sleep }, func(s split) int64 { return s.queue },
			func(s split) int64 { return s.other },
		} {
			v := make([]int64, len(k.split))
			for i, s := range k.split {
				v[i] = f(s)
			}
			cells = append(cells, p50Cell(v))
		}
		t.add(cells...)
	}
	t.print(w)
	fmt.Fprintln(w)
}

// writeSpans prints every span: its duration over the finished ones, its open and failed counts apart, how often it
// is on the critical path, and its slack where it is off it.
func (rep *report) writeSpans(w *bytes.Buffer, keys []*stats) {
	fmt.Fprintln(w, "spans (open spans are counted apart and left out of the durations)")
	t := &table{}
	t.add("span", "n", "open", "error", "p50", "p90", "p95", "max", "on path", "slack min", "slack p50")
	for _, k := range keys {
		cells := []string{indent(k), fmt.Sprint(len(k.dur) + k.open), fmt.Sprint(k.open), fmt.Sprint(k.err)}
		cells = append(cells, dist(k.dur)...)
		slackMin := "-"
		if len(k.slack) > 0 {
			slackMin = msCell(quantile(k.slack, 0))
		}
		t.add(append(cells, fmt.Sprintf("%d/%d", k.onPath, rep.runs), slackMin, p50Cell(k.slack))...)
	}
	t.print(w)
	fmt.Fprintln(w)
}

// writePolls prints the polls and queues: probes made, time probing and sleeping, and the width of the window in
// which the target became ready (the time a poll can lose to its interval).
func (rep *report) writePolls(w *bytes.Buffer, keys []*stats) {
	t := &table{}
	t.add("poll", "n", "polls p50", "max", "probe p50", "sleep p50", "ready window p50", "max")
	for _, k := range keys {
		p := k.polls
		if len(p["polls"]) == 0 {
			continue
		}
		window := []string{"-", "-"}
		if v := p["window"]; len(v) > 0 {
			window = []string{msCell(quantile(v, 50)), msCell(quantile(v, 100))}
		}
		t.add(relKey(k), fmt.Sprint(len(p["polls"])), fmt.Sprint(quantile(p["polls"], 50)),
			fmt.Sprint(quantile(p["polls"], 100)), p50Cell(p["probe_ns"]), p50Cell(p["sleep_ns"]), window[0], window[1])
	}
	if len(t.rows) > 1 {
		t.print(w)
		fmt.Fprintln(w)
	}
}

// writeChildren prints the child processes' CPU time.
func (rep *report) writeChildren(w *bytes.Buffer, keys []*stats) {
	t := &table{}
	t.add("child", "n", "user p50", "max", "sys p50", "max")
	for _, k := range keys {
		if len(k.user) == 0 {
			continue
		}
		t.add(relKey(k), fmt.Sprint(len(k.user)), p50Cell(k.user), msCell(quantile(k.user, 100)),
			p50Cell(k.sys), msCell(quantile(k.sys, 100)))
	}
	if len(t.rows) > 1 {
		t.print(w)
	}
}
