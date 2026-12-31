package vm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/sys"
)

// setupPurpose names the scratch bundle autoSetup boots: a clone of the partial base, so an attempt that fails leaves
// the installed macOS unbooted for the next one.
const setupPurpose = "setup"

// setupAdmin is the admin account autoSetup has macOS make.
const setupAdmin = "admin"

const (
	// setupSSHTimeout bounds the first boot until sshd answers: macOS finishes its install, makes the account and turns
	// Remote Login on. It took 17 to 19 s (D-566); a guest that ignores the account never answers.
	setupSSHTimeout = 10 * time.Minute
	// hostKeyTimeout bounds the wait for the host key on the guest's disk, from sshd's first answer.
	hostKeyTimeout = 2 * time.Minute
)

// noAutoSetup is why emu cannot set up the installed partial base by itself, "" when it can.
func (e *env) noAutoSetup(ctx context.Context) (why string, err error) {
	if exists(filepath.Join(e.img.partial(), manualMarker)) {
		return "an earlier run booted the installed macOS for it", nil
	}
	out, err := hostOutput(ctx, e.fx.r, e.exe, "can-provision", e.img.partial())
	if err != nil || out == "yes" {
		return "", err
	}
	if why, ok := strings.CutPrefix(out, "no: "); ok {
		return why, nil
	}
	return "", fmt.Errorf("emu-vm can-provision printed %.80q, not yes or no", out)
}

// autoSetup makes the base from a clone of the partial base with no window and no typing (D-566), then deletes the
// partial base.
func (e *env) autoSetup(ctx context.Context, s slot, ui UIAutomation) error {
	setup := e.img.scratch(setupPurpose)
	defer func() { _ = os.RemoveAll(setup) }() // renamed to the base on success
	if err := e.setUpClone(ctx, s, setup, ui); err != nil {
		return fmt.Errorf("setting up the base image: %w\n  the installed macOS is kept: run again, or do the Setup Assistant step in a window (--manual)\n"+
			sys.TryLine(createCommand(ui))+"\n"+sys.TryLine(createCommand(ui)+" --manual"), err)
	}
	if err := os.Rename(setup, e.img.base()); err != nil {
		return err
	}
	if err := os.RemoveAll(e.img.partial()); err != nil {
		sys.Warn("could not delete %s, which the base image no longer needs: %v", e.img.partial(), err)
	}
	return nil
}

// setUpClone clones the partial base to setup and boots it with an admin account whose random password only this
// process and the guest hold. It pins the host key it reads from the guest's own disk before that password goes out
// over ssh to run admin-setup.sh, which installs emu's key and replaces the password with one nobody keeps. With ui on,
// macOS also logs the account in to the desktop, where the script has it allow UI automation; the script then ends that
// login. The pin and the names in keys are written last, so a failed attempt leaves those of the goldens in use.
func (e *env) setUpClone(ctx context.Context, s slot, setup string, ui UIAutomation) error {
	if err := e.cloneFrom(ctx, e.img.partial(), setup, s); err != nil {
		return err
	}
	work, err := e.c.MkTemp(config.TempVMSetup, 0o700)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	password, err := randomPassword()
	if err != nil {
		return err
	}
	sys.Info("setting up the base image (account %s); no window opens", setupAdmin)
	args := append(floorArgs(), "--provision", setupAdmin)
	if ui == UIAutomationOn {
		args = append(args, "--auto-login")
	}
	p, err := startVMInput(ctx, e.fx, e.exe, setup, e.size, s, strings.NewReader(password+"\n"), args...)
	if err != nil {
		return err
	}
	defer p.forceStop()
	ip, pub, err := e.waitHostKey(ctx, p, setup, macSlots.mac(s.n), work)
	if err != nil {
		return err
	}
	pin, err := hostKeyLine(pub)
	if err != nil {
		return err
	}
	known := filepath.Join(work, "known_hosts")
	if err := os.WriteFile(known, []byte(pin), 0o600); err != nil {
		return err
	}
	sys.Info("running admin-setup.sh in the guest")
	g := guest{r: e.fx.r, host: ip, known: known}
	l := login{user: setupAdmin, key: e.keys.admin()}
	if err := e.runAdminSetup(ctx, g, l, work, password, ui); err != nil {
		return err
	}
	got, err := newBaseUIAutomation(ctx, g, l, ui)
	if err != nil {
		return err
	}
	if err := g.ssh(ctx, l, remoteCommand("/bin/rm", "-rf", guestSetupDir), cmdIO{}); err != nil {
		return err
	}
	return e.finishBase(ctx, p, g, l, pin, got)
}

