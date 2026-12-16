package vm

import (
	"os"
	"path/filepath"
	"strings"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/linuximage"
	"github.com/jpease/emu/internal/policy"
)

// linuxDoctor is emu vm doctor's part for the Linux golden: whether it applies (the VM routes use the proxy VM, which
// clones it, usesProxyVM, or vm_dir holds a Linux golden) and what stops the Linux VM sessions and the proxy VM.
func linuxDoctor(c *config.Config) (bool, []string) {
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil {
		return true, []string{err.Error()}
	}
	want, err := linuximage.Assets(shipped.Assets)
	if err != nil {
		return true, []string{err.Error()}
	}
	wantImage, err := dockerdriver.ImageAssets()
	if err != nil {
		return true, []string{err.Error()}
	}
	return linuxRouteProblems(linuxKeys{dir: filepath.Join(c.ConfigDir, "vm", "linux")}, p.VMDir, usesProxyVM(p), want, wantImage)
}

// usesProxyVM reports whether this host's VM routes use the instance's proxy VM (D-460, D-511): the Linux VM route is
// on, or vm_dir holds a macOS golden, whose sessions reach Squid through the proxy VM too.
func usesProxyVM(p *policy.Policy) bool {
	if p.LinuxVMRoute {
		return true
	}
	if p.VMDir == "" {
		return false
	}
	gs, err := images{dir: p.VMDir}.goldens()
	return err == nil && newest(gs) != ""
}

// linuxRouteProblems checks what a Linux VM, a session's or the proxy VM, needs on the host before it boots: vm_dir,
// its newest Linux golden made from this emu's image sources (want, the asset digest) holding the session image of
// this emu's (wantImage, D-412), the golden's host key pin, and the admin's and agent's keys. It applies when need is
// set (usesProxyVM) or vm_dir holds a Linux golden.
func linuxRouteProblems(k linuxKeys, vmDir string, need bool, want, wantImage string) (bool, []string) {
	g := ""
	if vmDir != "" {
		var err error
		if g, err = newestLinuxGolden(images{dir: vmDir}); err != nil {
			return true, []string{err.Error()}
		}
		if g != "" {
			g = images{dir: vmDir}.golden(g)
		}
	}
	if !need && g == "" {
		return false, nil
	}
	const fix = "(run: emu vm golden linux)"
	var problems []string
	switch {
	case vmDir == "":
		problems = append(problems, "vm_dir is unset in policy.toml; set it, then run: emu vm golden linux")
	case g == "":
		problems = append(problems, "vm_dir holds no Linux golden "+fix)
	default:
		problems = append(problems, linuxGoldenProblems(g, want, wantImage)...)
	}
	for _, f := range []string{k.admin(), k.admin() + ".pub", k.agent(), k.agent() + ".pub"} {
		if !exists(f) {
			problems = append(problems, f+" is missing "+fix)
		}
	}
	return true, problems
}

// linuxGoldenProblems is what is wrong with golden g: its host key pin, the image sources it records against want, and
// the session image it holds against wantImage.
func linuxGoldenProblems(g, want, wantImage string) []string {
	const fix = "(run: emu vm golden linux)"
	var problems []string
	if b, err := os.ReadFile(linuxKnownHosts(g)); err != nil {
		problems = append(problems, err.Error())
	} else if f := strings.Fields(string(b)); len(f) != 3 || f[0] != hostKeyAlias || f[1] != "ssh-ed25519" || !base64Key.MatchString(f[2]) {
		problems = append(problems, linuxKnownHosts(g)+" pins no host key for "+hostKeyAlias+" "+fix)
	}
	b, err := os.ReadFile(linuxGoldenAssets(g))
	switch {
	case os.IsNotExist(err):
		problems = append(problems, filepath.Base(g)+" records no image sources (made from an archive without its assets file, or before emu recorded them) "+fix)
	case err != nil:
		problems = append(problems, err.Error())
	case strings.TrimSpace(string(b)) != want:
		problems = append(problems, filepath.Base(g)+" was made from Linux image sources "+strings.TrimSpace(string(b))+", this emu's are "+want+" "+fix)
	}
	if why := goldenImagesProblem(g, wantImage); why != "" {
		problems = append(problems, why+" "+fix)
	}
	return problems
}
