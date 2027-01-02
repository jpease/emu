package emu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/proxy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// An emu run writes a start line once the backend starts the tool, with the flags that matter, and an end line with
// the exit status and the backend's reason; a session whose tool never started writes nothing.
func TestSessionRecordStartAndEnd(t *testing.T) {
	t.Parallel()
	c := &config.Config{StateDir: t.TempDir()}
	root, slug := repopkg.Path{Root: "/r/app"}, repopkg.SlugFor("/r/app")
	o := &driver.RunOptions{Tool: tool.ToolClaude, Net: proxy.NetLLM, Yolo: true, Issues: []int{7}, Publish: []int{3000}, RepoPublish: []int{8080}}

	never := newSessionRecord(context.Background(), c, workspace.KindContainer, o, root, slug)
	never.ended(125, nil)

	rec := newSessionRecord(context.Background(), c, workspace.KindContainer, o, root, slug)
	rec.notes.Started(driver.SessionStart{ID: "emu-claude-x-1", Addr: "172.30.1.0/24", Image: "sha256:abc"})
	rec.notes.End(driver.EndDeadline)
	rec.notes.End(driver.EndSignal) // the first reason stands
	rec.ended(143, nil)

	evs, err := workspace.ReadSessions(c, slug)
	if err != nil || len(evs) != 2 {
		t.Fatalf("events = %+v, %v; want a start and an end", evs, err)
	}
	s, e := evs[0], evs[1]
	if s.Event != workspace.EventStart || s.Session != "emu-claude-x-1" || s.Tool != "claude" || s.Route != "container" ||
		s.Net != "llm" || !s.Yolo || len(s.Issues) != 1 || len(s.Publish) != 2 || s.Addr != "172.30.1.0/24" || s.Image != "sha256:abc" || s.Repo != "/r/app" ||
		s.PID != os.Getpid() || s.PIDStart == 0 {
		t.Errorf("start = %+v", s)
	}
	if e.Event != workspace.EventEnd || e.Session != "emu-claude-x-1" || e.Exit == nil || *e.Exit != 143 || e.Reason != driver.EndDeadline {
		t.Errorf("end = %+v", e)
	}
}

// emu log --json is the record's events as a JSON array with the agent's names marked untrusted; the text sanitizes
// them; another repo's events and slot lines are not shown.
func TestLogJSONAndText(t *testing.T) {
	t.Parallel()
	c := &config.Config{StateDir: t.TempDir()}
	slug := repopkg.SlugFor("/r/app")
	exit := 0
	for _, e := range []workspace.SessionEvent{
		{Event: workspace.EventStart, Session: "emu-codex-x-1", Repo: "/r/app", Slug: slug.String(), Tool: "codex", Route: "container", Net: "dev", Addr: "172.30.1.0/24"},
		{Event: workspace.EventEnd, Session: "emu-codex-x-1", Repo: "/r/app", Slug: slug.String(), Exit: &exit, Reason: "exited"},
		{Event: workspace.EventImport, Repo: "/r/app", Slug: slug.String(), AcceptRisky: true, AcceptSecrets: true, Imported: true, Branches: []workspace.ImportedBranch{
			{Branch: "feat\x1b[31m", Commit: "0123456789abcdef", Blocked: []string{".githooks/pre-commit"}, SecretScan: "clean", Untrusted: true}}},
		{Event: workspace.EventOutbox, Repo: "/r/app", Slug: slug.String(), Filed: []workspace.FiledDraft{{File: "a.md", Sha256: "ff", Issue: "https://github.com/a/b/issues/1", Untrusted: true}}},
		{Event: workspace.EventStart, Session: "other", Repo: "/r/other", Slug: repopkg.SlugFor("/r/other").String()},
		{Event: workspace.EventSlot, VMSlot: new(int), Purpose: "open"},
	} {
		workspace.NoteSession(c, e)
	}
	evs, err := workspace.ReadRepoSessions(c, slug)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := printLog(&b, evs, true); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(b.Bytes(), &got); err != nil || len(got) != 4 {
		t.Fatalf("json = %s, %v", b.String(), err)
	}
	br := got[2]["branches"].([]any)[0].(map[string]any)
	if got[2]["accept_risky"] != true || got[2]["accept_secrets"] != true || got[2]["imported"] != true || br["untrusted"] != true || br["secret_scan"] != "clean" {
		t.Errorf("import event = %v", got[2])
	}
	b.Reset()
	if err := printLog(&b, nil, true); err != nil || strings.TrimSpace(b.String()) != "[]" {
		t.Errorf("empty = %q, %v; want []", b.String(), err)
	}
	b.Reset()
	if err := printLog(&b, evs, false); err != nil {
		t.Fatal(err)
	}
	text := b.String()
	for _, want := range []string{"start      emu-codex-x-1 codex container --net dev addr 172.30.1.0/24", "end        emu-codex-x-1 exit 0 exited",
		"imported with --accept-risky --accept-secrets; feat", "0123456789ab secrets clean blocking .githooks/pre-commit", "a.md -> https://github.com/a/b/issues/1"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b") || strings.Contains(text, "other") {
		t.Errorf("text shows a raw escape or another repo:\n%s", text)
	}
}