// finishBase shuts down g, the new base's guest that p boots and l administers, and records it.
func (e *env) finishBase(ctx context.Context, p *vmProc, g guest, l login, pin string, ui UIAutomation) error {
	guestOS, err := guestVersion(ctx, g, l)
	if err != nil {
		return err
	}
	if err := shutdown(ctx, g, l, p); err != nil {
		return err
	}
	return e.recordBase(pin, l.user, guestOS, ui)
}

// recordBase writes what the later commands need of the new base: its pinned host key, its admin, its macOS and whether
// it allows UI automation. `golden provision` cannot ask a stopped base. The goldens of the base before keep its pin
// and admin (keepGoldenRecords).
func (e *env) recordBase(pin, admin string, o guestOS, ui UIAutomation) error {
	if err := e.keys.keepGoldenRecords(e.img); err != nil {
		return err
	}
	for _, f := range []struct{ path, body string }{
		{e.keys.known(), pin},
		{e.keys.adminUser(), admin + "\n"},
		{e.keys.guestOSFile(), o.version + " " + o.build + "\n"},
		{e.keys.uiAutomationFile(), string(ui) + "\n"},
	} {
		if err := config.WriteAtomic(f.path, []byte(f.body), 0o600); err != nil {
			return err
		}
	}
	sys.Info("pinned the guest's host key in %s", e.keys.known())
	return nil
}

func randomPassword() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// guestSetupDir is where runAdminSetup puts admin-setup.sh and the admin key, in the admin's home.
const guestSetupDir = "emu-setup"

// runAdminSetup copies admin-setup.sh into g and runs it with sudo and the choice ui, logging in as l with password.
func (e *env) runAdminSetup(ctx context.Context, g guest, l login, work, password string, ui UIAutomation) error {
	share := filepath.Join(work, "share")
	if err := os.Mkdir(share, 0o700); err != nil {
		return err
	}
	if err := e.fillSetupShare(share, ui); err != nil {
		return err
	}
	ask, err := newAskpass(work, password)
	if err != nil {
		return err
	}
	defer ask.close()
	g.askpass = ask.program
	if err := ask.answer(); err != nil {
		return err
	}
	unpack := "umask 077 && /bin/mkdir -p " + guestSetupDir + " && /usr/bin/tar -xf - -C " + guestSetupDir
	if err := g.streamFrom(ctx, l, unpack, "/usr/bin/tar", []string{"-C", share, "-cf", "-", "."}); err != nil {
		return fmt.Errorf("copying %s into the guest: %w", adminSetup, err)
	}
	if err := ask.answer(); err != nil {
		return err
	}
	// The first line is sudo's, the second admin-setup.sh's.
	run := remoteCommand("sudo", "-S", "-p", "", "/bin/bash", guestSetupDir+"/"+adminSetup, "--password-stdin")
	if err := g.ssh(ctx, l, run, cmdIO{stdin: strings.NewReader(password + "\n" + password + "\n")}); err != nil {
		return fmt.Errorf("%s: %w", adminSetup, err)
	}
	return nil
}

// askpass gives ssh a password through SSH_ASKPASS. The program reads it from a named pipe that this process holds
// open, so it is in no file, argument or environment variable.
type askpass struct {
	program  string
	pipe     *os.File
	password string
}

func newAskpass(dir, password string) (*askpass, error) {
	a := &askpass{program: filepath.Join(dir, "askpass"), password: password}
	fifo := filepath.Join(dir, "askpass.pipe")
	script := "#!/bin/sh\nIFS= read -r p <" + sys.ShellQuote(fifo) + " && printf '%s\\n' \"$p\"\n"
	if err := os.WriteFile(a.program, []byte(script), 0o700); err != nil {
		return nil, err
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		return nil, fmt.Errorf("mkfifo %s: %w", fifo, err)
	}
	var err error
	// Read and write: opening for writing alone would wait for the program.
	a.pipe, err = os.OpenFile(fifo, os.O_RDWR, 0)
	return a, err
}

