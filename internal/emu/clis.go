package emu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/policy"
	repopkg "github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
	"github.com/jpease/emu/internal/workspace"
)

// cliRoute is what an attended emu run asks of its route about the agent CLIs (D-556): the artifact its sessions run
// (the container image, the Linux golden, the macOS golden), whether it is behind the active pins, which version of a
// CLI it runs, and how to rebuild it or match a CLI into it.
type cliRoute struct {
	what string // "the container image", ...
	cost string // what a match costs, for the prompt
	fix  string // the command that rebuilds the artifact
	// others says, after a match, what the match did not rebuild ("" when it leaves nothing behind).
	others string
	// behind reports whether the artifact is not built from the active pins a; warn says so without a terminal (the
	// container and Linux VM routes refuse the session themselves, naming fix).
	behind func(ctx context.Context, a clipin.Active) bool
	warn   bool
	// runs is the version of t the artifact runs, with the active pins a; rebuilt says it was just rebuilt from them.
	runs    func(t tool.Tool, a clipin.Active, rebuilt bool) string
	rebuild func(ctx context.Context) error
	match   func(ctx context.Context, t tool.Tool, v string) error
}

// activeVersion is the version the active pins give t: the artifact runs it once it is current.
func activeVersion(t tool.Tool, a clipin.Active, _ bool) string { return a.Manifest().Version(t) }

// cliRouteFor is the route of kind for a session with options o.
func cliRouteFor(c *config.Config, kind workspace.Kind, o *driver.RunOptions) cliRoute {
	ext := o.Image
	switch kind {
	case workspace.KindLinuxVM:
		return cliRoute{
			what: "the Linux golden", fix: "emu build refresh && emu vm golden linux",
			others:  "other image extensions keep their old CLIs until rebuilt\n" + sys.TryLine("emu build refresh && emu vm golden linux"),
			cost:    "the image that all Linux VM sessions on this host use: many minutes",
			behind:  func(context.Context, clipin.Active) bool { return !vmdriver.LinuxGoldenCurrent(c) },
			runs:    activeVersion,
			rebuild: func(ctx context.Context) error { return vmdriver.RebuildLinuxVM(ctx, c, ext) },
			match: func(ctx context.Context, t tool.Tool, v string) error {
				return vmdriver.MatchLinuxVM(ctx, c, t, v, ext)
			},
		}
	case workspace.KindMacOS:
		golden := func() (map[tool.Tool]string, bool) { return vmdriver.MacGoldenCLIs(c, o.Golden) }
		return cliRoute{
			what: "the macOS golden", fix: "emu vm golden provision", warn: true,
			cost: "the macOS image that all macOS VM sessions on this host use: an hour or more",
			behind: func(_ context.Context, a clipin.Active) bool {
				have, ok := golden()
				if !ok {
					return false // provisioned before emu recorded its CLIs: nothing to compare
				}
				for _, t := range clipin.Tools() {
					if v, ok := have[t]; ok && v != a.Manifest().Version(t) {
						return true
					}
				}
				return false
			},
			runs: func(t tool.Tool, a clipin.Active, rebuilt bool) string {
				if have, ok := golden(); ok && !rebuilt && have[t] != "" {
					return have[t]
				}
				return a.Manifest().Version(t)
			},
			rebuild: func(ctx context.Context) error { return vmdriver.RebuildMacOS(ctx, c, nil) },
			match:   func(ctx context.Context, t tool.Tool, v string) error { return vmdriver.MatchMacOS(ctx, c, t, v) },
		}
	}
	return cliRoute{
		what: "the container image", fix: "emu build refresh",
		others: "other image extensions keep their old CLIs until rebuilt\n" + sys.TryLine("emu build refresh"),
		cost:   "the container image: a few minutes",
		behind: func(context.Context, clipin.Active) bool {
			current, err := dockerdriver.BaseCurrent(c)
			return err == nil && !current
		},
		runs: activeVersion,
		rebuild: func(ctx context.Context) error {
			if err := dockerdriver.MakeBase(ctx, c, false); err != nil {
				return err
			}
			return buildExt(c, ext)
		},
		match: func(ctx context.Context, t tool.Tool, v string) error {
			return dockerdriver.MatchBase(ctx, c, t, v, ext)
		},
	}
}

// buildExt rebuilds the run's image extension n on the new base; "" is none.
func buildExt(c *config.Config, n imageext.Name) error {
	if n == "" {
		return nil
	}
	return dockerdriver.BuildExtension(c, n)
}

// cliHook is the check an attended emu run makes of its tool's CLI before the session (D-556).
type cliHook struct {
	store clipin.Store
	con   sys.Console
	route cliRoute
	probe func(ctx context.Context, t tool.Tool) (version, bin string)
	trial bool // --golden NAME: warn only, never build
	keep  bool // cli_match = "keep": the host's CLI is neither probed nor asked about
	// policyFile is the policy file's path, for messages, and setKeep sets cli_match = "keep" in it.
	policyFile string
	setKeep    func() error
}

