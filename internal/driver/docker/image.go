package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"slices"
	"strings"

	shipped "github.com/jpease/emu"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/imageext"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/sys"
)

// sessionImage is the image a session runs: the repo's image extension when its policy names one, else base. The
// helper containers (seed, export, status, sync, clean) always run base: they need only its git, tar and bash.
func sessionImage(base string, ext imageext.Name) string {
	if ext == "" {
		return base
	}
	return ext.Tag()
}

// HelperImage is an image emu builds from its embedded sources to run beside a session: the key forwarder and the MCP
// gateway. Its tag is the digest of its build inputs, so a changed source gets a new tag and an unchanged one keeps
// its image.
type HelperImage struct {
	// what names the image in messages.
	what string
	// repo is the repository the image is published under, and the default instance's local one (localRepo).
	repo string
	// dockerfile builds the image; its path is inside the tar context.
	dockerfile string
	// inputs are the asset directories the image is built from.
	inputs []string
}

// KeyForwarderImage is the provider key forwarder's image (cmd/emu-keyproxy).
var KeyForwarderImage = &HelperImage{
	what:       "forwarder",
	repo:       "emu-keyproxy",
	dockerfile: "image/keyproxy/Dockerfile",
	inputs:     []string{"image/keyproxy", "cmd/emu-keyproxy", "internal/keyproxy"},
}

// GatewayImage is the MCP gateway's image (cmd/emu-mcpgw), which also compiles the key forwarder's strict JSON and
// egress code and internal/sys.
var GatewayImage = &HelperImage{
	what:       "MCP gateway",
	repo:       "emu-mcpgw",
	dockerfile: "image/mcpgw/Dockerfile",
	inputs:     []string{"image/mcpgw", "cmd/emu-mcpgw", "internal/keyproxy", "internal/mcpgw", "internal/sys"},
}

// GoProxyImage is the Go module proxy's image (cmd/emu-goproxy), which the proxy's compose project runs as the shared
// emu-goproxy container. It also compiles the key forwarder's git fetch code.
var GoProxyImage = &HelperImage{
	what:       "Go module proxy",
	repo:       "emu-goproxy",
	dockerfile: "image/goproxy/Dockerfile",
	inputs:     []string{"image/goproxy", "cmd/emu-goproxy", "internal/goproxy", "internal/keyproxy"},
}

// HelperImages are the images emu build and emu up build beside the base image.
var HelperImages = []*HelperImage{KeyForwarderImage, GatewayImage, GoProxyImage}

// localRepo is the repository the image is tagged under in the local store: this instance's (instance.Image).
func (h *HelperImage) localRepo() string { return instance.Image(h.repo) }

