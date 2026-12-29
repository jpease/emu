package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/docker"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/emu"
	"github.com/jpease/emu/internal/hostprofile"
	"github.com/jpease/emu/internal/schedule"
	"github.com/jpease/emu/internal/sys"
)

// doctorCommand is `emu doctor`: what each route and platform feature needs on this host, found or missing, and the
// command that fixes each. Without hooks it changes nothing, and runs no session, VM or build. With json it prints a
// doctorDoc. With taskRepo it also checks what the tasks of that repo need (taskChecks, D-270), and with hooks then
// tries the repo's commit hooks in a session (tryHooks, D-546). With legacy it prints only the report of the old
// container route's workspace volumes (legacyReport).
type doctorCommand struct {
	json     bool
	legacy   bool
	hooks    bool
	taskRepo string
}

func parseDoctor(args []string) (Command, error) {
	rest, asJSON := sys.TakeFlag(args, "--json")
	rest, legacy := sys.TakeFlag(rest, "--legacy")
	rest, hooks := sys.TakeFlag(rest, "--hooks")
	o := doctorCommand{json: asJSON, legacy: legacy, hooks: hooks}
	var pos []string
	for i := 0; i < len(rest); i++ {
		switch a := rest[i]; a {
		case "--task":
			v, err := takeValue(rest, &i)
			if err != nil {
				return nil, err
			}
			o.taskRepo = v
		default:
			pos = append(pos, a)
		}
	}
	if _, err := operands(pos, 0); err != nil {
		return nil, err
	}
	if legacy && (asJSON || o.taskRepo != "" || hooks) {
		return nil, sys.Refuse("--legacy prints its own report and takes no --json, --task or --hooks", "emu doctor --legacy")
	}
	if hooks && (asJSON || o.taskRepo == "") {
		return nil, sys.Refuse("--hooks tries the commit hooks of the repo --task names, and prints its report as text only", "emu doctor --task . --hooks")
	}
	return o, nil
}

// The routes and features a check belongs to, in report order.
const (
	doctorContainer = "container route"
	doctorLinuxVM   = "Linux route (Linux VMs)"
	doctorVM        = "macOS VM route"
	doctorLeftover  = "earlier container route"
	doctorHost      = "host tools (emu host)"
	doctorReaper    = "reaper"
	doctorCreds     = "credentials"
	doctorPins      = "agent CLI pins"
)

// The required checks that emu build and emu vm golden linux fix; the image steps of emu setup and emu upgrade run on
// them. Every other required check names something only the owner can put right.
const (
	checkImage        = "image"
	checkLinuxGolden  = "Linux golden"
	checkProxyHelpers = "proxy VM helper images"
)

// checkState is what a check found.
type checkState int

const (
	checkOK checkState = iota
	checkMissing
	checkSkipped // not checked: something it needs is missing, or it does not apply here
)

// doctorCheck is one line of the report. Fix is the command or step that makes a missing check pass. Required checks
// make `emu doctor` exit non-zero; the others only matter to the route or feature they belong to.
type doctorCheck struct {
	Route    string
	Name     string
	State    checkState
	Detail   string
	Fix      string
	Required bool
	// Brief is what an advisory check of a task means for the reader, in one short line for emu lead; Detail says why.
	Brief string `json:"-"`
	// try is the command Detail ends with, joint and all; the text report puts it on a try line of its own.
	try tryTail
}

// tryTail is the command at the end of a check's Detail, which --json keeps in the one line: Detail is what comes
// before, then joint, command and after.
type tryTail struct{ joint, command, after string }