// cliCheck is emu run's agent CLI check, run by runIn for an attended run only: emu task runs and the trial session
// of emu doctor --task --hooks never ask. Tests replace it.
var cliCheck = func(ctx context.Context, c *config.Config, d driver.Driver, o *driver.RunOptions, root repopkg.Path) error {
	if _, ok := clipin.Package(o.Tool); !ok {
		return nil
	}
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	h := cliHook{store: clipin.Open(c.HostStateDir), con: sys.StdConsole(), route: cliRouteFor(c, d.Kind(), o),
		keep: p.KeepCLIs, policyFile: filepath.Join(c.ConfigDir, policy.PolicyFile), setKeep: func() error { return policy.SetKeepCLIs(c) },
		// Skip the repo and emu's own state and temp directories, where exported workspaces and staged files live.
		probe: clipin.NewProber(c.HostStateDir, root.String(), c.StateDir, c.TmpDir).HostVersion, trial: o.Golden != ""}
	return h.run(ctx, o.Tool)
}

// the answers of the match prompt
const (
	keepPin = iota
	keepQuiet
	matchHost
	neverAsk
)

// run checks t: it says what the store dropped or suspended, offers to rebuild the route's artifact when it is behind
// the active pins, then, unless h.keep, compares the host's t with the version the session runs and, when they differ,
// asks whether to keep it, keep it and stop asking for that host version, match the host, or never ask again. Without a
// terminal, with --no-input or with a trial golden it only warns. After a refused or failed match it says why and asks
// whether to go on with the version the session had; anything but yes stops the run.
func (h cliHook) run(ctx context.Context, t tool.Tool) error {
	st, active, err := h.load()
	if err != nil {
		return err
	}
	canAsk := h.con.CanAsk() && !h.trial
	rebuilt, err := h.offerRebuild(ctx, active, canAsk)
	if err != nil {
		return err
	}
	if h.keep {
		return nil
	}
	runs := h.route.runs(t, active, rebuilt)
	host, bin := h.probe(ctx, t)
	if host == "" || host == runs || st.Quieted(t, host) {
		return nil
	}
	whose := "emu's pin"
	if active.Overrides[t] == runs {
		whose = "your override"
	}
	if !canAsk {
		sys.Say(h.con.Out, sys.WarnLine, "%s on this host is %s %s; this session runs %s (%s)\n  to match it or stop this warning, run at a terminal:\n%s",
			bin, t, host, runs, whose, sys.TryLine("emu run "+string(t)))
		return nil
	}
	choice, err := h.ask(t, host, runs, bin, active)
	if err != nil {
		return err
	}
	return h.answer(ctx, choice, t, host, runs)
}

// load prunes the store, saying what it dropped or suspended, and returns it with the active pins it makes.
func (h cliHook) load() (clipin.State, clipin.Active, error) {
	emb, err := clipin.Embedded()
	if err != nil {
		return clipin.State{}, clipin.Active{}, err
	}
	notes, err := h.store.Prune(emb)
	if err != nil {
		return clipin.State{}, clipin.Active{}, err
	}
	for _, n := range notes {
		sys.Say(h.con.Out, sys.NoteLine, "%s", n)
	}
	st, err := h.store.Read()
	if err != nil {
		return st, clipin.Active{}, err
	}
	active, _ := clipin.Resolve(st, emb)
	return st, active, nil
}

// offerRebuild offers, when canAsk, to rebuild the route's artifact when it is behind the active pins, and reports
// whether it did; without a terminal a route that does not refuse such an artifact itself warns.
func (h cliHook) offerRebuild(ctx context.Context, active clipin.Active, canAsk bool) (bool, error) {
	if !h.route.behind(ctx, active) {
		return false, nil
	}
	if !canAsk {
		if h.route.warn {
			sys.Say(h.con.Out, sys.WarnLine, "%s is not built from the agent CLI pins in use (%s)\n%s", h.route.what, pinsNamed(active), sys.TryLine(h.route.fix))
		}
		return false, nil
	}
	yes, err := h.con.Ask(fmt.Sprintf("%s is not built from the agent CLI pins in use (%s); rebuild it now with %s?", h.route.what, pinsNamed(active), h.route.fix))
	if err != nil || !yes {
		return false, err
	}
	if err := h.route.rebuild(ctx); err != nil {
		sys.Say(h.con.Out, sys.ErrorLine, "rebuilding %s failed: %v", h.route.what, err)
		return false, nil
	}
	return true, nil
}

