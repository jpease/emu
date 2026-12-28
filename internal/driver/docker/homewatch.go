package docker

import (
	"context"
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

// noteChanges names the watched files in slug's HOME and clone that changed since the last session start, other than those
// home_seed placed, and records what both hold now. made says that this start made the clone, so there is nothing to
// compare it with. It only informs: a failure is a warning.
func noteChanges(c *config.Config, ctx context.Context, slug repo.Slug, made bool) {
	name := workspace.NameOf(c, slug)
	home := listTree(ctx, c, treeArgs(c.Image, homewatch.Home, homeVolume(slug), "/home/agent", "/home/agent"))
	clone := listTree(ctx, c, treeArgs(c.Image, homewatch.Clone, workspaceVolume(slug), "/work", "/work/repo"))

	seeded, err := homeseed.ReadRecord(homeSeedRecord(c, slug))
	home.report(name, homewatch.Home, "HOME's tool config", workspace.HomeManifestPath(c, slug), seeded, err)

	manifest := workspace.CloneManifestPath(c, slug)
	err = nil
	if made {
		err = homewatch.Forget(manifest, string(workspace.KindContainer))
	}
	clone.report(name, homewatch.Clone, "the workspace's git config and hooks", manifest, nil, err)
}

// report waits for l, the listing of tree in the workspace name, and reports it against the manifest in file, without the paths own. err is
// why that comparison cannot be made; nil when it can.
func (l *listing) report(name repo.WorkspaceName, tree *homewatch.Tree, what, file string, own []string, err error) {
	<-l.done
	if l.err != nil {
		// A session can cause this: long names overrun the output limit, a huge tree the time limit.
		tree.Unchecked(os.Stderr, name, l.h.Fail("listing "+what))
		return
	}
	if err == nil {
		err = tree.Report(os.Stderr, file, string(workspace.KindContainer), tree.Parse(string(l.out)), own)
	}
	if err != nil {
		sys.Warn("cannot compare %s with the last session start: %v", what, err)
	}
}
