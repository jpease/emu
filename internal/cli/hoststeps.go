package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	vmdriver "github.com/jpease/emu/internal/driver/vm"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/sys"
)

// hostSteps are the steps emu setup and emu upgrade share. Each asks emu doctor's checks whether it has anything to do,
// so a finished step is skipped and a run that stopped goes on where it was. A step runs the emu command an owner would
// type, from the installed binary: the build being installed may sit in a directory that is deleted afterwards. Tests
// replace every field that touches the host.
type hostSteps struct {
	cmd  string // the command being run, e.g. "emu setup"
	w    io.Writer
	con  sys.Console
	inst installer
	env  doctorEnv
	// emu runs the installed emu with args on this terminal.
	emu func(args ...string) error
	// extensions names the image extensions that are out of date, in their own image or in the Linux golden.
	extensions func() ([]string, error)
	// buildBundle reports whether a build VM can boot (vm.HasBuildBundle); emu build needs one on macOS.
	buildBundle func() bool
}

// newHostSteps is hostSteps of the running build on this host, for the command cmd. The checks of emu-vm look at the
// installed one.
func newHostSteps(c *config.Config, cmd string) (hostSteps, error) {
	inst, err := hostInstaller(cmd)
	if err != nil {
		return hostSteps{}, err
	}
	installed := *c
	installed.ExeDir = inst.dstDir
	con := sys.StdConsole()
	return hostSteps{cmd: cmd, w: os.Stdout, con: con, inst: inst, env: hostDoctorEnv(&installed),
		emu: func(args ...string) error {
			if con.NoInput {
				args = append(args, noInputFlag)
			}
			return runOnTerminal(filepath.Join(inst.dstDir, "emu"), args...)
		},
		extensions:  func() ([]string, error) { return extensionsBehind(&installed) },
		buildBundle: func() bool { return vmdriver.HasBuildBundle(&installed) },
	}, nil
}

// runOnTerminal runs a program with this process's standard streams.
func runOnTerminal(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// extensionsBehind are the image extensions emu build refresh rebuilds and, on macOS, those the Linux golden holds an
// older copy of or lacks.
func extensionsBehind(c *config.Config) ([]string, error) {
	im := imageext.HostImages(c.HostStateDir)
	names, err := outdatedDefined(c, im, false)
	if err != nil || !macOSHost {
		return names, err
	}
	return outdatedInGolden(c, im, names)
}

// step runs an emu command. The command says itself what went wrong; the error says what to do then.
func (h hostSteps) step(args ...string) error {
	line := "emu " + strings.Join(args, " ")
	sys.Section(h.w, "%s", line)
	if err := h.emu(args...); err != nil {
		return sys.Errorf("%s stopped at %s (%v)\n  fix what it reports, then run %s again: it goes on from there", h.cmd, line, err, h.cmd)
	}
	return nil
}

// install copies this build's binaries into ~/.local/bin and loads the reaper, unless both are in place.
func (h hostSteps) install(ctx context.Context) (did bool, err error) {
	job, err := h.inst.check()
	if err != nil {
		return false, err
	}
	stale, err := h.installStale(ctx)
	if err != nil || !stale {
		return false, err
	}
	return true, h.inst.apply(job)
}

// installStale reports whether install has anything to do.
func (h hostSteps) installStale(ctx context.Context) (bool, error) {
	current, err := h.inst.current()
	if err != nil {
		return false, err
	}
	return !current || h.env.GOOS == "darwin" && !allOK(macReaperChecks(ctx, h.env)), nil
}

func allOK(checks []doctorCheck) bool {
	for _, c := range checks {
		if c.State == checkMissing {
			return false
		}
	}
	return true
}

// images makes the images every session needs: the session and helper images, the image extensions that are out of date
// and, on macOS, the Linux golden that holds them.
func (h hostSteps) images(ctx context.Context) (did bool, err error) {
	behind, err := h.imagesBehind(ctx)
	if err != nil || !behind {
		return false, err
	}
	if h.env.GOOS == "darwin" && !h.buildBundle() {
		// With published images this makes everything. A checkout whose images are not published gets the build bundle
		// alone, which emu build needs, and the command refuses after making it.
		if err := h.step("vm", "golden", "linux"); err != nil && !h.buildBundle() {
			return true, err
		}
		if behind, err = h.imagesBehind(ctx); err != nil || !behind {
			return true, err
		}
	}
	if err := h.step("build", "refresh"); err != nil {
		return true, err
	}
	if h.env.GOOS == "darwin" {
		if err := h.step("vm", "golden", "linux"); err != nil {
			return true, err
		}
	}
	behind, err = h.imagesBehind(ctx)
	if err == nil && behind {
		err = sys.Errorf("the images are still out of date after they were made; this says why\n%s", sys.TryLine("emu doctor"))
	}
	return true, err
}

// imagesBehind reports whether an image has to be made. It fails on a required check no image step fixes, such as a
// missing Docker, with that check's fix.
func (h hostSteps) imagesBehind(ctx context.Context) (bool, error) {
	checks := containerChecks
	if h.env.GOOS == "darwin" {
		checks = linuxVMChecks
	}
	behind := false
	var blocked []string
	for _, c := range checks(ctx, h.env) {
		if c.State != checkMissing || !c.Required {
			continue
		}
		switch c.Name {
		case checkImage, checkLinuxGolden, checkProxyHelpers:
			behind = true
		default:
			blocked = append(blocked, fmt.Sprintf("%s: %s\n  fix: %s", c.Name, c.Detail, c.Fix))
		}
	}
	if len(blocked) > 0 {
		return false, sys.Errorf("%s", strings.Join(blocked, "\n  "))
	}
	if behind {
		return true, nil
	}
	names, err := h.extensions()
	return len(names) > 0, err
}
