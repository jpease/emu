package docker

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// ObjectKind is a kind of Docker object, as `docker <kind> rm` names it.
type ObjectKind string

const (
	ObjectContainer ObjectKind = "container"
	ObjectNetwork   ObjectKind = "network"
	ObjectVolume    ObjectKind = "volume"
	ObjectImage     ObjectKind = "image"
)

// InstanceObject is one Docker object of a named instance (emu down --purge).
type InstanceObject struct {
	Kind ObjectKind
	Name string
	ref  string // what docker removes it by: an id that a later object of the same name does not have, or the name
	// Live marks a container that has not ended and is not of the proxy stack: a session, or something working for one.
	Live  bool
	stack bool // a container of the instance's proxy stack, which is removed while it runs
	// Workspace and Home mark a volume that is Slug's clone or HOME, seeded from Repo ("" when it does not say).
	Workspace, Home bool
	Slug            repo.Slug
	Repo            string
	// Foreign says why an object with the instance's label is not the instance's to remove; "" when it is.
	Foreign string
}

// composeProjectLabel is the label docker compose puts on what it creates. The proxy stack has no other: emu's own
// label is on what emu creates itself.
const composeProjectLabel = "com.docker.compose.project"

// The listings: each line is an object's fields, tab-separated. A volume's repo comes last, as its path may hold a tab.
const (
	ownerFormat          = `{{.Label "` + instance.NameLabel + `"}}	{{.Label "` + composeProjectLabel + `"}}`
	purgeContainerFormat = `{{.ID}}	{{.Names}}	{{.State}}	` + ownerFormat
	purgeNetworkFormat   = `{{.ID}}	{{.Name}}	` + ownerFormat
	purgeVolumeFormat    = `{{.Name}}	` + ownerFormat + `	{{.Label "emu.repo"}}`
	purgeImageFormat     = `{{.ID}}	{{.Repository}}	{{.Tag}}	{{.Digest}}`
)

// ownedByName reports whether the container, network or volume called object is instance name's. The compose project
// decides when there is one: a container also inherits its image's labels, and an image may have been built by another
// instance. Otherwise only the label does: a name alone may be the default instance's (emu-ws-<slug> for an instance
// called ws) or not emu's at all.
func ownedByName(name, object, label, project string) bool {
	if project != "" {
		return project == "emu-"+name && strings.HasPrefix(object, instance.PrefixOf(name))
	}
	return label == name
}

// InstanceObjects lists the Docker objects of this process's instance, which must be a named one, in the order they
// can be removed in: containers, networks, volumes, images.
func InstanceObjects(ctx context.Context) ([]InstanceObject, error) {
	return instanceObjects(instance.Name(), func(args ...string) ([]byte, error) {
		return sys.OutputCmd(ctx, dockercli.Docker(args...))
	})
}

func instanceObjects(name string, docker dockerOutput) ([]InstanceObject, error) {
	if name == "" {
		return nil, sys.Errorf("the default instance's objects have no label to list them by")
	}
	var all []InstanceObject
	for _, l := range []struct {
		fields int
		object func(f []string) (InstanceObject, bool)
		args   []string
	}{
		{5, func(f []string) (InstanceObject, bool) {
			stack := f[4] != ""
			return InstanceObject{Kind: ObjectContainer, ref: f[0], Name: f[1], stack: stack, Live: !stack && (sessionView{state: f[2]}).present()},
				ownedByName(name, f[1], f[3], f[4])
		}, []string{"ps", "-a", "--no-trunc", "--format", purgeContainerFormat}},
		{4, func(f []string) (InstanceObject, bool) {
			return InstanceObject{Kind: ObjectNetwork, ref: f[0], Name: f[1]}, ownedByName(name, f[1], f[2], f[3])
		}, []string{"network", "ls", "--no-trunc", "--format", purgeNetworkFormat}},
		{4, func(f []string) (InstanceObject, bool) {
			return purgeVolume(name, f[0], f[3]), ownedByName(name, f[0], f[1], f[2])
		},
			[]string{"volume", "ls", "--format", purgeVolumeFormat}},
	} {
		rows, err := listRows(docker, l.fields, l.args...)
		if err != nil {
			return nil, err
		}
		for _, f := range rows {
			if o, own := l.object(f); own {
				all = append(all, o)
			}
		}
	}
	images, err := purgeImages(name, docker)
	return append(all, images...), err
}