// answer acts on the prompt's answer for the host's t at host, the session running runs.
func (h cliHook) answer(ctx context.Context, choice int, t tool.Tool, host, runs string) error {
	switch choice {
	case keepQuiet:
		if err := h.store.Quiet(t, host); err != nil {
			return err
		}
		sys.Say(h.con.Out, sys.StepLine, "running %s %s; emu will not ask about %s %s again\n  %s %s asks again", t, runs, t, host, clipin.ResetCommand, t)
	case neverAsk:
		if err := h.setKeep(); err != nil {
			sys.Say(h.con.Out, sys.WarnLine, "cli_match is not set: %v; running %s %s\n  fix: add %s at the top of %s", err, t, runs, policy.KeepCLIsLine, h.policyFile)
			return nil
		}
		sys.Say(h.con.Out, sys.StepLine, "running %s %s; emu will not ask about host versions again\n  %s in %s; remove it to be asked", t, runs, policy.KeepCLIsLine, h.policyFile)
	case matchHost:
		if err := h.route.match(ctx, t, host); err != nil {
			var me clipin.MatchError
			if !errors.As(err, &me) {
				err = fmt.Errorf("the build failed: %w", err)
			}
			sys.Say(h.con.Out, sys.ErrorLine, "%s %s not matched: %v; no session has started", t, host, err)
			con := h.con
			con.In = byteReader{h.con.In}
			yes, err := con.Ask(fmt.Sprintf("Continue on %s %s?", t, runs))
			if err != nil {
				return err
			}
			if !yes {
				return fmt.Errorf("cancelled; %s %s was not matched and no session started", t, host)
			}
			return nil
		}
		sys.Say(h.con.Out, sys.StepLine, "matched: this session runs %s %s (%s removes the override)", t, host, clipin.ResetCommand)
		if h.route.others != "" {
			sys.Say(h.con.Out, sys.NoteLine, "%s", h.route.others)
		}
	default:
		sys.Say(h.con.Out, sys.StepLine, "running %s %s", t, runs)
	}
	return nil
}

// say writes to the console's stream; a failed write to the terminal is not the run's to stop.
func (h cliHook) say(format string, a ...any) { _, _ = fmt.Fprintf(h.con.Out, format, a...) }

// byteReader hands out one byte per Read, so the buffered reader of sys.Console.Ask takes nothing past the answered
// line; see readLine.
type byteReader struct{ r io.Reader }

func (b byteReader) Read(p []byte) (int, error) { return b.r.Read(p[:min(1, len(p))]) }

// readLine reads one line from r a byte at a time, so nothing after its newline is consumed: the session the run
// then starts reads the same stdin. End of input ends the line. (internal/sys is among the MCP gateway image's
// inputs, so a line reader there would change that image's digest and its image.pin line.)
func readLine(r io.Reader) (string, error) {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				return string(line), nil
			}
			line = append(line, b[0])
		}
		if errors.Is(err, io.EOF) {
			return string(line), nil
		}
		if err != nil {
			return string(line), err
		}
	}
}

// pinsNamed names the active pins: emu's own, or the override's.
func pinsNamed(a clipin.Active) string {
	if a.Overridden() {
		return "your override: " + a.Summary()
	}
	return "emu's pins"
}

// ask puts the question and reads one line: 2 keeps and stops asking for this host version, 3 matches, 4 keeps and
// never asks again, anything else (an empty line, end of input) keeps the version the session runs. It says which of
// the two versions emu has tested: its own pin, and no other.
func (h cliHook) ask(t tool.Tool, host, runs, bin string, active clipin.Active) (int, error) {
	m, err := clipin.ParseManifest(active.Embedded.Package)
	if err != nil {
		return keepPin, err
	}
	pin := m.Version(t)
	ran := "not emu's pin"
	switch runs {
	case pin:
		ran = "pinned and tested by emu"
	case active.Overrides[t]:
		ran = "your override; not tested by emu"
	}
	untested := " (not tested by emu)"
	if host == pin {
		untested = ""
	}
	width := max(len(host), len(runs))
	h.say("%s version mismatch\n\n  This host:     %-*s  (%s)\n  This session:  %-*s  (%s)\n\n", t, width, host, bin, width, runs, ran)
	h.say("  1) Use %s (default)\n  2) Use %s and don't ask again about %s\n  3) Use %s%s. First rebuilds\n     %s.\n  4) Use %s and never ask about host versions\n\nChoose [1/2/3/4]: ",
		runs, runs, host, host, untested, h.route.cost, runs)
	line, err := readLine(h.con.In)
	if err != nil {
		return keepPin, nil
	}
	switch strings.TrimSpace(line) {
	case "2":
		return keepQuiet, nil
	case "3":
		return matchHost, nil
	case "4":
		return neverAsk, nil
	}
	return keepPin, nil
}
