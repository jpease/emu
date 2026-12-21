package vm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	dockerdriver "github.com/jpease/emu/internal/driver/docker"
	"github.com/jpease/emu/internal/hostprofile"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/tool"
)

// buildVMNode is a macOS host's lock generator (D-556): the image's pinned Node, pulled into the host's image cache
// and run in the build VM, whose npm reaches registry.npmjs.org only through emu's registry proxy.
type buildVMNode struct {
	ib   *imageBuilds
	node registry.Ref
}

func (buildVMNode) Registry() string { return goproxyURL + "/npm/" }

func (g buildVMNode) Node(ctx context.Context, script string, stdin []byte) ([]byte, error) {
	im, err := g.ib.pull(ctx, g.node)
	if err != nil {
		return nil, err
	}
	if err := g.ib.ready(ctx, true); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = g.ib.vm.Run(ctx, RunSpec{Image: registry.Tagged{Image: im, Tag: "emu-build/node:" + strings.TrimPrefix(g.node.Digest, "sha256:")[:20]},
		Command: []string{"node", "-e", script}, Online: true, Stdin: bytes.NewReader(stdin), Stdout: &out})
	return out.Bytes(), err
}

// matchLock is the Pending image/clis of t at v on the host's active one, its lock generated in the build VM, and its
// diff printed.
func (ib *imageBuilds) matchLock(ctx context.Context, t tool.Tool, v string) (clipin.Active, error) {
	cur, _, err := clipin.Load(ib.c.HostStateDir)
	if err != nil {
		return cur, err
	}
	fsys, err := cur.ImageFS()
	if err != nil {
		return cur, err
	}
	node, err := clipin.NodeImage(fsys)
	if err != nil {
		return cur, err
	}
	ref, err := registry.ParseRef(node)
	if err != nil {
		return cur, err
	}
	pending, diff, err := clipin.Match(ctx, buildVMNode{ib: ib, node: ref}, cur, t, v)
	if err != nil {
		return cur, err
	}
	fmt.Println(diff)
	return pending, nil
}

// commitBase builds the base from pending in the build VM (the job a refresh would run, built with pending's
// image/clis), checks each overridden CLI's --version in the built image there, then, under the override store's
// lock, writes pending as the override and tags the image c.Image in the host's cache. A failure before that leaves
// c.Image and the store as they were. ext, when not "", is the run's image extension, rebuilt on the new base.
func (ib *imageBuilds) commitBase(ctx context.Context, pending clipin.Active, ext imageext.Name) error {
	assets, err := dockerdriver.ActiveImageAssets(pending)
	if err != nil {
		return err
	}
	j, err := ib.baseJob(pending, assets, func(im registry.Image) error {
		if err := ib.checkCLIs(ctx, registry.Tagged{Image: im, Tag: ib.c.Image}, pending.Overrides); err != nil {
			return err
		}
		store := clipin.Open(ib.c.HostStateDir)
		unlock, err := store.Lock()
		if err != nil {
			return err
		}
		defer unlock()
		if err := store.Commit(pending); err != nil {
			return err
		}
		return ib.tag(ib.c.Image, im)
	})
	if err != nil {
		return err
	}
	if err := ib.run(ctx, j); err != nil {
		return err
	}
	if ext == "" {
		return nil
	}
	ib.planExtension(ext)
	if err := ib.plans[ext]; err != nil {
		return err
	}
	return ib.run(ctx, ib.exts[ext])
}

// checkCLIs runs each CLI of want (by tool, the version it must print) with --version in image in the build VM,
// without network, and refuses one that prints another version.
func (ib *imageBuilds) checkCLIs(ctx context.Context, image registry.Tagged, want map[tool.Tool]string) error {
	for _, t := range clipin.Tools() {
		v, ok := want[t]
		if !ok {
			continue
		}
		var out bytes.Buffer
		if err := ib.vm.Run(ctx, RunSpec{Image: image, Command: []string{string(t), "--version"}, Stdout: &out}); err != nil {
			return clipin.MatchError{Why: fmt.Sprintf("%s --version failed in the built image: %v", t, err)}
		}
		if got, _ := hostprofile.ParseVersion(out.String()); got != v {
			return clipin.MatchError{Why: fmt.Sprintf("the built image's %s --version prints %q, not %s", t, strings.TrimSpace(out.String()), v)}
		}
	}
	return nil
}