// answer has the password ready for one run of the program, so for one ssh connection.
func (a *askpass) answer() error {
	_, err := a.pipe.WriteString(a.password + "\n")
	return err
}

func (a *askpass) close() { _ = a.pipe.Close() }

// waitHostKey waits for the sshd of the VM booted from setup and returns its address with the ed25519 host key that the
// VM's own disk holds. The key an address presents over the network is never the pin: it only makes sshd create its keys
// and says which of mac's leases is this VM's.
func (e *env) waitHostKey(ctx context.Context, p *vmProc, setup, mac, work string) (ip, pub string, err error) {
	deadline, answered := e.fx.clk.now().Add(setupSSHTimeout), false
	last := "no DHCP lease for " + mac
	for {
		if p.exited() {
			return "", "", fmt.Errorf("emu-vm exited (status %d) before the guest was set up", p.rc())
		}
		offers := e.offeredKeys(ctx, mac, &last)
		if len(offers) > 0 {
			if !answered {
				answered, deadline = true, e.fx.clk.now().Add(hostKeyTimeout)
			}
			pub, err := e.diskHostKey(ctx, setup, work)
			if err != nil {
				last = err.Error()
			} else if i := slices.IndexFunc(offers, func(o offeredKey) bool { return o.key == keyBody(pub) }); i >= 0 {
				return offers[i].ip, pub, nil
			} else {
				last = "no address of " + mac + " presents the host key on the VM's disk"
			}
		}
		if ctx.Err() == nil && e.fx.clk.now().After(deadline) {
			if answered {
				return "", "", fmt.Errorf("the guest's host key was not read from its disk within %s: %s", hostKeyTimeout, last)
			}
			return "", "", fmt.Errorf("the guest did not answer ssh within %s (account not made?): %s", setupSSHTimeout, last)
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-e.fx.clk.after(2 * time.Second):
		}
	}
}

// offeredKey is the ed25519 key the sshd at ip presents, unauthenticated.
type offeredKey struct{ ip, key string }

// offeredKeys asks each address with a lease for mac for its host key; last is why there is none.
func (e *env) offeredKeys(ctx context.Context, mac string, last *string) []offeredKey {
	text, err := e.fx.leases()
	if err != nil {
		*last = err.Error()
		return nil
	}
	var out []offeredKey
	for _, ip := range leasesFor(parseLeases(string(text)), mac) {
		sctx, cancel := context.WithCancel(ctx)
		stdout, stderr := &sys.CapBuffer{Left: sshProbeStderrLimit, OnOver: cancel}, &sys.CapBuffer{Left: sshProbeStderrLimit, OnOver: cancel}
		err := e.fx.r.run(sctx, "/usr/bin/ssh-keyscan", []string{"-T", "5", "-t", "ed25519", ip}, cmdIO{stdout: stdout, stderr: stderr})
		cancel()
		if key := scannedKey(string(stdout.Bytes())); err == nil && key != "" {
			out = append(out, offeredKey{ip: ip, key: key})
			continue
		}
		*last = ip + " has a lease but does not answer ssh"
	}
	return out
}

// scannedKey is the ed25519 key in ssh-keyscan's output, beside whose "ADDRESS TYPE KEY" lines are comments; "" without
// one.
func scannedKey(out string) string {
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) >= 3 && f[1] == "ssh-ed25519" {
			return f[2]
		}
	}
	return ""
}

// keyBody is the base64 field of a public key line, "" for anything else.
func keyBody(pub string) string {
	if f := strings.Fields(pub); len(f) >= 2 {
		return f[1]
	}
	return ""
}

