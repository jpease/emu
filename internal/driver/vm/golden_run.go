package vm

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

// env is what the golden commands share, checked before anything boots: vm_dir, the VM size, emu-vm and the
// host-side keys directory.
type env struct {
	c    *config.Config
	fx   effects
	img  images
	keys keys
	size vmSize
	exe  string
	want vmWant // vm_runtimes and vm_tools
	// pfHelper is vm-pf as installed: a provisioning or doctor guest runs under its rules, as a session's does.
	pfHelper string
	// clis is the image/clis a provision installs the agent CLIs from: nil is the host's (clipin.Load), a match's
	// pending overlay otherwise, which is written only once its golden is published (D-556).
	clis *clipin.Active
}

func loadEnv(c *config.Config) (*env, error) {
	p, err := policy.Load(c)
	if err != nil {
		return nil, err
	}
	if err := makeVMDir(p, statfsInfo); err != nil {
		return nil, err
	}
	var o driver.RunOptions
	p.Apply(&o, "", driver.Defaults{}) // the global keys only: "" matches no [repo] table
	size, err := sizeFrom(o.Mem, o.CPUs)
	if err != nil {
		return nil, err
	}
	exe := filepath.Join(c.ExeDir, "emu-vm")
	if problems := emuVMProblems(context.Background(), exe); len(problems) > 0 {
		return nil, sys.Errorf("%s", strings.Join(problems, "\n  "))
	}
	k := keys{dir: filepath.Join(c.ConfigDir, "vm")}
	if strings.ContainsAny(k.dir, "\"\\\n") {
		return nil, sys.Errorf("%s: ssh cannot take a path with a quote, backslash or newline", k.dir)
	}
	if err := os.MkdirAll(k.dir, 0o700); err != nil {
		return nil, err
	}
	return &env{c: c, fx: hostEffects(), img: images{dir: p.VMDir}, keys: k, size: size, exe: exe,
		want: vmWant{runtimes: p.VMRuntimes, tools: p.VMTools}, pfHelper: helperPath}, nil
}

