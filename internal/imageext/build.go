package imageext

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/sys"
)

// Build builds e on the local base image base (image ID baseID) to the staging tag, checks the result there and only
// then tags it emu-<name>:latest. Whatever fails, :latest is as it was and the staging tag is gone: a failed build
// never changes what a session runs. docker's output goes to out. It holds e's build lock (in lockDir, see LockDir)
// throughout, so `emu build base` (or `all`, `refresh`) leaves the staging tag alone; a second build of e refuses to start.
func (e Extension) Build(lockDir, base, baseID string, out io.Writer) error {
	staging := e.Name.StagingTag()
	release, ok, err := lockStaging(lockDir, e.Name)
	if err != nil {
		return err
	}
	if !ok {
		return sys.Errorf("another emu build %s is running; wait for it to finish", e.Name)
	}
	defer release()
	_ = docker.DockerQuiet(context.Background(), "image", "rm", staging)                    // a tag a killed build left behind
	defer func() { _ = docker.DockerQuiet(context.Background(), "image", "rm", staging) }() // removes only the tag; :latest keeps the image
	b := docker.Docker(e.BuildArgs(base, baseID)...)
	b.Stdout, b.Stderr = out, out
	if err := b.Run(); err != nil {
		return err
	}
	if err := verifyStaged(e, Images{}.inspect(context.Background(), base), Images{}.inspect(context.Background(), staging)); err != nil {
		return err
	}
	return docker.Docker("tag", staging, e.Name.Tag()).Run()
}

// verifyStaged checks the built image: its layers start with the local base's (so the build used it rather than a
// pulled image of that name), its labels name this extension, base and definition, its entrypoint and user are the base's, and
// its ENV sets none of the variables emu owns.
func verifyStaged(e Extension, base, built *imageInfo) error {
	if s := judge(e.Name, e.Def, base, built); s != Current {
		return sys.Errorf("%s was built but is %s: it does not sit on the local base image, which the build must take (Docker's default builder sees it); %s is unchanged",
			e.Name.StagingTag(), s.Short(e.Name), e.Name.Tag())
	}
	if !slices.Equal(built.Config.Entrypoint, base.Config.Entrypoint) {
		return sys.Errorf("%s was built with ENTRYPOINT %q, not the base image's %q: sessions run through the base's emu-entrypoint; %s is unchanged",
			e.Name.StagingTag(), built.Config.Entrypoint, base.Config.Entrypoint, e.Name.Tag())
	}
	if built.Config.User != base.Config.User {
		return sys.Errorf("%s runs as user %q, not the base image's %q: sessions run as the agent user, so end the Dockerfile with USER %s; %s is unchanged",
			e.Name.StagingTag(), built.Config.User, base.Config.User, base.Config.User, e.Name.Tag())
	}
	if names := ownedEnvChanged(base.Config.Env, built.Config.Env); len(names) > 0 {
		return sys.Errorf("%s sets %s, which emu sets itself in every session (proxy, forwarder and identity variables and HOME): remove the ENV; %s is unchanged",
			e.Name.StagingTag(), strings.Join(names, ", "), e.Name.Tag())
	}
	return nil
}

// ownedEnvChanged is the names, sorted, of the variables emu owns that env sets to something other than base does
// (the extension inherits the base's own ENV, which is fine).
func ownedEnvChanged(base, env []string) []string {
	was := envMap(base)
	var out []string
	for name, v := range envMap(env) {
		if old, ok := was[name]; OwnsEnv(name) && (!ok || old != v) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		name, v, _ := strings.Cut(kv, "=")
		m[name] = v
	}
	return m
}

// ownedEnv are the variables emu sets in a session, besides the EMU_ prefix: the container's proxy, locale and job
// settings, the provider key and base-URL variables the key forwarder takes over, each tool's sandbox variables and
// HOME. PATH is not among them: an extension adds to it, and emu-entrypoint.sh keeps those additions. A test in
// internal/driver keeps the list in step with the driver's reservedEnv.
var ownedEnv = []string{"HOME", "TERM", "LANG", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy",
	"all_proxy", "NO_PROXY", "no_proxy", "NODE_USE_ENV_PROXY", "CARGO_BUILD_JOBS", "DISABLE_AUTOUPDATER",
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "GEMINI_CLI_TRUST_WORKSPACE", "PI_CONFIG_FILES", "PI_CODEX_WEBSOCKET",
	"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_OAUTH_TOKEN", "ANTHROPIC_BASE_URL",
	"OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_GEMINI_BASE_URL"}

// OwnsEnv reports whether name is a variable emu sets in sessions, which an extension image must not set.
func OwnsEnv(name string) bool {
	return strings.HasPrefix(name, "EMU_") || slices.Contains(ownedEnv, name)
}

// stagingListArgs lists the staging tags of every extension build emu started (label emu=1), one repository:tag per
// line. The default instance's pattern also matches a named instance's tags; parseStaging drops them.
func stagingListArgs() []string {
	return []string{"image", "ls", "--filter", "label=emu=1", "--filter", "reference=" + repoPrefix() + "*:" + StagingTagName,
		"--format", "{{.Repository}}:{{.Tag}}"}
}

// parseStaging picks this instance's staging tags from a listing: repository:tag lines of an extension's repository
// whose tag is StagingTagName.
func parseStaging(listing string) []string {
	var out []string
	for line := range strings.SplitSeq(listing, "\n") {
		ref := strings.TrimSpace(line)
		rest, ours := strings.CutPrefix(ref, repoPrefix())
		name, staging := strings.CutSuffix(rest, ":"+StagingTagName)
		if ours && staging && nameShape.MatchString(name) {
			out = append(out, ref)
		}
	}
	return out
}

// LeftoverStaging is the emu-NAME:building tags in the local store that no running build holds (see LockDir for
// lockDir). A build removes its own tag when it ends, so one left behind is a build that was killed (a crash, a power
// loss) after docker built the image; it keeps that image's layers on disk. A tag whose build lock is held belongs
// to a build in progress and is left out. An error is a docker that could not list.
func LeftoverStaging(lockDir string) ([]string, error) {
	out, err := docker.Docker(stagingListArgs()...).Output()
	if err != nil {
		return nil, err
	}
	var refs []string
	for _, ref := range parseStaging(string(out)) {
		if !stagingHeld(lockDir, stagingName(ref)) {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

// PruneStaging removes every leftover staging tag, reporting each on w; only the tags go, so an image that is still
// emu-NAME:latest stays. A tag whose build lock is held belongs to a running `emu build NAME` and stays; the
// lock is held while the tag is removed, so a build cannot start on it meanwhile. An image a container still uses
// stays, with a note.
func PruneStaging(lockDir string, w io.Writer) error {
	refs, err := LeftoverStaging(lockDir)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if err := pruneOne(lockDir, ref, w); err != nil {
			return err
		}
	}
	return nil
}

// pruneOne removes the staging tag ref under its build lock, unless a build took the lock since it was listed.
func pruneOne(lockDir, ref string, w io.Writer) error {
	release, ok, err := lockStaging(lockDir, stagingName(ref))
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	defer release()
	if msg, err := docker.Docker("image", "rm", ref).CombinedOutput(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "emu: kept %s: %s\n", ref, strings.TrimSpace(string(msg)))
		return nil
	}
	_, _ = fmt.Fprintf(w, "removed leftover build image %s\n", ref)
	return nil
}
