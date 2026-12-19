package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/schedule"
	"github.com/jpease/emu/internal/sys"
)

const installUsage = `usage: emu install [--dry-run]

Install emu on this Mac: copy emu and the binaries beside it into ~/.local/bin, then load the com.emu.reap LaunchAgent,
which runs emu reap every 10 seconds and stops any session that outlives its deadline. Run it from the directory that
holds the binaries: an unpacked release, or bin/ in a build. It copies nothing when emu already runs from ~/.local/bin,
and loads the LaunchAgent again with the DOCKER_HOST, DOCKER_CONTEXT and EMU_* settings of the shell it runs in.

  --dry-run   print what would be copied and the LaunchAgent, and change nothing
`

// installFiles are the binaries emu install copies, in the order just uninstall lists them. emu finds the others
// beside itself, and a lead tool's MCP configuration names ~/.local/bin/emu-taskctl.
var installFiles = []string{
	"emu", "emu-vm", "emu-confirm", "emu-taskctl",
	"emu-precheck-linux-arm64", "emu-precheck-linux-amd64", "emu-precheck-darwin-arm64",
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
	if runtime.GOOS != "darwin" {
		return sys.Errorf("emu install needs macOS: it loads a launchd LaunchAgent, and this host runs %s", runtime.GOOS)
	}
	if err := defaultInstanceOnly(instance.Name()); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	agents, err := schedule.StdAgents()
	if err != nil {
		return err
	}
	return runInstall(os.Stdout, agents, filepath.Dir(exe), filepath.Join(home, ".local", "bin"),
		sys.LogDir(home), os.Getenv("PATH"), os.Environ(), o.dryRun)
}

// defaultInstanceOnly refuses emu install in a named instance (D-187): the reaper's LaunchAgent, which copies the EMU_*
// settings it is installed with, serves the default instance only. A named instance runs `emu reap` itself.
func defaultInstanceOnly(name string) error {
	if name == "" {
		return nil
	}
	return sys.Refuse(fmt.Sprintf("emu install sets up the reaper of the default emu instance, and %s=%s names another; "+
		"run it from a shell without %s", instance.Env, name, instance.Env), "emu install")
}

// runInstall copies the binaries of srcDir into dstDir and loads the reaper's LaunchAgent in a, which runs
// dstDir/emu. logDir holds its log, path is the PATH it runs with and environ the environment it copies variables
// from. With dry set it prints the plan and changes nothing.
func runInstall(w io.Writer, a schedule.Agents, srcDir, dstDir, logDir, path string, environ []string, dry bool) error {
	if missing := missingInstallFiles(srcDir); len(missing) > 0 {
		return sys.Errorf("%s is missing beside emu in %s: run emu install from an unpacked release or from bin/ in a "+
			"build (just install does this after building)", strings.Join(missing, ", "), srcDir)
	}
	job := schedule.ReapJob(filepath.Join(dstDir, "emu"), path, environ, filepath.Join(logDir, "emu-reap.log"))
	if s := job.Checked(); s != "" {
		return sys.Errorf("%q holds a character a launchd property list cannot carry", s)
	}
	same := sameDir(srcDir, dstDir)
	if dry {
		if same {
			_, _ = fmt.Fprintf(w, "Would copy nothing: emu already runs from %s.\n", dstDir)
		} else {
			_, _ = fmt.Fprintf(w, "Would copy %d files from %s into %s.\n", len(installFiles), srcDir, dstDir)
		}
		_, _ = fmt.Fprintf(w, "Would load %s from %s:\n\n%s", schedule.ReapLabel, a.Definition(schedule.ReapLabel), job.Plist())
		return nil
	}
	if !same {
		if err := copyInstalled(srcDir, dstDir, installFiles); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(w, "Copied %d files into %s.\n", len(installFiles), dstDir)
	}
	for _, f := range retiredFiles {
		if p := filepath.Join(dstDir, f); fileExists(p) {
			_, _ = fmt.Fprintf(w, "note: %s is left from an earlier emu and no longer used (the key forwarder and MCP gateway run in the proxy VM); remove it: rm %s\n", p, p)
		}
	}
	// Unload the old definition first: bootstrap refuses a label that is already loaded.
	if err := a.Uninstall(schedule.ReapLabel); err != nil {
		return err
	}
	if err := a.Install(job); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(w, "Loaded %s (emu reap every 10 s; log %s).\n", schedule.ReapLabel, job.Log)
	if !onPath(dstDir, path) {
		_, _ = fmt.Fprintf(w, "Add %s to PATH first: export PATH=\"%s:$PATH\"  (put that in ~/.zshrc)\n", dstDir, dstDir)
	}
	_, _ = fmt.Fprintln(w, "Next: emu doctor, then emu build refresh (gets the session image and the helper images the proxy VM needs before any session starts).")
	return nil
}

// fileExists reports whether p names a file, a link to one included.
func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// missingInstallFiles are the installFiles that dir does not hold.
func missingInstallFiles(dir string) []string {
	var missing []string
	for _, f := range installFiles {
		if st, err := os.Stat(filepath.Join(dir, f)); err != nil || !st.Mode().IsRegular() {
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
