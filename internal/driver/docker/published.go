package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	shipped "github.com/jpease/emu"
	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// RegistryEnv names the repository emu build pulls the published session image from, in place of image.pin's (a
// mirror holding the same manifest). The helper images come from the same namespace under their own names (a
// repository of the same parent path). Each image is still pulled by its pinned digest.
const RegistryEnv = "EMU_REGISTRY"

// Published is an image the release workflow pushed (DECISIONS D-162, D-163): the asset digest it was built from (the
// session image's image/ digest, a helper image's input digest) and where it is, by manifest digest.
type Published struct {
	Assets string // the asset digest the image's LabelAssets carries
	Repo   string // the repository, e.g. ghcr.io/jpease/emu or ghcr.io/jpease/emu-keyproxy
	Digest string // sha256:<64 hex>, the manifest (list) digest
}

// Ref is the image's reference by digest, which docker checks the pulled content against.
func (p Published) Ref() string { return p.Repo + "@" + p.Digest }

// repoName is the last path component of repo, the image's name: emu for the session image, a helper's repository
// (emu-keyproxy, emu-mcpgw, emu-goproxy) for a helper image.
func repoName(repo string) string { return repo[strings.LastIndex(repo, "/")+1:] }

// isHelperName reports whether name is the repository of one of HelperImages.
func isHelperName(name string) bool {
	return slices.ContainsFunc(HelperImages, func(h *HelperImage) bool { return h.repo == name })
}