// ensureKey makes an ed25519 key pair at path unless one exists, and refuses a private key others can read.
func (e *env) ensureKey(ctx context.Context, path, comment string) error {
	st, err := os.Stat(path)
	if err == nil {
		_, err = config.ParseOwnerOnly(path, st.Mode().Perm())
		return err
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return e.fx.r.run(ctx, "/usr/bin/ssh-keygen", []string{"-q", "-t", "ed25519", "-N", "", "-C", comment, "-f", path}, cmdIO{})
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// takeMacSlot takes a macOS slot for a golden command or the doctor under the memory cap, and records it (noteSlot).
// proxied says that the VM uses the instance's proxy VM (memCap). It refuses while the host's memory pressure is
// critical (admit).
func (e *env) takeMacSlot(ctx context.Context, purpose string, proxied bool) (slot, error) {
	mem, err := New(e.c).memCap(e.size, proxied)
	if err != nil {
		return slot{}, err
	}
	s, err := macSlots.sessionSlot(ctx, e.fx.clk, e.c.HostStateDir, purpose, false, "", mem, e.fx.admit)
	if err != nil {
		return slot{}, err
	}
	noteSlot(e.c, s, purpose)
	return s, nil
}

// create is `emu vm golden create`: install macOS into the partial base, set it up (its admin account, emu's key and the
// pinned host key) and make it the base. emu sets up a clone by itself (autoSetup) where macOS can take the account from
// the host. Otherwise, and with manual, the partial base boots for the owner's Setup Assistant step (firstBoot).
func (e *env) create(ctx context.Context, ipsw string, manual bool, ui UIAutomation) error {
	// Before the check for the base: two runs would download into one file and replace each other's host key pin.
	release, err := e.img.lockGolden("create", "emu vm golden create")
	if err != nil {
		return err
	}
	defer release()
	e.img.sweepScratch(pidAlive, lockHeld)
	if exists(e.img.base()) {
		return sys.Refuse(e.img.base()+" exists (delete it first to make a new base image)", "emu vm golden provision")
	}
	ui, err = e.chooseUIAutomation(ui)
	if err != nil {
		return err
	}
	if err := e.ensureKey(ctx, e.keys.admin(), "emu-vm-admin"); err != nil {
		return err
	}
	if err := e.ensureKey(ctx, e.keys.agent(), "emu-vm-agent"); err != nil {
		return err
	}
	s, err := e.takeMacSlot(ctx, "golden create", false)
	if err != nil {
		return err
	}
	defer s.release()
	if err := e.install(ctx, ipsw); err != nil {
		return err
	}
	if !manual {
		why, err := e.noAutoSetup(ctx)
		if err != nil {
			return err
		}
		// With a kept account the earlier run may have done the owner's step: firstBoot says whether it is needed.
		if manual = why != ""; manual && !exists(e.setupRecordFile()) {
			sys.Note("the base image needs the manual Setup Assistant step: %s", why)
		}
	}
	if manual {
		err = e.manualSetup(ctx, s, ui)
	} else {
		err = e.autoSetup(ctx, s, ui)
	}
	if err != nil {
		return err
	}
	sys.Info("base image ready: %s\n%s", e.img.base(), sys.TryLine("emu vm golden provision"))
	return nil
}

// install runs `emu-vm install` into the partial base, unless an earlier create got that far.
func (e *env) install(ctx context.Context, ipsw string) error {
	marker := filepath.Join(e.img.partial(), installedMarker)
	if exists(marker) {
		sys.Info("reusing the installed %s", e.img.partial())
		return nil
	}
	if exists(e.img.partial()) {
		return sys.Errorf("%s is left from an install that did not finish; delete it and run again", e.img.partial())
	}
	if ipsw == "" {
		return sys.Errorf("emu vm golden create needs IPSW, a file or https URL (newest: emu-vm ipsw-url)")
	}
	if err := e.needFree(goldenEstimate, "the base image"); err != nil {
		return err
	}
	file, err := e.fetchIPSW(ctx, ipsw)
	if err != nil {
		return err
	}
	if err := e.fx.r.run(ctx, e.exe, []string{"install", e.img.partial(), file}, cmdIO{}); err != nil {
		return fmt.Errorf("emu-vm install: %w", err)
	}
	if err := restrictBundle(e.img.partial()); err != nil {
		return err
	}
	return os.WriteFile(marker, nil, 0o644)
}

var ipswName = regexp.MustCompile(`^[A-Za-z0-9._-]+\.ipsw$`)

// fetchIPSW returns arg when it is a file, else downloads the https URL into vm_dir/ipsw, resuming a partial download.
// Like fetchFile it follows redirects over https only. It checks no digest. Apple's CDN sends an
// x-amz-meta-digest-sha256 header for a restore image. That header comes from the same server as the file, so it can
// detect a corrupted download and cannot detect a compromised server. The URL comes from Apple's software-update
// catalog, so the transport and the vendor's host are the trust; emu-vm install refuses a file that is not a restore
// image.
func (e *env) fetchIPSW(ctx context.Context, arg string) (string, error) {
	if !strings.HasPrefix(arg, "https://") {
		st, err := os.Stat(arg)
		if err != nil {
			return "", err
		}
		if !st.Mode().IsRegular() {
			return "", sys.Errorf("%s is not a file", arg)
		}
		return filepath.Abs(arg)
	}
	u, err := url.Parse(arg)
	if err != nil {
		return "", err
	}
	name := path.Base(u.Path)
	if !ipswName.MatchString(name) {
		return "", sys.Errorf("%s does not name an .ipsw file", arg)
	}
	dst := filepath.Join(e.img.dir, ipswDir, name)
	done := dst + ".done"
	if exists(done) && exists(dst) {
		return dst, nil
	}
	// The marker goes first: a download interrupted halfway must not leave a partial file beside it.
	if err := os.Remove(done); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	if err := e.fx.r.run(ctx, "/usr/bin/curl", []string{"-q", "--fail", "--silent", "--show-error", "--location", "--proto", "=https",
		"--proto-redir", "=https", "--continue-at", "-", "--output", dst, "--", arg}, cmdIO{}); err != nil {
		return "", fmt.Errorf("download %s: %w", arg, err)
	}
	return dst, os.WriteFile(done, nil, 0o644)
}

// setupSteps is what the owner does in the window; ui is the choice the run was started with.
func setupSteps(ui UIAutomation) string {
	dialog := ""
	if ui == UIAutomationOn {
		dialog = "     First macOS asks to allow UI automation: approve it with the admin's password.\n"
	}
	return `
The base image is booting in a window. One manual step:
  1. Finish Setup Assistant: create the admin account; do not sign in with an Apple Account.
  2. System Settings > General > Sharing: turn on Remote Login.
  3. In Terminal, as the admin:
       sudo mkdir -p /private/tmp/emu && sudo mount_virtiofs emu /private/tmp/emu && sudo /bin/bash /private/tmp/emu/admin-setup.sh
` + dialog + `     It asks for the admin's password again, then replaces it with one nobody keeps.
emu then shuts the VM down. If the VM stops first, start again (the installed image is reused):
` + sys.TryLine(createCommand(ui)) + `

`
}

// manualMarker is in partialBundle once it has booted for the owner's step: its Setup Assistant may be done, and macOS
// takes an account from the host only before that. It holds the UI automation choice, for a run that resumes this one.
const manualMarker = "emu-manual-setup"

// setupRecord in partialBundle is the account admin-setup.sh set up: the admin's name, then the guest's public host key.
// It is kept before the script replaces the admin's password, so that a later run can finish with emu's key.
const setupRecord = "emu-manual-account"

func (e *env) setupRecordFile() string { return filepath.Join(e.img.partial(), setupRecord) }

// setupAccount is the admin admin-setup.sh set up and the guest it did that in.
type setupAccount struct {
	name, pub, pin string // pub is the guest's host key as it wrote it, pin the known_hosts line for it
}

// parseSetupAccount checks an admin's name and public host key, which came from the guest.
func parseSetupAccount(name, pub string) (setupAccount, error) {
	a := setupAccount{name: strings.TrimSpace(name), pub: pub}
	if !ownerName.MatchString(a.name) {
		return a, sys.Errorf("admin-setup.sh reported a bad user name: %q", a.name)
	}
	var err error
	a.pin, err = hostKeyLine(pub)
	return a, err
}

// keptSetupAccount is the account an earlier run kept, zero when none did.
func (e *env) keptSetupAccount() (setupAccount, error) {
	s, err := readShared(e.setupRecordFile())
	if errors.Is(err, fs.ErrNotExist) {
		return setupAccount{}, nil
	}
	if err != nil {
		return setupAccount{}, err
	}
	name, pub, _ := strings.Cut(s, "\n")
	return parseSetupAccount(name, pub)
}

// unfinishable is the error for a partial base whose kept account cannot finish it: only a new one can.
func (e *env) unfinishable(ui UIAutomation, why error) error {
	return sys.Errorf("cannot finish the earlier run's setup: %v\n  delete %s, then start again\n%s",
		why, e.img.partial(), sys.TryLine(createCommand(ui)+" IPSW"))
}

// manualSetup makes the partial base the base through the owner's Setup Assistant step.
func (e *env) manualSetup(ctx context.Context, s slot, ui UIAutomation) error {
	if err := os.WriteFile(filepath.Join(e.img.partial(), manualMarker), []byte(ui), 0o600); err != nil {
		return err
	}
	if err := e.firstBoot(ctx, s, ui); err != nil {
		return err
	}
	return os.Rename(e.img.partial(), e.img.base())
}

// firstBoot boots the partial base with a window and a share holding admin-setup.sh and what it reads, waits for the
// owner's step, checks the guest over ssh with the host key admin-setup.sh wrote back, and shuts it down cleanly. With
// an account kept by an earlier run whose script replaced the password, there is no owner step. The pin and the names
// in keys are written last, so a failed attempt leaves those of the goldens in use.
func (e *env) firstBoot(ctx context.Context, s slot, ui UIAutomation) error {
	account, err := e.keptSetupAccount()
	if err != nil {
		return e.unfinishable(ui, err)
	}
	share, err := e.c.MkTemp(config.TempVMSetup, 0o700)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(share) }()
	if err := e.fillSetupShare(share, ui); err != nil {
		return err
	}
	work, err := e.c.MkTemp(config.TempVMSetup, 0o700) // apart from the share, which the guest can write
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	p, err := startVM(ctx, e.fx, e.exe, e.img.partial(), e.size, s, append(floorArgs(), "--gui", "--share", "emu="+share)...)
	if err != nil {
		return err
	}
	defer p.forceStop()
	var g guest
	var l login
	done := false
	if account.name != "" {
		if g, l, done, err = e.resumeSetup(ctx, p, work, ui, account); err != nil {
			return err
		}
	}
	if !done {
		fmt.Fprint(os.Stderr, setupSteps(ui))
		if account, err = e.waitSetup(ctx, p, share, ui); err != nil {
			return err
		}
		if g, l, err = e.setupSSH(ctx, p, work, account); err != nil {
			return err
		}
	}
	got, err := newBaseUIAutomation(ctx, g, l, ui)
	if err != nil {
		if ctx.Err() == nil {
			err = fmt.Errorf("%w\n  delete %s, then start again\n%s", err, e.img.partial(), sys.TryLine(createCommand(ui)+" IPSW"))
		}
		return err
	}
	return e.finishBase(ctx, p, g, l, account.pin, got)
}

// resumeSetup asks the guest p boots, which an earlier run set up as a, whether the admin's password was replaced
// there: done means the owner has no step left.
func (e *env) resumeSetup(ctx context.Context, p *vmProc, work string, ui UIAutomation, a setupAccount) (g guest, l login, done bool, err error) {
	sys.Info("an earlier run's setup may be complete; checking over ssh before asking for anything")
	g, l, err = e.setupSSH(ctx, p, work, a)
	if err == nil {
		done, err = passwordReplaced(ctx, g, l)
	}
	switch {
	case err == nil:
	case ctx.Err() != nil:
		err = ctx.Err()
	case p.exited():
		err = fmt.Errorf("%w\n%s", err, sys.TryLine(createCommand(ui)))
	default:
		err = e.unfinishable(ui, err)
	}
	return g, l, done, err
}

// setupSSH waits for the guest p boots to accept emu's admin key for a, under a's pin, kept in work.
func (e *env) setupSSH(ctx context.Context, p *vmProc, work string, a setupAccount) (guest, login, error) {
	l := login{user: a.name, key: e.keys.admin()}
	known := filepath.Join(work, "known_hosts")
	if err := os.WriteFile(known, []byte(a.pin), 0o600); err != nil {
		return guest{}, l, err
	}
	mac, err := bundleMAC(e.img.partial())
	if err != nil {
		return guest{}, l, err
	}
	g, err := waitSSH(ctx, e.fx, p, mac, known, l, 10*time.Minute)
	return g, l, err
}

// passwordReplaced is whether admin-setup.sh replaced l's password, which it records in the guest.
func passwordReplaced(ctx context.Context, g guest, l login) (bool, error) {
	out, err := g.output(ctx, l, remoteCommand("/bin/sh", "-c", "cat /etc/emu/admin-password-replaced 2>/dev/null || true"))
	if err != nil {
		return false, fmt.Errorf("reading whether the admin's password was replaced: %w", err)
	}
	return strings.TrimSpace(out) == l.user, nil
}

// guestVersion is the macOS of the running guest g, as sw_vers reports it.
func guestVersion(ctx context.Context, g guest, l login) (guestOS, error) {
	out, err := g.output(ctx, l, remoteCommand("/usr/bin/sw_vers"))
	if err != nil {
		return guestOS{}, fmt.Errorf("sw_vers: %w", err)
	}
	return parseSwVers(out)
}

// fillSetupShare puts into the first boot's share, readable by the guest, the script admin-setup.sh and what it reads
// beside itself: the admin public key as admin.pub and, as ui-automation, whether to have macOS allow UI automation.
func (e *env) fillSetupShare(share string, ui UIAutomation) error {
	if ui != UIAutomationOn {
		ui = UIAutomationOff
	}
	if err := os.WriteFile(filepath.Join(share, "ui-automation"), []byte(ui+"\n"), 0o644); err != nil {
		return err
	}
	for name, src := range map[string]string{
		adminSetup:  filepath.Join(e.c.Root, guestDir, adminSetup),
		"admin.pub": e.keys.admin() + ".pub",
	} {
		b, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(share, name), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// waitSetup follows admin-setup.sh through the share until it writes admin-user, and returns the account it set up.
// Before the script replaces the admin's password it writes admin-name and waits for admin-kept: emu answers once it
// holds the account in the partial base.
func (e *env) waitSetup(ctx context.Context, p *vmProc, share string, ui UIAutomation) (setupAccount, error) {
	kept := ""
	for !exists(filepath.Join(share, "admin-user")) {
		if exists(filepath.Join(share, "admin-name")) {
			a, err := sharedSetupAccount(share, "admin-name")
			if err != nil {
				return setupAccount{}, err
			}
			if a.name != kept {
				if err := e.keepSetupAccount(share, a); err != nil {
					return setupAccount{}, err
				}
				kept = a.name
			}
		}
		if p.exited() {
			return setupAccount{}, sys.Errorf("emu-vm exited (status %d) before admin-setup.sh finished\n%s", p.rc(), sys.TryLine(createCommand(ui)))
		}
		select {
		case <-ctx.Done():
			return setupAccount{}, ctx.Err()
		case <-e.fx.clk.after(2 * time.Second):
		}
	}
	return sharedSetupAccount(share, "admin-user")
}

// sharedSetupAccount reads from the share the account nameFile names, with the host key written beside it.
func sharedSetupAccount(share, nameFile string) (setupAccount, error) {
	name, err := readShared(filepath.Join(share, nameFile))
	if err != nil {
		return setupAccount{}, err
	}
	pub, err := readShared(filepath.Join(share, "host_ed25519.pub"))
	if err != nil {
		return setupAccount{}, err
	}
	return parseSetupAccount(name, pub)
}

// keepSetupAccount keeps a in the partial base and only then tells admin-setup.sh, which goes on.
func (e *env) keepSetupAccount(share string, a setupAccount) error {
	if err := config.WriteAtomic(e.setupRecordFile(), []byte(a.name+"\n"+a.pub), 0o600); err != nil {
		return err
	}
	return config.WriteAtomic(filepath.Join(share, "admin-kept"), []byte(a.name+"\n"), 0o644)
}

// readShared reads a small regular file the guest wrote into the share; the guest could have put anything there.
func readShared(p string) (string, error) {
	st, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Size() > 4096 {
		return "", sys.Errorf("%s is not a small regular file", p)
	}
	b, err := os.ReadFile(p)
	return string(b), err
}

// provision is `emu vm golden provision`: clone the base, boot the clone, run the guest steps over ssh as the admin,
// shut it down cleanly and publish it as the newest golden. Nothing happens when a golden of the same inputs exists.
// A trial (trial != "") is built under trial-NAME.bundle instead: it is not the newest golden, nothing is pruned, and
// a golden of the same inputs does not stop it.
func (e *env) provision(ctx context.Context, trial string) error {
	if trial != "" { // two runs of one trial would write and remove each other's files
		release, err := e.img.lockGolden("trial-"+trial, "emu vm golden provision --trial "+trial)
		if err != nil {
			return err
		}
		defer release()
	}
	return sys.InSpan(ctx, "golden.provision", func(ctx context.Context) error { return e.runProvision(ctx, trial) })
}

func (e *env) runProvision(ctx context.Context, trial string) error {
	e.img.sweepScratch(pidAlive, lockHeld)
	if trial != "" && exists(e.img.golden(trialBundle(trial))) {
		return sys.Refuse(fmt.Sprintf("the trial golden %s exists", e.img.golden(trialBundle(trial))), "emu vm golden rm "+trial)
	}
	admin, err := e.provisionPreflight(ctx)
	if err != nil {
		return err
	}
	in, err := e.inputs(ctx, admin)
	if err != nil {
		return err
	}
	old, err := e.img.goldens()
	if err != nil {
		return err
	}
	if g := withDigest(old, in.digest()); g != "" && trial == "" {
		sys.Info("%s already holds these inputs; nothing to provision", e.img.golden(g))
		return nil
	}
	if err := e.needFree(e.provisionEstimate(old), "a new golden"); err != nil {
		return err
	}
	defer sys.StartStatus(ctx)()
	sys.Status("provision: fetching the vm_tools downloads")
	if err = sys.InSpan(ctx, "golden.fetch", func(ctx context.Context) (err error) {
		in.files, err = e.fetchTools(ctx, in.tools)
		return err
	}); err != nil {
		return err
	}
	s, err := e.takeMacSlot(ctx, "golden provision", true)
	if err != nil {
		return err
	}
	defer s.release()
	fw, err := e.packageForwards(ctx, s.n)
	if err != nil {
		return err
	}
	clone := e.img.scratch("provision")
	var trees map[string]string
	if err := sys.InSpan(ctx, "golden.boot-provision", func(ctx context.Context) (err error) {
		trees, err = e.bootAndProvision(ctx, s, clone, &in, fw)
		return err
	}); err != nil {
		return err
	}
	e.showTrees(newest(old), trees)
	return e.storeGolden(clone, trial, in, trees, old)
}

// inputs is what a provision on this host now puts into a golden (hostInputs), with the agent CLIs of e.clis.
func (e *env) inputs(ctx context.Context, admin string) (inputs, error) {
	clis := e.clis
	if clis == nil {
		a, _, err := clipin.Load(e.c.HostStateDir)
		if err != nil {
			return inputs{}, err
		}
		clis = &a
	}
	return hostInputs(ctx, e.fx.r, e.c.Root, clis.Files, e.keys, admin, e.want)
}

// storeGolden moves the provisioned clone to its name, the newest golden's or the trial's, and writes the files beside
// it. A golden is then published and the goldens it replaces (old) pruned; a trial is neither.
func (e *env) storeGolden(clone, trial string, in inputs, trees map[string]string, old []string) error {
	name := goldenName(e.fx.clk.now(), in.digest())
	if trial != "" {
		name = trialBundle(trial)
	}
	g := e.img.golden(name)
	sidecars := []struct{ path, body string }{
		{e.img.macosFile(name), in.macOS.version + " " + in.macOS.build + "\n"},
		{e.img.treesFile(name), formatTrees(trees)},
		{e.img.clisFile(name), formatCLIs(in.tools)},
		// This golden's provision.sh has session-id-read with the per-boot host key (#187, #344): sessions may boot it.
		{g + sessionIDMarker, "session-id-read host-key\n"},
	}
	// The files go down before the bundle takes its name: a failure in between must not leave a newest golden that
	// every session refuses and provision calls up to date (#372).
	removeSidecars := func() {
		for _, sc := range sidecars {
			_ = os.Remove(sc.path)
		}
	}
	for _, sc := range sidecars {
		if err := os.WriteFile(sc.path, []byte(sc.body), 0o600); err != nil {
			removeSidecars()
			return err
		}
	}
	if err := os.Rename(clone, g); err != nil {
		removeSidecars()
		return err
	}
	if trial != "" {
		sys.Info("built the trial golden %s\n  only sessions with --golden %s clone it", e.img.golden(name), trial)
		return nil
	}
	sys.Info("published %s", e.img.golden(name))
	e.prune(old)
	return nil
}

// goldenEstimate is what a golden or a base image takes when no golden exists to measure (D-165 puts a re-provision
// at 47 GB; this leaves room above it).
const goldenEstimate = 60 * sys.GiB

// provisionEstimate is the space a provision's scratch bundle needs: the newest golden's allocated size, or
// goldenEstimate when there is none or it cannot be measured.
func (e *env) provisionEstimate(old []string) sys.Size {
	if g := newest(old); g != "" {
		if n, err := bundleBytes(e.img.golden(g)); err == nil && n > 0 {
			return n
		}
	}
	return goldenEstimate
}

// bundleBytes is the space bundle's files occupy on disk.
func bundleBytes(bundle string) (sys.Size, error) {
	var n sys.Size
	err := filepath.WalkDir(bundle, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			n += sys.Size(st.Blocks) * 512
		}
		return nil
	})
	return n, err
}

// needFree refuses, before anything is cloned or downloaded, when vm_dir's volume could not hold estimate for what
// and still keep sys.DefaultMinFree free: the floor the VM's own --min-free then holds while it runs.
func (e *env) needFree(estimate sys.Size, what string) error {
	free, err := e.fx.free(e.img.dir)
	if err != nil {
		return sys.Errorf("cannot measure free space on vm_dir's volume (%s): %v", e.img.dir, err)
	}
	if need := estimate + sys.DefaultMinFree; free < need {
		return sys.Errorf("not enough space on vm_dir's volume (%s): %s free; free some space\n  %s needs about %s plus %s kept free, %s in all",
			e.img.dir, free, what, estimate, sys.DefaultMinFree, need)
	}
	return nil
}

// provisionPreflight checks what provisioning needs from `golden create` and returns the guest admin's name.
func (e *env) provisionPreflight(ctx context.Context) (string, error) {
	if !exists(e.img.base()) {
		return "", sys.Refuse("no base image at "+e.img.base(), "emu vm golden create IPSW")
	}
	if held, err := lockHeld(e.img.base()); err != nil || held {
		return "", sys.Errorf("cannot provision: %s is running or unreadable (%v)", e.img.base(), err)
	}
	if !exists(e.keys.known()) || !exists(e.keys.admin()) {
		return "", sys.Refuse(fmt.Sprintf("%s or %s is missing", e.keys.known(), e.keys.admin()), "emu vm golden create")
	}
	if !exists(e.pfHelper) {
		return "", sys.Refuse(e.pfHelper+" is missing; provisioning needs the vm-pf rules", "emu vm install")
	}
	if err := e.ensureKey(ctx, e.keys.agent(), "emu-vm-agent"); err != nil {
		return "", err
	}
	return e.keys.readAdminUser()
}

// bootAndProvision clones the base to clone with the slot's MAC, boots it under the vm-pf rules, provisions it and
// shuts it down cleanly. With ports, the npm and pip installs reach the registry proxy, and anything else the dev
// profile's proxy, through a tunnel to them, their only way out, with a dev session's registry settings
// (provisionRegistry). The clone is deleted unless all of that succeeded. A base whose macOS is not recorded gets it
// from the guest here, into in. trees are the resolved dependency trees of the vm_tools packages, by name.
func (e *env) bootAndProvision(ctx context.Context, s slot, clone string, in *inputs, fw provisionForwards) (trees map[string]string, err error) {
	sys.Status("provision: cloning %s", e.img.base())
	if err := sys.InSpan(ctx, "golden.clone", func(ctx context.Context) error {
		return e.cloneFrom(ctx, e.img.base(), clone, s)
	}); err != nil {
		_ = os.RemoveAll(clone)
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(clone)
		}
	}()
	sys.Status("provision: starting the guest")
	var p *vmProc
	unconfine := func() {}
	defer func() {
		if p != nil {
			p.forceStop()
		}
		unconfine()
	}()
	if err = sys.InSpan(ctx, "golden.start", func(ctx context.Context) (err error) {
		p, unconfine, err = e.startConfined(ctx, clone, s, unconfine)
		return err
	}); err != nil {
		return nil, err
	}
	admin := login{user: in.admin, key: e.keys.admin()}
	sys.Status("provision: waiting for the guest to boot and answer ssh")
	var g guest
	if err = sys.InSpan(ctx, "golden.wait-ssh", func(ctx context.Context) (err error) {
		g, err = waitSSH(ctx, e.fx, p, macSlots.mac(s.n), e.keys.known(), admin, 5*time.Minute)
		return err
	}); err != nil {
		return nil, err
	}
	if err := bootClock(ctx, e.fx.clk, g, admin, &macLayout); err != nil {
		return nil, err
	}
	if err := e.askBase(ctx, g, admin, in); err != nil {
		return nil, err
	}
	plog, err := openProvisionLog(e.c.StateDir, e.fx.clk.now())
	if err != nil {
		return nil, err
	}
	defer func() { _ = plog.Close() }()
	pr := provisioner{g: g, admin: admin, agent: login{user: agentUser, key: e.keys.agent()}, in: *in, trees: map[string]string{}, log: plog}
	if fw != (provisionForwards{}) {
		open, stop := tunnelStep(ctx, e.fx, g, admin, fw)
		defer stop()
		pr.tunnel, pr.registry = open, provisionRegistry()
	}
	if err := sys.InSpan(ctx, "golden.steps", pr.run); err != nil {
		return nil, err
	}
	sys.Status("provision: shutting the guest down")
	err = sys.InSpan(ctx, "golden.shutdown", func(ctx context.Context) error { return shutdown(ctx, g, admin, p) })
	return pr.trees, err
}

