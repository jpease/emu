package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/schedule"
	"github.com/jpease/emu/internal/sys"
)

const installUsage = `usage: emu install [--dry-run]

Copy emu and the binaries beside it into ~/.local/bin. Run it from the directory that holds the binaries.

emu reap removes what a dead session left behind. On Linux it also stops containers past their deadline or below their
--min-free floor. On macOS it never stops a VM (emu-vm stops its own at the deadline). This command loads the
com.emu.reap LaunchAgent, which runs emu reap, on macOS. On Linux it prints how to schedule it and installs no unit.

  --dry-run   print what would be copied and, on macOS, the LaunchAgent, and change nothing

Docs: {docs}/install.md#installing
`

// installFiles are the binaries emu install copies on a host that runs goos, on macOS in the order just uninstall lists
// them. emu finds the others beside itself, and a lead tool's MCP configuration names ~/.local/bin/emu-taskctl. A Linux
// host has container sessions alone, so it needs neither the Swift tools nor the macOS guest's pre-check.
func installFiles(goos string) []string {
	if goos == "darwin" {
		return []string{
			"emu", "emu-vm", "emu-confirm", "emu-taskctl",
			"emu-precheck-linux-arm64", "emu-precheck-linux-amd64", "emu-precheck-darwin-arm64",
		}
	}
	return []string{"emu", "emu-taskctl", "emu-precheck-linux-arm64", "emu-precheck-linux-amd64"}
}

// retiredFiles are binaries an earlier emu installed that this one no longer ships: the macOS VM route's host key
// forwarder and MCP gateway, which run in the proxy VM now (D-511). emu install names any it finds and leaves them;
// just uninstall removes them with the rest.
var retiredFiles = []string{"emu-keyproxy", "emu-mcpgw"}

type installCommand struct{ dryRun bool }

func (installCommand) standalone() {}

func parseInstall(args []string) (Command, error) {
	rest, dry := sys.TakeFlag(args, "--dry-run")
	if _, err := operands(rest, 0); err != nil {
		return nil, err
	}
	return installCommand{dryRun: dry}, nil
}

func (o installCommand) Exec(*config.Config) error {
	i, err := hostInstaller("emu install")
	if err != nil {
		return err
	}
	return i.run(o.dryRun)
}

// installer copies a build's binaries into dstDir and, on macOS, loads the reaper that runs from there.
type installer struct {
	w      io.Writer
	goos   string
	agents schedule.Agents // the scheduler that runs emu reap on macOS; nil on Linux, where the owner schedules it
	srcDir string          // the directory of the build
	dstDir string          // ~/.local/bin
	logDir string          // holds the reaper's log
	path   string          // the PATH of this shell, which the reaper runs with
	// environ is the environment the reaper's EMU_* variables come from.
	environ []string
	// reapScheduled reports whether cron or a systemd timer runs emu reap (Linux).
	reapScheduled func(context.Context) bool
}

