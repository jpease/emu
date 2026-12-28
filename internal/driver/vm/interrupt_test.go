package vm

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/sys"
)

// interruptEnv holds, in the child of TestInterruptToTheGroup, the case it runs and the directory it reports into.
const interruptEnv = "EMU_TEST_INTERRUPT"

// A terminal's ^C is a SIGINT to emu's whole process group. Each case runs a session on real ssh processes in a child
// that leads a group of its own, and sends its group the signal.
func TestInterruptToTheGroup(t *testing.T) {
	if !exists(sshPath) {
		t.Skipf("no %s", sshPath)
	}
	for _, tc := range []struct {
		name, report string
	}{
		{"export-once", "rc 0; ssh 255"},                          // it ended with its connection
		{"export-twice", "rc 0; ssh 137"},                         // the session killed it
		{"tool-without-terminal", "rc 143; tunnel 143; exported"}, // the session ended both
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cmd := exec.Command(os.Args[0], "-test.run=^TestInterruptChild$", "-test.v")
			cmd.Env = append(os.Environ(), interruptEnv+"="+tc.name+":"+dir)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if got, _ := os.ReadFile(filepath.Join(dir, "report")); string(got) != tc.report {
				t.Errorf("%q, want %q\n%s", got, tc.report, out)
			}
			if tc.name == "export-once" && !strings.Contains(string(out), "^C again stops now") {
				t.Errorf("the first ^C was not answered:\n%s", out)
			}
		})
	}
}

// localSSH is the argument list of an ssh that reaches no host: script stands in for its connection and runs in ssh's
// process group. ssh runs a ProxyCommand with exec, so it is one command. ssh exits 255 when script ends.
func localSSH(script string) []string {
	return []string{"-F", "/dev/null", "-o", "BatchMode=yes", "-o", "ConnectTimeout=60", "-o", "ProxyCommand=/bin/sh -c " + sys.ShellQuote(script), "nowhere"}
}

// interruptGroup sends the process group SIGINT and lets it be handled.
func interruptGroup() {
	_ = syscall.Kill(0, syscall.SIGINT)
	time.Sleep(200 * time.Millisecond)
}

func waitFile(t *testing.T, path string) {
	for deadline := time.Now().Add(time.Minute); !exists(path); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Errorf("%s never appeared", path)
			return
		}
	}
}

// TestInterruptChild is one case of TestInterruptToTheGroup; it runs only as its child.
func TestInterruptChild(t *testing.T) {
	name, dir, ok := strings.Cut(os.Getenv(interruptEnv), ":")
	if !ok {
		t.Skip("child of TestInterruptToTheGroup only")
	}
	r := newRig(t)
	r.seed()
	r.d.fx.signals = hostEffects().signals
	ready, toolReady := filepath.Join(dir, "ready"), filepath.Join(dir, "tool-ready")
	report := func(s string) { writeFile(t, filepath.Join(dir, "report"), s) }
	if name == "tool-without-terminal" {
		// The tunnel's ssh stays up until it is told to end; the tool's gets the signal once both run.
		stay := "; exec sed -n d 2>/dev/null" // reads until ssh ends and answers nothing
		var tunnel proc
		r.d.fx.start = starterFunc(func(s procSpec) (p proc, err error) {
			if s.name != sshPath {
				return r.start(s)
			}
			if slices.Contains(s.args, "-N") {
				s.args = localSSH("touch '" + ready + "'" + stay)
				tunnel, err = execStarter{}.start(s)
				return tunnel, err
			}
			waitFile(t, ready)
			s.args = localSSH("touch '" + toolReady + "'" + stay)
			go func() {
				waitFile(t, toolReady)
				interruptGroup()
			}()
			return execStarter{}.start(s)
		})
		rc, err := r.runSession(r.opts())
		got := "no export"
		if slices.Contains(r.log(), "ssh tar home") {
			got = "exported"
		}
		if err != nil {
			t.Fatal(err)
		}
		<-tunnel.done()
		report("rc " + strconv.Itoa(rc) + "; tunnel " + strconv.Itoa(tunnel.status()) + "; " + got)
		return
	}
	next, status := r.d.fx.r, 0
	r.d.fx.r = runnerFunc(func(ctx context.Context, cmd string, args []string, c cmdIO) error {
		if cmd != sshPath || args[len(args)-1] != macLayout.catCommand() {
			return next.run(ctx, cmd, args, c)
		}
		go func() {
			waitFile(t, ready)
			interruptGroup()
			if name == "export-twice" {
				interruptGroup()
			}
		}()
		status = statusOf(execRunner{}.run(ctx, cmd, localSSH("touch '"+ready+"'; exec sleep 2 2>/dev/null"), cmdIO{stdout: io.Discard, stderr: io.Discard}))
		if err := ctx.Err(); err != nil {
			return err
		}
		return next.run(ctx, cmd, args, c)
	})
	rc, err := r.runSession(r.opts())
	if err != nil {
		t.Fatal(err)
	}
	report("rc " + strconv.Itoa(rc) + "; ssh " + strconv.Itoa(status))
}