// listRows runs the docker listing args and splits each line into its tab-separated fields. A line with fewer is an
// error, never skipped: an object that cannot be read may be a live session.
func listRows(docker dockerOutput, fields int, args ...string) ([][]string, error) {
	what := "docker " + args[0]
	out, err := docker(args...)
	if err != nil {
		return nil, sys.Errorf("%s: %v", what, err)
	}
	var rows [][]string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimRight(line, "\r"); line == "" {
			continue
		}
		f := strings.SplitN(line, "\t", fields)
		if len(f) != fields {
			return nil, sys.Errorf("unexpected %s line: %q", what, sys.Sanitize(line))
		}
		rows = append(rows, f)
	}
	return rows, nil
}

// purgeVolume is instance name's volume called volume. A volume with a workspace's prefix and no slug emu reads is a
// workspace all the same: its Slug is zero. One without the instance's prefix is no volume emu makes for the instance.
func purgeVolume(name, volume, repoPath string) InstanceObject {
	o := InstanceObject{Kind: ObjectVolume, Name: volume, ref: volume}
	prefix := instance.PrefixOf(name)
	if !strings.HasPrefix(volume, prefix) {
		o.Foreign = "it has this instance's label and not its name"
		return o
	}
	rest := ""
	if rest, o.Workspace = strings.CutPrefix(volume, prefix+wsVolumeBase); !o.Workspace {
		rest, o.Home = strings.CutPrefix(volume, prefix+homeVolumeBase)
	}
	if o.Workspace || o.Home {
		o.Repo = repoPath
		if s, err := repo.ParseSlug(rest); err == nil {
			o.Slug = s
		}
	}
	return o
}

// purgeImages are the images named for instance name, with its label or not (a pulled or retagged one has none), and
// those with its label under any other name. Each is removed by its name, so an image that also has another instance's
// name stays under that one.
func purgeImages(name string, docker dockerOutput) ([]InstanceObject, error) {
	prefix := instance.ImageOf(name, "")
	var all []InstanceObject
	seen := map[string]bool{}
	for _, filter := range []string{"reference=" + prefix + "*", "label=" + instance.NameLabel + "=" + name} {
		rows, err := listRows(docker, 4, "image", "ls", "--no-trunc", "--filter", filter, "--format", purgeImageFormat)
		if err != nil {
			return nil, err
		}
		for _, f := range rows {
			o := InstanceObject{Kind: ObjectImage}
			id, repository, tag, digest := f[0], f[1], f[2], f[3]
			switch {
			case repository == "<none>":
				o.Name, o.ref = "untagged "+id, id
			case tag != "<none>":
				o.Name = repository + ":" + tag
			default:
				o.Name = repository + "@" + digest
			}
			if o.ref == "" {
				o.ref = o.Name
			}
			if seen[o.ref] {
				continue
			}
			seen[o.ref] = true
			if !strings.HasPrefix(repository, prefix) && (repository == "emu" || strings.HasPrefix(repository, "emu-")) {
				o.Foreign = "it has this instance's label and another instance's name"
			}
			all = append(all, o)
		}
	}
	return all, nil
}

// LiveNetworks names this instance's container sessions' networks that CountLive counts: a session that is starting
// has one before it has a container.
func LiveNetworks(ctx context.Context) ([]string, error) {
	ns, unreadable, _, err := listSessionNetworks(ctx)
	if err != nil {
		return nil, err
	}
	return liveNetworks(ns, unreadable, time.Now()), nil
}

// RemoveInstanceObject removes o. The transcripts a killed session left in a HOME volume are archived first, as emu rm
// does. Nothing but the proxy stack is removed by force: docker refuses a container that started, a network or volume in
// use and an image a container runs, and that refusal is the error.
func RemoveInstanceObject(ctx context.Context, c *config.Config, o InstanceObject) error {
	if o.Home && o.Slug != (repo.Slug{}) {
		archiveTranscripts(ctx, c, o.Slug)
	}
	cmd := dockercli.Docker(removeArgs(o)...)
	s := sys.CmdSpan(ctx, cmd)
	out, err := cmd.CombinedOutput()
	s.EndCmd(cmd, err)
	if err != nil {
		if why := strings.TrimSpace(string(out)); why != "" {
			return fmt.Errorf("cannot remove %s %s: %s", o.Kind, o.Name, sys.Sanitize(why))
		}
		return fmt.Errorf("cannot remove %s %s: %w", o.Kind, o.Name, err)
	}
	return nil
}

// removeArgs is the docker command that removes o. The proxy stack's containers go with the anonymous volumes their
// images declare, which nothing names once the container is gone.
func removeArgs(o InstanceObject) []string {
	args := []string{string(o.Kind), "rm"}
	if o.stack {
		args = append(args, "--force", "--volumes")
	}
	return append(args, o.ref)
}
