package vm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jpease/emu/internal/goproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/slotfile"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// closingClock is the rig's clock with a hook that runs when emu vm open starts waiting for its VM to end: the only
// wait of hours.
type closingClock struct {
	*autoClock
	waiting func()
}

func (c closingClock) after(d time.Duration) <-chan time.Time {
	if d > 7*time.Hour {
		c.waiting()
	}
	return c.autoClock.after(d)
}

// openRig is a rig on a set-up host whose end runs once the VM is open and emu waits for it.
func openRig(t *testing.T, end func(r *rig)) *rig {
	t.Helper()
	r := newRig(t)
	if fi, _ := statfsInfo(r.vmDir); fi.typ != "apfs" {
		t.Skipf("vm_dir's checks need APFS; the test directory is on %s", fi.typ)
	}
	writeFile(t, r.d.agent().key, "KEY")
	writeFile(t, r.d.keys().known(), "PIN")
	r.d.fx.clk = closingClock{r.clk, func() { end(r) }}
	r.labels[remoteCommand("/usr/bin/sudo", "-n", "/bin/bash", "-c", makeAdminScript)] = "make admin"
	return r
}

func closeWindow(r *rig) { r.vmProc.exit(vmForced) }

func lostEgress(err error) bool {
	var exit sys.ExitError
	return errors.As(err, &exit) && exit.Code == exitEgressLost
}

func (r *rig) open(o OpenCommand) (string, error) {
	var out strings.Builder
	err := r.d.open(context.Background(), o, &out)
	return out.String(), err
}

// hostsList is the host list of slot's listeners in the proxy's sessions directory (D-188).
func (r *rig) hostsList(slot int) string {
	return strings.TrimSuffix(r.hostsLease(slot), ".lease") + ".txt"
}

func (r *rig) openClone() string { return images{dir: r.vmDir}.scratchOf(openPurpose, 4242) }

// checkOpenGone fails unless the clone, the hosts' lease and both slots are free again.
func (r *rig) checkOpenGone() {
	r.t.Helper()
	if exists(r.openClone()) {
		r.t.Error("the clone was not deleted")
	}
	if exists(r.hostsLease(0)) {
		r.t.Error("the hosts' lease was not dropped")
	}
	if exists(r.hostsList(0)) {
		r.t.Error("the run's hosts are still listed")
	}
	for n := range macSlots.count {
		f, ok, err := slotfile.TryLock(macSlots.path(r.c.HostStateDir, n))
		if err != nil || !ok {
			r.t.Errorf("slot %d still held: %v", n, err)
			continue
		}
		_ = f.Close()
	}
}

// emu vm open boots a scratch clone in a window as a dev shell session is booted and confined, then makes the
// administrator when asked, and deletes the clone when the window closes. The password reaches the guest on standard
// input alone.
func TestOpenOrderAndAdmin(t *testing.T) {
	var leased, hosts, holder string
	r := openRig(t, func(r *rig) {
		b, _ := os.ReadFile(r.hostsLease(0))
		leased, holder = string(b), r.slotHolder()
		h, _ := os.ReadFile(r.hostsList(0))
		hosts = string(h)
		closeWindow(r)
	})
	r.d.fx.tty = func() bool { return true }
	share := t.TempDir()
	out, err := r.open(OpenCommand{Admin: true, AllowHosts: []string{"Extra.example.com"}, Share: share})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"vm-pf check",
		"emu-vm clone --mac 02:65:6d:75:00:01",
		"start emu-vm run",
		"vm-pf up",
		"ssh ssh ready",
		"ssh session id",
		"proxy reconfigure",
		"start ssh tunnel",
		"ssh self-check dev",
		"ssh make admin",
		"signal tunnel TERM",
		"proxy reconfigure",
		"vm-pf down",
		"remove " + filepath.Base(r.openClone()),
	}
	if got := r.log(); !reflect.DeepEqual(got, want) {
		t.Errorf("events:\n got %q\nwant %q", got, want)
	}
	r.checkOpenGone()
	if !strings.HasPrefix(holder, "open, 16 GiB, pid") {
		t.Errorf("slot 0 holds %q", holder)
	}
	if !strings.Contains(leased, `"slug":""`) || !strings.Contains(leased, filepath.Base(r.openClone())) {
		t.Errorf("lease %q", leased)
	}
	if !strings.Contains(hosts, "extra.example.com") {
		t.Errorf("the run's host was not allowed: %q", hosts)
	}
	listener := proxy.VMListener(0, proxy.NetDev, proxy.ClassOf(tool.ToolShell, false))
	args := strings.Join(r.tunnelArgs(), " ")
	if !strings.Contains(args, r.d.proxyVM().sock(listener.Port)) || !strings.Contains(args, r.d.proxyVM().sock(goproxy.GitHubPort)) {
		t.Errorf("tunnel %s: want the slot's dev shell listener and the Go module proxy", args)
	}
	vm := r.starts[0].args
	real, _ := filepath.EvalSymlinks(share)
	joined := strings.Join(vm, " ")
	for _, part := range []string{"--gui", "--grace 1", "--share " + automountTag + "=" + real + ":ro",
		"--deadline " + strconv.FormatInt(newAutoClock().t.Add(8*time.Hour+exportGrace).Unix(), 10)} {
		if !strings.Contains(joined, part) {
			t.Errorf("emu-vm run %s lacks %s", joined, part)
		}
	}
	password := strings.TrimSpace(r.stdins["make admin"])
	if len(password) != 14 || !strings.Contains(out, password) || r.users["make admin"] != "admin" {
		t.Errorf("password %q to %q, printed %q", password, r.users["make admin"], out)
	}
	for _, remote := range r.remotes {
		if strings.Contains(remote, password) {
			t.Error("the password is in a guest command line the host ran")
		}
	}
	for _, s := range r.starts {
		if strings.Contains(strings.Join(slices.Concat(s.args, s.env), " "), password) {
			t.Errorf("the password is in %s's arguments", s.name)
		}
	}
}