// askBase puts into in what only the base's booted clone g can say: whether it allows UI automation, and its macOS when
// `golden create` did not record it yet.
func (e *env) askBase(ctx context.Context, g guest, l login, in *inputs) (err error) {
	if !in.macOS.known() {
		if in.macOS, err = guestVersion(ctx, g, l); err != nil {
			return err
		}
	}
	in.uiAutomation, err = e.baseUIAutomation(ctx, g, l)
	return err
}

// tunnelStep is the provisioning step that opens the tunnel to the proxy and the registry proxy (provisioner.tunnel),
// and what stops the tunnel it opened. The tunnel lives for the rest of the run, so it takes the run's ctx, not the
// step's.
func tunnelStep(ctx context.Context, fx effects, g guest, l login, fw provisionForwards) (open func(context.Context) error, stop func()) {
	stopTunnel := func() {}
	open = func(context.Context) error {
		s, err := provisionTunnel(ctx, fx, g, l, fw)
		if err == nil {
			stopTunnel = s
		}
		return err
	}
	return open, func() { stopTunnel() }
}

// floorArgs is the emu-vm flag every provisioning, first-boot and doctor boot runs with: stop the VM below the free
// space the preflight (needFree) already required, as a session's boot does, so a full disk ends the boot at a floor.
func floorArgs() []string {
	return []string{"--min-free", strconv.FormatInt(int64(sys.DefaultMinFree), 10)}
}

