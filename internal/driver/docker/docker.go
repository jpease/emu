package docker

import (
	"context"
	"fmt"
	"io/fs"
	"testing/fstest"
	"time"

	shipped "github.com/jpease/emu"
	"github.com/jpease/emu/internal/clipin"
	"github.com/jpease/emu/internal/config"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// workspaceVolume holds a repo's clone at /work; homeVolume is the HOME (/home/agent: logins, tool config, caches)
// of that repo's sessions. Both are per repo, so nothing one repo's session writes is mounted into another's, and
// per instance (emu-ws-<slug>, emu-NAME-ws-<slug>), so a named instance never mounts the default's.
func workspaceVolume(s repo.Slug) string { return instance.Object(wsVolumeBase + s.String()) }

func homeVolume(s repo.Slug) string { return instance.Object(homeVolumeBase + s.String()) }

// The volume names after the instance's prefix, before the slug.
const (
	wsVolumeBase   = "ws-"
	homeVolumeBase = "home-"
)

// slugLabel marks a repo's containers and volumes; emu import filters on it to find a running session.
func slugLabel(s repo.Slug) string { return "emu.slug=" + s.String() }

// sessionLabel marks the session container and every sidecar started for it with the session's id, so whatever
// outlives emu run (emu watch) can find and remove the sidecars without knowing what they are.
const sessionLabel = "emu.session"

func (id SessionID) label() string { return sessionLabel + "=" + id.s }

// volumeCreateArgs creates a volume owned by the repo at root. A volume carries no emu.instance label (D-159), only a
// named instance's name.
func volumeCreateArgs(name string, root repo.Path, s repo.Slug) []string {
	a := append([]string{"volume", "create", "--label", "emu=1", "--label", "emu.repo=" + root.String(), "--label", slugLabel(s)}, instance.Labels()...)
	return append(a, name)
}

// SessionID names one container session: tool, repo and the emu run pid, so concurrent sessions on a repo differ.
type SessionID struct{ s string }

func newSessionID(t tool.Tool, s repo.Slug, pid int) SessionID {
	return SessionID{s: fmt.Sprintf("emu-%s-%s-%d", t, s, pid)}
}

func (id SessionID) String() string { return id.s }

// LabelAssets is the label emu build sets on the base image: the digest of the image/ files it was built from (imageInputs).
const LabelAssets = "emu.assets"

// imageInputs are the files of image/ the session Dockerfile reads: itself and the sources of its COPY lines from the
// build context (TestImageInputsMatchDockerfile keeps the list equal to them). The rest of image/ (the extension
// templates, the helper images' Dockerfiles) is not in the base image, so editing it must not make an image stale: a
// helper has its own digest (HelperImage.inputs).
var imageInputs = []string{
	"Dockerfile",
	"clis/package.json",
	"clis/package-lock.json",
	"semgrep-requirements.txt",
	"emu-entrypoint.sh",
	"gemini-held-key.json",
	"omp-settings.yml",
	"cargo-config.toml",
	"registry.gitattributes",
}

// ImageAssets is the digest of the files in the binary's embedded image/ subtree that the base image is built from
// (imageInputs), the value emu build records in LabelAssets and the release workflow labels the published image with.
// Other assets (the proxy's, the VM helper's, the extension templates) do not rebuild the image, so they stay out of it.
func ImageAssets() (string, error) {
	sub, err := fs.Sub(shipped.Assets, "image")
	if err != nil {
		return "", err
	}
	return imageAssets(sub)
}

// EffectiveImageAssets is the asset digest of the image/ tree a build on this host uses: ImageAssets, or with an agent
// CLI override (clipin, D-556) the digest of the embedded tree with the override's image/clis in it. It is what a
// session's image must carry; ImageAssets stays the release's, which image.pin and the published images go by. a is
// the active image/clis it was taken over.
func EffectiveImageAssets(hostState string) (digest string, a clipin.Active, err error) {
	a, _, err = clipin.Load(hostState)
	if err != nil {
		return "", a, err
	}
	digest, err = ActiveImageAssets(a)
	return digest, a, err
}

// ActiveImageAssets is the asset digest of the image/ tree with a's image/clis.
func ActiveImageAssets(a clipin.Active) (string, error) {
	fsys, err := a.ImageFS()
	if err != nil {
		return "", err
	}
	return imageAssets(fsys)
}

// imageAssets is config.AssetDigest over the imageInputs of the image/ tree fsys.
func imageAssets(fsys fs.FS) (string, error) {
	in := make(fstest.MapFS, len(imageInputs))
	for _, p := range imageInputs {
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return "", err
		}
		in[p] = &fstest.MapFile{Data: b}
	}
	return config.AssetDigest(in)
}