// doctorEnv is everything doctor asks of the host, so a test can make each requirement absent in turn. Every field
// is set.
type doctorEnv struct {
	GOOS string
	// ReapLoaded reports whether the reap agent (com.emu.reap) is loaded in the host's scheduler.
	ReapLoaded func() bool
	// ReapScheduled reports whether a cron entry or systemd user timer runs `emu reap` (Linux).
	ReapScheduled func(context.Context) bool
	// DockerCLI is nil when a docker CLI was found; Docker runs it.
	DockerCLI func() error
	Docker    func(ctx context.Context, args ...string) (string, error)
	// Image is nil when the local store holds the image built from this binary's assets.
	Image func(ctx context.Context) error
	// ContainerRuntime is the Docker runtime sessions use, or why emu run refuses the one the policy names
	// (dockerdriver.RuntimeStatus).
	ContainerRuntime func(ctx context.Context) (string, error)
	// Run runs a host command, output combined; Look finds one on PATH.
	Run  func(ctx context.Context, name string, args ...string) (string, error)
	Look func(name string) (string, error)
	// PFHelper and EmuVM are the VMs' own checks (vm doctor's): the problems found, and the pf state.
	PFHelper func(ctx context.Context) (problems []string, state string, err error)
	EmuVM    func(ctx context.Context) []string
	// LinuxGolden is what stops the Linux golden, which the Linux route's sessions, the proxy VM and the build VM clone
	// (vm.LinuxGoldenProblems).
	LinuxGolden func() []string
	// ProxyHelpers is what stops the proxy VM loading its helper images: each neither pinned for this binary's sources
	// nor built in the host's image cache (vm.ProxyHelperProblems).
	ProxyHelpers func() []string
	// LeftoverVolumes is this instance's emu volumes in the host's Docker, the workspaces of the container route a
	// macOS host no longer has (D-512).
	LeftoverVolumes func(ctx context.Context) ([]string, error)
	// EnvFile is the env file's path and the error of looking at it: nil when it exists.
	EnvFile func() (path string, err error)
	// ReapLoadedProgram is the program the loaded reap agent runs, as launchd reports it; ReapInstalled is where `emu
	// install` puts the emu the agent should run.
	ReapLoadedProgram func(context.Context) (string, error)
	ReapInstalled     func() (string, error)
	// ReapBinary is the program the reap agent's plist runs; ReapVersion runs `<program> version`, output trimmed.
	ReapBinary  func() (string, error)
	ReapVersion func(ctx context.Context, program string) (string, error)
	// OwnVersion is the version line of the binary that asks (what `emu version` prints).
	OwnVersion func() (string, error)
	// Source is the checkout this binary was built in and the VCS revision it was built from ("" for either: the
	// binary records none, as a release's does); CommitsBehind is how many commits that checkout's HEAD has beyond
	// the revision, an error when it cannot say (D-551).
	Source        func() (checkout, revision string)
	CommitsBehind func(ctx context.Context, checkout, revision string) (int, error)
	// ProxyVM is the proxy VM (vm.ProxyVMDoctor): its state, and a problem.
	ProxyVM func() (detail, problem string)
	// SessionRoom is the VMs' memory cap and the sessions that fit under it (vm.SessionRoom), and a problem.
	SessionRoom func() (detail, problem string)
	// CLIPins is the agent CLI pins builds use on this host (clipin.Load): the active overrides, what the store holds
	// that does not apply, and an unreadable store's error.
	CLIPins func() (clipin.Active, []string, error)
}

// swiftMajor is the lowest Swift major version vm/Package.swift (tools version 6.0) builds with.
const swiftMajor = 6

var swiftVersion = regexp.MustCompile(`Swift version (\d+)`)

// firstLine is the first line of out, trimmed.
func firstLine(out string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	return line
}

// runDoctor makes every check that applies on env.GOOS: a macOS host runs its sessions in VMs, a Linux host in
// containers (D-512). A check whose prerequisite is missing is skipped, not repeated as a second failure.
func runDoctor(ctx context.Context, env doctorEnv) []doctorCheck {
	var out []doctorCheck
	if env.GOOS == "darwin" {
		out = macosChecks(ctx, env)
	} else {
		out = containerChecks(ctx, env)
	}
	if env.GOOS == "linux" {
		out = append(out, linuxReaperCheck(env.ReapScheduled(ctx)))
	}
	if c, ok := sourceBehindCheck(ctx, env); ok {
		out = append(out, c)
	}
	out = append(out, envFileCheck(env.EnvFile))
	return append(out, cliPinsChecks(env.CLIPins)...)
}

// cliPinsChecks report the agent CLI override (D-556): none, the active one, and each override the store holds that
// does not apply (suspended or caught up by emu's pins). None of them is required: emu's pins are a working state.
func cliPinsChecks(load func() (clipin.Active, []string, error)) []doctorCheck {
	a, notes, err := load()
	if err != nil {
		return []doctorCheck{{Route: doctorPins, Name: "agent CLI override", State: checkMissing, Detail: firstLine(err.Error()),
			Fix: clipin.ResetCommand}}
	}
	detail := "none: the agent CLIs are at emu's pins"
	if a.Overridden() {
		detail = "active: " + a.Summary() + " (" + clipin.ResetCommand + " removes it)"
	}
	out := []doctorCheck{{Route: doctorPins, Name: "agent CLI override", Detail: detail}}
	for _, n := range notes {
		out = append(out, doctorCheck{Route: doctorPins, Name: "agent CLI override", State: checkSkipped, Detail: n})
	}
	return out
}

