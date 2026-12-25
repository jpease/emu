package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/schedule"
)

// The harness (`just trace-start`): N traced session starts of a no-op tool on a route's fixture repo, after one
// warm-up run that is reported apart as the cold start. macOS only.

// reapAgent is the LaunchAgent `emu install` loads to run `emu reap` every 10 s.
const reapAgent = "com.emu.reap"

// runTimeout bounds one session start; on expiry emu is sent SIGTERM, which ends its session.
const runTimeout = 15 * time.Minute

var labelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

type harness struct {
	route, label, repo, emu string
	n                       int
	force                   bool
	dir                     string // this measurement's trace directory
	host                    schedule.Host
	out                     io.Writer
}

// runRecord is one line of runs.jsonl.
type runRecord struct {
	Run        int     `json:"run"`
	Cold       bool    `json:"cold"`
	Trace      string  `json:"trace"`
	Exit       int     `json:"exit"`
	WallNS     int64   `json:"wall_ns"`
	Load1Start float64 `json:"load1_start"`
	Load1End   float64 `json:"load1_end"`
	OverLimit  bool    `json:"over_limit"`
	Reap       string  `json:"reap"` // "ran", "idle", or "unknown" (the agent is not loaded)
}

func startCmd(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("start", flag.ContinueOnError)
	fl.SetOutput(stderr)
	h := &harness{out: stdout}
	fl.StringVar(&h.route, "route", "", "the route: container or macos")
	fl.IntVar(&h.n, "n", 20, "measured runs after the warm-up")
	fl.StringVar(&h.label, "label", "", "the trace directory's label (default: the route)")
	fl.StringVar(&h.emu, "emu", "bin/emu", "the emu binary to measure")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if err := h.run(); err != nil {
		_, _ = fmt.Fprintln(stderr, "trace-start: error:", err)
		return 1
	}
	return 0
}

func (h *harness) run() error {
	if err := h.setup(); err != nil {
		return err
	}
	if err := h.preflight(); err != nil {
		return err
	}
	if err := h.makeDir(); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(h.out, "traces: %s\n", h.dir)
	recs, err := h.runAll()
	if err != nil {
		return err
	}
	return h.report(recs)
}

// setup checks the arguments and finds the fixture repo, from TRACE_REPO_<ROUTE> (set it in private.just).
func (h *harness) setup() error {
	if runtime.GOOS != "darwin" {
		return errors.New("the harness runs on macOS only for now")
	}
	if h.route != "container" && h.route != "macos" {
		return fmt.Errorf("route %q: want container or macos", h.route)
	}
	if h.n < 1 {
		return fmt.Errorf("n is %d; want at least 1", h.n)
	}
	if h.label == "" {
		h.label = h.route
	}
	if !labelRE.MatchString(h.label) {
		return fmt.Errorf("label %q: use [a-z0-9._-]", h.label)
	}
	v := "TRACE_REPO_" + strings.ToUpper(h.route)
	if h.repo = os.Getenv(v); h.repo == "" {
		return fmt.Errorf("%s is not set: name the route's fixture repo in private.just (export %s := \"/path/to/repo\")", v, v)
	}
	var err error
	if h.repo, err = filepath.Abs(h.repo); err != nil {
		return err
	}
	if fi, err := os.Stat(h.repo); err != nil || !fi.IsDir() {
		return fmt.Errorf("%s (%s) is not a directory", v, h.repo)
	}
	if h.emu, err = filepath.Abs(h.emu); err != nil {
		return err
	}
	if _, err := os.Stat(h.emu); err != nil {
		return fmt.Errorf("the emu to measure: %w", err)
	}
	h.host, err = schedule.StdHost(&config.Config{})
	h.force = os.Getenv("FORCE") == "1"
	return err
}

// preflight refuses, unless FORCE=1, while the load is above the core count or another emu session or VM runs.
func (h *harness) preflight() error {
	var why []string
	if load, err := h.host.Load(); err != nil {
		why = append(why, "cannot read the load average: "+err.Error())
	} else if s := schedule.LoadSkip(load, 0, h.host.Cores); s != "" {
		why = append(why, s)
	}
	busy, err := otherEmu()
	if err != nil {
		return err
	}
	why = append(why, busy...)
	if len(why) == 0 {
		return nil
	}
	if !h.force {
		return fmt.Errorf("not measuring (FORCE=1 overrides): %s", strings.Join(why, "; "))
	}
	_, _ = fmt.Fprintf(h.out, "trace-start: warning: FORCE=1: measuring anyway: %s\n", strings.Join(why, "; "))
	return nil
}

