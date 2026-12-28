package vm

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

// InstallCommand is `emu vm install`: vm/host/install.sh, under sudo, copies vm-pf root-owned to helperPath and
// writes sudoersRule for the invoking user.
type InstallCommand struct{}

// UninstallCommand is `emu vm uninstall`: vm/host/install.sh, under sudo, removes both while no vm-pf rules are loaded.
type UninstallCommand struct{}

// DoctorCommand is `emu vm doctor`: checks what install made, the pf state and the emu-vm binary, without root, then
// the newest golden image, booting a throwaway clone of it for the checks inside the guest.
type DoctorCommand struct{}

// GoldenCreateCommand is `emu vm golden create [--manual] [--ui-automation on|off] [IPSW]`: the base image, from macOS
// install to its admin account and a pinned host key. IPSW, a file or an https URL, is needed unless an earlier run
// installed it. Manual asks for the owner's Setup Assistant step where emu could set the image up by itself.
// UIAutomation is "" without its flag.
type GoldenCreateCommand struct {
	IPSW         string
	Manual       bool
	UIAutomation UIAutomation
}

// GoldenProvisionCommand is `emu vm golden provision [--trial NAME]`: a provisioned clone of the base, published as the
// newest golden; with Trial, built as that trial golden instead, which publishes and prunes nothing.
type GoldenProvisionCommand struct{ Trial string }

// GoldenRmCommand is `emu vm golden rm NAME`: deletes the trial golden NAME, or the golden bundle called NAME.
type GoldenRmCommand struct{ Name string }

// GoldenLsCommand is `emu vm golden ls`: the golden images in vm_dir (listGoldens). It boots nothing.
type GoldenLsCommand struct{}

func (GoldenLsCommand) Exec(c *config.Config) error {
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	if problems := vmDirProblems(p.VMDir, statfsInfo); len(problems) > 0 {
		return sys.Errorf("%s", strings.Join(problems, "\n  "))
	}
	return listGoldens(os.Stdout, images{dir: p.VMDir}, time.Now(), lockHeld, pidAlive)
}

func (o GoldenRmCommand) Exec(c *config.Config) error {
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	if problems := vmDirProblems(p.VMDir, statfsInfo); len(problems) > 0 {
		return sys.Errorf("%s", strings.Join(problems, "\n  "))
	}
	return removeGolden(images{dir: p.VMDir}, o.Name)
}

// removeGolden deletes the trial golden name, or the golden or Linux golden bundle called name. The newest golden of
// each OS stays: it is the one every session clones, and a provision or emu vm golden linux replaces it. A bundle whose
// lock is held stays too.
func removeGolden(m images, name string) error {
	bundle := trialBundle(name)
	if linuxGoldenPattern.MatchString(name) {
		ls, err := linuxGoldens(m)
		if err != nil {
			return err
		}
		if !slices.Contains(ls, name) {
			return sys.Errorf("no Linux golden %s in %s (emu vm golden ls lists them)", name, m.dir)
		}
		if name == newest(ls) {
			return sys.Refuse(name+" is the newest Linux golden, the one every Linux VM session clones", "emu vm golden linux")
		}
		if !m.removeBundle(name, "deleted") {
			return sys.Errorf("%s was not deleted", m.golden(name))
		}
		return nil
	}
	if goldenPattern.MatchString(name) {
		gs, err := m.goldens()
		if err != nil {
			return err
		}
		if !slices.Contains(gs, name) {
			return sys.Errorf("no golden %s in %s (emu vm golden ls lists them)", name, m.dir)
		}
		if name == newest(gs) {
			return sys.Refuse(name+" is the newest golden, the one every session clones", "emu vm golden provision")
		}
		bundle = name
	} else if err := driver.CheckTrialName("emu vm golden rm", name); err != nil {
		return err
	} else if !exists(m.golden(bundle)) {
		return sys.Errorf("no trial golden %s in %s (emu vm golden ls lists them)", name, m.dir)
	}
	if !m.removeBundle(bundle, "deleted") {
		return sys.Errorf("%s was not deleted", m.golden(bundle))
	}
	return nil
}

// signalContext is cancelled by ^C or SIGTERM, so a golden command stops its VM and cleans up before it exits.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func (o GoldenCreateCommand) Exec(c *config.Config) error {
	if err := hostSupport(false); err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()
	e, err := loadEnv(c)
	if err != nil {
		return err
	}
	return e.create(ctx, o.IPSW, o.Manual, o.UIAutomation)
}

func (o GoldenProvisionCommand) Exec(c *config.Config) error {
	if err := hostSupport(false); err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()
	e, err := loadEnv(c)
	if err != nil {
		return err
	}
	return e.provision(ctx, o.Trial)
}

// commandsOnOwnLines joins problems for a report, moving the "(…: command)" a problem ends with onto a try line. The
// problems keep that form elsewhere: emu doctor --json carries them.
func commandsOnOwnLines(problems []string) string {
	out := make([]string, len(problems))
	for i, p := range problems {
		out[i] = p
		body, closed := strings.CutSuffix(p, ")")
		if !closed {
			continue
		}
		for _, marker := range []string{" (run: ", " (build and link it with: ", " (rebuild it with: "} {
			if at := strings.LastIndex(body, marker); at >= 0 {
				out[i] = body[:at] + "\n" + sys.TryLine(body[at+len(marker):])
				break
			}
		}
	}
	return strings.Join(out, "\n  ")
}

// RootRefusal is why emu vm install does not run as root; cli.Execute refuses before it writes anything.
func (InstallCommand) RootRefusal() string {
	return "run it as yourself; it asks for sudo when it needs it\n" + sys.TryLine("emu vm install")
}

