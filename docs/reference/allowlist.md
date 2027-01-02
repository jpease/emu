# Customising the allowlist

The shipped image and the allowlists in `proxy/allow-*.txt` (embedded in the binary) are defaults tuned for Rust, Go,
Node, Elixir, Python and Swift. You can add your own hosts without rebuilding.

## What each session reaches

Each tool's sessions reach their own vendor's hosts and no other vendor's. A session whose key or shared login the
[key forwarder](logging-in.md#the-key-forwarder) holds reaches none of them:

| Session | Vendor hosts (`proxy/`) | With a held key or login |
|---|---|---|
| claude | `allow-llm-claude.txt`: `api.anthropic.com`, `console.anthropic.com`, `platform.claude.com`, `claude.ai` | none |
| codex | `allow-llm-codex.txt`: `api.openai.com`, `auth.openai.com`, `chatgpt.com` | none |
| gemini | `allow-llm-gemini.txt`: `generativelanguage.googleapis.com`, `cloudcode-pa.googleapis.com` (the Gemini API), `accounts.google.com`, `oauth2.googleapis.com` (sign-in and token refresh), `www.googleapis.com` | none |
| shell | none | (no key is held) |

An omp session reaches no vendor host. Its forwarder reaches `api.anthropic.com` for an Anthropic key and `chatgpt.com`
for the shared omp login.

On top of its vendor hosts:

| Session | Also gets |
|---|---|
| every | `allow_llm` |
| `dev` | `proxy/allow-dev.txt` and `allow_dev` |
| macOS VM `dev` | `proxy/allow-swift.txt` |
| container | its repo's `[repo]` table `allow_llm`, and on `dev` that table's `allow_dev` ([Hosts for one repo](#hosts-for-one-repo)) and `allow_presets` ([Documentation hosts](#documentation-hosts-allow_presets)) |

`www.googleapis.com` fronts many Google APIs, so a gemini session without a held key can reach those too, uploads
included (see
[Limits and notes](../security.md#limits-and-notes)).

With a held key the provider's API host is reachable only through the key forwarder, which leaves through Squid's `keys`
listener (container port 3130). That listener's list (`allow-keys.txt`) holds the providers' API hosts and serves no
session. On the container route the forwarder reaches it from its own network, `<session>-keysnet`; on the macOS VM
route, from the host at the published port.

What a held key takes from each tool, as far as it is known:

- **claude:** the sign-in and token refresh (`claude.ai`, `platform.claude.com`), and the documentation pages on those
  hosts. Claude Code 2.1.334 doesn't name `console.anthropic.com`.
- **codex:** the sign-in and token refresh (`auth.openai.com`), and ChatGPT's plugins, apps and usage figures
  (`chatgpt.com`).
- **gemini:** the Google sign-in and token refresh (`accounts.google.com`, `oauth2.googleapis.com`,
  `www.googleapis.com`), and the Code Assist backend of that sign-in (`cloudcode-pa.googleapis.com`).
- **omp:** its own sign-ins, and the ChatGPT usage figures.

If a tool needs one of these hosts, `emu denied` shows it, and `allow_llm` in the repo's table gives it back to that
repo's sessions ([Hosts for one repo](#hosts-for-one-repo)). The provider's API host stays refused.

## Adding hosts

Add hosts with two keys in [`~/.config/emu/policy.toml`](policy-file.md) (`EMU_CONFIG` moves the directory). At the top
of the file they reach every session:

- `allow_dev` extends the `dev` profile (and the macOS VM route's `dev` listeners), for every tool.
- `allow_llm` extends both profiles, for every tool, `shell` included. Use it sparingly: `llm` is the narrow profile, and
  a host here has emu check [public trackers](github-outbox.md#the-tracker-and-the-hosts-gh) on `llm` too. A
  vendor host listed there reaches every tool's sessions, but a held-key session's own provider API host stays
  refused (for codex also `chatgpt.com`).

Each is a list of exact hostnames. Wildcards, leading dots, schemes, ports, paths, whitespace and IP literals are
rejected, and the error names the file and key. Duplicates are dropped, and so are `allow_dev` hosts the shipped dev
list already allows. A host that one repo needs belongs in that repo's table instead
([Hosts for one repo](#hosts-for-one-repo)).

emu warns about a [package or image registry's host](#hosts-for-one-repo) in either key and still allows it, since these
lists are yours. A session that reaches such a host directly can publish there with any token it finds. Installs need
none of them: they go through emu's read-only registry proxy. Each command that reads `policy.toml` warns once, on
stderr.

```sh
$ cat ~/.config/emu/policy.toml
# private package index
allow_dev = [
  "packages.example.com",
  "api.example.com",          # hosts the shipped lists allow are dropped
]
$ emu reload              # re-renders the proxy files and restarts the proxy
```

## Hosts for one repo

`allow_dev` and `allow_llm` inside a `[repo."PATH"]` table reach that repo's sessions and no other repo's, on both
routes. `allow_llm` applies on both profiles, `allow_dev` on `dev` only.

```toml
[repo."/abs/path/to/repo"]
allow_dev = ["repo.spring.io"]
allow_llm = ["huggingface.co"]
```

- The hosts are checked like the global keys.
- A registry host that emu's read-only registry proxy serves is refused: `registry.npmjs.org`, `registry.yarnpkg.com`,
  `pypi.org`, `files.pythonhosted.org`, `crates.io`, `index.crates.io`, `static.crates.io`, `hex.pm`,
  `plugins.gradle.org`, `rubygems.org`, the separate index `test.pypi.org`, and the hosts that only take uploads:
  `upload.pypi.org`, `central.sonatype.com`, `ossrh-staging-api.central.sonatype.com` and `www.nuget.org`. A session
  that reached one directly could also publish there.
- The hosts of the image registries that emu's read-only image route serves ([Container images](#container-images)) are
  refused the same way: `registry-1.docker.io`, `auth.docker.io`, `production.cloudflare.docker.com`,
  `production.cloudfront.docker.com`, `docker-images-prod.6aa30f8b08e16409b46e0173d6de2f56.r2.cloudflarestorage.com`,
  `ghcr.io` and `pkg-containers.githubusercontent.com`.
  A session that reached one directly could push images there. The error names the image route and the `docker` key,
  whose engine pulls through that route.
- `github.com` is accepted. It lets the tools that connect to GitHub themselves work ([GitHub](#github)). It also lets
  the repo's sessions push there with any token they find.
- A held-key session's own provider API host stays refused, as for the global keys.
- Squid allows a container session's repo hosts from that session's own /28 ([Session subnets](#session-subnets)). Every
  macOS VM session has the same address, so Squid tells the two VM slots apart by listener
  ([The proxy VM's ports](#the-proxy-vms-ports)).
- The rule is added when the session starts and removed when it ends, with `squid -k reconfigure`
  ([Per-session hosts](#per-session-hosts)). No `emu reload` is needed and other sessions keep their connections.
- Each session gets the table's hosts as they were when it started. An edit reaches the repo's next session.
- A verify run does not get them. The table's `verify_allow` is its own list
  ([Verifying imported branches](verify.md#verifying-imported-branches)).

## Documentation hosts (`allow_presets`)

`allow_presets = ["docs"]` in a `[repo."PATH"]` table lets that repo's `dev` sessions read the documentation hosts below.
It is off by default and has no global form. No reload is needed, as for [`allow_dev`](#hosts-for-one-repo).

```toml
[repo."/abs/path/to/repo"]
allow_presets = ["docs"]
```

The proxy cannot see the method or the path of a request inside TLS. So a host is on the list only when its operator's
published configuration shows two things: it takes no uploads, and it serves nothing its users wrote. Checked on
2026-12-28, by reading that configuration and with `GET` requests that carried no credentials:

| Host | How it was checked |
|---|---|
| `doc.rust-lang.org` | [`rust-lang/simpleinfra`](https://github.com/rust-lang/simpleinfra), `terragrunt/modules/release-distribution/cloudfront-doc.tf`: the CloudFront distribution accepts `GET`, `HEAD` and `OPTIONS` alone, over the bucket Rust's releases are published to. The host's answers name CloudFront and S3. |
| `docs.python.org` | [`python/psf-salt`](https://github.com/python/psf-salt), `salt/docs/config/nginx.docs-backend.conf`: nginx serves one directory of static files and has no handler that takes an upload. The documentation is built from CPython's own source. |

These documentation hosts are left out:

| Host | Why |
|---|---|
| `docs.rs`, `hexdocs.pm` | They show the documentation of every published package, which anyone can publish. |
| `pkg.go.dev` | It shows every public module's text. It also passes `POST /play/share` on to the Go playground, which stores the program sent ([`golang/pkgsite`](https://github.com/golang/pkgsite), `internal/frontend`). |
| `developer.mozilla.org` | Its playground stores what a signed-in user saves and serves it by address ([`mdn/rumba`](https://github.com/mdn/rumba), `src/api/play.rs`). |

A host left out can still be listed in `allow_dev`.

## Checking a host

`emu policy check [--json] HOST [--net llm|dev] [--tool TOOL] [--repo PATH]` reports, without a session, whether each
tool's sessions on each profile (or the profile and tool named) reach HOST. It also names the entry that decides it: the
`proxy/allow-*.txt` entry, the `allow_*` entry of `policy.toml`, or none. It uses the same matching as the proxy, and
`dev` includes everything `llm` allows. A line for a tool's provider API host adds
`with a held key only through the key forwarder`, and one for a host that a held key takes away adds
`denied with a held key`.

- `--tool` takes `claude`, `codex`, `gemini`, `omp` or `shell`. Without it, every tool is checked; without `--net`,
  both profiles.
- With `--repo`, the check is for that repo's sessions and its table's `allow_llm`, `allow_dev` and
  `allow_presets` count too (on both routes). Such a line names the key as the source: `[repo."PATH"] allow_dev`,
  `allow_llm`, or `allow_presets "docs"` for a preset's host.
- Without `--net` and `--tool`, a last line reports the `mcp` listener, which only the MCP gateways and the host use.
  HOST is allowed there when the `url` of a `[mcp_server]` table in `policy.toml` names it.
- `--json` prints one object instead of the lines: `{"host", "results": [{"profile", "tool", "allowed", "source",
  "entry", "forwarder_only", "held_key_forwarder_only", "held_key_denied", "detail"}]}`, one result for each
  line of the text, in the same order. The `mcp` result has tool `""`.
- A denied host is an answer, not a failure: the exit status is 0 either way, 1 for a failure and 2 for a usage error.

Output from emu v0.6.2-0.20261228204739-7c3df22e6239+dirty, with no `policy.toml`:

```text
$ emu policy check github.com
llm  claude denied   no entry in the llm allowlists of claude sessions
llm  codex  denied   no entry in the llm allowlists of codex sessions
llm  gemini denied   no entry in the llm allowlists of gemini sessions
llm  omp    denied   no entry in the llm allowlists of omp sessions
llm  shell  denied   no entry in the llm allowlists of shell sessions
dev  claude denied   no entry in the dev allowlists of claude sessions; dev reads GitHub through emu's registry proxy, which forwards no push
dev  codex  denied   no entry in the dev allowlists of codex sessions; dev reads GitHub through emu's registry proxy, which forwards no push
dev  gemini denied   no entry in the dev allowlists of gemini sessions; dev reads GitHub through emu's registry proxy, which forwards no push
dev  omp    denied   no entry in the dev allowlists of omp sessions; dev reads GitHub through emu's registry proxy, which forwards no push
dev  shell  denied   no entry in the dev allowlists of shell sessions; dev reads GitHub through emu's registry proxy, which forwards no push
mcp  -      denied   no [mcp_server] url names it
```

`emu denied --allow HOST [--net llm|dev] [--repo PATH]` adds HOST to `allow_dev` (default) or `allow_llm` after a
`[y/N]` confirmation. With `--repo` it adds HOST to the table of the repo at PATH, or of its main checkout when PATH is
a linked worktree without a table of its own. When that repo has no table, emu creates one at the end of the file. It
keeps the rest of `policy.toml` (comments, other keys) as written.

- It refuses a host every session of that profile already reaches (with `--repo`, the repo's table included). A host on
  one vendor's list only can still be added, for every tool.
- With `--repo` it also refuses the registry hosts above. Without `--repo` it warns about them before the question.
- Without a terminal or with `--no-input` it refuses, naming `emu policy check HOST --net NET` (with `--repo PATH`).
- `--yes` skips the question but is a security override: it too needs a terminal on stdin and stdout, unless the global
  `unattended_overrides` names `allow` ([Unattended use](../guides/unattended-use.md)).

Sessions already running are unaffected. For a global host, `emu reload` makes the proxy serve it to new container and
macOS sessions. A repo's host needs no reload.

`emu policy check` and `emu policy show` compare the running proxy's `emu.proxy.digest` label with the digest the
current policy renders, without writing the files. After a global `allow_dev` or `allow_llm` edit the proxy serves the
older allowlist until `emu reload`, and they warn on stderr, naming `emu reload`, after their output (so `--json` stays
whole). Nothing is printed when the proxy is not running or serves the current files. A repo table's hosts are not part
of the digest.

## Go modules

A `dev` session gets `GOPROXY=http://emu-goproxy:3150,direct` (on the macOS VM route `http://127.0.0.1:3131,direct`,
through its tunnel), emu's own Go module proxy, unless the repo's policy `env` sets `GOPROXY`.

The reason: `proxy.golang.org` redirects every module download to a signed URL on `storage.googleapis.com`. That host
would also take a session's uploads, because Squid sees only the host of an HTTPS tunnel. So the shared `emu-goproxy`
container fetches from `proxy.golang.org`, follows that redirect itself, and serves the checksum database
(`sum.golang.org`, the default `GOSUMDB`) through its `/sumdb/`. None of the three hosts is on a session's list. The
container reaches them only through Squid's `goproxy` listener (container port 3151, list `allow-goproxy.txt`), which
serves the container's own network and no session.

The container answers GET and HEAD for the module proxy protocol's paths only (anything else is 405 or 404). It logs
each request's client address, method, path and status (`docker logs emu-goproxy`). It caches each complete version's
`.info`, `.mod` and `.zip` in `$EMU_STATE/gomod`, least recently used first: a write that takes the cache past 10 GiB
prunes it to 9 GiB, and `emu gc --delete` prunes it to 10 GiB. An `.info` for a branch or a short version (`@main`,
`@v1.2`) is passed through to the upstream each time and not cached.

Private modules (`GOPRIVATE`, `GONOPROXY`) never reach it, as the go command fetches them directly. A module the public
proxy lacks falls back to `direct` too. Either way that is git, and so GitHub only, through the proxy's [GitHub
route](#github). `GOPROXY=direct` in a session works the same way. An `llm` session gets no `GOPROXY` and cannot reach
the container, unless its repo sets [`llm_registry`](#registries-for-llm-sessions).

## npm, PyPI and crates.io

The same `emu-goproxy` container serves npm, PyPI and crates.io read-only. Their hosts (`registry.npmjs.org`,
`registry.yarnpkg.com`, `pypi.org`, `files.pythonhosted.org`, `crates.io`, `index.crates.io`, `static.crates.io`) are
not on `allow-dev.txt`, so a `dev` session can install but never publish.

A `dev` session gets these settings, where `<proxy>` is `http://emu-goproxy:3150` (macOS VM: `http://127.0.0.1:3131`).
The repo's policy `env` overrides any of them.

| Client | Setting |
|---|---|
| npm, pnpm 10 and earlier | `npm_config_registry=<proxy>/npm/`, `npm_config_audit=false` |
| pnpm 11 | `pnpm_config_registry` |
| yarn 2+ | `YARN_NPM_REGISTRY_SERVER`, `YARN_UNSAFE_HTTP_WHITELIST` |
| bun | `BUN_CONFIG_REGISTRY` |
| pip | `PIP_INDEX_URL=<proxy>/pypi/simple/`, `PIP_TRUSTED_HOST` |
| uv | `UV_DEFAULT_INDEX` |
| mix, rebar3 | `HEX_MIRROR=<proxy>/hex` |
| Maven, Gradle, Bundler, gem, NuGet | `EMU_REGISTRY_URL=<proxy>`, which the settings files of the image extension read ([Maven, RubyGems and NuGet](#maven-rubygems-and-nuget)) |
| `./mvnw` | `MVNW_REPOURL=<proxy>/maven/central` |
| cargo | source replacement `crates-io` → `sparse+<proxy>/crates/` in `/.cargo/config.toml` in the image and `/Users/.cargo/config.toml` in the macOS golden (an older golden needs provisioning again). A repo's own `.cargo/config.toml` wins. |

The proxy serves GET and HEAD only, for:

- an npm packument (`/npm/NAME`, scoped as `@scope/name` or `@scope%2fname`) and tarball (`/npm/NAME/-/FILE.tgz`).
- a PyPI project page (`/pypi/simple/PROJECT/`, HTML or JSON) and file (`/pypi/files/packages/...`).
- cargo's sparse index (`/crates/config.json`, the index files, `/crates/dl/NAME/VERSION/download`).

Index documents pass through uncached, with their package URLs rewritten to the proxy. Packages are cached in the Go
proxy's cache (`$EMU_STATE/gomod`, the same 10 GiB bound), with names escaped so case never collides. Search, audit,
login, publish, yank and the PyPI root index are not served.

**Hex and rustup.** The proxy also serves, GET and HEAD only:

- Hex at `/hex/`, as `HEX_MIRROR` expects:
  - `names`, `versions`, `packages/NAME`, `keys/intermediate` and `keys/signing` pass through uncached from
    `repo.hex.pm`;
  - `tarballs/NAME-VERSION.tar` is cached;
  - under `installs/`, the lists and files of `mix local.hex` and `mix local.rebar` pass through from `builds.hex.pm`.
- rustup's dist server at `/rustup/`, as `RUSTUP_DIST_SERVER` expects: `/rustup/dist/channel-rust-CHANNEL.toml` (and
  its `.sha256` and `.asc`) pass through uncached, and every file under a release date, `/rustup/dist/YYYY-MM-DD/FILE`,
  is cached.

It passes the bytes unchanged, with the header Hex checks a resource's age by. So Hex still checks the registry's
signature and each tarball's checksum, mix the hash of what it installs, and rustup its hashes.

Every session and run that has the registry proxy gets `HEX_MIRROR`. `hex.pm` takes uploads, so neither it nor its
download hosts are on `allow-dev.txt`. A `dev` session reaches `static.rust-lang.org` directly, as it takes no uploads.
A verify run, the command of a session's `emu-verify` (see
[Verifying imported branches](verify.md#verifying-imported-branches)) and an `llm` session with
[`llm_registry`](#registries-for-llm-sessions) also get `RUSTUP_DIST_SERVER`.

What does not work with Hex in a session:

- **Private organizations.** Their packages (`organization: "acme"`) are not served, and no login reaches `hex.pm`. They
  stay out until a [`[credential]`](logging-in.md#host-credentials-credential) covers them, which has not been
  set up or tested. Until then vendor them.
- Whatever asks Hex's API: `mix hex.publish`, `mix hex.user`, `mix hex.info`, `mix hex.search`.
- `mix hex.docs fetch`.
- `mix local.hex` as it is. The Linux image's Hex is in `/opt/mix`, which the session cannot write. To install another
  version, first run `export MIX_ARCHIVES="$HOME/.mix/archives"`, and keep it set for later `mix` commands.

**Lockfiles.** npm's `package-lock.json` keeps `registry.npmjs.org` URLs, and pnpm's lockfile and Cargo.lock name no
proxy. uv has no mirror setting, so it rewrites `uv.lock` to the proxy's URLs. The git of a session with the registry
proxy therefore sets
`core.attributesFile=/etc/emu-registry.gitattributes` (via `GIT_CONFIG_COUNT`/`KEY`/`VALUE`) with a clean filter that
maps the URLs back to PyPI's on `git add`. The commit holds PyPI's lock while the work tree holds the proxy's, and
`git status` may list `uv.lock` as modified until it is added. `emu import`'s secret scan has the rule
`emu-registry-proxy-url`, which stops an import whose commits hold either route's proxy URL, or a credential's address
at the key forwarder. gitleaks skips `package-lock.json`, `pnpm-lock.yaml` and `yarn.lock`, so a URL there passes.

**Limits.**

- A lockfile that pins another host's URL (yarn 1's `registry.yarnpkg.com`) fails until it is re-locked against the
  proxy.
- The proxy sends no token. A private npm or Python registry needs a
  [`[credential]`](logging-in.md#private-npm-and-python-registries-kind--npm-kind--pypi) of its kind, and a private git
  dependency a [git one](logging-in.md#private-git-repositories-kind--git). Other private registries are not supported.
- poetry and other tools that ignore these settings need their own configuration.

**Load.** The proxy bounds what one session can make it do:

- Requests for one uncached file share a single fetch.
- At most 8 downloads and index rewrites run at once. A ninth waits up to 30 s for a slot, then gets 503.
- A client that reads nothing of an index for 20 s loses the connection, and its slot is free again.
- Index documents stream through the rewrite instead of being held in memory.
- A download counts against the 10 GiB cache cap while it is still a temporary file. A download that would pass the
  cap is refused with 502, and its temporary file is removed.

## Maven, RubyGems and NuGet

The base image has no JDK, Ruby or .NET. The [image extension](images.md#image-extensions) templates `java`, `ruby` and
`dotnet` add them, with settings that take the packages from the same `emu-goproxy` container. It serves, GET and HEAD
only:

| Registry | Path below `<proxy>` | Passed through, uncached | Cached |
|---|---|---|---|
| Maven Central (`repo.maven.apache.org`) | `/maven/central/` | an artifact's `maven-metadata.xml` and its checksums | the files of a released version |
| Gradle plugin portal (`plugins.gradle.org`) | `/maven/gradle-plugins/` | the same | the same |
| RubyGems (`rubygems.org`) | `/rubygems/` | the compact index (`versions`, `names`, `info/NAME`) and the `specs.4.8.gz` lists | gems and their specifications |
| NuGet (`api.nuget.org`) | `/nuget/v3/index.json` | version lists, registration pages and known vulnerabilities | `.nupkg` and `.nuspec` files |

The bounds are those of the other registries ([Load](#npm-pypi-and-cratesio)). The portal redirects some files to
`plugins-artifacts.gradle.org` or Maven Central, and the proxy follows these redirects itself.

**How each client gets there.**

| Client | Setting in the template |
|---|---|
| Maven 3.9 and later, also the one `./mvnw` downloads | `MAVEN_ARGS=-gs /etc/emu-maven-settings.xml`: a mirror of `central` |
| Gradle | an init script in the image's Gradle: it points `mavenCentral()`, `gradlePluginPortal()` and their addresses at the proxy |
| Bundler, gem | `rubygems/defaults/operating_system.rb`: Bundler's mirror of `https://rubygems.org`, and gem's default source. `Gemfile.lock` keeps `https://rubygems.org/` |
| `dotnet restore`, `build`, `test`, `add package` | `RestoreConfigFile=/etc/emu-nuget.config`, whose one source is the proxy |

**Publishing fails.** The proxy answers `mvn deploy`, `gem push --host` and any other upload with 405. The NuGet service
index names no address to push to. The registries' own hosts are on no session's list.

**Limits.**

- **`./gradlew`** fails: it downloads Gradle from `services.gradle.org`, and no setting moves that. Run `gradle`, with
  `GRADLE_VERSION` in the extension's `pins` set to the wrapper's version.
- **`mvn wrapper:wrapper`** in a session writes the proxy's address into `maven-wrapper.properties`. The import's secret
  scan stops such a commit.
- **Another Maven repository** (`repo.spring.io`, a company's) needs its host in `allow_dev`. Java ignores
  `HTTPS_PROXY`, so also pass `-Dhttps.proxyHost` and `-Dhttps.proxyPort` with the host and port of that variable to
  `mvn` or `gradle`.
- **Another NuGet source** in the repo's `nuget.config` is not read by a restore: it asks nuget.org for a private
  package's name too. `RestoreConfigFile = ""` in the policy's `[repo.env]` table makes a restore read the repo's file
  again, and then it does not reach nuget.org.
- **`dotnet tool install` and `restore`** ignore `RestoreConfigFile`: add `--configfile "$RestoreConfigFile"`. An
  MSBuild SDK that `global.json` or a project names by version is asked of nuget.org directly, and fails.
- Snapshots, Android's `google()` repository and NuGet searches are not served.

## GitHub

The same `emu-goproxy` container serves GitHub to `dev` sessions, read-only. GitHub's hosts are not on `allow-dev.txt`,
so a session can fetch from GitHub but not push to it. It serves, under `<proxy>/github/OWNER/REPO/`, the paths
`github.com` has:

| What | Path below the repository |
|---|---|
| git clone and fetch | `info/refs?service=git-upload-pack` and `git-upload-pack`, with or without `.git` |
| archives | `archive/...`, `tarball/REF`, `zipball/REF` |
| raw files | `raw/REF/PATH` |
| release assets | `releases/download/TAG/FILE`, `releases/latest/download/FILE` |
| Git LFS objects | git-lfs's download requests |

Everything else is refused: `git-receive-pack`, which a push needs, the API, issue and release pages, a query, and any
other method. The refusal says that dev reads GitHub only.

- **Anonymous.** The proxy sends none of the client's credentials, cookies or trailers, so a token a session finds has
  no use here. A private repository needs a git [`[credential]`](logging-in.md#private-git-repositories-kind--git). It
  wins over this route for the paths it declares.
- **Redirects.** GitHub answers a download with a redirect to another host. The proxy follows it itself, to
  `codeload.github.com`, `raw.githubusercontent.com`, `objects.githubusercontent.com`,
  `release-assets.githubusercontent.com` and `media.githubusercontent.com` only. LFS objects come from
  `github-cloud.githubusercontent.com` or `github-cloud.s3.amazonaws.com`.
- **Bounds.** A git request is at most 4 MiB. At most 16 git fetches and 8 downloads run at once for all sessions.
  Another waits up to 30 s, then gets 503. A client that reads nothing for 20 s loses the connection. A download is at
  most 2 GiB. LFS objects are checked against their hash and cached; nothing else of GitHub is. git-lfs's request for its
  objects' addresses is at most 128 KiB and takes no download slot.
- **Who has it.** `dev` sessions and [`emu vm open`](../apple.md#opening-a-vm-by-hand). A verify run and an `llm`
  session with [`llm_registry`](#registries-for-llm-sessions) reach the same container and are refused with 403. A
  golden's provisioning has the registries only.

**What works in a `dev` session.** The repo's policy `env` can replace the variables.

| Client | How it gets there |
|---|---|
| git, and what runs it: Go's `direct`, mix, pip, uv, SwiftPM | `url.<proxy>/github/.insteadOf` for `https://github.com/`, `ssh://git@github.com/` and `git@github.com:`, in `GIT_CONFIG_*` |
| git-lfs, in a clone made in the session | the same settings |
| npm and pnpm git dependencies | the same settings: they try `codeload.github.com` first, are refused, and clone |
| cargo git dependencies | the same settings, with `CARGO_NET_GIT_FETCH_WITH_CLI=true` |
| `uv python install` | `UV_PYTHON_INSTALL_MIRROR` |
| mise's `http:` tools on `github.com` and `raw.githubusercontent.com` | `MISE_URL_REPLACEMENTS` |
| a download you write out | `$EMU_GITHUB_URL` in place of `https://github.com`: `curl -fLO "$EMU_GITHUB_URL/OWNER/REPO/releases/download/TAG/FILE"` |

**What is refused.** A tool that opens a connection to a GitHub host itself gets 403 on CONNECT, whatever it wants to
read:

- `curl`, `wget` and install scripts with a `https://github.com/` or `https://raw.githubusercontent.com/` address
  written in them;
- SwiftPM binary targets, CocoaPods `:http` sources and Carthage binaries on GitHub releases;
- npm packages whose install script downloads a prebuilt binary from GitHub, and a dependency given as a
  `https://github.com/.../archive/...` or release URL;
- a git address with a user name or token in it (`https://TOKEN@github.com/...`), which git does not rewrite;
- a container the session's own Docker engine runs, which has none of the settings above.

`api.github.com` is refused too, so tools that ask it for the latest release, mise's GitHub and aqua backends among
them, fail. `emu denied` shows these requests and says how `dev` reads GitHub. For a tool you need, list `github.com`
and the download host in the repo's `allow_dev`, which also allows a push.

## Registries for llm sessions

`llm_registry = true` in a `[repo]` table lets that repo's `llm` sessions and tasks reach the registry proxy. It is off
by default and has no global form.

```toml
[repo."/Users/me/src/app"]
llm_registry = true
```

- **What it gives.** Go modules, npm, PyPI, crates.io, Hex, rustup, Maven, RubyGems and NuGet, read-only, with the
  settings of the sections above. `GOPROXY` has no `direct`, since an `llm` session has no GitHub to fall back to.
  Private Hex organizations fail.
- **What stays closed.** GitHub and the proxy's [GitHub route](#github), every registry's own host and the hosts on
  `allow-dev.txt` are refused as before. Dependencies fetched by git fail. These
  sessions have no [image route](#container-images).
- **The channel it opens.** The session chooses the package names and versions it asks for, and the requests reach the
  upstream registries. An injected agent can encode data in them. A Go module path also names a host, and the public Go
  proxy asks that host for a module it does not hold
  ([What the allowlist does not stop](../security.md#what-the-allowlist-does-not-stop)).
- **What tells you.** The start banner has a line about it. The start self-check expects the proxy to answer and
  `github.com` to be refused.
- **Trackers.** The public-tracker rule still counts such a session as `llm`
  ([Tracker](github-outbox.md#the-tracker-and-the-hosts-gh)).

## Container images

In the proxy VM, the same `emu-goproxy` program serves container images read-only, for a Docker daemon's
`registry-mirrors`, on a listener of its own (container port 3248) whose root is the registry API's `/v2/`, since a
mirror takes no path. The port is published on the proxy VM's loopback only. A Linux VM session or verify run with
Docker on `dev` uses it as its engine's registry mirror ([Linux VM route](linux-vm-route.md#linux-vm-route)). On a Linux
host, whose sessions run in containers, nothing listens on the port.

- Two registries: Docker Hub and `ghcr.io`. A client names the registry in the `ns` query, as containerd does for a
  mirror. Without one it is Docker Hub, and any other name is 404. The session's engine is set up for both.
- GET and HEAD only, for `/v2/`, `/v2/NAME/manifests/TAG`, `/v2/NAME/manifests/DIGEST`, `/v2/NAME/blobs/DIGEST` and
  `/v2/NAME/referrers/DIGEST`.
  NAME, TAG and DIGEST (`sha256` or `sha512`) follow the distribution specification's grammar. Any other method is 405
  and any other path 404, so push, the catalog, tag lists and logins fail.
- Public images only, anonymously. The proxy itself gets a pull-only token per repository, from `auth.docker.io` or
  `ghcr.io/token`, and keeps it until it expires. It sends nothing of the client's request upstream, credentials included. A missing or
  private repository is 404.
- Manifests and blobs named by digest are cached under `$EMU_STATE/gomod/oci/` (the same 10 GiB bound), filed by
  digest, and stored only once their bytes match it. A tag passes through uncached: a GET is served only when its bytes
  match the digest the registry names, and a HEAD is the registry's HEAD. A HEAD of an uncached blob is the registry's
  HEAD too, so it downloads nothing.
- Referrers are the signatures and attestations a registry lists for an image. The list passes through uncached. Where
  the registry answers 404, as `ghcr.io` does for every image, the route answers with an empty list.
- A manifest is at most 4 MiB and a blob at most 2 GiB. An answer over its bound, a manifest that is not an OCI or
  Docker schema 2 index or manifest, or content that does not match its digest is 502 and never cached.
- Downloads share the 8 slots above. Each request is logged as for the other routes.

The registries' hosts (listed in [Hosts for one repo](#hosts-for-one-repo), where they are refused) are on
`allow-goproxy.txt` and on no session's list. A push goes to the registry's own host and is refused there. An image of
any other registry is not served: an engine sends its pull to
the registry itself, through its own proxy, where the session's list refuses it.

## Reading the proxy log

`emu denied --json` and `emu allowed --json` print a JSON array with one object per logged request, `[]` when the log
has no match:

`{"time", "client", "result", "status", "bytes", "method", "url", "untrusted", "session", "vm_background"}`

- `time` is RFC 3339.
- `result` is squid's `TCP_DENIED` or `TCP_TUNNEL`, and `status` the HTTP status it logged.
- `untrusted` is always true: the URL is what a session asked for.
- `session` is the session that had the client address then, from the session record (`""` when none did; see
  [Session record and quarantine](session-record.md)).
- `vm_background` is `true` for the macOS VM route's background traffic (below). It is always `false` in
  `emu allowed`.

The text mode prints the same entries as time, client, session (`-` when unknown, `vm-background` for the background
traffic), result and url. The time is `HH:MM:SS` for requests of today and `YYYY-MM-DD HH:MM:SS` for earlier days.

Squid's access.log is rotated (`squid -k rotate`) to a single `access.log.0` once it is above 8 MiB. The proxy
container's health check looks at the size every 5 s, so the two files hold about 16 MiB plus what Squid writes between
two checks. `emu denied` and `emu allowed` read `access.log.0` and then `access.log`, so recent entries survive a
rotation. They read the logs of the proxy VM's two Squids the same way, over its admin's ssh, and print the entries of
both in time order ([The proxy VM](linux-vm-route.md#the-proxy-vm)). Each Squid rotates its own log.

`emu denied [--session NAME] [--repo PATH] [--all] [N]` shows the last N denied requests that pass its filters. The
filters apply before the cut.

- `--session NAME` keeps the requests of that session id (the one in the `emu denied` session column and in
  `emu log --json`).
- `--repo PATH` keeps those of the sessions the record lists for that repo (the `start` lines' `slug`).
- Both together keep the sessions that match both.

Attribution of requests from the macOS VM route:

- A request that no VM session in the record covers ([Reading the record](session-record.md#reading-the-record)) is
  background traffic, such as the guest's own to Apple services (`sylvan.apple.com`). It is shown as `vm-background`.
- `emu denied` leaves it out unless `--all`, saying on stderr how many it left out. A `--session` or `--repo` filter
  never includes it.
- While a macOS session runs, requests from the VM route are attributed to it, background ones included.
- With two macOS sessions running at once, each request goes to the session whose VM slot (the `start` line's `vm_slot`)
  owns the listener it came in on. A request logged without a listener port, or on the `keys` or `mcp` listener, goes to
  the macOS session that started last.

Requests the Go module proxy makes for a session reach Squid from the goproxy network, so no session covers that
address. They appear in `emu denied` with an empty session column, and no `--session` or `--repo` filter keeps them.

## Reloading the proxy

`emu up` starts the egress proxy and the Go module proxy, and builds the missing Go module proxy, key forwarder and MCP
gateway images ([Building images](images.md#building-images-emu-build)). On macOS it starts the instance's proxy VM
instead ([The proxy VM](linux-vm-route.md#the-proxy-vm)), which stops again after 10 minutes without a session.
`emu reload` applies an edit of the global `allow_dev` or `allow_llm`. A `[repo]` table's hosts need no reload.

`emu up`, `emu run` and `emu reload` render `squid.conf` and the allowlists into `$EMU_STATE/proxy/` (default
`~/.local/state/emu/proxy/`), which `compose.yaml` mounts. `squid-1.conf` and `squid-2.conf` beside them are for the
proxy VM's two Squids. They differ from `squid.conf` in their listeners alone. The allowlists are the shipped vendor, dev and Swift lists,
`allow-llm-extra.txt` holding `allow_llm`, `allow-dev.txt` with `allow_dev` merged in, `allow-keys.txt`,
`allow-goproxy.txt`, and `allow-mcp.txt` holding the hosts of the `[mcp_server]` urls.

The proxy container carries the digest of those files as its `emu.proxy.digest` label. `emu run` and `emu up` compare it
with the digest of the files they just rendered. When they differ (a global allowlist edit, an emu that changes
`squid.conf.in`):

| State | Result |
|---|---|
| No session network exists | The proxy is recreated. |
| Container sessions are live | No restart, since it would reset their open connections and cut their network until the proxy is rejoined. The new session is refused with `the proxy is running an older allowlist; emu reload restarts it (live sessions: N)`. |

A running VM session's tunnel reaches a restarted proxy VM again by itself.

`emu reload` always recreates the proxy and the Go module proxy, and warns about live sessions. It then rejoins them to
every live container session's and running verify's networks. A running session's network is back once `emu reload`
returns, and it then reaches the hosts of the new allowlist.

`emu down` stops both containers and drops live sessions' network until `emu up` (or the next `emu run`) starts the
proxy again, which rejoins it the same way.

`emu down` also stops the instance's proxy VM, which the Linux VM route uses instead of these containers
([Linux VM route](linux-vm-route.md#linux-vm-route)). The proxy VM stays down, running Linux VM sessions without egress,
until the next `emu run` or `emu up`. The watches of running sessions do not start it again. `emu reload` stops it too.
Since the proxy VM renders its files at each boot, a running session boots it again at once with the new policy, and
otherwise the next session does.

Only one emu process of an instance brings the proxy up or down at a time. A second one prints
`emu: another emu is starting or replacing the proxy; waiting for it`, waits, then checks the proxy again. The lock
(`$EMU_TMP/locks/proxy-up`) stays held until a running `docker compose` ends, even if its emu is killed.

Removing a host from `allow_dev` takes effect for new sessions. `emu policy check` answers from the files on disk.

On macOS the same holds for the proxy VM, which reads the allowlists when it boots. Before a session, verify run, build
or golden provisioning starts, and at `emu up`, emu compares the files it booted with to those the policy renders now.
When they differ:

- if no other emu process uses the proxy VM, emu restarts it and the start goes on.
- otherwise the start is refused with
  `the proxy VM is running an older allowlist and another emu process uses it; emu reload restarts it`, and the running
  sessions are left alone.

`emu policy check`, `emu policy show` and `emu doctor --task` warn about an older proxy VM as they do about an older
proxy container.

The Go module proxy container (`emu-goproxy`) starts with the proxy. When emu's build of it changed, `emu run` and
`emu up` replace it if no session is live. Otherwise they keep the older one, which live dev sessions are attached to,
with a note naming `emu reload`.

A live session, for these checks, is a container session's network that the sweep would not remove (a network whose
deadline cannot be read counts), a running macOS VM session, or a macOS VM booted by `emu vm golden provision`,
`emu vm doctor` or a VM-route verify run. A network left by a killed `emu run` stops counting once it is past its
deadline and holds only emu's own containers.

### Per-session hosts

A repo table's `allow_dev`, `allow_llm` and `allow_presets` ([Hosts for one repo](#hosts-for-one-repo)) need no digest
change and no restart. emu writes a rule per live session, keyed to a container session's subnet or a macOS VM slot's
listeners, and a host list of its own, under `$EMU_STATE/proxy/sessions/`. `squid.conf` includes them after the held-key
refusals.

`emu run` changes them once the session's network exists and before its container starts, or once a VM session's clone
has booted and before its tunnel opens, and again when the session ends. It then runs `squid -k parse` and
`squid -k reconfigure` once the proxy container sees every file as written (checked by SHA-256, for up to 15 s, since a
bind mount can lag). The proxy is not recreated.

- If the files do not show within 15 s, or the reconfigure fails, `sessions.conf` and the host lists are put back and
  the session is refused. A start also rewrites and reconfigures when a file on disk differs from the state (a list a
  killed `emu run` left half written), so a slot's list never carries another repo's hosts into the next reconfigure.
- A container session whose `emu run` was killed keeps its rule until a new session takes an overlapping subnet. That
  session's start removes the rule before its container runs, so it never inherits another repo's hosts.
- A VM session writes its slot's lease before its rule and removes it after the rule is gone. A killed `emu run` leaves
  both. The slot's next session replaces or removes the rule before its tunnel opens; `emu vm golden provision` removes
  it before its own tunnel to the slot's listeners. `emu reap` removes the rule and lease of a slot no emu VM holds.
- [`emu vm open`](../apple.md#opening-a-vm-by-hand) gives its `--allow-host` hosts to its VM slot the same way, and
  drops them when its VM ends.
- Open risk: a reconfigure must leave live sessions' tunnels open. Squid's reconfigure is meant to keep established
  connections, and an integration test checks it, but it has not been run yet. Squid also closes and reopens its
  listening ports during a reconfigure, so a new connection made at that moment may be refused once.

## Session subnets

Each session network is a /28 from a per-profile pool, by default `172.30.64.0/18` (`llm`) and `172.30.128.0/18`
(`dev`). Each pool is split into sixteen equal slices:

| Slice | Holds |
|---|---|
| One per tool and key state | That class's session networks: claude, claude with a held key, codex, codex held, gemini, gemini held, omp with the ChatGPT login, omp with an Anthropic key and the ChatGPT login, and shell. omp with an Anthropic key alone shares claude's held slice. |
| Last | The key forwarders' networks. |
| Second-to-last (dev) | The Go module proxy's own network (`emu-goproxy-net`, its first /28: `172.30.184.0/28` by default). Squid serves it the `goproxy` listener only. |
| Third-to-last (dev, `172.30.180.0/22`) | Each verify run's network ([Verifying imported branches](verify.md#verifying-imported-branches)). Squid is on one only for a run with `verify_allow` hosts, and serves the slice its `dev` listener alone, with no host but the run's own. |

The other slices are unused. Squid serves each slice its own hosts. A third pool, `172.30.192.0/18` by default, holds
the MCP gateways' egress networks ([MCP servers in a session](mcp-servers.md)); Squid serves it the `mcp` listener only.

If those ranges clash with your VPN or Docker networks, set `EMU_NET_POOL_LLM` / `EMU_NET_POOL_DEV` /
`EMU_NET_POOL_MCP` to an aligned private IPv4 CIDR between /16 and /24, then run `emu reload`. Smaller pools are
refused, and no two may overlap. After changing `EMU_NET_POOL_DEV`, which moves the Go module proxy's network, run
`emu down` and `emu up` instead. The ACLs (access rules) in the rendered `squid.conf` come from the pools.

`emu run` skips slots that overlap an existing Docker network. Sessions already running keep their old subnets and lose
proxy access after the pools change.

## Published ports

On a Linux host, whose sessions run in containers, the proxy publishes these ports on `127.0.0.1`:

| Port | Listener |
|---|---|
| 3131 | `mcp`: the egress of the host's own MCP client in `emu mcp tools` and `emu mcp file`. MCP gateways use it over their own networks. Its allowlist is `allow-mcp.txt`, and no session and no key forwarder may use it. |
| 3150 | The Go module proxy, in the container `emu-goproxy`. |

`EMU_PORT_BASE=N` moves them all by N-3128 (N from 1024 to 65513). A named instance (`EMU_INSTANCE`) must set it, and
the pools, clear of the default instance's (3128-3150).

## The proxy VM's ports

On macOS the [proxy VM](linux-vm-route.md#the-proxy-vm) has those listeners at the same ports, `keys` (3130, the key
forwarders' egress, which no session may use), and one for each VM slot, profile and class. All of them are on the VM's
own loopback, and none is a port of your Mac: `emu mcp tools` and `emu mcp file` reach `mcp` through a private socket
that lasts as long as the command. `EMU_PORT_BASE` does not move them, and no named instance has to keep clear of them.

| Ports | Listener |
|---|---|
| 3132-3149 | VM slot 0, one listener per profile and class (`vm0-llm-claude` 3132, `vm0-llm-claude-held` 3133, ... `vm0-llm-omp-codex` 3138, `vm0-llm-omp-claude-codex` 3139, `vm0-llm-shell` 3140, `vm0-dev-claude` 3141, ... `vm0-dev-shell` 3149). |
| 3152-3169 | VM slot 1 (`vm1-llm-claude` 3152, ... `vm1-dev-shell` 3169). |
| 3170, 3171 | `vm0-verify`, `vm1-verify`: a macOS VM verify run with `verify_allow` reaches its slot's, which allows those hosts alone. |
| 3172-3247 | The Linux VM route's first four slots (VM slots 2 to 5), each with 18 `vmN-<profile>-<tool>` listeners and then `vmN-verify`. Their dev listeners serve what a container's dev profile reaches, without the Swift list. |
| 3248 | `emu-goproxy`'s image route ([Container images](#container-images)). |
| 3249 | `emu-goproxy` with [GitHub](#github). |
| 3250-3325 | The Linux VM route's other four slots (VM slots 6 to 9), on the [second Squid](linux-vm-route.md#the-proxy-vm). |

A session's tunnel reaches the listener for its slot, profile, tool and key state. At most two macOS VMs run at once,
counting sessions, verify runs and [`emu vm open`](../apple.md#opening-a-vm-by-hand), which uses its slot's `dev`
`shell` listener. `emu vm open` is no session in the record, so `emu denied` counts its requests as background ones and
shows them with `--all`.

A session's tunnel that has the registry proxy forwards its guest port 3131 to `emu-goproxy`: a `dev` session's to 3249,
and that of a verify run, an `llm` session or golden provisioning to 3150.