// --lift needs a person at a terminal: without one it refuses naming the session record, never the lift, and the
// mark stays; with one and a yes it lifts and records the lift.
func TestLiftNeedsATerminal(t *testing.T) {
	t.Parallel()
	host, _ := agentClone(t)
	root, err := repopkg.ResolveRepo(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	slug, err := repopkg.SlugOf(root)
	if err != nil {
		t.Fatal(err)
	}
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	if _, err := workspace.SetQuarantine(c, slug, root); err != nil {
		t.Fatal(err)
	}
	for name, con := range map[string]sys.Console{
		"no terminal": {In: strings.NewReader("y\n"), Out: io.Discard},
		"--no-input":  {In: strings.NewReader("y\n"), Out: io.Discard, TTY: true, OutTTY: true, NoInput: true},
	} {
		var r sys.Refusal
		err := liftQuarantine(c, con, root, slug)
		if !errors.As(err, &r) || r.Try != "emu log "+sys.ShellQuote(root.String()) || strings.Contains(r.Error(), "can allow") {
			t.Errorf("%s: %v, want a refusal naming emu log", name, err)
		}
	}
	if _, ok := workspace.Quarantined(c, slug); !ok {
		t.Fatal("a refused lift removed the mark")
	}
	tty := sys.Console{In: strings.NewReader("y\n"), Out: io.Discard, TTY: true, OutTTY: true}
	if err := liftQuarantine(c, tty, root, slug); err != nil {
		t.Fatal(err)
	}
	if _, ok := workspace.Quarantined(c, slug); ok {
		t.Error("the mark survived the lift")
	}
	evs, _ := workspace.ReadSessions(c, slug)
	if len(evs) != 1 || evs[0].Event != workspace.EventLift {
		t.Errorf("record = %+v, want the lift", evs)
	}
}

// emu quarantine marks the repo and each of its task workspaces before it stops anything, then stops what uses every
// one of them, going on past a failure; a quarantined task imports nothing, and the report lists the tasks.
func TestQuarantineStopsEveryTaskWorkspace(t *testing.T) {
	// Serial: an import points the whole process's git at its quarantine (GIT_OBJECT_DIRECTORY).
	root, err := repopkg.ResolveRepo(context.Background(), commitRepo(t, "main.go").String())
	if err != nil {
		t.Fatal(err)
	}
	slug, _ := repopkg.SlugOf(root)
	c := &config.Config{StateDir: t.TempDir(), TmpDir: t.TempDir()}
	var tasks []workspace.Task
	for _, n := range []string{"a", "b"} {
		name, _ := repopkg.ParseTaskName(n)
		tk, _, err := workspace.OpenTask(c, root, name, nil)
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, tk)
	}
	var stopped []repopkg.Slug
	stop := func(c *config.Config, s repopkg.Slug) error {
		if _, ok := workspace.Quarantined(c, s); !ok {
			t.Errorf("%s stopped before it was marked", s)
		}
		stopped = append(stopped, s)
		if s == tasks[0].Slug {
			return errors.New("still running")
		}
		return nil
	}
	q, got, err := quarantine(c, root, slug, stop)
	if q.Since.IsZero() || len(got) != 2 || err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("quarantine = %+v, %+v, %v", q, got, err)
	}
	if len(stopped) != 3 || stopped[0] != slug || stopped[1] != tasks[0].Slug || stopped[2] != tasks[1].Slug {
		t.Errorf("stopped %v", stopped)
	}
	var r sys.Refusal
	if err := ImportTask(c, tasks[1]); !errors.As(err, &r) || !strings.Contains(r.What, "quarantined") {
		t.Errorf("import of a quarantined task: %v", err)
	}
	var b bytes.Buffer
	printQuarantined(&b, c, root, slug, got, q)
	for _, tk := range tasks {
		if !strings.Contains(b.String(), "  "+tk.Name.String()+"  "+tk.Slug.String()+"\n") {
			t.Errorf("report lacks task %s:\n%s", tk.Name, b.String())
		}
	}
}