// files lists the embedded files the image is built from (tests excluded), in lexical order per input.
func (h *HelperImage) files(assets fs.FS) ([]string, error) {
	var files []string
	for _, dir := range h.inputs {
		err := fs.WalkDir(assets, dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(p, "_test.go") {
				return err
			}
			files = append(files, p)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// Digest is the digest of the content of the image's build inputs among assets: its tag, and the LabelAssets value of
// the image published for them (DECISIONS D-163). It never reads the state directory.
func (h *HelperImage) Digest(assets fs.FS) (string, error) {
	files, err := h.files(assets)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	for _, p := range files {
		b, err := fs.ReadFile(assets, p)
		if err != nil {
			return "", err
		}
		sum.Write([]byte(p))
		sum.Write([]byte{0})
		sum.Write(b)
		sum.Write([]byte{0})
	}
	return hex.EncodeToString(sum.Sum(nil))[:16], nil
}

// Ref names the image by the content of its build inputs among assets: <repository>:<Digest>.
func (h *HelperImage) Ref(assets fs.FS) (string, error) {
	digest, err := h.Digest(assets)
	if err != nil {
		return "", err
	}
	return h.localRepo() + ":" + digest, nil
}

// context is the build context as a tar stream of the embedded build inputs, so docker never reads files from disk
// that could have been added there.
func (h *HelperImage) context(assets fs.FS) (*bytes.Buffer, error) {
	files, err := h.files(assets)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, p := range files {
		b, err := fs.ReadFile(assets, p)
		if err != nil {
			return nil, err
		}
		if err := tw.WriteHeader(&tar.Header{Name: p, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(b); err != nil {
			return nil, err
		}
	}
	return &buf, tw.Close()
}

// Source is what a build VM builds the image from (D-512): its Dockerfile's path in the context, and the context.
func (h *HelperImage) Source(assets fs.FS) (dockerfile string, ctx *bytes.Buffer, err error) {
	ctx, err = h.context(assets)
	return h.dockerfile, ctx, err
}

// What names the image in messages.
func (h *HelperImage) What() string { return h.what }

// Repo is the repository h is published under, which names its image.pin line.
func (h *HelperImage) Repo() string { return h.repo }

// Stale picks from tags (repository:tag) those of h's repository other than current, as Prune does from Docker's.
func (h *HelperImage) Stale(tags []string, current string) []string {
	return h.stale(strings.Join(tags, "\n"), current)
}

// buildArgs labels the image emu=1 like the base image, so prune filters can exclude it, and with a named instance's
// name; the context is the tar stream on stdin.
func (h *HelperImage) buildArgs(image string) []string {
	a := slices.Concat([]string{"build", "--label", "emu=1"}, instance.Labels(), dockercli.BuildLoadArgs())
	return append(a, "-t", image, "-f", h.dockerfile, "-")
}

// Build builds the image from the embedded assets and returns its reference.
func (h *HelperImage) Build() (string, error) {
	image, err := h.Ref(shipped.Assets)
	if err != nil {
		return "", err
	}
	ctx, err := h.context(shipped.Assets)
	if err != nil {
		return "", err
	}
	b := dockercli.Docker(h.buildArgs(image)...)
	b.Stdin, b.Stdout, b.Stderr = ctx, os.Stdout, os.Stderr
	return image, b.Run()
}

// Ensure builds the image unless the local store already holds it, and returns its reference. ctx is the trace
// parent of its docker inspect.
func (h *HelperImage) Ensure(ctx context.Context) (string, error) {
	return h.Make(ctx, true, "", true)
}

// Make pulls the image published for the digest of its inputs, by the digest image.pin pins, and tags it as Ref names
// it (DECISIONS D-163), or builds it from the embedded assets when local is set or none is published for them; it
// returns the image's reference. registry is $EMU_REGISTRY's value, "" when unset. With ifMissing it does nothing
// when the local store already holds the image. ctx is the trace parent of its docker inspect.
func (h *HelperImage) Make(ctx context.Context, local bool, registry string, ifMissing bool) (string, error) {
	digest, err := h.Digest(shipped.Assets)
	if err != nil {
		return "", err
	}
	image := h.localRepo() + ":" + digest
	if ifMissing && dockercli.DockerQuiet(ctx, "image", "inspect", image) == nil {
		return image, nil
	}
	if !local {
		pulled, err := PullPublished(ctx, image, h.repo, digest, registry)
		if pulled || err != nil {
			return image, err
		}
		sys.Say(os.Stdout, sys.StepLine, "no published %s image for this binary's sources (%s); building %s here", h.what, digest, image)
	}
	return h.Build()
}

// listArgs lists the images of h's repository that emu built (label emu=1) as repository:tag lines, one per tag.
func (h *HelperImage) listArgs() []string {
	return []string{"image", "ls", "--filter", "label=emu=1", "--filter", "reference=" + h.localRepo(), "--format", "{{.Repository}}:{{.Tag}}"}
}

// stale picks from listing (repository:tag lines) the tags of h's repository other than current: every source change
// leaves its predecessor's tag behind. Other repositories and untagged entries are never picked.
func (h *HelperImage) stale(listing, current string) []string {
	var stale []string
	for _, line := range strings.Split(listing, "\n") {
		ref := strings.TrimSpace(line)
		repo, tag, ok := strings.Cut(ref, ":")
		if !ok || repo != h.localRepo() || tag == "" || tag == "<none>" || ref == current {
			continue
		}
		stale = append(stale, ref)
	}
	return stale
}

// Prune removes the images of h's repository other than current and reports each one it removed on stdout. An image a
// session's container still uses stays, with a note on stderr: docker refuses to remove it, and the next `emu build base` (or `all`, `refresh`)
// takes it. Only a failure to list the images is an error.
func (h *HelperImage) Prune(current string) error {
	out, err := dockercli.Docker(h.listArgs()...).Output()
	if err != nil {
		return err
	}
	for _, ref := range h.stale(string(out), current) {
		if msg, err := dockercli.Docker("image", "rm", ref).CombinedOutput(); err != nil {
			sys.Note("kept %s: %s", ref, strings.TrimSpace(string(msg)))
			continue
		}
		sys.Say(os.Stdout, sys.StepLine, "removed stale %s image %s", h.what, ref)
	}
	return nil
}