func (InstallCommand) Exec(c *config.Config) error {
	if err := hostSupport(false); err != nil {
		return err
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	rule, err := sudoersRule(u.Username)
	if err != nil {
		return err
	}
	sys.Info("running %s/%s with sudo: install %s and %s", shippedDir, installScript, helperPath, sudoersPath)
	return sys.ExecScript(filepath.Join(c.Root, shippedDir, installScript), []string{"install", rule})
}

func (UninstallCommand) Exec(c *config.Config) error {
	if err := hostSupport(false); err != nil {
		return err
	}
	return sys.ExecScript(filepath.Join(c.Root, shippedDir, installScript), []string{"uninstall"})
}

// PFHelperProblems is what `emu vm doctor` finds wrong with the installed pf helper and its sudoers rule (see
// hostProblems), without root. state is the pf state it read, "" when it could not.
func PFHelperProblems(c *config.Config) (problems []string, state string, err error) {
	var buf strings.Builder
	problems, err = hostProblems(filepath.Join(c.Root, shippedDir, helperName), &buf)
	return problems, strings.TrimSpace(buf.String()), err
}

// EmuVMProblems is what `emu vm doctor` finds wrong with the emu-vm tool beside emu (see emuVMProblems).
func EmuVMProblems(ctx context.Context, c *config.Config) []string {
	return emuVMProblems(ctx, filepath.Join(c.ExeDir, "emu-vm"))
}

func (DoctorCommand) Exec(c *config.Config) error {
	if err := hostSupport(false); err != nil {
		return err
	}
	problems, state, err := PFHelperProblems(c)
	if err != nil {
		return err
	}
	if state != "" {
		fmt.Println(state)
	}
	vmTool := EmuVMProblems(context.Background(), c)
	problems = append(problems, vmTool...)
	var golden []string
	if len(vmTool) == 0 {
		ctx, stop := signalContext()
		golden = goldenChecks(ctx, c)
		stop()
	}
	var msgs []string
	if len(problems) > 0 {
		msgs = append(msgs, fmt.Sprintf("the macOS VM host setup is incomplete:\n  %s\n%s", commandsOnOwnLines(problems), sys.TryLine("emu vm install")))
	} else {
		fmt.Println("macOS VM host setup: " + sys.Mark(os.Stdout, sys.StepLine, "OK"))
	}
	if len(golden) > 0 {
		msgs = append(msgs, fmt.Sprintf("the golden image is not ready:\n  %s", strings.Join(golden, "\n  ")))
	}
	if linux := LinuxGoldenProblems(c); len(linux) > 0 {
		msgs = append(msgs, fmt.Sprintf("the Linux golden is not ready:\n  %s", commandsOnOwnLines(linux)))
	} else {
		fmt.Println("Linux golden: " + sys.Mark(os.Stdout, sys.StepLine, "OK"))
	}
	if detail, problem := ProxyVMDoctor(c); problem != "" {
		msgs = append(msgs, "the proxy VM: "+problem+"\n  the next VM session boots it again\n"+sys.TryLine("emu vm proxy status"))
	} else {
		fmt.Println("proxy VM: " + detail)
	}
	if over := linuxMemOverHost(c.ConfigDir, hostMemory); over != "" {
		sys.Warn("%s", over)
	}
	if len(msgs) > 0 {
		return sys.Errorf("%s", strings.Join(msgs, "\n"))
	}
	return nil
}

// hostProblems checks the installed helper (ownership, mode, the directories above it, content against the shipped
// copy at shipped), the sudoers rule file, the grant sudo reports, and that the grant runs `vm-pf check`. The pf state
// that check reports is written to state.
func hostProblems(shipped string, state io.Writer) ([]string, error) {
	out := rootFileProblems(helperPath, 0o755, true, lstatOwner)
	out = append(out, rootFileProblems(sudoersPath, 0o440, false, lstatOwner)...)
	sh, err := driver.FileDigest(shipped)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", shipped, err)
	}
	in, err := driver.FileDigest(helperPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", helperPath, err)
	}
	if !in.Present {
		return out, nil // rootFileProblems said so; sudo has nothing to run
	}
	out = append(out, driver.HelperDrift([]driver.HelperPair{{Name: helperPath, Installed: in, Shipped: sh}})...)
	list, err := pfGrants(context.Background(), execRunner{})
	if err != nil {
		return append(out, err.Error()), nil
	}
	grants := grantProblems(parseSudoList(list))
	if len(grants) > 0 {
		return append(out, grants...), nil
	}
	verdict, err := pfVerdict(hostPf().run(context.Background(), "check"))
	if err != nil {
		return append(out, err.Error()), nil
	}
	_, _ = fmt.Fprintln(state, verdict)
	return out, nil
}

// emuVMProblems checks that the VM tool is installed beside emu and signed with the virtualization entitlement.
func emuVMProblems(ctx context.Context, path string) []string {
	ctx, span := sys.StartSpan(ctx, "vm.tool")
	defer span.End(nil) // a problem is reported, not a failure of the check
	if _, err := os.Stat(path); err != nil {
		return []string{fmt.Sprintf("emu-vm beside emu: %v (build and link it with: just install)", err)}
	}
	plist, err := sys.OutputCmd(ctx, exec.Command("codesign", "-d", "--entitlements", "-", "--xml", path))
	if err != nil {
		return []string{fmt.Sprintf("codesign -d --entitlements %s: %v", path, err)}
	}
	if !entitled(plist) {
		return []string{path + ": not signed for virtualization (rebuild it with: just install)"}
	}
	if stale := emuVMStale(path); stale != "" {
		return []string{stale}
	}
	return nil
}