// otherEmu names the emu processes running other than the reaper (an emu session, its watcher, a task) and every
// emu-vm (a macOS VM).
func otherEmu() ([]string, error) {
	out, err := exec.Command("ps", "-axww", "-o", "pid=,comm=").Output()
	if err != nil {
		return nil, fmt.Errorf("ps: %w", err)
	}
	var busy []string
	for _, l := range strings.Split(string(out), "\n") {
		pid, comm, ok := strings.Cut(strings.TrimSpace(l), " ")
		comm = filepath.Base(strings.TrimSpace(comm))
		if !ok || (comm != "emu" && comm != "emu-vm") {
			continue
		}
		if comm == "emu" {
			args, err := exec.Command("ps", "-o", "args=", "-p", pid).Output()
			if err != nil || strings.HasSuffix(strings.TrimSpace(string(args)), " reap") {
				continue // gone since, or the reaper
			}
		}
		busy = append(busy, fmt.Sprintf("%s is running (pid %s)", comm, pid))
	}
	return busy, nil
}

// makeDir creates ${TRACE_DIR:-<EMU_STATE's parent>/emu-traces}/<date>-<label>/, 0700. It is not under EMU_STATE
// itself: emu refuses a trace file inside EMU_STATE or EMU_TMP, which sessions can reach.
func (h *harness) makeDir() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	env := config.EmuEnv(home, os.Getenv)
	base := os.Getenv("TRACE_DIR")
	if base == "" {
		base = filepath.Join(filepath.Dir(env["EMU_STATE"]), "emu-traces")
	}
	if base, err = filepath.Abs(base); err != nil {
		return err
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return err
	}
	for _, root := range []string{env["EMU_STATE"], env["EMU_TMP"]} {
		if inside(base, root) {
			return fmt.Errorf("TRACE_DIR %s is inside %s, where emu refuses a trace file", base, root)
		}
	}
	h.dir = filepath.Join(base, time.Now().Format("2006-01-02T150405")+"-"+h.label)
	if err := os.Mkdir(h.dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(h.dir, 0o700)
}

// inside reports whether dir is root or under it, both with their symlinks resolved; APFS ignores case.
func inside(dir, root string) bool {
	d, r := resolved(dir), resolved(root)
	if runtime.GOOS == "darwin" {
		d, r = strings.ToLower(d), strings.ToLower(r)
	}
	return d == r || strings.HasPrefix(d, r+string(filepath.Separator))
}

func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

// meta is meta.json: what was measured, and on what.
type meta struct {
	Route      string `json:"route"`
	Label      string `json:"label"`
	Repo       string `json:"repo"`
	RepoBytes  int64  `json:"repo_bytes"`
	RepoFiles  int    `json:"repo_files"`
	Emu        string `json:"emu"`
	EmuVersion string `json:"emu_version"`
	N          int    `json:"n"`
	Cores      int    `json:"cores"`
	Force      bool   `json:"force"`
	Started    string `json:"started"`
}

func (h *harness) writeMeta() error {
	m := meta{Route: h.route, Label: h.label, Repo: h.repo, Emu: h.emu, N: h.n, Cores: h.host.Cores, Force: h.force,
		Started: time.Now().Format(time.RFC3339)}
	err := filepath.WalkDir(h.repo, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		fi, err := d.Info()
		if err == nil {
			m.RepoBytes += fi.Size()
			m.RepoFiles++
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("measuring the fixture repo: %w", err)
	}
	if v, err := exec.Command(h.emu, "version").Output(); err == nil {
		m.EmuVersion = strings.TrimSpace(string(v))
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(h.out, "fixture: %s (%d files, %.1f MB); %s\n", h.repo, m.RepoFiles, float64(m.RepoBytes)/1e6, m.EmuVersion)
	return os.WriteFile(filepath.Join(h.dir, "meta.json"), append(b, '\n'), 0o600)
}

// runAll runs the warm-up and the N measured starts, appending each to runs.jsonl. It stops when the warm-up fails
// or emu writes no trace.
func (h *harness) runAll() ([]runRecord, error) {
	if err := h.writeMeta(); err != nil {
		return nil, err
	}
	var recs []runRecord
	for i := 0; i <= h.n; i++ {
		r, err := h.runOne(i)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		if err := appendLine(filepath.Join(h.dir, "runs.jsonl"), b); err != nil {
			return nil, err
		}
		_, _ = fmt.Fprintln(h.out, r.summary())
		if i == 0 && r.Exit != 0 {
			return nil, fmt.Errorf("the warm-up run failed (exit %d); see %s", r.Exit, h.path(i, ".log"))
		}
		recs = append(recs, r)
	}
	return recs, nil
}

func appendLine(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (h *harness) path(i int, ext string) string {
	return filepath.Join(h.dir, fmt.Sprintf("run-%02d%s", i, ext))
}

// runOne runs `emu --no-input run shell <repo> -- true` with EMU_TRACE set, its output to run-NN.log.
func (h *harness) runOne(i int) (runRecord, error) {
	r := runRecord{Run: i, Cold: i == 0, Trace: filepath.Base(h.path(i, ".jsonl"))}
	logf, err := os.OpenFile(h.path(i, ".log"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return r, err
	}
	defer func() { _ = logf.Close() }() // emu's output, for reading after a failure; nothing depends on it
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.emu, "--no-input", "run", "shell", h.repo, "--", "true")
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = time.Minute
	cmd.Env = append(withoutTraceEnv(os.Environ()), "EMU_TRACE="+h.path(i, ".jsonl"))
	cmd.Stdout, cmd.Stderr = logf, logf
	reapBefore := reapState()
	r.Load1Start, _ = h.host.Load() // 0 when unreadable; the preflight already said so
	start := time.Now()
	err = cmd.Run()
	r.WallNS = time.Since(start).Nanoseconds()
	r.Load1End, _ = h.host.Load()
	r.Reap = reapRan(reapBefore, reapState())
	limit := float64(h.host.Cores)
	r.OverLimit = r.Load1Start > limit || r.Load1End > limit
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		r.Exit = ee.ExitCode()
	case err != nil:
		return r, fmt.Errorf("running %s: %w", h.emu, err)
	}
	if fi, err := os.Stat(h.path(i, ".jsonl")); err != nil || fi.Size() == 0 {
		return r, fmt.Errorf("emu wrote no trace for run %d; see %s", i, h.path(i, ".log"))
	}
	return r, nil
}

// withoutTraceEnv drops the harness's own EMU_TRACE and EMU_PPROF, if any.
func withoutTraceEnv(env []string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, "EMU_TRACE=") && !strings.HasPrefix(kv, "EMU_PPROF=") {
			out = append(out, kv)
		}
	}
	return out
}

