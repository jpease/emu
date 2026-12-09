package imageext

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// imageInfo is the part of `docker image inspect` the checks read.
type imageInfo struct {
	ID     string `json:"Id"`
	Config struct {
		Labels     map[string]string
		Entrypoint []string
		User       string
		Env        []string // NAME=value, the base's included
	}
	RootFS struct {
		Layers []string
	}
}

// inspect reads ref from the local image store; nil when it is not there. ctx is the trace parent of the docker run.
func inspect(ctx context.Context, ref string) *imageInfo {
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

// ImageID is ref's local image ID; ok is false when the image is not in the local store.
func ImageID(ctx context.Context, ref string) (id string, ok bool) {
	info := inspect(ctx, ref)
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
func Check(ctx context.Context, configDir string, n Name, base string) State {
	def, _ := DefDigest(Dir(configDir, n))
	return judge(n, def, inspect(ctx, base), inspect(ctx, n.Tag()))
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
	switch s {
	case Missing:
		return sys.Errorf("image %s not found: this repo's policy sets image = %q; run: emu build %s", n.Tag(), string(n), n)
	case Foreign:
		return sys.Errorf("image %s was not built by emu build %s (no %s=%s label); run: emu build %s", n.Tag(), n, LabelImage, n, n)
	}
	return nil
}

// Warning is the note a session gets for a stale image; "" otherwise.
func (s State) Warning(n Name, base string) string {
	if s == Edited {
		return "note: " + n.Tag() + " was built from an earlier definition of the extension (its Dockerfile, pins or context files changed since); it runs without the edit until: emu build " + string(n)
	}
	if s != Stale {
		return ""
	}
	return "note: " + n.Tag() + " was built on an earlier " + base + "; it keeps that base's tools (agent CLIs, toolchains) until: emu build " + string(n)
}

// Short is s for emu ls.
func (s State) Short(n Name) string {
	switch s {
	case Missing:
		return "not built (emu build " + string(n) + ")"
	case Foreign:
		return "not built by emu (emu build " + string(n) + ")"
	case Stale:
		return "built on an earlier base (emu build " + string(n) + ")"
	case Edited:
		return "edited since build (emu build " + string(n) + ")"
	}
	return "built"
}

// BuiltPins is the pins n's local image was built with (its emu.pin.NAME labels, by NAME); nil when the image is not
// in the local store.
func BuiltPins(ctx context.Context, n Name) map[string]string {
	info := inspect(ctx, n.Tag())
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