// containerChecks are a Linux host's container route: the docker CLI, its daemon, buildx, compose, the image and the
// container runtime.
func containerChecks(ctx context.Context, env doctorEnv) []doctorCheck {
	var out []doctorCheck
	add := func(c doctorCheck) { out = append(out, c) }
	// Every container route check is required.
	missing := func(name, detail, fix string) doctorCheck {
		return doctorCheck{Route: doctorContainer, Name: name, State: checkMissing, Detail: detail, Fix: fix, Required: true}
	}
	skipped := func(name, why string) doctorCheck {
		return doctorCheck{Route: doctorContainer, Name: name, State: checkSkipped, Detail: why}
	}
	found := func(name, detail string) doctorCheck {
		return doctorCheck{Route: doctorContainer, Name: name, Detail: detail}
	}
	cliErr := env.DockerCLI()
	if cliErr != nil {
		add(missing("docker CLI", "not found", docker.InstallHint(env.GOOS)))
		for _, n := range []string{"docker daemon", "docker buildx (BuildKit)", "docker compose", checkImage, "container runtime"} {
			add(skipped(n, "needs the docker CLI"))
		}
	} else {
		add(found("docker CLI", ""))
		daemonUp := false
		if v, err := env.Docker(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
			add(missing("docker daemon", "does not answer", docker.DaemonHint(env.GOOS)))
		} else {
			daemonUp = true
			add(found("docker daemon", "Docker Engine "+firstLine(v)))
		}
		for _, p := range []struct{ name, sub, hint string }{
			{"docker buildx (BuildKit)", "buildx", docker.BuildxHint(env.GOOS)},
			{"docker compose", "compose", docker.ComposeHint(env.GOOS)},
		} {
			if v, err := env.Docker(ctx, p.sub, "version"); err != nil {
				add(missing(p.name, "`docker "+p.sub+" version` fails", p.hint))
			} else {
				add(found(p.name, firstLine(v)))
			}
		}
		switch {
		case !daemonUp:
			add(skipped(checkImage, "needs the docker daemon"))
			add(skipped("container runtime", "needs the docker daemon"))
		default:
			if err := env.Image(ctx); err != nil {
				add(missing(checkImage, firstLine(err.Error()), "emu build refresh"))
			} else {
				add(found(checkImage, "built from this emu binary's assets"))
			}
			if rt, err := env.ContainerRuntime(ctx); err != nil {
				add(missing("container runtime", firstLine(err.Error()), "register it with the Docker daemon, or correct container_runtime in policy.toml"))
			} else {
				add(found("container runtime", rt))
			}
		}
	}
	return out
}

// envFileCheck reports whether the env file, where provider keys and tokens live, exists. It is not required: a
// session can log in at the tool's own prompt, or use a shared login (emu login add). It never reads the file.
func envFileCheck(look func() (string, error)) doctorCheck {
	path, err := look()
	if err == nil {
		return doctorCheck{Route: doctorCreds, Name: "env file", Detail: path}
	}
	return doctorCheck{Route: doctorCreds, Name: "env file", State: checkMissing, Detail: path + " does not exist",
		Fix: "create it at mode 600, one NAME=value line per key (docs/guides/credentials.md)"}
}

// reapCronLine is the crontab line that runs the installed emu reap every minute on a Linux host.
const reapCronLine = "* * * * * $HOME/.local/bin/emu reap"

// linuxReaperCheck reports whether something schedules `emu reap` on Linux. emu installs no scheduler there, so when
// none is found the check says what to set up. Like the macOS reaper check it is not required: it never changes the
// exit status.
func linuxReaperCheck(scheduled bool) doctorCheck {
	if scheduled {
		return doctorCheck{Route: doctorReaper, Name: "scheduled `emu reap`", Detail: "a cron entry or systemd user timer runs it"}
	}
	return doctorCheck{Route: doctorReaper, Name: "scheduled `emu reap`", State: checkMissing,
		Detail: "not scheduled: a session whose emu run is killed keeps running",
		Fix: "crontab line `" + reapCronLine + "`, with your shell's DOCKER_* and EMU_* " +
			"(docs/reference/doctor.md)"}
}