// LinuxGoldenCurrent reports whether the newest Linux golden holds the session image a build on this host makes
// (EffectiveImageAssets): false when it holds another, or records none. A host with no Linux golden, or whose policy
// or vm_dir cannot be read, reports true: the session's own checks name what is missing.
func LinuxGoldenCurrent(c *config.Config) bool {
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil || p.VMDir == "" {
		return true
	}
	m := images{dir: p.VMDir}
	g, err := newestLinuxGolden(m)
	if err != nil || g == "" {
		return true
	}
	want, _, err := dockerdriver.EffectiveImageAssets(c.HostStateDir)
	return err != nil || goldenImagesProblem(m.golden(g), want) == ""
}

// MacGoldenCLIs is GoldenCLIs of the newest macOS golden in the policy's vm_dir (or the trial golden trial).
func MacGoldenCLIs(c *config.Config, trial string) (map[tool.Tool]string, bool) {
	p, err := policy.LoadGlobalPolicy(c.ConfigDir)
	if err != nil || p.VMDir == "" {
		return nil, false
	}
	return GoldenCLIs(p.VMDir, trial)
}

// lockMatch takes the instance's match lock without waiting, so two runs never build one staging image.
func lockMatch(c *config.Config) (func(), error) {
	release, err := c.TryLockFile("clis-match")
	if errors.Is(err, config.ErrLockBusy) {
		return nil, clipin.MatchError{Why: "another emu run is matching an agent CLI on this instance"}
	}
	return release, err
}

// MatchLinuxVM matches the Linux VM route's CLI t to version v (D-556) on a macOS host: the lock is generated in a
// build VM, the base built and checked there with it and the override written (commitBase), the run's image
// extension ext rebuilt, then the Linux golden remade with them (emu vm golden linux). A refusal is a
// clipin.MatchError, and nothing is written.
func MatchLinuxVM(ctx context.Context, c *config.Config, t tool.Tool, v string, ext imageext.Name) error {
	release, err := lockMatch(c)
	if err != nil {
		return err
	}
	defer release()
	ib := newImageBuilds(c)
	err = func() error {
		defer ib.close()
		pending, err := ib.matchLock(ctx, t, v)
		if err != nil {
			return err
		}
		return ib.commitBase(ctx, pending, ext)
	}()
	if err != nil {
		return err
	}
	return GoldenLinuxCommand{}.Exec(c)
}

// RebuildLinuxVM is the Linux VM route's own rebuild when its golden is behind the active pins (D-556, after a match
// on another route or emu pins reset): emu build base, the run's image extension ext, then emu vm golden linux.
func RebuildLinuxVM(ctx context.Context, c *config.Config, ext imageext.Name) error {
	err := BuildImages(ctx, c, ImageBuild{Base: true, Refresh: true,
		Extensions: func(imageext.Images, bool) ([]string, error) {
			if ext == "" {
				return nil, nil
			}
			return []string{string(ext)}, nil
		},
		Each: func(names []string, build func(imageext.Name) error) error {
			for _, n := range names {
				if err := build(imageext.Name(n)); err != nil {
					return err
				}
			}
			return nil
		}})
	if err != nil {
		return err
	}
	return GoldenLinuxCommand{}.Exec(c)
}

// MatchMacOS matches the macOS VM route's CLI t to version v (D-556): the lock is generated in a build VM, then the
// golden is provisioned with it, which checks each CLI's --version against its manifest (agent.sh check), and only
// once it is published is the override written.
func MatchMacOS(ctx context.Context, c *config.Config, t tool.Tool, v string) error {
	release, err := lockMatch(c)
	if err != nil {
		return err
	}
	defer release()
	ib := newImageBuilds(c)
	pending, err := ib.matchLock(ctx, t, v)
	ib.close()
	if err != nil {
		return err
	}
	if err := RebuildMacOS(ctx, c, &pending); err != nil {
		return err
	}
	store := clipin.Open(c.HostStateDir)
	unlock, err := store.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	return store.Commit(pending)
}

// RebuildMacOS provisions the macOS golden from clis (nil: the host's active image/clis), as emu vm golden provision
// does: the macOS VM route's own rebuild when its golden's CLIs are behind the active pins.
func RebuildMacOS(ctx context.Context, c *config.Config, clis *clipin.Active) error {
	if err := hostSupport(false); err != nil {
		return err
	}
	e, err := loadEnv(c)
	if err != nil {
		return err
	}
	e.clis = clis
	return e.provision(ctx, "")
}
