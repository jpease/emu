package docker

import (
	"context"
	"errors"
	"os"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/homewatch"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
	"github.com/jpease/emu/internal/wsscript"
)

// treeArgs is the `docker run` that lists the watched files of tree, which is dir once volume is mounted at mount,
// read-only in a network-less, hardened helper.
func treeArgs(image string, tree *homewatch.Tree, volume, mount, dir string) []string {
	a := append(helperArgs(), "-v", volume+":"+mount+":ro", "-e", "HOME=/tmp", image, "bash", "-c", wsscript.WatchScript, "emu", dir)
	return append(a, tree.Watched...)
}

// listing is a helper that lists a tree's watched files in the background.
type listing struct {
	h    *helper
	out  []byte
	err  error
	done chan struct{}
}

func listTree(ctx context.Context, c *config.Config, args []string) *listing {
	l := &listing{h: newHelper(ctx, c, args), done: make(chan struct{})}
	go func() {
		defer close(l.done)
		l.out, l.err = l.h.Output(manifestLimit)
	}()
	return l
}

// noteChanges names the watched files in slug's HOME and clone that differ from what they held when the last session's
// tool started, other than those home_seed placed, and records what both hold now, until recordWatched replaces it. It
// runs before this start writes to either. made says that this start made the clone, so there is nothing to compare it
// with. It only informs: a failure is a warning.
func noteChanges(c *config.Config, ctx context.Context, slug repo.Slug, made bool) {
	home := listTree(ctx, c, treeArgs(c.Image, homewatch.Home, homeVolume(slug), "/home/agent", "/home/agent"))
	clone := listTree(ctx, c, treeArgs(c.Image, homewatch.Clone, workspaceVolume(slug), "/work", "/work/repo"))

	seeded, err := homeseed.ReadRecord(homeSeedRecord(c, slug))
	home.report(homewatch.Home, workspace.DropHomeCommand(c, slug), "HOME's tool config", workspace.HomeManifestPath(c, slug), seeded, err)

	manifest := workspace.CloneManifestPath(c, slug)
	err = nil
	if made {
		err = homewatch.Forget(manifest, string(workspace.KindContainer))
	}
	clone.report(homewatch.Clone, workspace.DropCloneCommand(c, slug), "the workspace's git config and hooks", manifest, nil, err)
}

// adoptSync runs sync, which may change the clone's git config (a first Git LFS object, a new submodule), and puts what
// it changed into the clone's manifest, so the next start does not name it. The listings only inform: a failure is a
// warning.
func adoptSync(ctx context.Context, c *config.Config, slug repo.Slug, sync func() error) error {
	list := func() *listing {
		l := listTree(ctx, c, treeArgs(c.Image, homewatch.Clone, workspaceVolume(slug), "/work", "/work/repo"))
		<-l.done
		return l
	}
	before := list()
	if err := sync(); err != nil {
		return err
	}
	after := list()
	err := errors.Join(before.err, after.err)
	if err == nil {
		err = homewatch.Adopt(workspace.CloneManifestPath(c, slug), string(workspace.KindContainer),
			homewatch.Clone.Parse(string(before.out)), homewatch.Clone.Parse(string(after.out)))
	}
	if err != nil {
		sys.Warn("cannot record the workspace's git config after the sync: %v\n  the next session start may name .git/config", err)
	}
	return nil
}

// entrypoint is the image's, which a helper runs only when its command names it.
const entrypoint = "/usr/local/bin/emu-entrypoint"

// recordWatched makes what slug's HOME and clone hold now the manifests the next start compares with. It runs after
// every write of emu's and the seed's and before the tool. The image writes to HOME when the session's container starts
// (its entrypoint's block in each tool's context file), so the helper that lists HOME runs the entrypoint of the
// session's image first, with the session's GitHub context mounted. It only informs: a failure is a warning.
func recordWatched(ctx context.Context, c *config.Config, slug repo.Slug, image, ghContext string) {
	args := append(helperArgs(), "-v", homeVolume(slug)+":/home/agent")
	args = append(append(args, ghContextArgs(ghContext)...), image, entrypoint, "bash", "-c", wsscript.WatchScript, "emu", "/home/agent")
	home := listTree(ctx, c, append(args, homewatch.Home.Watched...))
	clone := listTree(ctx, c, treeArgs(c.Image, homewatch.Clone, workspaceVolume(slug), "/work", "/work/repo"))
	home.record(homewatch.Home, "HOME's tool config", workspace.HomeManifestPath(c, slug))
	clone.record(homewatch.Clone, "the workspace's git config and hooks", workspace.CloneManifestPath(c, slug))
}

// record waits for l, the listing of tree, and stores it as the manifest in file.
func (l *listing) record(tree *homewatch.Tree, what, file string) {
	<-l.done
	err := l.err
	if err != nil {
		err = l.h.Fail("listing " + what)
	} else {
		err = homewatch.Record(file, string(workspace.KindContainer), tree.Parse(string(l.out)))
	}
	if err != nil {
		sys.Warn("cannot record %s: %v\n  the next session start may name files emu wrote", what, err)
	}
}

// report waits for l, the listing of tree, which the command reset makes new, and reports it against the manifest in
// file, without the paths own. err is why that comparison cannot be made; nil when it can.
func (l *listing) report(tree *homewatch.Tree, reset, what, file string, own []string, err error) {
	<-l.done
	if l.err != nil {
		// A session can cause this: long names overrun the output limit, a huge tree the time limit.
		err = tree.Unchecked(os.Stderr, file, string(workspace.KindContainer), reset, l.h.Fail("listing "+what))
	} else if err == nil {
		err = tree.Report(os.Stderr, file, string(workspace.KindContainer), tree.Parse(string(l.out)), own)
	}
	if err != nil {
		sys.Warn("cannot compare %s with the last session start: %v", what, err)
	}
}