// startConfined starts the clone's VM and confines it. On a confine error it returns the VM and what undoes the
// rules begun, for the caller's cleanup; on a start error it returns the unconfine it was given.
func (e *env) startConfined(ctx context.Context, clone string, s slot, unconfine func()) (*vmProc, func(), error) {
	p, err := startVM(ctx, e.fx, e.exe, clone, e.size, s, floorArgs()...)
	if err != nil {
		return nil, unconfine, err
	}
	unconfine, err = e.confine(ctx, p, s)
	return p, unconfine, err
}

// confine loads the vm-pf rules for the guest p boots, once emu-vm has started it and vmnet's bridge is up and before
// anything connects to it, as a session does (design 5.3), and returns what ends them with a session's slot
// accounting (down, or check while another emu VM runs), to call once p has stopped. Once up has begun, the end is
// returned even when up fails.
func (e *env) confine(ctx context.Context, p *vmProc, s slot) (end func(), err error) {
	end = func() {}
	if err := p.waitStarted(ctx); err != nil {
		return end, err
	}
	if err := waitBridge(ctx, e.fx, p, bridgeTimeout); err != nil {
		return end, err
	}
	pf := e.pfc()
	return func() { pf.end(ctx, s.path(e.c.HostStateDir)) }, pf.up(ctx)
}