// macosChecks are a macOS host's: the VMs' tool, the Linux golden and the proxy VM, which every session needs
// (required), the macOS VM route's pf helper, which a host that runs only Linux VMs does without (D-565), and build
// tools, the container route's leftovers, srt, and the reaper's LaunchAgent. No check asks for Docker (D-512). Xcode
// and Swift are needed only to build emu from source, so an installed emu runs without them.
func macosChecks(ctx context.Context, env doctorEnv) []doctorCheck {
	out := linuxVMChecks(ctx, env)
	add := func(c doctorCheck) { out = append(out, c) }

	pf, state, err := env.PFHelper(ctx)
	if err != nil {
		pf = append(pf, err.Error())
	}
	helper := doctorCheck{Route: doctorVM, Name: "pf helper vm-pf and its sudoers rule", Detail: state}
	if len(pf) > 0 {
		helper.State, helper.Detail = checkMissing, strings.Join(pf, "; ")
		helper.Fix = "emu vm install (needs sudo; only macOS VM sessions need it)"
	}
	add(helper)

	// Xcode and Swift build emu-vm and emu-confirm (`just build`); an installed emu does not run them, so an absent or
	// old one is skipped (optional), never missing.
	const sourceOnly = "optional: only needed to build emu from source (just build)"
	xcode, xerr := env.Run(ctx, "xcode-select", "-p")
	if xerr != nil {
		add(doctorCheck{Route: doctorVM, Name: "Xcode", State: checkSkipped,
			Detail: "no developer directory selected; " + sourceOnly})
	} else {
		add(doctorCheck{Route: doctorVM, Name: "Xcode", Detail: firstLine(xcode)})
	}
	ver, serr := env.Run(ctx, "swift", "--version")
	switch m := swiftVersion.FindStringSubmatch(ver); {
	case serr != nil:
		add(doctorCheck{Route: doctorVM, Name: "Swift " + strconv.Itoa(swiftMajor), State: checkSkipped,
			Detail: "swift not found; " + sourceOnly})
	case m == nil || atoi(m[1]) < swiftMajor:
		add(doctorCheck{Route: doctorVM, Name: "Swift " + strconv.Itoa(swiftMajor), State: checkSkipped,
			Detail: firstLine(ver) + "; building from source needs Swift " + strconv.Itoa(swiftMajor) + " or newer"})
	default:
		add(doctorCheck{Route: doctorVM, Name: "Swift " + strconv.Itoa(swiftMajor), Detail: firstLine(ver)})
	}

	golden := tryTail{joint: sys.RunJoint, command: "emu vm doctor"}
	add(doctorCheck{Route: doctorVM, Name: "golden image", State: checkSkipped, Detail: "booting one is slow" + golden.joint + golden.command, try: golden})
	if c, ok := leftoverCheck(ctx, env); ok {
		add(c)
	}
	add(srtCheck(ctx, env))
	return append(out, macReaperChecks(ctx, env)...)
}

// macReaperChecks are the reaper's on macOS: its LaunchAgent is loaded and runs the installed emu, at this binary's
// version.
func macReaperChecks(ctx context.Context, env doctorEnv) []doctorCheck {
	const agent = "LaunchAgent " + reapAgent
	if !env.ReapLoaded() {
		return []doctorCheck{{Route: doctorReaper, Name: agent, State: checkMissing, Detail: "not loaded",
			Fix: "emu install (from a release), or just install (in emu's checkout)"}}
	}
	out := []doctorCheck{{Route: doctorReaper, Name: agent, Detail: "loaded"}, reapVersionCheck(ctx, env)}
	if c, ok := reapLoadedCheck(ctx, env); ok {
		out = append(out, c)
	}
	return out
}

