package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/hostprofile"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// nodeContainer is the container route's lock generator (D-556): a throwaway container of the image's pinned Node,
// hardened as a helper is, reaching registry.npmjs.org on Docker's default network as the image build's npm ci does.
type nodeContainer struct{ image string }

func (nodeContainer) Registry() string { return clipin.NPMRegistry }

func (n nodeContainer) Node(ctx context.Context, script string, stdin []byte) ([]byte, error) {
	args := append([]string{"run", "--rm", "-i", "--label", "emu=1", "--entrypoint", ""}, HardenArgs()...)
	args = append(args, "-e", "HOME=/tmp", n.image, "node", "-e", script)
	var out bytes.Buffer
	err := runDockerIn(ctx, bytes.NewReader(stdin), &out, args...)
	return out.Bytes(), err
}

// runDockerIn is runDocker with stdin; a variable so a test can stand in for the daemon.
var runDockerIn = func(ctx context.Context, stdin *bytes.Reader, w *bytes.Buffer, args ...string) error {
	c := dockercli.DockerContext(ctx, args...)
	c.Stdin, c.Stdout, c.Stderr = stdin, w, os.Stderr
	return c.Run()
}

// MatchBase matches the container route's CLI t to version v (D-556): the lock is generated in a Node container
// from the active one (clipin.Match), its package-level diff printed, then CommitBase builds and installs it. A
// refusal is a clipin.MatchError; nothing is written and c.Image is untouched.
func MatchBase(ctx context.Context, c *config.Config, t tool.Tool, v string) error {
	release, err := c.TryLockFile("clis-match")
	if errors.Is(err, config.ErrLockBusy) {
		return clipin.MatchError{Why: "another emu run is matching an agent CLI on this instance"}
	}
	if err != nil {
		return err
	}
	defer release()
	cur, _, err := clipin.Load(c.HostStateDir)
	if err != nil {
		return err
	}
	fsys, err := cur.ImageFS()
	if err != nil {
		return err
	}
	node, err := clipin.NodeImage(fsys)
	if err != nil {
		return err
	}
	pending, diff, err := clipin.Match(ctx, nodeContainer{image: node}, cur, t, v)
	if err != nil {
		return err
	}
	fmt.Println(diff)
	return CommitBase(ctx, c, pending)
}

// StagingTag is the tag a match builds c.Image to before it is checked: the same repository, tag clis-staging.
func StagingTag(image string) string {
	repo := image
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		repo = image[:i]
	}
	return repo + ":clis-staging"
}

// CommitBase builds the base from pending to StagingTag, checks each overridden CLI's --version in it, then, under
// the override store's lock, writes pending as the override and tags the staged image c.Image. A failed build or
// check removes the staging tag and leaves c.Image and the store as they were.
func CommitBase(ctx context.Context, c *config.Config, pending clipin.Active) error {
	assets, err := ActiveImageAssets(pending)
	if err != nil {
		return err
	}
	staging := StagingTag(c.Image)
	dir, done, err := BaseContext(c, pending)
	if err != nil {
		return err
	}
	defer done()
	unstage := func() { _ = runDocker(ctx, &bytes.Buffer{}, "image", "rm", staging) }
	if err := runDocker(ctx, os.Stdout, BaseBuildArgs(staging, assets, dir)...); err != nil {
		unstage()
		return fmt.Errorf("building %s with the matched CLIs: %w", staging, err)
	}
	if err := checkCLIs(ctx, staging, pending.Overrides); err != nil {
		unstage()
		return err
	}
	store := clipin.Open(c.HostStateDir)
	unlock, err := store.Lock()
	if err != nil {
		unstage()
		return err
	}
	defer unlock()
	if err := store.Commit(pending); err != nil {
		unstage()
		return err
	}
	if err := runDocker(ctx, os.Stdout, "tag", staging, c.Image); err != nil {
		return err
	}
	unstage()
	return nil
}

// checkCLIs runs each CLI of want (by tool, the version it must print) with --version in image, without network, and
// refuses one that prints another version.
func checkCLIs(ctx context.Context, image string, want map[tool.Tool]string) error {
	for _, t := range clipin.Tools() {
		v, ok := want[t]
		if !ok {
			continue
		}
		var out bytes.Buffer
		args := append([]string{"run", "--rm", "--network", "none", "--entrypoint", ""}, HardenArgs()...)
		args = append(args, "-e", "HOME=/tmp", image, string(t), "--version")
		if err := runDocker(ctx, &out, args...); err != nil {
			return clipin.MatchError{Why: fmt.Sprintf("%s --version failed in the built image: %v", t, err)}
		}
		if got, _ := hostprofile.ParseVersion(out.String()); got != v {
			return clipin.MatchError{Why: fmt.Sprintf("the built image's %s --version prints %q, not %s", t, strings.TrimSpace(out.String()), v)}
		}
	}
	return nil
}

// BuildExtension builds the image extension n on the local base image to a staging tag and tags it :latest once the
// result checks out (see imageext.Extension.Build).
func BuildExtension(c *config.Config, n imageext.Name) error {
	e, err := imageext.Load(c.ConfigDir, n, imageext.TemplatesDir(c.Root))
	if err != nil {
		return err
	}
	baseID, ok := imageext.Images{}.ImageID(context.Background(), c.Image)
	if !ok {
		return sys.Refuse(fmt.Sprintf("base image %s not found", c.Image), "emu build base")
	}
	if err := e.Build(imageext.LockDir(c.TmpDir), c.Image, baseID, os.Stdout); err != nil {
		return err
	}
	fmt.Printf("built %s on %s (%d pins)\n", n.Tag(), c.Image, len(e.Pins))
	return nil
}
