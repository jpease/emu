package vm

import (
	"os"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
)

// DiskImage is one bundle of vm_dir as emu disk reports it. Try is the command that frees it, "" when sessions or
// provisioning need it, or a VM or a process uses it.
type DiskImage struct {
	Name string
	Size sys.Size
	Note string
	Try  string
}

// DiskImages measures every bundle of vm_dir. It boots nothing.
func DiskImages(c *config.Config) ([]DiskImage, error) {
	m, err := usableImages(c)
	if err != nil {
		return nil, err
	}
	return diskImages(m, lockHeld, pidAlive)
}

// usableImages is vm_dir's images, refused when vm_dir cannot be used (vmDirProblems).
func usableImages(c *config.Config) (images, error) {
	p, err := policy.Load(c)
	if err != nil {
		return images{}, err
	}
	if problems := vmDirProblems(p.VMDir, statfsInfo); len(problems) > 0 {
		return images{}, sys.Errorf("%s", strings.Join(problems, "\n  "))
	}
	return images{dir: p.VMDir}, nil
}

// diskImages is DiskImages with held reporting a bundle's emu-vm lock and alive whether a pid runs.
func diskImages(m images, held func(bundle string) (bool, error), alive func(pid int) (bool, error)) ([]DiskImage, error) {
	out, err := keptAndRemovable(m, held)
	if err != nil {
		return nil, err
	}
	ss, err := m.scratches()
	if err != nil {
		return nil, err
	}
	for _, s := range ss {
		stray, note := scratchStatus(m, s, alive, held)
		try := ""
		if stray {
			note, try = "stray scratch bundle", "emu reap"
		}
		out = append(out, DiskImage{Name: s, Note: note, Try: try})
	}
	for i, im := range out {
		if out[i].Size, err = sys.DiskBytes(m.golden(im.Name)); err != nil {
			return nil, sys.Errorf("cannot measure %s: %v", m.golden(im.Name), err)
		}
	}
	return out, nil
}

// keptAndRemovable is the base, the goldens of each OS and the trials, unmeasured.
func keptAndRemovable(m images, held func(bundle string) (bool, error)) ([]DiskImage, error) {
	gs, err := m.goldens()
	if err != nil {
		return nil, err
	}
	ts, err := m.trials()
	if err != nil {
		return nil, err
	}
	ls, err := linuxGoldens(m)
	if err != nil {
		return nil, err
	}
	var out []DiskImage
	if _, err := os.Stat(m.base()); err == nil {
		out = append(out, DiskImage{Name: baseBundle, Note: "kept: emu vm golden provision clones it"})
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	for _, set := range []struct {
		names []string
		kept  string
	}{{gs, "newest: sessions clone it"}, {ls, "newest: Linux VM sessions clone it"}} {
		for _, g := range set.names {
			if g == newest(set.names) {
				out = append(out, DiskImage{Name: g, Note: set.kept})
			} else {
				out = append(out, removable(m, held, g, "older golden", g))
			}
		}
	}
	for _, t := range ts {
		out = append(out, removable(m, held, t, "trial golden", trialPattern.FindStringSubmatch(t)[1]))
	}
	return out, nil
}

// removable is a golden or trial that emu vm golden rm takes by arg, unless its lock is held or unreadable.
func removable(m images, held func(bundle string) (bool, error), name, note, arg string) DiskImage {
	switch on, err := held(m.golden(name)); {
	case err != nil:
		return DiskImage{Name: name, Note: "lock unreadable: " + err.Error()}
	case on:
		return DiskImage{Name: name, Note: "running"}
	}
	return DiskImage{Name: name, Note: note, Try: "emu vm golden rm " + arg}
}
