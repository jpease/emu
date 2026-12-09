package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const msNS = int64(1e6)

// sp is a hand-built span with its times in ms.
func sp(id, parent int64, name, kind string, start, end int64) *span {
	return &span{ID: id, Parent: parent, Name: name, Kind: kind, Start: start * msNS, End: end * msNS}
}

// traceOf writes spans as a trace file of one run, in the order spans end (as emu writes them), so the test goes
// through the parser.
func traceOf(t *testing.T, spans ...*span) *run {
	t.Helper()
	sorted := slices.Clone(spans)
	slices.SortStableFunc(sorted, func(a, b *span) int { return int(a.End/msNS - b.End/msNS) })
	var b bytes.Buffer
	b.WriteString(`{"trace":1,"anchor_unix_ns":1764763200000000000,"pid":4242}` + "\n")
	for _, s := range sorted {
		line, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(line, '\n'))
	}
	runs, err := readRuns(&b, "hand.jsonl")
	if err != nil || len(runs) != 1 {
		t.Fatalf("readRuns: %d runs, %v", len(runs), err)
	}
	return runs[0]
}

// session is a VM-like session start: overlapping siblings (image.ensure and proxy.ensure), nested spans
// (preflight > doctor > ...), a waits_on edge (self-check on tunnel, which ends while self-check runs), a poll
// (ssh.wait), and an open span (the proc.exit of the VM process, which outlasts its step).
func session(t *testing.T) *run {
	t.Helper()
	imageEnsure := sp(6, 5, "image.ensure", "child", 42, 120)
	imageEnsure.Attrs = map[string]int64{"exit": 0, "user_ns": 20 * msNS, "sys_ns": 10 * msNS}
	proxyEnsure := sp(7, 5, "proxy.ensure", "child", 60, 198)
	proxyEnsure.Attrs = map[string]int64{"exit": 0, "user_ns": 5 * msNS, "sys_ns": 5 * msNS}
	sshWait := sp(10, 8, "ssh.wait", "poll", 300, 420)
	sshWait.Attrs = map[string]int64{"polls": 3, "probe_ns": 30 * msNS, "sleep_ns": 90 * msNS,
		"ready_lo_ns": 360 * msNS, "ready_hi_ns": 420 * msNS}
	vmExit := sp(15, 9, procExit, "child", 290, 1000)
	vmExit.Open = true
	selfCheck := sp(12, 2, "self-check", "work", 430, 490)
	selfCheck.WaitsOn = []int64{11}
	return traceOf(t,
		sp(1, 0, rootName, "work", 0, 1000),
		sp(2, 1, startName, "work", 10, 500),
		sp(3, 2, "config.load", "work", 10, 40),
		sp(4, 2, "preflight", "work", 40, 200),
		sp(5, 4, "doctor", "work", 42, 198),
		imageEnsure, proxyEnsure,
		sp(8, 2, "boot", "work", 200, 420),
		sp(9, 8, "vm.start", "child", 200, 300),
		sshWait, vmExit,
		sp(11, 2, "tunnel", "child", 420, 450),
		selfCheck,
		sp(13, 2, "workspace.in", "work", 430, 480),
		sp(14, 1, "watcher", "child", 450, 1000),
		sp(16, 1, "session.run", "work", 500, 900),
		sp(17, 1, "session.end", "work", 900, 1000),
	)
}

func byName(res *result) map[string]*node {
	m := map[string]*node{}
	for _, n := range res.t.nodes {
		m[n.Name] = n
	}
	return m
}

