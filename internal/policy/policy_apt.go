package policy

import (
	"errors"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/sys"
)

// resolveApt checks the repo-only key apt, Debian packages emu builds into an image of their own (imageext.Apt), into r:
// the list and that image as the repo's. It excludes image, which names another.
func resolveApt(s policySettings, r *settings, check func(key string, err error)) {
	packages, err := imageext.AptPackages(s.Apt)
	check("apt", err)
	if err != nil || len(packages) == 0 {
		return
	}
	if s.Image != nil {
		check("apt", errors.New("cannot be set with image; install the packages in that extension's Dockerfile"))
		return
	}
	r.apt, r.image = packages, imageext.Apt(packages).Name
}

// AptSetting is root's apt list as `emu policy show` prints it; none when it has none.
func (p *Policy) AptSetting(root string) []Effective {
	if packages := p.table(root).apt; len(packages) > 0 {
		return []Effective{{"apt", strings.Join(packages, " "), FromRepo}}
	}
	return nil
}

// RepoApt is root's apt list; none when it has none.
func (p *Policy) RepoApt(root string) []string { return p.table(root).apt }

// DefinedExtensions are the names of the image extensions of this host, sorted: those in the config directory
// (imageext.Defined) and one for each apt list.
func DefinedExtensions(c *config.Config) ([]string, error) {
	names, err := imageext.Defined(c.ConfigDir)
	if err != nil {
		return nil, err
	}
	p, err := Load(c)
	if err != nil {
		return nil, err
	}
	for _, t := range p.repos {
		if len(t.apt) > 0 {
			names = append(names, string(t.image))
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// LoadExtension is the image extension n, checked: generated from the apt list it is named for, else read from the
// config directory (imageext.Load).
func LoadExtension(c *config.Config, n imageext.Name) (imageext.Extension, error) {
	if !n.IsApt() {
		return imageext.Load(c.ConfigDir, n, imageext.TemplatesDir(c.Root))
	}
	p, err := Load(c)
	if err != nil {
		return imageext.Extension{}, err
	}
	for _, t := range p.repos {
		if len(t.apt) > 0 && t.image == n {
			return imageext.Apt(t.apt), nil
		}
	}
	return imageext.Extension{}, sys.Errorf("no repo's apt list in the policy makes %s\n%s", n, sys.TryLine("emu policy show"))
}
