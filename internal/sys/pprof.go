package sys

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strconv"
	"syscall"
)

// PprofEnv names a directory for a CPU profile of the emu process (#301). A run of a few seconds at the default
// 100 Hz yields few samples, so it supplements, not replaces, the trace's per-span rusage.
const PprofEnv = "EMU_PPROF"

// StartProfile starts a CPU profile when EMU_PPROF names a directory and removes the variable from the environment,
// so no child inherits it. The profile is `emu-<pid>.pprof` in that directory, created 0600 and never through a
// symlink; a directory inside sessionRoots, which sessions can reach, is refused. The returned stop ends the profile;
// call it once at exit. An unusable directory warns once and the run continues unprofiled. Profiling installs no
// signal handler of emu's own.
func StartProfile(sessionRoots ...string) (stop func()) {
	dir := os.Getenv(PprofEnv)
	if dir == "" {
		return func() {}
	}
	_ = os.Unsetenv(PprofEnv)
	f, err := openProfile(dir, sessionRoots)
	if err == nil {
		if err = pprof.StartCPUProfile(f); err != nil {
			_ = f.Close()
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "emu: %s is ignored: %v\n", PprofEnv, err)
		return func() {}
	}
	return func() {
		pprof.StopCPUProfile()
		_ = f.Close()
	}
}

func openProfile(dir string, roots []string) (*os.File, error) {
	name := filepath.Join(dir, "emu-"+strconv.Itoa(os.Getpid())+".pprof")
	if root := underAny(name, roots); root != "" {
		return nil, fmt.Errorf("%s is inside %s, which sessions can reach", dir, root)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
}