// Without --admin the guest's admin is asked for what a session asks and nothing more.
func TestOpenWithoutAdminChangesNothingInTheGuest(t *testing.T) {
	r := openRig(t, closeWindow)
	out, err := r.open(OpenCommand{})
	if err != nil || out != "" {
		t.Fatalf("out %q, err %v", out, err)
	}
	var asked []string
	for _, e := range r.log() {
		if strings.HasPrefix(e, "ssh ") {
			asked = append(asked, e)
		}
	}
	if want := []string{"ssh ssh ready", "ssh session id", "ssh self-check dev"}; !reflect.DeepEqual(asked, want) {
		t.Errorf("guest commands %q, want %q", asked, want)
	}
	r.checkOpenGone()
}

// However the run ends, the clone, the hosts, the lease and the slot go.
func TestOpenEndings(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(r *rig)
		end  func(r *rig)
		ok   func(err error) bool
	}{
		{"guest shut down", func(r *rig) { r.clk.auto = 10 * time.Second }, // the wait for the VM never ends
			func(r *rig) { r.tunnelProc.exit(255); time.Sleep(50 * time.Millisecond); r.vmProc.exit(0) },
			func(err error) bool { return err == nil }},
		{"interrupted while open", nil, func(r *rig) { r.sigs <- syscall.SIGINT }, func(err error) bool { return err == nil }},
		{"interrupted while booting", func(r *rig) {
			r.atGuest(readSessionID, func() { r.signal(syscall.SIGINT) })
			r.refuseCancelled()
		}, closeWindow, isInterrupt},
		{"failed boot", func(r *rig) { r.pfRC["up"] = 1 }, closeWindow, func(err error) bool { return err != nil }},
		{"tunnel lost while the VM runs", nil, func(r *rig) { r.tunnelProc.exit(255) },
			lostEgress},
		{"pf rules gone", func(r *rig) { r.d.pfPoll = time.Second },
			func(r *rig) {
				r.mu.Lock()
				r.pfRC["check"] = 1
				r.mu.Unlock()
			}, lostEgress},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := openRig(t, tc.end)
			if tc.set != nil {
				tc.set(r)
			}
			if _, err := r.open(OpenCommand{AllowHosts: []string{"extra.example.com"}}); !tc.ok(err) {
				t.Errorf("err %v", err)
			}
			r.checkOpenGone()
		})
	}
}

// Both slots taken refuses the run, and so do a full memory budget, a --admin without a terminal and a login with no
// desktop, before any clone is made.
func TestOpenRefusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		o    OpenCommand
		set  func(r *rig)
		want string
	}{
		{"both slots taken", OpenCommand{}, func(r *rig) {
			for range macSlots.count {
				s, err := macSlots.take(r.c.HostStateDir, "app session")
				if err != nil {
					r.t.Fatal(err)
				}
				r.t.Cleanup(s.release)
			}
		}, "both macOS VM slots are in use"},
		{"memory budget full", OpenCommand{}, func(r *rig) {
			s, err := linuxSlots.take(r.c.HostStateDir, slotfile.Sized("web session", 26))
			if err != nil {
				r.t.Fatal(err)
			}
			r.t.Cleanup(s.release)
		}, "26 GiB in use (web session, 26 GiB"},
		{"no terminal for the password", OpenCommand{Admin: true}, nil, "terminal"},
		{"no desktop session", OpenCommand{}, func(r *rig) { r.manager = "Background" }, "desktop session"},
		{"registry host", OpenCommand{AllowHosts: []string{"registry.npmjs.org"}}, nil, "--allow-host"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := openRig(t, closeWindow)
			if tc.set != nil {
				tc.set(r)
			}
			if _, err := r.open(tc.o); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err %v, want %q", err, tc.want)
			}
			for _, e := range r.log() {
				if strings.HasPrefix(e, "emu-vm") || e == "start emu-vm run" {
					t.Errorf("refused after %q", e)
				}
			}
		})
	}
}