// The inspection command mounts both volumes read-only, with no network, and runs nothing from them; a host with no
// container route (D-512) names none. The text names the store of the VM route that holds the workspace, and no
// other's.
func TestQuarantinedText(t *testing.T) {
	state := t.TempDir()
	c := &config.Config{StateDir: state, Image: "emu:latest"}
	slug := repopkg.SlugFor("/r/app")
	linuxStore := filepath.Join(state, "vm", "linux-ws", slug.String())
	if err := os.MkdirAll(linuxStore, 0o700); err != nil {
		t.Fatal(err)
	}
	old := hostDrivers
	t.Cleanup(func() { hostDrivers = old })
	hostDrivers = func(c *config.Config) driver.Registry {
		return driver.Registry{MacOS: vm.New(c), LinuxVM: vm.NewLinux(c)}
	}
	var vmOnly bytes.Buffer
	printQuarantined(&vmOnly, c, repopkg.Path{Root: "/r/app"}, slug, nil, workspace.Quarantine{})
	if strings.Contains(vmOnly.String(), "container route") || !strings.Contains(vmOnly.String(), "Linux VM route: ") {
		t.Errorf("a host without a container route:\n%s", vmOnly.String())
	}
	hostDrivers = func(c *config.Config) driver.Registry {
		return driver.Registry{Container: dockerdriver.Driver{Config: c}, MacOS: vm.New(c), LinuxVM: vm.NewLinux(c)}
	}
	var b bytes.Buffer
	printQuarantined(&b, c, repopkg.Path{Root: "/r/app"}, slug, nil, workspace.Quarantine{})
	out := b.String()
	for _, want := range []string{"--network none", " -v emu-ws-" + slug.String() + ":/inspect/work:ro ",
		" -v emu-home-" + slug.String() + ":/inspect/home:ro ", " --read-only ", "--entrypoint bash emu:latest --norc --noprofile",
		"Linux VM route: " + linuxStore + " holds",
		"emu quarantine --lift /r/app", "emu rm --force /r/app", "emu log /r/app"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "macOS VM route") {
		t.Errorf("text names the macOS VM route's store, which does not hold the workspace:\n%s", out)
	}
}

// fakeLinuxVM is the Linux VM backend of a registry of stand-ins.
type fakeLinuxVM struct{ fakeMacOS }

func (fakeLinuxVM) Kind() workspace.Kind { return workspace.KindLinuxVM }

// Quarantine reports a VM of either OS still running for the workspace, not only the macOS VM's.
func TestLiveVMsChecksEveryVMBackend(t *testing.T) {
	slug := repopkg.SlugFor("/r/app")
	old := hostDrivers
	hostDrivers = func(*config.Config) driver.Registry {
		return driver.Registry{Container: dockerdriver.Driver{}, MacOS: fakeMacOS{},
			LinuxVM: fakeLinuxVM{fakeMacOS{live: map[string][]string{slug.String(): {"VM app-1.bundle"}}}}}
	}
	t.Cleanup(func() { hostDrivers = old })
	errs := liveVMs(&config.Config{}, slug)
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "VM app-1.bundle is still running for "+slug.String()) {
		t.Errorf("liveVMs = %v; want the Linux VM named", errs)
	}
}

// An import's record keeps a bounded number and size of paths and counts the rest.
func TestCapPaths(t *testing.T) {
	t.Parallel()
	paths := func(n int, p string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = p
		}
		return out
	}
	const budget = 4 << 10
	for _, tc := range []struct {
		name     string
		branches int
		paths    []string
		kept     int // of the first branch; -1: whatever fits
	}{
		{"one long list", 1, paths(150, "a"), 100},
		{"many branches of long paths", 1000, paths(3, strings.Repeat("d/", 200)), -1},
		{"control characters", 1, paths(100, strings.Repeat("\x01", 100)), budget / 602},
		{"few paths", 2, paths(2, "a/b"), 2},
	} {
		in := make([]workspace.ImportedBranch, tc.branches)
		for i := range in {
			in[i] = workspace.ImportedBranch{Branch: "b", Blocked: tc.paths}
		}
		out := capPaths(in, budget)
		size, total := 0, 0
		for _, b := range out {
			for _, p := range b.Blocked {
				enc, err := json.Marshal(p)
				if err != nil {
					t.Fatal(err)
				}
				size += len(enc)
			}
			total += len(b.Blocked) + b.BlockedMore
		}
		if size > budget || total != tc.branches*len(tc.paths) || tc.kept >= 0 && len(out[0].Blocked) != tc.kept {
			t.Errorf("%s: %d bytes, %d counted, %d kept", tc.name, size, total, len(out[0].Blocked))
		}
		if j, err := json.Marshal(out); err != nil || tc.name == "few paths" && strings.Contains(string(j), "_more") {
			t.Errorf("%s: %s, %v", tc.name, j, err)
		}
	}
	if b := capPaths([]workspace.ImportedBranch{{Branch: strings.Repeat("&", 4<<10)}}, budget)[0].Branch; len(b) > recordName+len(" (cut)") {
		t.Errorf("a long branch name keeps %d bytes", len(b))
	}
}

