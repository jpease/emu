package driver

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/keyproxy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
)

// The routes EMU_ROUTE names.
const (
	RouteContainer = "container"
	RouteVM        = "vm"
)

// PolicyEnv is the repo's policy env as NAME=value, in name order: what a session and a verify run both get from the
// [repo.env] table.
func PolicyEnv(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for _, k := range slices.Sorted(maps.Keys(env)) {
		out = append(out, k+"="+env[k])
	}
	return out
}

// HostColorTerm is the host's COLORTERM value v when it is one that says the terminal shows true colour, else "".
func HostColorTerm(v string) string {
	if v == "truecolor" || v == "24bit" {
		return v
	}
	return ""
}

// SessionEnv is what every session's tool sees beyond the route's own variables, as NAME=value: the host's COLORTERM
// (o.ColorTerm) unless the repo's policy env sets it, that policy env in name order, then emu's identity and caps, then
// the pinned CLIs' update switches (a session's CLIs are pinned and their install prefix is read-only, so a self-update
// only fails), then the tool's own sandbox variables (Tool.SandboxEnv). cpus and memBytes are the session's real caps:
// the container's --cpus and --memory, or the VM's vCPUs and memory. Policy env cannot name any of the variables after
// it (ReservedEnv), so they never collide.
func SessionEnv(o *RunOptions, route, cpus string, memBytes int64) []string {
	var env []string
	if o.ColorTerm != "" {
		env = unlessPolicyEnv(o, []string{"COLORTERM=" + o.ColorTerm})
	}
	env = append(append(env, PolicyEnv(o.Env)...), "EMU_SESSION=1", "EMU_TOOL="+string(o.Tool), "EMU_NET="+string(o.Net), "EMU_CPUS="+cpus,
		"EMU_MEM_BYTES="+strconv.FormatInt(memBytes, 10), "EMU_ROUTE="+route,
		"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	return append(env, o.Tool.SandboxEnv()...)
}

// HasRegistry reports whether o's session reaches emu's registry proxy: on dev, and on llm with the repo's policy
// llm_registry (D-641).
func (o *RunOptions) HasRegistry() bool { return o.Net == proxy.NetDev || o.LLMRegistry }

// RegistryBanner is the start banner's line for a session of profile n: the channel policy llm_registry (llmRegistry)
// opens on llm; "" for any other session.
func RegistryBanner(n proxy.NetProfile, llmRegistry bool) string {
	if n != proxy.NetLLM || !llmRegistry {
		return ""
	}
	return "\n  package registries through emu's proxy (llm_registry): the names and versions it asks for leave the session"
}

// RegistryEnv is a dev session's package-manager settings, pointing each at emu's proxy at url (the Go module proxy,
// which also serves npm, PyPI, crates.io, Hex, Maven, RubyGems and NuGet read-only): GOPROXY (then direct, which is git, and so GitHub through
// the proxy, for a module the public proxy lacks), npm's, pnpm's (npm_config_registry for pnpm 10 and earlier,
// pnpm_config_registry for 11), yarn's and bun's registry, and pip's and uv's index, and Hex's mirror, then the
// settings that take GitHub downloads there (gitHubVars). A variable the repo's policy env sets wins, so `GOPROXY =
// "direct"` keeps working. An llm session gets none, as it cannot reach the proxy, or with llm_registry the settings of
// a run with no web proxy (offlineRegistryEnv). GOSUMDB stays the default, sum.golang.org, which the go command then
// asks through the proxy (no session reaches it directly). Cargo takes its source replacement from a config file
// (image/cargo-config.toml). uv has no mirror setting and writes the proxy's URLs into uv.lock, so git gets
// the attributes file RegistryAttributes and its emu-registry clean filter (GitConfigEnv), which maps them back to
// PyPI's on `git add`.
func RegistryEnv(o *RunOptions, url string) []string {
	switch {
	case o.Net == proxy.NetDev:
		return unlessPolicyEnv(o, append(registryVars(url), gitHubVars(url)...))
	case o.HasRegistry():
		return offlineRegistryEnv(o, url)
	}
	return nil
}

// PackageEnv is the package managers' settings for emu's proxy at url, for a run that has the registries there and no
// GitHub route: an image build and a golden's provisioning.
func PackageEnv(url string) []string { return registryVars(url) }

// offlineRegistryEnv is a verify run's settings (VerifyRegistryEnv) for a run that has the registry proxy at url and no
// other way to a package: GOPROXY goes without direct, which is git from GitHub.
func offlineRegistryEnv(o *RunOptions, url string) []string {
	env := VerifyRegistryEnv(PolicyEnv(o.Env), url)
	for i, kv := range env {
		if strings.HasPrefix(kv, "GOPROXY=") {
			env[i] = strings.TrimSuffix(kv, ",direct")
		}
	}
	return env
}

// VerifyRegistryEnv is a verify run's package-manager settings for emu's proxy at url (D-181): a dev session's
// (registryVars), then RUSTUP_DIST_SERVER, which a session does not get: it reaches static.rust-lang.org directly. A
// variable the repo's [repo.env] table (policyEnv, as NAME=value) sets wins, as in a
// session. A verify run gets no git settings: it commits nothing.
func VerifyRegistryEnv(policyEnv []string, url string) []string {
	o := &RunOptions{Net: proxy.NetDev, Env: make(map[string]string, len(policyEnv))}
	for _, kv := range policyEnv {
		name, value, _ := strings.Cut(kv, "=")
		o.Env[name] = value
	}
	return unlessPolicyEnv(o, append(registryVars(url), "RUSTUP_DIST_SERVER="+url+"/rustup"))
}

// SessionVerifyEnv is how the session's emu-verify changes the environment of the policy command (D-145), as the lines
// of wsscript.VerifyEnvFile: NAME=value sets a variable and NAME unsets it. The command gets the import run's registry
// settings for emu's proxy at url, on either profile, and GOPROXY without direct, which reaches GitHub in a session
// (offlineRegistryEnv). The session's git settings and its GitHub settings go, since the import run has neither: git and
// the downloaders would reach GitHub through the proxy. Without verify_allow the import run has no web proxy, so the session's variables for it go. A
// process can set them again: this is advice, and the session's network is unchanged.
func SessionVerifyEnv(o *RunOptions, url string) []string {
	var out []string
	if len(o.VerifyAllow) == 0 {
		out = slices.Clone(webProxyEnv)
	}
	names := []string{"GIT_CONFIG_COUNT"}
	for _, kv := range gitHubVars(url) {
		name, _, _ := strings.Cut(kv, "=")
		names = append(names, name)
	}
	return slices.Concat(out, unlessPolicyEnv(o, names), offlineRegistryEnv(o, url))
}

// GitConfigEnv is the session's git settings as GIT_CONFIG_COUNT and GIT_CONFIG_KEY_n/GIT_CONFIG_VALUE_n, which git
// applies after every config file, so an edit to the repo's .git/config does not replace them: with the registry proxy
// (HasRegistry) the uv.lock attributes file and clean filter for it at url (D-118), then core.hooksPath at hooks, the
// route's read-only directory of CommitHooks, when the repo's policy sets commit_hook or commit_msg_hook (D-133), then
// the settings that send git to the git credentials among creds, held by the forwarder at credsURL
// (gitCredentialConfig), then on dev those that send every
// other GitHub address to the proxy (gitHubConfig). git takes the longest match, and the first of two as long, so a
// credential wins for its declared paths. As with RegistryEnv, a variable
// the repo's policy env sets wins. None when none applies.
func GitConfigEnv(o *RunOptions, url, hooks string, creds []Credential, credsURL string) []string {
	var kv [][2]string
	if o.HasRegistry() {
		kv = append(kv, [2]string{"core.attributesFile", RegistryAttributes}, [2]string{"filter.emu-registry.clean", registryCleanFilter(url, creds, credsURL)})
	}
	if hasCommitHooks(o) {
		kv = append(kv, [2]string{"core.hooksPath", hooks})
	}
	kv = append(kv, gitCredentialConfig(creds, credsURL)...)
	if o.Net == proxy.NetDev {
		kv = append(kv, gitHubConfig(url)...)
	}
	if len(kv) == 0 {
		return nil
	}
	env := make([]string, 0, 1+2*len(kv))
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(kv)))
	for i, p := range kv {
		n := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+n+"="+p[0], "GIT_CONFIG_VALUE_"+n+"="+p[1])
	}
	return unlessPolicyEnv(o, env)
}