func TestCriticalPath(t *testing.T) {
	res, err := analyse(session(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.skip != "" {
		t.Fatalf("run left out: %s", res.skip)
	}
	if res.t.root.Name != startName {
		t.Fatalf("analysed from %s, want %s", res.t.root.Name, startName)
	}
	var order []string
	for _, n := range res.path.order {
		order = append(order, n.Name)
	}
	// Backwards from session.start's end. self-check is charged only after tunnel ended, and the path continues in
	// tunnel rather than in workspace.in or boot; image.ensure overlaps proxy.ensure, which ended later.
	want := []string{startName, "self-check", "tunnel", "boot", "ssh.wait", "vm.start", "preflight", "doctor",
		"proxy.ensure", "config.load"}
	if !slices.Equal(order, want) {
		t.Fatalf("path %v\nwant %v", order, want)
	}
	n := byName(res)
	self := map[string]int64{startName: 10, "self-check": 40, "tunnel": 30, "boot": 0, "ssh.wait": 120,
		"vm.start": 100, "preflight": 4, "doctor": 18, "proxy.ensure": 138, "config.load": 30}
	var total int64
	for name, d := range self {
		if got := res.path.self[n[name]]; got != d*msNS {
			t.Errorf("self of %s = %d ms, want %d", name, got/msNS, d)
		}
		total += res.path.self[n[name]]
	}
	if total != n[startName].dur() {
		t.Errorf("path sums to %d ms, want session.start's %d", total/msNS, n[startName].dur()/msNS)
	}
	for name, d := range map[string]int64{startName: 490, "boot": 220, "preflight": 160, "doctor": 156} {
		if got := res.incl[n[name]]; got != d*msNS {
			t.Errorf("path time inside %s = %d ms, want %d", name, got/msNS, d)
		}
	}
	// Off the path: workspace.in could end 10 ms later (at self-check's end), image.ensure 78 ms (at
	// proxy.ensure's). The open proc.exit outlasts its step, so it has no slack.
	for name, d := range map[string]int64{"workspace.in": 10, "image.ensure": 78} {
		if got, ok := res.slack[n[name]]; !ok || got != d*msNS {
			t.Errorf("slack of %s = %d ms (%v), want %d", name, got/msNS, ok, d)
		}
	}
	if _, ok := res.slack[n[procExit]]; ok || res.path.visited[n[procExit]] {
		t.Errorf("the open proc.exit got a slack or is on the path")
	}
}

func TestSplitAndCoverage(t *testing.T) {
	res, err := analyse(session(t))
	if err != nil {
		t.Fatal(err)
	}
	n := byName(res)
	if got, want := res.split[n["ssh.wait"]], (split{probe: 30 * msNS, sleep: 90 * msNS}); got != want {
		t.Errorf("ssh.wait split %+v, want %+v", got, want)
	}
	if got, want := res.split[n["proxy.ensure"]], (split{cpu: 10 * msNS, other: 128 * msNS}); got != want {
		t.Errorf("proxy.ensure split %+v, want %+v", got, want)
	}
	// Untraced: session.start after self-check (10 ms) and preflight around doctor (4 ms); vm.start, whose only
	// child is a proc.exit, is a step and has none.
	if res.untraced != 14*msNS || res.holder != n[startName] || res.failed {
		t.Errorf("untraced %d ms in %s, failed %v; want 14 ms in session.start, passed", res.untraced/msNS, res.holder.key, res.failed)
	}
	for p, d := range map[string]int64{startName: 490, "session.run": 400, "session.end": 100} {
		if res.phases[p] != d*msNS {
			t.Errorf("phase %s = %d ms, want %d", p, res.phases[p]/msNS, d)
		}
	}
}

func TestCoverageFailureNamesTheGap(t *testing.T) {
	res, err := analyse(traceOf(t,
		sp(1, 0, rootName, "work", 0, 200),
		sp(2, 1, startName, "work", 0, 100),
		sp(3, 2, "plan", "work", 0, 90),
		sp(4, 3, "image.id", "child", 0, 20),
		sp(5, 3, "net.create", "child", 30, 80),
	))
	if err != nil {
		t.Fatal(err)
	}
	// plan holds 20 ms no child covers (20-30 and 80-90); session.start 10 ms after plan.
	if !res.failed || res.untraced != 30*msNS || res.holder.Name != "plan" {
		t.Fatalf("failed %v, untraced %d ms in %v", res.failed, res.untraced/msNS, res.holder.Name)
	}
	if !strings.Contains(res.skip, startName+keySep+"plan") {
		t.Errorf("the failure does not name the span holding the gap: %s", res.skip)
	}
}

// A poll's sleep between probes and a child process's own window are accounted by the span's kind, not untraced:
// the VM tunnel's ssh child spawns the process and its window is the wait for the first traffic.
func TestCoverageIgnoresPollSleepAndProcessWindows(t *testing.T) {
	res, err := analyse(traceOf(t,
		sp(1, 0, rootName, "work", 0, 200),
		sp(2, 1, startName, "work", 0, 100),
		sp(3, 2, "ssh.wait", "poll", 0, 60),
		sp(4, 3, "ssh", "child", 0, 10),
		sp(5, 2, "tunnel", "child", 60, 100),
		sp(6, 5, "ssh", "child", 60, 61),
	))
	if err != nil {
		t.Fatal(err)
	}
	if res.untraced != 0 || res.failed {
		t.Errorf("untraced %d ms, failed %v; want none", res.untraced/msNS, res.failed)
	}
}

func TestRunsLeftOut(t *testing.T) {
	open := sp(2, 1, startName, "work", 0, 50)
	open.Open = true
	failed := sp(2, 1, startName, "work", 0, 50)
	failed.Error = true
	for name, r := range map[string]*run{
		"killed":  traceOf(t, sp(3, 2, "config.load", "work", 0, 5)),
		"open":    traceOf(t, sp(1, 0, rootName, "work", 0, 50), open),
		"refused": traceOf(t, sp(1, 0, rootName, "work", 0, 50), failed),
	} {
		res, err := analyse(r)
		if err != nil {
			t.Fatal(err)
		}
		if res.skip == "" || res.failed {
			t.Errorf("%s run: skip %q, failed %v; want left out, not failed", name, res.skip, res.failed)
		}
	}
}

func TestQuantileAndP95(t *testing.T) {
	v := make([]int64, 19)
	for i := range v {
		v[i] = int64(i+1) * msNS
	}
	if got := dist(v); got[0] != "10.0" || got[1] != "18.0" || got[2] != "-" || got[3] != "19.0" {
		t.Errorf("19 samples: %v; want p50 10, p90 18, no p95, max 19", got)
	}
	v = append(v, 20*msNS)
	if got := dist(v); got[2] != "19.0" {
		t.Errorf("20 samples: p95 %s, want 19.0", got[2])
	}
}

func TestReportAggregatesRuns(t *testing.T) {
	rep := &report{keys: map[string]*stats{}, phases: map[string][]int64{}}
	for range 3 {
		res, err := analyse(session(t))
		if err != nil {
			t.Fatal(err)
		}
		rep.add(res)
	}
	k := rep.keys[startName+keySep+"boot"+keySep+"ssh.wait"]
	if k == nil || k.onPath != 3 || len(k.self) != 3 || k.self[0] != 120*msNS {
		t.Fatalf("ssh.wait stats %+v", k)
	}
	if w := rep.keys[startName+keySep+"workspace.in"]; w.onPath != 0 || len(w.slack) != 3 {
		t.Errorf("workspace.in on path %d, %d slack samples; want 0 and 3", w.onPath, len(w.slack))
	}
	if e := rep.keys[startName+keySep+"boot"+keySep+"vm.start"+keySep+procExit]; e.open != 3 || len(e.dur) != 0 {
		t.Errorf("proc.exit: %d open, %d durations; want 3 open, none in the durations", e.open, len(e.dur))
	}
	var b bytes.Buffer
	if err := rep.write(&b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"3 of 3 runs analysed", "critical path", "ssh.wait", "ready window"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, b.String())
		}
	}
}

func TestParseAgent(t *testing.T) {
	out := "gui/501/com.emu.reap = {\n\tactive count = 0\n\tstate = running\n\truns = 2687\n\tendpoints = {\n\t\tstate = active\n\t}\n}\n"
	if s := parseAgent(out); s.runs != 2687 || !s.running || !s.ok {
		t.Errorf("parseAgent = %+v", s)
	}
	if got := reapRan(agentState{runs: 5, ok: true}, agentState{runs: 5, ok: true}); got != "idle" {
		t.Errorf("no new run: %s", got)
	}
	if got := reapRan(agentState{runs: 5, ok: true}, agentState{runs: 6, ok: true}); got != "ran" {
		t.Errorf("one new run: %s", got)
	}
}