// linuxVMChecks are what every session of a macOS host needs (required): emu-vm, which runs the VMs of both routes, the
// Linux golden, the helper images the proxy VM loads, and the proxy VM every session leaves through (a stopped one is no
// problem: the next session boots it). The memory cap is not required: a repo's mem or --mem may still fit under it.
func linuxVMChecks(ctx context.Context, env doctorEnv) []doctorCheck {
	var out []doctorCheck
	check := func(name string, p []string, fix string) {
		c := doctorCheck{Route: doctorLinuxVM, Name: name, Required: true}
		if len(p) > 0 {
			c.State, c.Detail, c.Fix = checkMissing, strings.Join(p, "; "), fix
		}
		out = append(out, c)
	}
	check("emu-vm", env.EmuVM(ctx), "just install")
	check(checkLinuxGolden, env.LinuxGolden(), "emu vm golden linux")
	check(checkProxyHelpers, env.ProxyHelpers(), "emu build base, then emu vm golden linux")
	detail, problem := env.ProxyVM()
	c := doctorCheck{Route: doctorLinuxVM, Name: "proxy VM", Detail: detail}
	if problem != "" {
		c.State, c.Detail, c.Fix = checkMissing, problem, "emu vm proxy status (why it stopped), then emu up"
	}
	out = append(out, c)
	detail, problem = env.SessionRoom()
	c = doctorCheck{Route: doctorLinuxVM, Name: "VM memory cap", Detail: detail}
	if problem != "" {
		c.State, c.Detail, c.Fix = checkMissing, problem, "lower mem or raise vm_mem in policy.toml"
	}
	return append(out, c)
}

// leftoverCheck names this instance's emu volumes (label emu=1: the container route's workspaces and HOMEs, its
// proxy's log), with the report command and the command that removes them, when the host's Docker answers and holds
// any (D-512). It is one informational line, skipped rather than missing: emu no longer uses them on macOS, so they
// are no gap in any requirement.
func leftoverCheck(ctx context.Context, env doctorEnv) (doctorCheck, bool) {
	if env.DockerCLI() != nil {
		return doctorCheck{}, false
	}
	if _, err := env.Docker(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
		return doctorCheck{}, false
	}
	vols, err := env.LeftoverVolumes(ctx)
	if err != nil || len(vols) == 0 {
		return doctorCheck{}, false
	}
	return doctorCheck{Route: doctorLeftover, Name: "Docker volumes", State: checkSkipped,
		Detail: fmt.Sprintf("%d volume(s) of the old container route (workspaces, HOMEs with logins, logs); "+
			"check `emu doctor --legacy` for unsaved work before `docker volume rm %s`",
			len(vols), strings.Join(vols, " "))}, true
}

// srtCheck reports whether srt is on PATH and at least hostprofile.MinSRT.
func srtCheck(ctx context.Context, env doctorEnv) doctorCheck {
	const name = "srt (sandbox-runtime)"
	p, err := env.Look("srt")
	if err != nil {
		return doctorCheck{Route: doctorHost, Name: name, State: checkMissing, Detail: "not on PATH",
			Fix: "npm install -g @anthropic-ai/sandbox-runtime"}
	}
	out, err := env.Run(ctx, p, "--version")
	if problem := hostprofile.SRTVersionProblem(out, err); problem != "" {
		return doctorCheck{Route: doctorHost, Name: name, State: checkMissing, Detail: problem,
			Fix: "npm install -g @anthropic-ai/sandbox-runtime@latest (at least " + hostprofile.MinSRT + ")"}
	}
	return doctorCheck{Route: doctorHost, Name: name, Detail: p + " " + firstLine(out)}
}

// reapVersionCheck compares the binary the reap agent runs with this one: the agent does the enforcement, and `just
// install` is what replaces it. A binary it cannot read or run is reported as missing too.
func reapVersionCheck(ctx context.Context, env doctorEnv) doctorCheck {
	name := "binary of " + reapAgent
	const fix = "emu install (from a release), or just install (in emu's checkout)"
	prog, err := env.ReapBinary()
	if err != nil {
		return doctorCheck{Route: doctorReaper, Name: name, State: checkMissing, Detail: "cannot read its plist: " + firstLine(err.Error()), Fix: fix}
	}
	theirs, err := env.ReapVersion(ctx, prog)
	if err != nil {
		return doctorCheck{Route: doctorReaper, Name: name, State: checkMissing, Detail: prog + " does not run: " + firstLine(err.Error()), Fix: fix}
	}
	ours, err := env.OwnVersion()
	if err != nil {
		return doctorCheck{Route: doctorReaper, Name: name, State: checkSkipped, Detail: "this binary's version is unknown: " + firstLine(err.Error())}
	}
	if theirs != ours {
		return doctorCheck{Route: doctorReaper, Name: name, State: checkMissing,
			Detail: prog + " is " + theirs + ", not this binary's " + ours, Fix: fix}
	}
	return doctorCheck{Route: doctorReaper, Name: name, Detail: prog + " is this version"}
}