// unlessPolicyEnv is env (NAME=value entries) without the variables the repo's policy env sets.
func unlessPolicyEnv(o *RunOptions, env []string) []string {
	return slices.DeleteFunc(env, func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		_, set := o.Env[name]
		return set
	})
}

// RegistryAttributes is the git attributes file of a session with the registry proxy, image/registry.gitattributes, at
// the same path in the image and the macOS golden: uv.lock goes through the emu-registry filter.
const RegistryAttributes = "/etc/emu-registry.gitattributes"

// registryCleanFilter is a sed command that turns the proxy at url's PyPI URLs in a uv.lock back into PyPI's: the
// index (uv writes it with the trailing slash UV_DEFAULT_INDEX has, the lock PyPI's without) and the files host. The
// URLs of each pypi credential of creds, at the forwarder's credsURL, become its registry's.
func registryCleanFilter(url string, creds []Credential, credsURL string) string {
	var private strings.Builder
	for _, c := range creds {
		if c.Kind == keyproxy.KindPyPI {
			private.WriteString(` -e 's|` + strings.ReplaceAll(credsURL+c.Path(), ".", `\.`) + `/|https://` + c.Host + `/|g'`)
		}
	}
	u := strings.ReplaceAll(url, ".", `\.`)
	return `sed -e 's|` + u + `/pypi/simple/\{0,1\}"|https://pypi.org/simple"|g' -e 's|` + u +
		`/pypi/files/|https://files.pythonhosted.org/|g'` + private.String()
}