// hostInstaller is the installer of the running build on this host, for the command cmd.
func hostInstaller(cmd string) (installer, error) {
	i := installer{w: os.Stdout, goos: runtime.GOOS, path: os.Getenv("PATH"), environ: os.Environ(), reapScheduled: reapScheduled}
	if i.goos == "darwin" {
		if err := defaultInstanceOnly(cmd, instance.Name()); err != nil {
			return i, err
		}
		var err error
		if i.agents, err = schedule.StdAgents(); err != nil {
			return i, err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return i, err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return i, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return i, err
	}
	i.srcDir, i.dstDir, i.logDir = filepath.Dir(exe), filepath.Join(home, ".local", "bin"), sys.LogDir(home)
	return i, nil
}

// defaultInstanceOnly refuses cmd in a named instance on macOS (D-187): the reaper's LaunchAgent, which copies the
// EMU_* settings it is installed with, serves the default instance only. A named instance runs `emu reap` itself.
func defaultInstanceOnly(cmd, name string) error {
	if name == "" {
		return nil
	}
	return sys.Refuse(fmt.Sprintf("%s only sets up the default instance; %s=%s names another",
		cmd, instance.Env, name), instance.Env+"= "+cmd)
}

// run copies the binaries and sets the reaper going, then says what is left to do. With dry it prints the plan and
// changes nothing.
func (i installer) run(dry bool) error {
	job, err := i.check()
	if err != nil {
		return err
	}
	if dry {
		i.plan(job)
		return nil
	}
	next := "make the images sessions need and store a key\n" + sys.TryLine("emu setup")
	if fileExists(filepath.Join(i.dstDir, "emu")) {
		next = "bring the images and the rest of this host up to date\n" + sys.TryLine("emu upgrade")
	}
	if err := i.apply(job); err != nil {
		return err
	}
	if !onPath(i.dstDir, i.path) {
		sys.Say(i.w, sys.NoteLine, "add %s to PATH first (put this line in your shell's startup file)\n%s", i.dstDir, sys.TryLine(pathLine(i.dstDir)))
	}
	sys.Say(i.w, sys.NoteLine, "next: %s", next)
	return nil
}

// current reports whether dstDir holds this build's binaries, byte for byte.
func (i installer) current() (bool, error) {
	if sameDir(i.srcDir, i.dstDir) {
		return true, nil
	}
	for _, f := range installFiles(i.goos) {
		ours, err := driver.FileDigest(filepath.Join(i.srcDir, f))
		if err != nil {
			return false, err
		}
		theirs, err := driver.FileDigest(filepath.Join(i.dstDir, f))
		if err != nil || ours != theirs {
			return false, err
		}
	}
	return true, nil
}

// pathLine is the shell line that puts dir first on PATH.
func pathLine(dir string) string { return fmt.Sprintf("export PATH=\"%s:$PATH\"", dir) }

// check refuses an install that cannot be completed, before anything is changed, and returns the reaper's job.
func (i installer) check() (schedule.Job, error) {
	if missing := i.missing(); len(missing) > 0 {
		build := "just install"
		if i.goos != "darwin" {
			build = "just go-bins && bin/emu install"
		}
		return schedule.Job{}, sys.Errorf("%s is missing beside emu in %s\n"+
			"  run emu install from an unpacked release, or build and install in the emu checkout:\n%s", strings.Join(missing, ", "), i.srcDir, sys.TryLine(build))
	}
	job := schedule.ReapJob(filepath.Join(i.dstDir, "emu"), i.path, i.environ, filepath.Join(i.logDir, "emu-reap.log"))
	if s := job.Checked(); i.agents != nil && s != "" {
		return job, sys.Errorf("%q holds a character a launchd property list cannot carry", s)
	}
	return job, nil
}

// plan prints what apply would do.
func (i installer) plan(job schedule.Job) {
	if sameDir(i.srcDir, i.dstDir) {
		_, _ = fmt.Fprintf(i.w, "Would copy nothing: emu already runs from %s.\n", i.dstDir)
	} else {
		_, _ = fmt.Fprintf(i.w, "Would copy %d files from %s into %s.\n", len(installFiles(i.goos)), i.srcDir, i.dstDir)
	}
	if i.agents != nil {
		_, _ = fmt.Fprintf(i.w, "Would load %s from %s:\n\n%s", schedule.ReapLabel, i.agents.Definition(schedule.ReapLabel), job.Plist())
	}
}

// apply copies the binaries unless emu runs from dstDir already, then loads the reaper or says how to schedule it.
func (i installer) apply(job schedule.Job) error {
	if !sameDir(i.srcDir, i.dstDir) {
		files := installFiles(i.goos)
		if err := copyInstalled(i.srcDir, i.dstDir, files); err != nil {
			return err
		}
		sys.Say(i.w, sys.StepLine, "Copied %d files into %s.", len(files), i.dstDir)
	}
	for _, f := range retiredFiles {
		if p := filepath.Join(i.dstDir, f); fileExists(p) {
			sys.Say(i.w, sys.NoteLine, "%s is left from an earlier emu and unused; remove it\n%s", p, sys.TryLine("rm "+p))
		}
	}
	if i.agents == nil {
		if !i.reapScheduled(context.Background()) {
			sys.Say(i.w, sys.NoteLine, "nothing runs emu reap, which stops a session whose emu run was killed\n"+
				"  add this line with crontab -e, with your shell's DOCKER_* and EMU_* settings:\n"+
				"  %s\n  for a systemd user timer, see docs/reference/doctor.md", reapCronLine)
		}
		return nil
	}
	// Unload the old definition first: bootstrap refuses a label that is already loaded.
	if err := i.agents.Uninstall(schedule.ReapLabel); err != nil {
		return err
	}
	if err := i.agents.Install(job); err != nil {
		return err
	}
	sys.Say(i.w, sys.StepLine, "Loaded %s (emu reap every 10 s).", schedule.ReapLabel)
	return nil
}

// fileExists reports whether p names a file, a link to one included.
func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// missing are the installFiles srcDir does not hold.
func (i installer) missing() []string {
	var missing []string
	for _, f := range installFiles(i.goos) {
		if st, err := os.Stat(filepath.Join(i.srcDir, f)); err != nil || !st.Mode().IsRegular() {
			missing = append(missing, f)
		}
	}
	return missing
}

// sameDir reports whether a and b are the same directory, symbolic links followed; false when either cannot be read.
func sameDir(a, b string) bool {
	ra, err := filepath.EvalSymlinks(a)
	if err != nil {
		return false
	}
	rb, err := filepath.EvalSymlinks(b)
	return err == nil && ra == rb
}

// copyInstalled copies files from srcDir into dstDir, creating it. Each file is written beside its target and renamed
// into place, so a running copy keeps its pages and a failed copy leaves the old file whole.
func copyInstalled(srcDir, dstDir string, files []string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		if err := copyFileAtomic(filepath.Join(srcDir, f), filepath.Join(dstDir, f)); err != nil {
			return sys.Errorf("copying %s into %s: %v", f, dstDir, err)
		}
	}
	return nil
}

func copyFileAtomic(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".new")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmp.Name(), st.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// onPath reports whether dir is one of the directories of path, a colon-separated list.
func onPath(dir, path string) bool {
	for _, p := range filepath.SplitList(path) {
		if p == dir {
			return true
		}
	}
	return false
}