// checkImageAssets refuses an image whose recorded asset digest have is not want, the effective one; override names
// the agent CLI override want includes, "" for none.
func checkImageAssets(image, have, want, override string) error {
	if have == want {
		return nil
	}
	if override != "" {
		return sys.Refuse(fmt.Sprintf("image %s is stale or lacks your agent CLI override (%s)", image, override), "emu build refresh")
	}
	return sys.Refuse(fmt.Sprintf("image %s was not built by this version of emu", image), "emu build refresh")
}

// imageAssetsLabel is image's LabelAssets value; ok is false when the local store lacks the image. ctx is the trace
// parent of its docker inspect.
func imageAssetsLabel(ctx context.Context, image string) (have string, ok bool) {
	info, err := dockercli.InspectImage(ctx, image)
	if err != nil {
		return "", false
	}
	return info.Labels[LabelAssets], true
}

func ensureImage(ctx context.Context, c *config.Config) error {
	have, ok := imageAssetsLabel(ctx, c.Image)
	if !ok {
		return sys.Refuse(fmt.Sprintf("image %s not found", c.Image), "emu build refresh")
	}
	want, a, err := EffectiveImageAssets(c.HostStateDir)
	if err != nil {
		return err
	}
	return checkImageAssets(c.Image, have, want, a.Summary())
}

// BaseCurrent reports whether the local store holds c.Image built from the image/ assets a build on this host uses
// (EffectiveImageAssets), the case in which emu build refresh does not rebuild it.
func BaseCurrent(c *config.Config) (bool, error) {
	have, ok := imageAssetsLabel(context.Background(), c.Image)
	if !ok {
		return false, nil
	}
	want, _, err := EffectiveImageAssets(c.HostStateDir)
	return have == want, err
}

// helperArgs opens the `docker run` of a helper container (seed, import, sync, export, status, size, clean, outbox):
// removed on exit, no network, hardened, capped like a session (memory, CPUs, processes), labelled for emu reap with
// a deadline (helper.go), and with the image entrypoint cleared. The entrypoint seeds rustup state into
// HOME for a session; a helper must never do that (a HOME it touches first would get the base image's toolchain, and
// a read-only or absent HOME makes it print errors). flags go after "run --rm", before the common options.
func helperArgs(flags ...string) []string {
	a := append([]string{"run", "--rm"}, flags...)
	a = append(a, helperLimitArgs(helperName(), time.Now())...)
	a = append(a, "--network", "none", "--entrypoint", "")
	return append(a, HardenArgs()...)
}

// HardenArgs are applied to every container this tool starts, here and in a Linux VM session's guest (DECISIONS D-411).
func HardenArgs() []string {
	return []string{"--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only",
		"--user", "1000:1000", "--tmpfs", "/tmp:size=1g,mode=1777,exec"}
}

// SidecarLogOpts are the docker run options that bound the log Docker keeps of a session's key forwarder or MCP gateway,
// here and in the proxy VM. Each logs a line per request, so without a bound a session could fill the disk. The driver
// refuses a single file with its default compression.
const SidecarLogOpts = "--log-driver local --log-opt max-size=10m --log-opt max-file=1 --log-opt compress=false"

// CheckImage fails, naming the fix, unless the local store holds c.Image built from this binary's image/ assets.
func CheckImage(ctx context.Context, c *config.Config) error { return ensureImage(ctx, c) }