// registryVars are RegistryEnv's variables for the proxy at url (http://HOST:PORT).
func registryVars(url string) []string {
	host := strings.TrimPrefix(url, "http://")
	return []string{
		"GOPROXY=" + url + ",direct",
		"npm_config_registry=" + url + "/npm/",
		"pnpm_config_registry=" + url + "/npm/", // pnpm 11 reads pnpm_config_*, not npm_config_*
		"npm_config_audit=false",                // the registry's audit endpoint is a POST the proxy refuses
		"YARN_NPM_REGISTRY_SERVER=" + url + "/npm",
		"YARN_UNSAFE_HTTP_WHITELIST=" + strings.Split(host, ":")[0],
		"BUN_CONFIG_REGISTRY=" + url + "/npm/",
		"PIP_INDEX_URL=" + url + "/pypi/simple/",
		"PIP_TRUSTED_HOST=" + host,
		"UV_DEFAULT_INDEX=" + url + "/pypi/simple/",
		"HEX_MIRROR=" + url + "/hex", // Hex's packages, and what mix local.hex and mix local.rebar install
		// Maven, Gradle, RubyGems and NuGet take no address from a variable of their own. The settings files of the image
		// extension templates java, ruby and dotnet read this one.
		"EMU_REGISTRY_URL=" + url,
		"MVNW_REPOURL=" + url + "/maven/central", // where ./mvnw downloads Maven
	}
}

// gitHubURL is where the proxy at url serves github.com (D-710).
func gitHubURL(url string) string { return url + "/github/" }

// gitHubConfig is the git configuration that fetches github.com's repositories through the proxy at url, for each form a
// manifest or a remote writes the address in. git-lfs reads it too.
func gitHubConfig(url string) [][2]string {
	key := "url." + gitHubURL(url) + ".insteadOf"
	return [][2]string{{key, "https://github.com/"}, {key, "ssh://git@github.com/"}, {key, "git@github.com:"}}
}

// gitHubVars are the settings that take the downloads of GitHub files through the proxy at url: cargo fetches with the git
// command, so a release whose built-in client reads no git settings from the environment follows them too; uv gets its Python builds, and mise
// what it downloads from github.com and raw.githubusercontent.com. EMU_GITHUB_URL is the address for a download a person
// or an agent writes out.
func gitHubVars(url string) []string {
	return []string{
		"EMU_GITHUB_URL=" + strings.TrimSuffix(gitHubURL(url), "/"),
		"CARGO_NET_GIT_FETCH_WITH_CLI=true",
		"UV_PYTHON_INSTALL_MIRROR=" + gitHubURL(url) + "astral-sh/python-build-standalone/releases/download",
		`MISE_URL_REPLACEMENTS={"regex:^https://github\\.com/":"` + gitHubURL(url) +
			`","regex:^https://raw\\.githubusercontent\\.com/([^/]+/[^/]+)/":"` + gitHubURL(url) + `$1/raw/"}`,
	}
}

// RegistryVar reports whether name is one of a dev session's RegistryEnv variables or one GitConfigEnv may set, which a
// repo's policy env replaces.
func RegistryVar(name string) bool {
	return name == "GIT_CONFIG_COUNT" || strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_") ||
		slices.ContainsFunc(append(registryVars("http://x"), gitHubVars("http://x")...), func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
}

// ReadPathRecord reads a host-side record of the context paths a refresh copied into a clone, one per line; none
// when the file does not exist. A line that is not a valid context name is dropped: a record emu did not write
// must never name what a refresh deletes.
func ReadPathRecord(file string) ([]string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l == "" || repo.CheckContextName(l) != nil {
			continue
		}
		out = append(out, l)
	}
	return out, nil
}

// WritePathRecord replaces the record with paths, or removes it when there are none.
func WritePathRecord(file string, paths []string) error {
	if len(paths) == 0 {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return config.WriteAtomic(file, []byte(strings.Join(paths, "\n")+"\n"), 0o600)
}

// NotWork is what export and the status probe leave out of a workspace of repoRoot: its build output (built-in
// and the policy's build_output), then the policy's context copies.
func NotWork(repoRoot string, buildOutput, contextPaths []string) []string {
	return append(repo.BuildOf(context.Background(), repoRoot, buildOutput).Patterns(), repo.ContextPatterns(contextPaths)...)
}
