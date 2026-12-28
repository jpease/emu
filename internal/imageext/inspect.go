package imageext

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/registry"
	"github.com/jpease/emu/internal/sys"
)

// imageInfo is the part of `docker image inspect` the checks read.
type imageInfo struct {
	ID     string `json:"Id"`
	Config imageConfig
	RootFS struct {
		Layers []string
	}
}

type imageConfig struct {
	Labels     map[string]string
	Entrypoint []string
	User       string
	Env        []string // NAME=value, the base's included
}

// Images is where the host keeps the images emu builds and pulls for its sessions: the host's Docker on a Linux host,
// emu's own image store on macOS, which has no Docker (D-512).
type Images struct{ store *registry.Store }

// HostImages is this host's: emu's image store under hostStateDir on macOS, else the host's Docker.
func HostImages(hostStateDir string) Images {
	if runtime.GOOS == "darwin" {
		return StoreImages(registry.HostStore(hostStateDir))
	}
	return Images{}
}

// StoreImages is the images of s, by their local tags.
func StoreImages(s registry.Store) Images { return Images{store: &s} }

// Answers is nil when the images can be asked: always for the store, while the daemon answers for the host's Docker.
func (im Images) Answers(ctx context.Context) error {
	if im.store != nil {
		return nil
	}
	return docker.NeedDocker(ctx)
}

// inspect reads ref from the images; nil when it is not there. ctx is the trace parent of the docker run.
func (im Images) inspect(ctx context.Context, ref string) *imageInfo {
	if im.store != nil {
		i, err := im.store.Local(ref)
		if err != nil {
			return nil
		}
		return infoOf(i)
	}
	out, err := sys.OutputCmd(ctx, docker.Docker("image", "inspect", "--format", "{{json .}}", ref))
	if err != nil {
		return nil
	}
	var info imageInfo
	if json.Unmarshal(out, &info) != nil {
		return nil
	}
	return &info
}

// infoOf is i as the checks read it: Docker's image ID is the config's digest, and its layers the uncompressed ones.
func infoOf(i registry.Image) *imageInfo {
	info := &imageInfo{ID: i.ID(), Config: imageConfig{Labels: i.Labels, Entrypoint: i.Entrypoint, User: i.User, Env: i.Env}}
	info.RootFS.Layers = i.DiffIDs
	return info
}

// ImageID is ref's image ID; ok is false when the images do not hold it.
func (im Images) ImageID(ctx context.Context, ref string) (id string, ok bool) {
	info := im.inspect(ctx, ref)
	if info == nil {
		return "", false
	}
	return info.ID, true
}

// State is what the local image store holds for an extension.
type State int

const (
	Current State = iota // emu-<name>:latest, built by emu build <name> on the current base
	Missing              // no emu-<name>:latest
	Foreign              // an emu-<name>:latest emu build <name> did not build
	Stale                // built on a base image other than the current one (the base was rebuilt since)
	Edited               // its Dockerfile, pins or context files changed since it was built
)

// Check reports the state of n's image against the base image base and the definition under configDir. A definition
// that cannot be read (removed since the build) is not compared.
func (im Images) Check(ctx context.Context, configDir string, n Name, base string) State {
	def, _ := DefDigest(Dir(configDir, n))
	return judge(n, def, im.inspect(ctx, base), im.inspect(ctx, n.Tag()))
}

// CheckBuilt checks built, the image a build VM made of e, as Build checks its staged image (verifyStaged), against
// the base image base among im.
func (im Images) CheckBuilt(ctx context.Context, e Extension, base string, built registry.Image) error {
	return verifyStaged(e, im.inspect(ctx, base), infoOf(built))
}

// judge is Check on inspected images and the definition's current digest def ("" when unknown); nil is an image the
// store lacks. An extension is on the current base when its layers start with all of the base's, which also proves the
// build used the local base rather than a pulled one, and its emu.base label is the base's image ID (a rebuild that
// changed only the image's configuration keeps the layers but not the ID). Its emu.def label is def's value.
func judge(n Name, def string, base, ext *imageInfo) State {
	switch {
	case ext == nil:
		return Missing
	case ext.Config.Labels[LabelImage] != string(n):
		return Foreign
	case base == nil || len(base.RootFS.Layers) == 0 || len(ext.RootFS.Layers) < len(base.RootFS.Layers) ||
		!slices.Equal(ext.RootFS.Layers[:len(base.RootFS.Layers)], base.RootFS.Layers):
		return Stale
	case ext.Config.Labels[LabelBase] != base.ID:
		return Stale
	case def != "" && ext.Config.Labels[LabelDef] != def:
		return Edited
	}
	return Current
}

// Err is the refusal a session gets for s; nil when the image can run (a stale or edited one runs, with Warning).
func (s State) Err(n Name) error {
	switch {
	case s == Missing && n.IsApt():
		return sys.Refuse(fmt.Sprintf("image %s not found: it holds the packages this repo's policy lists in apt", n.Tag()), "emu build "+string(n))
	case s == Missing:
		return sys.Refuse(fmt.Sprintf("image %s not found: this repo's policy sets image = %q", n.Tag(), string(n)), "emu build "+string(n))
	case s == Foreign:
		return sys.Refuse(fmt.Sprintf("image %s was not built by emu build %s (no %s=%s label)", n.Tag(), n, LabelImage, n), "emu build "+string(n))
	}
	return nil
}

// Warning is the note a session gets for a stale image; "" otherwise.
func (s State) Warning(n Name, base string) string {
	if s == Edited {
		return n.Tag() + " runs without your edits to the extension until it is rebuilt\n" + sys.TryLine("emu build "+string(n))
	}
	if s != Stale {
		return ""
	}
	return n.Tag() + " keeps the tools of an earlier " + base + " until it is rebuilt\n" + sys.TryLine("emu build "+string(n))
}

// Reason is s in a few words, for a message that names the build command on a try line of its own.
func (s State) Reason() string {
	switch s {
	case Missing:
		return "not built"
	case Foreign:
		return "not built by emu"
	case Stale:
		return "built on an earlier base"
	case Edited:
		return "edited since build"
	}
	return "built"
}

// Short is s for emu ls: the reason and, unless the image is current, the command that builds it.
func (s State) Short(n Name) string {
	if s == Current {
		return s.Reason()
	}
	return s.Reason() + " (emu build " + string(n) + ")"
}

// BuiltPins is the pins n's local image was built with (its emu.pin.NAME labels, by NAME); nil when the image is not
// in the local store.
func (im Images) BuiltPins(ctx context.Context, n Name) map[string]string {
	info := im.inspect(ctx, n.Tag())
	if info == nil {
		return nil
	}
	pins := map[string]string{}
	for k, v := range info.Config.Labels {
		if name, ok := strings.CutPrefix(k, LabelPin); ok {
			pins[name] = v
		}
	}
	return pins
}