// The line of an import that blocked very many paths stays under 4 MiB, and emu log says how many it left out.
func TestImportRecordLineIsBounded(t *testing.T) {
	t.Parallel()
	c := &config.Config{StateDir: t.TempDir()}
	branches := make([]importer.BranchRecord, 1000)
	blocked := make([]string, 150)
	for i := range blocked {
		blocked[i] = ".claude/" + strings.Repeat("\x01", 2000)
	}
	for i := range branches {
		branches[i] = importer.BranchRecord{Branch: strings.Repeat("&", 1000), Blocked: blocked}
	}
	r := &importRecord{c: c, e: workspace.SessionEvent{Event: workspace.EventImport}}
	r.branches(branches, false)
	r.write(errors.New(strings.Repeat("\x01", 1<<20)))
	fi, err := os.Stat(workspace.SessionsPath(c))
	if err != nil || fi.Size() >= 4<<20 {
		t.Fatalf("the line is %d bytes, %v", fi.Size(), err)
	}
	if got := LogLine(workspace.SessionEvent{Event: workspace.EventImport, Branches: []workspace.ImportedBranch{
		{Branch: "b", Blocked: []string{"a"}, BlockedMore: 50}}}); !strings.Contains(got, "blocking a and 50 more") {
		t.Errorf("LogLine = %q", got)
	}
}

// A task action reads as its action, task and surface; a send shows length and hash only; a session of a task
// workspace names its task.
func TestLogLineShowsTaskActions(t *testing.T) {
	t.Parallel()
	n := 12
	for _, tc := range []struct {
		e    workspace.SessionEvent
		want string
	}{
		{workspace.SessionEvent{Event: workspace.EventTask, Action: "send", Task: "fix", Surface: workspace.SurfaceControl, SendBytes: &n, SendSHA256: "ab"}, "send fix via control 12 bytes sha256 ab"},
		{workspace.SessionEvent{Event: workspace.EventTask, Action: "send", Task: "fix", Surface: workspace.SurfaceControl, SendBytes: &n, SendSHA256: "ab",
			Base: "rebased"}, "send fix via control 12 bytes sha256 ab --base rebased"},
		{workspace.SessionEvent{Event: workspace.EventTask, Action: "land", Task: "fix", Surface: workspace.SurfaceTerminal, Commit: "0123456789abcdef", Mode: "merge", Confirmed: "touch-id"}, "land fix via terminal 0123456789ab merge confirmed touch-id"},
		{workspace.SessionEvent{Event: workspace.EventTask, Action: "land", Surface: workspace.SurfaceTerminal, Branch: "feat", Commit: "0123456789abcdef",
			Mode: "apply", Confirmed: "password"}, "land via terminal branch feat 0123456789ab apply confirmed password"},
		{workspace.SessionEvent{Event: workspace.EventTask, Action: "land", Task: "b", Surface: workspace.SurfaceTerminal, Commit: "bbbbbbbbbbbbbbbb", Mode: "merge",
			Confirmed: "touch_id", Series: []string{"aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb", "cccccccccccccccc"}},
			"land b via terminal bbbbbbbbbbbb merge confirmed touch_id series aaaaaaaaaaaa,bbbbbbbbbbbb,cccccccccccc"},
		{workspace.SessionEvent{Event: workspace.EventEnd, Session: "s1", Task: "fix", Reason: "exited"}, "end        s1 task fix exited"},
		{workspace.SessionEvent{Event: workspace.EventTask, Action: "call", Call: "task_land_request", Task: "fix", Surface: workspace.SurfaceControl,
			Branch: "feat\x1b[2J", Commit: "0123456789abcdef"}, "call task_land_request fix via control branch feat[2J 0123456789ab"},
		{workspace.SessionEvent{Event: workspace.EventTask, Action: "call", Call: "task_start", Task: "fix", Surface: workspace.SurfaceControl,
			Issues: []int{187, 197}}, "call task_start fix via control --issue 187 --issue 197"},
		{workspace.SessionEvent{Event: workspace.EventTask, Action: "call", Call: "outbox_draft", Surface: workspace.SurfaceControl,
			Draft: "login\x1b[2J.md", DraftSHA256: "0123456789abcdef0123"}, "call outbox_draft via control draft login[2J.md 0123456789ab"},
		{workspace.SessionEvent{Event: workspace.EventTask, Action: "start", Task: "fix", Surface: workspace.SurfaceControl, Tool: "claude",
			Yolo: true, Issues: []int{187}}, "start fix via control claude --yolo --issue 187"},
		{workspace.SessionEvent{Event: workspace.EventTask, Action: "call", Call: "task_status", Surface: workspace.SurfaceControl,
			Error: "bad name"}, "call task_status via control failed: bad name"},
	} {
		if got := LogLine(tc.e); !strings.Contains(got, tc.want) {
			t.Errorf("LogLine = %q; want it to contain %q", got, tc.want)
		}
	}
}