// reapLoadedCheck compares the program launchd runs for the loaded reap agent with the emu `emu install` puts in place:
// an agent loaded by an older build keeps running that build's program until `just install` reloads it. It reports
// nothing when they match, or when launchd's answer or the install path is unknown (the other reaper checks speak
// then).
func reapLoadedCheck(ctx context.Context, env doctorEnv) (doctorCheck, bool) {
	loaded, err := env.ReapLoadedProgram(ctx)
	if err != nil || loaded == "" {
		return doctorCheck{}, false
	}
	want, err := env.ReapInstalled()
	if err != nil || filepath.Clean(loaded) == filepath.Clean(want) {
		return doctorCheck{}, false
	}
	return doctorCheck{Route: doctorReaper, Name: "program of loaded " + reapAgent, State: checkMissing,
		Detail: "launchd runs " + loaded + ", not the installed " + want,
		Fix:    "just install (in emu's checkout), or emu install (from a release)"}, true
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// printDoctor writes the report, grouped by route, each missing check followed by its fix, and returns how many
// required checks are missing.
func printDoctor(w io.Writer, checks []doctorCheck) (failed int) {
	route := ""
	for _, c := range checks {
		if c.Route != route {
			route = c.Route
			_, _ = fmt.Fprintf(w, "%s:\n", route)
		}
		tag := checkStateNames[c.State]
		if c.State == checkMissing {
			tag = strings.ToUpper(tag)
		}
		kind := sys.StepLine
		switch {
		case c.State == checkMissing && c.Required:
			kind = sys.ErrorLine
		case c.State == checkMissing:
			kind = sys.WarnLine
		}
		tag = fmt.Sprintf("%-8s", tag)
		if c.State != checkSkipped {
			tag = sys.Mark(w, kind, tag)
		}
		line := fmt.Sprintf("  %s %s", tag, c.Name)
		if detail := strings.TrimSuffix(c.Detail, c.try.joint+c.try.command+c.try.after); detail != "" {
			line += ": " + detail
		}
		_, _ = fmt.Fprintln(w, line)
		if c.try.command != "" {
			_, _ = fmt.Fprintf(w, "         %s\n", sys.TryLine(c.try.command))
		}
		if c.State == checkMissing {
			_, _ = fmt.Fprintf(w, "           fix: %s\n", c.Fix)
			if c.Required {
				failed++
			}
		}
	}
	return failed
}

// doctorDoc is `emu doctor --json`: every check in report order. OK is false when a required check is missing, which
// is also when emu doctor exits 1 (Failed counts them). Checks are the report's lines: Route groups them, State is ok,
// missing or skipped, Fix is the command or step that makes a missing check pass ("" otherwise), Required says whether
// a missing check fails the command; the others only matter to the route or feature they belong to. Detail is what the
// host's tools said, one line.
type doctorDoc struct {
	OK     bool             `json:"ok"`
	Failed int              `json:"failed"`
	Checks []doctorCheckDoc `json:"checks"`
}

type doctorCheckDoc struct {
	Route    string `json:"route"`
	Name     string `json:"name"`
	State    string `json:"state"`
	Detail   string `json:"detail"`
	Fix      string `json:"fix"`
	Required bool   `json:"required"`
}

// checkStateNames are the states of a check in the text report (upper-cased there for a missing one) and in --json.
var checkStateNames = map[checkState]string{checkOK: "ok", checkMissing: "missing", checkSkipped: "skipped"}

// docOf is checks as the document, and how many required ones are missing.
func docOf(checks []doctorCheck) doctorDoc {
	d := doctorDoc{Checks: make([]doctorCheckDoc, len(checks))}
	for i, c := range checks {
		d.Checks[i] = doctorCheckDoc{c.Route, c.Name, checkStateNames[c.State], sys.SanitizeLine(c.Detail), c.Fix, c.Required}
		if c.State == checkMissing && c.Required {
			d.Failed++
		}
	}
	d.OK = d.Failed == 0
	return d
}

// reportDoctor writes checks to w as text or as the document, and fails when a required check is missing.
func reportDoctor(w io.Writer, checks []doctorCheck, asJSON bool) error {
	failed := 0
	if asJSON {
		d := docOf(checks)
		if err := sys.WriteJSON(w, d); err != nil {
			return err
		}
		failed = d.Failed
	} else {
		failed = printDoctor(w, checks)
	}
	switch {
	case failed > 0 && asJSON:
		return sys.Errorf("%d required check(s) failed; the fixes are the \"fix\" fields of the document", failed)
	case failed > 0:
		return sys.Errorf("%d required check(s) failed; the fixes are listed above", failed)
	}
	return nil
}

func (o doctorCommand) Exec(c *config.Config) error {
	ctx := context.Background()
	if o.legacy {
		return legacyReport(ctx, os.Stdout, hostDoctorEnv(c), func(each func(dockerdriver.LegacyVolume)) error {
			return dockerdriver.ScanLegacy(ctx, c, each)
		})
	}
	var task *taskDoctor
	if o.taskRepo != "" {
		t, err := hostTaskDoctor(ctx, c, o.taskRepo)
		if err != nil {
			return err
		}
		task = &t
	}
	checks := runDoctor(ctx, hostDoctorEnv(c))
	if task != nil {
		checks = append(checks, taskChecks(*task)...)
	}
	err := reportDoctor(os.Stdout, checks, o.json)
	if !o.hooks {
		return err
	}
	trialErr := tryHooks(os.Stdout, *task, func(args []string, out io.Writer) (int, error) {
		ro, err := emu.ParseRun(args)
		if err != nil {
			return 0, err
		}
		ro.Stdout = out
		return emu.RunTrial(ctx, c, ro)
	})
	if trialErr != nil {
		return trialErr
	}
	return err
}

// legacyReport is `emu doctor --legacy`: for each workspace volume of the old container route, its repo, the commits
// its refs hold that the host repo lacks, and its uncommitted file count. It writes nothing. scan reads the volumes
// (dockerdriver.ScanLegacy) and calls its argument with each as it finishes; a host without a working Docker has
// nothing to report.
func legacyReport(ctx context.Context, w io.Writer, env doctorEnv, scan func(each func(dockerdriver.LegacyVolume)) error) error {
	if err := env.DockerCLI(); err != nil {
		return sys.Errorf("no docker CLI, so there are no legacy volumes to read: %v", err)
	}
	if _, err := env.Docker(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
		return sys.Errorf("the docker daemon does not answer: legacy volumes not read")
	}
	n, unsaved, unread := 0, 0, 0
	err := scan(func(v dockerdriver.LegacyVolume) {
		n++
		repoName := v.Repo
		if repoName == "" {
			repoName = "(no repo label)"
		}
		if v.Problem != "" {
			unread++
			_, _ = fmt.Fprintf(w, "%s\n  repo %s\n  not read: %s\n", v.Volume, sys.SanitizeLine(repoName), sys.SanitizeLine(v.Problem))
			return
		}
		if v.Missing > 0 || v.Uncommitted > 0 {
			unsaved++
		}
		line := fmt.Sprintf("  %d commit(s) the host repo lacks", v.Missing)
		if len(v.Branches) > 0 {
			line += " (branches " + strings.Join(v.Branches, ", ") + ")"
		}
		_, _ = fmt.Fprintf(w, "%s\n  repo %s\n%s; %d uncommitted file(s)\n", v.Volume, sys.SanitizeLine(repoName), sys.SanitizeLine(line), v.Uncommitted)
	})
	if err != nil {
		return err
	}
	switch {
	case n == 0:
		_, _ = fmt.Fprintln(w, "no workspace volumes of the earlier container route")
	case unread == 0:
		_, _ = fmt.Fprintf(w, "%d workspace volume(s), %d holding work the host repo lacks; nothing was changed\n  remove one you no longer need:\n%s\n", n, unsaved, sys.TryLine("docker volume rm NAME"))
	case unread == n:
		_, _ = fmt.Fprintf(w, "%d workspace volume(s), %d not read; nothing was changed\n  do not remove them: what they hold is unknown\n", n, unread)
	default:
		_, _ = fmt.Fprintf(w, "%d workspace volume(s), %d holding work the host repo lacks; nothing was changed\n"+
			"  %d not read, contents unknown: do not remove those\n  remove one that was read and you no longer need:\n%s\n", n, unsaved, unread, sys.TryLine("docker volume rm NAME"))
	}
	return nil
}

// hostProbeLimit bounds each probe of the host: a hung daemon must not hang the report.
const hostProbeLimit = 20 * time.Second

// schedulesReap reports whether out, a crontab or a timer listing, has a line that runs emu reap: one that names it
// and is not a crontab comment.
func schedulesReap(out string) bool {
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "#") && (strings.Contains(line, "emu reap") || strings.Contains(line, "emu-reap")) {
			return true
		}
	}
	return false
}