func (r runRecord) summary() string {
	what := "warm"
	if r.Cold {
		what = "cold (warm-up)"
	}
	var flags []string
	if r.Exit != 0 {
		flags = append(flags, "exit "+strconv.Itoa(r.Exit))
	}
	if r.OverLimit {
		flags = append(flags, "LOAD OVER LIMIT")
	}
	if r.Reap != "idle" {
		flags = append(flags, "reap "+r.Reap)
	}
	return fmt.Sprintf("run %2d  %-14s  %8.1f ms  load1 %.2f -> %.2f  %s", r.Run, what, float64(r.WallNS)/1e6,
		r.Load1Start, r.Load1End, strings.Join(flags, ", "))
}

// agentState is what launchctl says of the reaper's agent: how many times launchd has started it, and whether it
// runs now. ok is false when the agent is not loaded.
type agentState struct {
	runs        int
	running, ok bool
}

func reapState() agentState {
	out, err := exec.Command("launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), reapAgent)).Output()
	if err != nil {
		return agentState{}
	}
	return parseAgent(string(out))
}

// parseAgent reads `launchctl print`'s top-level "state = " and "runs = " lines (one tab deep).
func parseAgent(out string) agentState {
	s := agentState{ok: true}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "\t\t") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimSpace(l), " = ")
		switch {
		case !ok:
		case k == "runs":
			s.runs, _ = strconv.Atoi(v)
		case k == "state":
			s.running = v == "running"
		}
	}
	return s
}

func reapRan(before, after agentState) string {
	switch {
	case !before.ok || !after.ok:
		return "unknown"
	case after.runs > before.runs || before.running || after.running:
		return "ran"
	}
	return "idle"
}

// report prints and saves (report.txt, with the run lines first) the cold run's report and the warm runs' report. A
// run whose emu exited nonzero is left out of both; its trace stays in the directory. report.txt holds no path.
func (h *harness) report(recs []runRecord) error {
	var cold, warm []string
	for _, r := range recs {
		if r.Exit != 0 {
			continue
		}
		f := filepath.Join(h.dir, r.Trace)
		if r.Cold {
			cold = append(cold, f)
		} else {
			warm = append(warm, f)
		}
	}
	var b bytes.Buffer
	for _, set := range []struct {
		name  string
		files []string
	}{{"cold (the warm-up run)", cold}, {"warm", warm}} {
		fmt.Fprintf(&b, "\n== %s: %s, %d run(s)\n\n", h.label, set.name, len(set.files))
		if len(set.files) == 0 {
			continue
		}
		rep, err := loadReport(set.files)
		if err == nil {
			err = rep.write(&b)
		}
		if err != nil {
			return err
		}
	}
	_, _ = h.out.Write(b.Bytes())
	var runs bytes.Buffer
	fmt.Fprintf(&runs, "%s route, %d warm run(s) after a warm-up (cold) run\n", h.route, h.n)
	for _, r := range recs {
		runs.WriteString(r.summary() + "\n")
	}
	return os.WriteFile(filepath.Join(h.dir, "report.txt"), append(runs.Bytes(), b.Bytes()...), 0o600)
}
