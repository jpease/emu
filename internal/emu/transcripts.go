package emu

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/transcripts"
)

// transcriptArchive is one repo's archive as emu transcripts ls lists them.
type transcriptArchive struct {
	Workspace string   `json:"workspace"`
	Repo      string   `json:"repo,omitempty"`
	Snapshots int      `json:"snapshots"`
	Bytes     sys.Size `json:"bytes"`
	Dir       string   `json:"dir"`
}

// TranscriptsList is emu transcripts ls: every repo's archive, or with target the snapshots of one and the files each
// holds. The files' names are the sessions' and print sanitized; their content is never printed.
func TranscriptsList(c *config.Config, target string, asJSON bool) error {
	if target == "" {
		return listArchives(os.Stdout, c, asJSON)
	}
	owner, err := archiveOf(c, target)
	if err != nil {
		return err
	}
	snaps, err := transcripts.List(c, owner)
	if err != nil {
		sys.Warn("%s", sys.Sanitize(err.Error()))
	}
	if asJSON {
		if snaps == nil {
			snaps = []transcripts.Snapshot{}
		}
		return sys.WriteJSON(os.Stdout, snaps)
	}
	used, err := transcripts.UsageOf(c, owner)
	if err != nil {
		return err
	}
	return printSnapshots(os.Stdout, owner, snaps, used)
}

func listArchives(w io.Writer, c *config.Config, asJSON bool) error {
	owners, err := transcripts.Owners(c)
	if err != nil {
		return err
	}
	out := []transcriptArchive{}
	for _, o := range owners {
		u, err := transcripts.UsageOf(c, o)
		if err != nil {
			return err
		}
		out = append(out, transcriptArchive{Workspace: o.String(), Repo: archivedRepo(c, o), Snapshots: u.Snapshots, Bytes: u.Size, Dir: transcripts.Dir(c, o)})
	}
	if asJSON {
		return sys.WriteJSON(w, out)
	}
	if len(out) == 0 {
		_, err := fmt.Fprintln(w, "no transcripts archived")
		return err
	}
	for _, a := range out {
		u := transcripts.Usage{Snapshots: a.Snapshots, Size: a.Bytes}
		if _, err := fmt.Fprintf(w, "%s  %s  %s\n", a.Workspace, u, sys.SanitizeLine(a.Repo)); err != nil {
			return err
		}
	}
	return nil
}

// archivedRepo is the path of owner's repo as its newest snapshot names it, "" when none does.
func archivedRepo(c *config.Config, owner repo.Slug) string {
	snaps, _ := transcripts.List(c, owner) // a snapshot that cannot be read is reported when its archive is listed
	if len(snaps) == 0 {
		return ""
	}
	return snaps[len(snaps)-1].Repo
}

func printSnapshots(w io.Writer, owner repo.Slug, snaps []transcripts.Snapshot, used transcripts.Usage) error {
	var b strings.Builder
	var earlierPruned bool
	for _, s := range snaps {
		fmt.Fprintf(&b, "%s  %s  %s  %d files (%s)", s.Taken.Local().Format(time.RFC3339), sys.SanitizeLine(s.Session), s.Route, len(s.Files), s.Size().Short())
		if s.Unchanged > 0 {
			fmt.Fprintf(&b, ", %d unchanged since an earlier snapshot", s.Unchanged)
			if earlierPruned {
				b.WriteString(" (a pruned one no longer holds its files)")
			}
		}
		gone := ""
		if s.Pruned != nil {
			earlierPruned, gone = true, "  (pruned)"
			fmt.Fprintf(&b, ", pruned %s: the files are deleted", s.Pruned.Local().Format(time.RFC3339))
		}
		if s.LeftOutCount > 0 {
			fmt.Fprintf(&b, ", %d left out", s.LeftOutCount)
		}
		if s.Stopped != "" {
			b.WriteString(", ended early: " + sys.SanitizeLine(s.Stopped))
		}
		fmt.Fprintf(&b, "\n  %s\n", s.Dir)
		for _, f := range s.Files {
			fmt.Fprintf(&b, "    %-6s  %7s  %s%s\n", f.Tool, sys.Size(f.Size).Short(), sys.SanitizeLine(f.Path), gone)
		}
		for _, l := range s.LeftOut {
			fmt.Fprintf(&b, "    left out  %s: %s\n", sys.SanitizeLine(l.Path), l.Reason)
		}
	}
	fmt.Fprintf(&b, "%s: %s of at most %s\n", owner, used, transcripts.MaxRepo)
	_, err := io.WriteString(w, b.String())
	return err
}