// reapScheduled reports whether cron or a systemd timer schedules emu reap.
func reapScheduled(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, hostProbeLimit)
	defer cancel()
	for _, c := range [][]string{{"crontab", "-l"}, {"systemctl", "--user", "list-timers", "--all", "--no-legend"}} {
		out, err := exec.CommandContext(ctx, c[0], c[1:]...).Output()
		if err == nil && schedulesReap(string(out)) {
			return true
		}
	}
	return false
}

// reapBinary is the program the reap LaunchAgent runs.
func reapBinary() (string, error) {
	a, err := schedule.StdAgents()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(a.Definition(reapAgent))
	if err != nil {
		return "", err
	}
	return schedule.PlistProgram(data)
}

// hostDoctorEnv is the real host.
func hostDoctorEnv(c *config.Config) doctorEnv {
	const limit = hostProbeLimit
	return doctorEnv{
		GOOS: runtime.GOOS,
		ReapLoaded: func() bool {
			a, err := schedule.StdAgents()
			return err == nil && a.Loaded(reapAgent)
		},
		ReapScheduled: reapScheduled,
		DockerCLI:     func() error { return docker.ResolvedDocker().Err },
		Docker: func(ctx context.Context, args ...string) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			out, err := docker.DockerContext(ctx, args...).CombinedOutput()
			return string(out), err
		},
		Image:            func(ctx context.Context) error { return dockerdriver.CheckImage(ctx, c) },
		ContainerRuntime: func(ctx context.Context) (string, error) { return dockerdriver.RuntimeStatus(ctx, c) },
		Run: func(ctx context.Context, name string, args ...string) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
			return string(out), err
		},
		Look:         exec.LookPath,
		PFHelper:     func(context.Context) ([]string, string, error) { return vmdriver.PFHelperProblems(c) },
		EmuVM:        func(ctx context.Context) []string { return vmdriver.EmuVMProblems(ctx, c) },
		LinuxGolden:  func() []string { return vmdriver.LinuxGoldenProblems(c) },
		ProxyHelpers: func() []string { return vmdriver.ProxyHelperProblems(c) },
		LeftoverVolumes: func(ctx context.Context) ([]string, error) {
			ctx, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			return dockerdriver.LeftoverVolumes(ctx)
		},
		ProxyVM:           func() (string, string) { return vmdriver.ProxyVMDoctor(c) },
		SessionRoom:       func() (string, string) { return vmdriver.SessionRoom(c) },
		ReapBinary:        reapBinary,
		ReapLoadedProgram: reapLoadedProgram,
		ReapInstalled:     reapInstalledProgram,
		ReapVersion:       reapProgramVersion,
		OwnVersion: func() (string, error) {
			sum, err := config.AssetDigest(shipped.Assets)
			if err != nil {
				return "", err
			}
			return versionLine(buildInfo(), sum), nil
		},
		Source:        func() (string, string) { return sourceCheckout, buildRevision(buildInfo()) },
		CLIPins:       func() (clipin.Active, []string, error) { return clipin.Load(c.HostStateDir) },
		CommitsBehind: commitsBehind,
		EnvFile: func() (string, error) {
			path := filepath.Join(c.ConfigDir, "env")
			_, err := os.Stat(path)
			return path, err
		},
	}
}

// reapLoadedProgram is the program launchd runs for the loaded reaper agent.
func reapLoadedProgram(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, hostProbeLimit)
	defer cancel()
	out, err := exec.CommandContext(ctx, "launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), reapAgent)).Output()
	if err != nil {
		return "", err
	}
	return launchctlProgram(string(out)), nil
}

// reapInstalledProgram is the emu `emu install` leaves in the user's bin directory.
func reapInstalledProgram() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin", "emu"), err
}

// reapProgramVersion is the version line program prints.
func reapProgramVersion(ctx context.Context, program string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, hostProbeLimit)
	defer cancel()
	out, err := exec.CommandContext(ctx, program, "version").Output()
	return strings.TrimSpace(string(out)), err
}

// launchctlProgram is the program of a `launchctl print` report ("" when it names none).
func launchctlProgram(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "program = "); ok {
			return v
		}
	}
	return ""
}