// diskHostKey reads the ed25519 host key from the disk of the bundle, which may be running: it attaches an APFS clone of
// the disk read-only, as the user, and mounts its Data volume. A key the guest has not written out yet is an error. The
// clone is detached and deleted before it returns, so ctx's end does not interrupt it.
func (e *env) diskHostKey(ctx context.Context, bundle, work string) (pub string, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	img, mnt := filepath.Join(bundle, "host-key.img"), filepath.Join(work, "mnt")
	if err := os.MkdirAll(mnt, 0o700); err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(img)) }()
	if _, err := e.quiet(ctx, "", "/bin/cp", "-c", filepath.Join(bundle, "Disk.img"), img); err != nil {
		return "", err
	}
	var disk struct {
		Entities []struct {
			Dev  string `json:"dev-entry"`
			Hint string `json:"content-hint"`
		} `json:"system-entities"`
	}
	if err := e.plist(ctx, &disk, "/usr/bin/hdiutil", "attach", "-readonly", "-nomount", "-plist", "-imagekey", "diskimage-class=CRawDiskImage", img); err != nil {
		return "", err
	}
	if len(disk.Entities) == 0 {
		return "", fmt.Errorf("hdiutil attached no device for %s", img)
	}
	defer func() {
		dev := disk.Entities[0].Dev // detaching any of an image's devices detaches the image
		if _, derr := e.quiet(ctx, "", "/usr/bin/hdiutil", "detach", dev); derr != nil {
			_, derr = e.quiet(ctx, "", "/usr/bin/hdiutil", "detach", "-force", dev)
			err = errors.Join(err, derr)
		}
	}()
	for _, d := range disk.Entities {
		if !strings.HasPrefix(d.Hint, apfsContainer) {
			continue
		}
		vol, err := e.dataVolume(ctx, d.Dev)
		if err != nil {
			return "", err
		}
		if vol != "" {
			return e.mountedHostKey(ctx, vol, mnt)
		}
	}
	return "", fmt.Errorf("the guest's disk has no Data volume")
}

// apfsContainer starts the partition type hdiutil lists a synthesized APFS container's disk with.
const apfsContainer = "EF57347C-"

// dataVolume is the device of the Data volume of the APFS container on dev, "" when it has none.
func (e *env) dataVolume(ctx context.Context, dev string) (string, error) {
	var list struct {
		Containers []struct {
			Volumes []struct {
				Device string `json:"DeviceIdentifier"`
				Roles  []string
			}
		}
	}
	if err := e.plist(ctx, &list, "/usr/sbin/diskutil", "apfs", "list", "-plist", dev); err != nil {
		return "", err
	}
	for _, c := range list.Containers {
		for _, v := range c.Volumes {
			if slices.Equal(v.Roles, []string{"Data"}) {
				return v.Device, nil
			}
		}
	}
	return "", nil
}

// mountedHostKey reads the host key from the Data volume vol, mounted read-only at mnt for the read.
func (e *env) mountedHostKey(ctx context.Context, vol, mnt string) (pub string, err error) {
	if _, err := e.quiet(ctx, "", "/usr/sbin/diskutil", "mount", "readOnly", "nobrowse", "-mountPoint", mnt, vol); err != nil {
		return "", err
	}
	defer func() {
		_, uerr := e.quiet(ctx, "", "/usr/sbin/diskutil", "unmount", mnt)
		err = errors.Join(err, uerr)
	}()
	pub, err = readShared(filepath.Join(mnt, "private", "etc", "ssh", "ssh_host_ed25519_key.pub"))
	if err == nil {
		_, err = hostKeyLine(pub)
	}
	return pub, err
}

// plist runs a host tool that prints a property list and decodes it into v.
func (e *env) plist(ctx context.Context, v any, name string, args ...string) error {
	out, err := e.quiet(ctx, "", name, args...)
	if err != nil {
		return err
	}
	js, err := e.quiet(ctx, out, "/usr/bin/plutil", "-convert", "json", "-o", "-", "-")
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(js), v); err != nil {
		return fmt.Errorf("%s %s: %w", name, args[0], err)
	}
	return nil
}

// quiet runs a host tool with stdin and returns its stdout; its stderr shows only in the error.
func (e *env) quiet(ctx context.Context, stdin, name string, args ...string) (string, error) {
	var stdout, stderr strings.Builder
	if err := e.fx.r.run(ctx, name, args, cmdIO{stdin: strings.NewReader(stdin), stdout: &stdout, stderr: &stderr}); err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