func (e *env) pfc() pfCtl { return pfCtl{c: e.c, r: e.fx.r, helper: e.pfHelper} }

// prune deletes the goldens a newer one replaced (design 4.2). Clones made from them are independent APFS files and
// keep working. One whose lock is held stays.
func (e *env) prune(old []string) {
	for _, g := range old {
		e.img.removeBundle(g, "deleted the older")
	}
}

// goldenChecks is `emu vm doctor`'s golden part: vm_dir, the newest golden present and stopped, the base stopped, the
// host-side keys, then the in-guest checks as the agent in a throwaway clone of the golden.
func goldenChecks(ctx context.Context, c *config.Config) []string {
	e, err := loadEnv(c)
	if err != nil {
		return []string{err.Error()}
	}
	e.img.sweepScratch(pidAlive, lockHeld)
	gs, err := e.img.goldens()
	if err != nil {
		return []string{fmt.Sprintf("vm_dir: %v", err)}
	}
	g := newest(gs)
	if g == "" {
		return []string{"no golden image in " + e.img.dir + "\n" + sys.TryLine("emu vm golden create IPSW") + "\n" + sys.TryLine("emu vm golden provision")}
	}
	var problems []string
	for _, b := range []string{e.img.base(), e.img.golden(g)} {
		if held, err := lockHeld(b); err != nil || held {
			problems = append(problems, fmt.Sprintf("%s is running or its lock is unreadable (%v); stop it", b, err))
		}
	}
	admin, err := e.keys.readAdminUser()
	if err != nil {
		problems = append(problems, err.Error())
	}
	for _, f := range []string{e.keys.known(), e.keys.agent()} {
		if !exists(f) {
			problems = append(problems, f+" is missing\n"+sys.TryLine("emu vm golden create"))
		}
	}
	if err := checkSessionIDGolden(e.img.golden(g)); err != nil {
		problems = append(problems, err.Error())
	}
	if len(problems) > 0 {
		return problems
	}
	gos := e.img.readMacOS(g)
	hostVer := ""
	if out, err := hostOutput(ctx, e.fx.r, "/usr/bin/sw_vers", "-productVersion"); err == nil {
		hostVer = out
	}
	now := e.fx.clk.now()
	fmt.Printf("golden image %s: guest macOS %s, %d days old\n", g, gos, goldenAge(g, now))
	for _, w := range goldenWarnings(g, now, gos, hostVer) {
		sys.Say(os.Stdout, sys.WarnLine, "%s", w)
	}
	sys.Info("booting a throwaway clone of %s for the in-guest checks", e.img.golden(g))
	if err := e.bootCheck(ctx, e.img.golden(g), admin); err != nil {
		return []string{fmt.Sprintf("%s: %v", g, err)}
	}
	fmt.Printf("golden image %s: %s\n", g, sys.Mark(os.Stdout, sys.StepLine, "OK"))
	return nil
}