// TranscriptsRemove is emu transcripts rm: it deletes every snapshot of target's repo, after asking.
func TranscriptsRemove(c *config.Config, target string, force bool) error {
	owner, err := archiveOf(c, target)
	if err != nil {
		return err
	}
	u, err := transcripts.UsageOf(c, owner)
	if err != nil {
		return err
	}
	name := owner.String()
	if p := archivedRepo(c, owner); p != "" {
		name += " (" + sys.SanitizeLine(p) + ")"
	}
	if err := confirmDestroy(force, fmt.Sprintf("Delete the transcript archive of %s (%s)? It is the only copy no session could change.", name, u),
		"emu transcripts rm deletes the transcript archive of "+name); err != nil {
		return err
	}
	if u, err = transcripts.Remove(c, owner); err != nil {
		return err
	}
	fmt.Printf("deleted the transcript archive of %s (%s)\n", name, u)
	return nil
}

// archiveOf is the repo whose archive target names: a directory's repo, else a workspace name (a task's names its
// repo), else the basename of the one archived repo path that ends in it. The repo and its workspaces may be gone. A
// bare name that is a directory of one repo and names another's archive is refused, as emu rm does.
func archiveOf(c *config.Config, target string) (repo.Slug, error) {
	owners, err := transcripts.Owners(c)
	if err != nil {
		return repo.Slug{}, err
	}
	named := archivesNamed(c, target, owners)
	if st, err := os.Stat(target); err == nil && st.IsDir() {
		root, err := repo.ResolveRepo(context.Background(), target)
		if err != nil {
			return repo.Slug{}, err
		}
		own, err := repo.SlugOf(root)
		if err != nil {
			return repo.Slug{}, err
		}
		if i := slices.IndexFunc(named, func(o repo.Slug) bool { return o != own }); i >= 0 {
			return repo.Slug{}, sys.Refuse(fmt.Sprintf("%s is a directory of %s and also names the archive %s; give ./%s or %s",
				target, root, named[i], target, named[i]), "emu transcripts ls")
		}
		named = nil
		if slices.Contains(owners, own) {
			named = []repo.Slug{own}
		}
	}
	switch len(named) {
	case 0:
		return repo.Slug{}, sys.Refuse("no transcripts are archived for "+target, "emu transcripts ls")
	case 1:
		return named[0], nil
	}
	return repo.Slug{}, sys.Refuse(fmt.Sprintf("%s names %d archives; give a workspace name", target, len(named)), "emu transcripts ls")
}

// archivesNamed are those of owners that target names as a workspace, or else as the basename of the repo's path.
func archivesNamed(c *config.Config, target string, owners []repo.Slug) []repo.Slug {
	if slug, err := repo.ParseSlug(target); err == nil {
		if slug = transcripts.OwnerOf(c, slug); slices.Contains(owners, slug) {
			return []repo.Slug{slug}
		}
		return nil
	}
	var out []repo.Slug
	for _, o := range owners {
		if filepath.Base(archivedRepo(c, o)) == target {
			out = append(out, o)
		}
	}
	return out
}

// keptTranscripts is the line emu rm ends with when the archive of owner's repo stays; "" when it has none.
func keptTranscripts(c *config.Config, owner repo.Slug) string {
	u, err := transcripts.UsageOf(c, owner)
	switch {
	case err != nil:
		return fmt.Sprintf("kept the transcript archive of %s in %s (cannot measure it: %v)\n", owner, transcripts.Dir(c, owner), err)
	case u.Snapshots == 0:
		return ""
	}
	return fmt.Sprintf("kept the transcript archive of %s (%s); to delete it:\n%s\n", owner, u, sys.TryLine("emu transcripts rm "+owner.String()))
}