var (
	pinAssets = regexp.MustCompile(`^[0-9a-f]{16}$`)
	pinDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// pinRepo is a lower-case repository reference without tag or digest; it never starts with '-', so docker never
	// reads it as an option.
	pinRepo = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:-]*$`)
)

// parsePin reads image.pin: comment and blank lines, then `<assets> <repo>@<digest>` lines, at most one per image name
// (the repository's last path component).
func parsePin(text string) ([]Published, error) {
	var pins []Published
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 {
			return nil, fmt.Errorf("image.pin: %q is not <assets> <repository>@sha256:<digest>", line)
		}
		repo, digest, _ := strings.Cut(f[1], "@")
		p := Published{Assets: f[0], Repo: repo, Digest: digest}
		if !pinAssets.MatchString(p.Assets) || !pinRepo.MatchString(p.Repo) || !pinDigest.MatchString(p.Digest) {
			return nil, fmt.Errorf("image.pin: %q is not <assets> <repository>@sha256:<digest>", line)
		}
		if slices.ContainsFunc(pins, func(q Published) bool { return repoName(q.Repo) == repoName(p.Repo) }) {
			return nil, fmt.Errorf("image.pin: more than one line for image %s", repoName(p.Repo))
		}
		pins = append(pins, p)
	}
	return pins, nil
}

// imagePin is image.pin's text; a variable so a test can pin an image.
var imagePin = shipped.ImagePin

// publishedFor is the published image pinned for the asset digest assets, from registry when it is not "" (the value
// of RegistryEnv), else from image.pin's repository. name is the helper image's repository, or "" for the session
// image (the pinned line whose name is no helper's). ok is false when image.pin pins no such image or one built from
// other assets: the binary's sources changed since the last published image.
func publishedFor(name, assets, registry string) (p Published, ok bool, err error) {
	pins, err := parsePin(imagePin)
	if err != nil {
		return Published{}, false, err
	}
	i := slices.IndexFunc(pins, func(q Published) bool {
		if name == "" {
			return !isHelperName(repoName(q.Repo))
		}
		return repoName(q.Repo) == name
	})
	if i < 0 || pins[i].Assets != assets {
		return Published{}, false, nil
	}
	p = pins[i]
	if registry != "" {
		if !pinRepo.MatchString(registry) {
			return Published{}, false, sys.Errorf("%s=%q is not a repository reference (registry/name, lower case, no tag or digest)", RegistryEnv, registry)
		}
		p.Repo = registry
		if name != "" {
			p.Repo = registry[:strings.LastIndex(registry, "/")+1] + name
		}
	}
	return p, true, nil
}

// PinnedSessionImage is the published session image image.pin pins for this binary's image/ sources, from registry
// when it is not "" (RegistryEnv's value); ok is false when none is pinned for them.
func PinnedSessionImage(registry string) (p Published, ok bool, err error) {
	want, err := ImageAssets()
	if err != nil {
		return Published{}, false, err
	}
	return publishedFor("", want, registry)
}

// Pinned is the published image image.pin pins for the binary's sources of h, from registry when it is not ""
// (RegistryEnv's value); ok is false when none is pinned for them.
func (h *HelperImage) Pinned(registry string) (p Published, ok bool, err error) {
	digest, err := h.Digest(shipped.Assets)
	if err != nil {
		return Published{}, false, err
	}
	return publishedFor(h.repo, digest, registry)
}

// SessionImageName is the name of the published session image (the last component of its repository); the helper
// images are named by their HelperImage repositories.
const SessionImageName = "emu"

// PublishedAssets is the asset digest the image named name must carry in LabelAssets for this binary's sources: the
// image/ digest for SessionImageName, the digest of its inputs for a helper image's repository. The release workflow
// labels each image it publishes with it (DECISIONS D-162, D-163).
func PublishedAssets(name string) (string, error) {
	if name == SessionImageName {
		return ImageAssets()
	}
	for _, h := range HelperImages {
		if h.repo == name {
			return h.Digest(shipped.Assets)
		}
	}
	return "", fmt.Errorf("%q is not a published image: the images are %s, %s", name, SessionImageName, strings.Join(helperNames(), ", "))
}

func helperNames() []string {
	names := make([]string, len(HelperImages))
	for i, h := range HelperImages {
		names[i] = h.repo
	}
	return names
}

// PullPublished pulls the image published for want, the binary's asset digest for it, by its pinned digest and tags
// it image (DECISIONS D-162, D-163). name is the helper image's repository, or "" for the session image; registry,
// when not "", replaces image.pin's repository. pulled is false, and nothing was done, when no image is published
// for want: the caller builds image from the assets instead.
func PullPublished(ctx context.Context, image, name, want, registry string) (pulled bool, err error) {
	p, ok, err := publishedFor(name, want, registry)
	if err != nil || !ok {
		return false, err
	}
	sys.Say(os.Stdout, sys.StepLine, "pulling %s for %s", p.Ref(), image)
	return true, pullBase(ctx, image, p, want)
}

// runDocker runs docker with args, its standard output to w and its standard error to the terminal; a variable so a
// test can stand in for the daemon and the registry.
var runDocker = func(ctx context.Context, w io.Writer, args ...string) error {
	c := dockercli.DockerContext(ctx, args...)
	c.Stdout, c.Stderr = w, os.Stderr
	return c.Run()
}

// pullBase pulls p by digest and tags it image, after refusing it unless its LabelAssets is want, the binary's asset
// digest for it. A refused image is never tagged, so image stays what it was and sessions refuse it as before.
func pullBase(ctx context.Context, image string, p Published, want string) error {
	ref := p.Ref()
	if err := runDocker(ctx, os.Stdout, "pull", ref); err != nil {
		return sys.Refuse(fmt.Sprintf("pulling %s failed: %v (a private package needs a login first)\n%s", ref, err, sys.TryLine("docker login "+registryHost(p.Repo))), "emu build base --local")
	}
	var out bytes.Buffer
	if err := runDocker(ctx, &out, "image", "inspect", "--format", "{{json .Config.Labels}}", ref); err != nil {
		return err
	}
	var labels map[string]string
	if err := json.Unmarshal(out.Bytes(), &labels); err != nil {
		return fmt.Errorf("reading the labels of %s: %w", ref, err)
	}
	if have := labels[LabelAssets]; have != want {
		return sys.Refuse(fmt.Sprintf("published image %s was built from other assets than this emu binary's (image %q, binary %q); %s was left as it was", ref, have, want, image), "emu build base --local")
	}
	return runDocker(ctx, os.Stdout, "tag", ref, image)
}

// registryHost is the registry part of repo, for the login hint.
func registryHost(repo string) string {
	host, _, _ := strings.Cut(repo, "/")
	return host
}