// bootCheck clones golden, boots the clone under the vm-pf rules with a session identity as a session does, checks
// that the guest reports it (#187) over the admin's login (reading it needs the guest's root), runs agent.sh check
// and agent.sh desktop in it as the agent, then forces the clone's stop, ends the rules and deletes it: nothing of it
// is kept, so it needs no clean shutdown.
func (e *env) bootCheck(ctx context.Context, golden, admin string) error {
	script, err := os.ReadFile(filepath.Join(e.c.Root, guestDir, agentScript))
	if err != nil {
		return err
	}
	s, err := e.takeMacSlot(ctx, "doctor", false)
	if err != nil {
		return err
	}
	defer s.release()
	clone := e.img.scratch("doctor")
	defer func() { _ = os.RemoveAll(clone) }()
	if err := e.cloneFrom(ctx, golden, clone, s); err != nil {
		return err
	}
	id, err := newSessionID(e.c)
	if err != nil {
		return err
	}
	defer id.remove()
	p, err := startVM(ctx, e.fx, e.exe, clone, e.size, s, append(floorArgs(), id.share()...)...)
	if err != nil {
		return err
	}
	unconfine := func() {}
	defer func() { p.forceStop(); unconfine() }()
	if unconfine, err = e.confine(ctx, p, s); err != nil {
		return err
	}
	agent := login{user: agentUser, key: e.keys.agent()}
	// A golden without the filter goes on to the checks below, which report it, rather than ending the run here.
	g, err := waitBooted(ctx, e.fx, p, &macLayout, endpoint{mac: macSlots.mac(s.n)}, e.keys.known(), agent, false)
	if err != nil {
		return err
	}
	// From here on the guest presents the host key it made for this boot, pinned in the clone (#344).
	if g, err = verifySessionID(ctx, e.fx, g, login{user: admin, key: e.keys.admin()}, p, id.token, cloneKnown(clone), sessionIDWait); err != nil {
		return err
	}
	err = errors.Join(agentCheck(ctx, g, agent, script, admin), desktopCheck(ctx, g, agent, script))
	rep, rerr := g.output(ctx, agent, remoteCommand("/usr/bin/xcrun", "simctl", "list", "runtimes", "-j"))
	if rerr == nil {
		rep, rerr = runtimeReport(rep)
	}
	if rerr != nil {
		return errors.Join(err, rerr)
	}
	fmt.Print(rep)
	return err
}

// cloneFrom clones the stopped bundle src to clone with s's MAC; both are made owner-only.
func (e *env) cloneFrom(ctx context.Context, src, clone string, s slot) error {
	if err := restrictBundle(src); err != nil {
		return err
	}
	if err := e.fx.r.run(ctx, e.exe, []string{"clone", src, clone, "--mac", macSlots.mac(s.n)}, cmdIO{}); err != nil {
		return fmt.Errorf("emu-vm clone: %w", err)
	}
	return restrictBundle(clone)
}