func TestShareDir(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(base, "dir", "f"), "x")
	writeFile(t, filepath.Join(base, "repo", ".git", "config"), "x")
	for link, to := range map[string]string{"link": "dir", "gitlink": "repo/.git"} {
		if err := os.Symlink(to, filepath.Join(base, link)); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := shareDir(filepath.Join(base, "link")); err != nil || got != filepath.Join(base, "dir") {
		t.Errorf("a symlinked directory: %q, %v", got, err)
	}
	for _, p := range []string{"missing", "dir/f", "repo/.git", "gitlink"} {
		if got, err := shareDir(filepath.Join(base, p)); err == nil {
			t.Errorf("%s was accepted as %q", p, got)
		}
	}
}

// closingLineText is the line ssh prints when the guest it tunnels to closes the tunnel.
const closingLineText = "Connection to 192.168.64.5 closed by remote host."

func TestClosingLine(t *testing.T) {
	long := strings.Repeat("a", closingLineMax+1)
	for _, tc := range []struct {
		name   string
		writes []string
		passed string // what passes on before release
		all    string // what the output holds once released
	}{
		{"closing line alone with CRLF", []string{closingLineText + "\r\n"}, "", closingLineText + "\r\n"},
		{"closing line alone with LF", []string{closingLineText + "\n"}, "", closingLineText + "\n"},
		{"closing line in pieces", []string{"Connection to 192.168.64.5 ", "closed by ", "remote host.\r", "\n"}, "",
			closingLineText + "\r\n"},
		{"lines around it pass in order", []string{"before\n", closingLineText + "\n", "after\n"}, "before\nafter\n",
			"before\nafter\n" + closingLineText + "\n"},
		{"a line that resembles it passes", []string{"Connection to x closed.\n"}, "Connection to x closed.\n",
			"Connection to x closed.\n"},
		{"unfinished text waits for release", []string{"Warning: ", "partial"}, "", "Warning: partial"},
		{"a line past the bound passes at once", []string{long}, long, long},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			c := &closingLine{w: &out}
			for _, w := range tc.writes {
				if n, err := c.Write([]byte(w)); n != len(w) || err != nil {
					t.Fatalf("Write(%q) = %d, %v", w, n, err)
				}
			}
			if got := out.String(); got != tc.passed {
				t.Errorf("before release: %q, want %q", got, tc.passed)
			}
			c.release()
			c.release()
			if got := out.String(); got != tc.all {
				t.Errorf("after release: %q, want %q", got, tc.all)
			}
		})
	}
}

// closingTunnel makes the rig's tunnel ssh print the closing line its guest leaves when the guest closes the tunnel.
func closingTunnel(r *rig) {
	inner := r.d.fx.start
	r.d.fx.start = starterFunc(func(s procSpec) (proc, error) {
		p, err := inner.start(s)
		if err == nil && s.name == sshPath && slices.Contains(s.args, "-N") && s.io.stderr != nil {
			_, _ = io.WriteString(s.io.stderr, closingLineText+"\r\n")
		}
		return p, err
	})
}

// TestOpenClosingLine: a window's tunnel shows its closing line only when the tunnel is lost while the VM runs.
func TestOpenClosingLine(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   func(r *rig)
		end   func(r *rig)
		shown bool
		ok    func(err error) bool
	}{
		{"guest shut down", func(r *rig) { r.clk.auto = 10 * time.Second }, // the wait for a lost tunnel never ends
			func(r *rig) { r.tunnelProc.exit(255); r.vmProc.exit(0) }, false, func(err error) bool { return err == nil }},
		{"tunnel lost while the VM runs", nil, func(r *rig) { r.tunnelProc.exit(255) }, true, lostEgress},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := openRig(t, tc.end)
			if tc.set != nil {
				tc.set(r)
			}
			closingTunnel(r)
			var err error
			got := captureStderr(t, func() {
				_, err = r.open(OpenCommand{AllowHosts: []string{"extra.example.com"}})
			})
			if !tc.ok(err) {
				t.Errorf("err %v", err)
			}
			if shown := strings.Contains(got, closingLineText); shown != tc.shown {
				t.Errorf("closing line shown %v, want %v: stderr %q", shown, tc.shown, got)
			}
			r.checkOpenGone()
		})
	}
}
