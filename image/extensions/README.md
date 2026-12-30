# Image extensions

A repo that needs Debian packages alone lists them in the policy key `apt`, and emu writes the extension.

Some repos need other tools the base image doesn't have. An image extension adds them. It is a Dockerfile built on top
of your local `emu:latest`.

The host's policy file picks the extension for a repo; the repo itself never does. Every other repo keeps using the
same base image.

This directory holds templates. None is enabled or built by default.

## Using one

```sh
mkdir -p ~/.config/emu/images
cp -R <emu assets>/image/extensions/web-test ~/.config/emu/images/web-test   # the error of emu build NAME names the path
$EDITOR ~/.config/emu/images/web-test/pins          # match the repo's own pins
emu build base web-test                             # the base image, then emu-web-test:latest
emu build refresh                                   # later: rebuilds whatever is out of date, web-test included
```

Then in `~/.config/emu/policy.toml`:

```toml
[repo."/abs/path/to/repo"]
image = "web-test"
```

`emu run` on that repo now starts its container sessions from `emu-web-test:latest`. The helper containers (seed,
sync, export, status, clean) keep using `emu:latest`. `emu policy show` and `emu ls` name the image a repo's sessions
run.

## What emu checks

An extension is a directory `~/.config/emu/images/NAME/` (`$EMU_CONFIG/images/NAME/`). NAME is lowercase letters and
digits in dash-separated words. The directory holds two files.

**`Dockerfile`:**

- It declares `ARG BASE` (no default) before the first `FROM`.
- Its final stage is `FROM ${BASE}`.
- Earlier stages may start from `${BASE}`, an earlier stage, or an image pinned by digest (`IMAGE@sha256:...`). The
  digest may come through an ARG default or a pin.
- The final stage may not replace the `ENTRYPOINT`, because the entrypoint seeds the repo's rustup state.
- The directory is the build context, so the Dockerfile can `COPY` files kept next to it.
- `COPY --from=` and `RUN --mount=...,from=` must name an earlier stage (or its index) or an image pinned by digest.
- emu refuses a Dockerfile it can't read the way Docker does. That means a `# syntax=` or `# escape=` parser
  directive, or a heredoc (`<<WORD`) whose terminator line never comes. emu skips heredoc bodies, so it would miss
  the instructions after one.

**`pins`:**

- `NAME=VALUE` lines. Comments are allowed.
- Each pin is passed as a build argument and recorded on the image as the label `emu.pin.NAME`.
- Every pin must be an `ARG` of the Dockerfile, and every `ARG` without a default must be pinned.

### Building

`emu build NAME` refuses before building when any of these checks fail. It also refuses when `emu:latest` is missing,
because the build would otherwise try to pull an image of that name. NAME may not be `keyproxy`, `mcpgw` or
`goproxy` (emu's own images), or a build target (`all`, `base`, `refresh`).

The build goes to `emu-NAME:building`. emu labels that image `emu=1`, `emu.image=NAME`,
`emu.base=<emu:latest's image ID>` and `emu.def`. Then it checks three things:

- the image's layers start with `emu:latest`'s,
- its labels match,
- its `ENTRYPOINT` equals the base's.

Only then does emu tag `emu-NAME:latest`. On any failure it removes the staging tag and leaves `emu-NAME:latest`
alone. A failed build never changes what `emu run` uses.

### Running

`emu run` refuses a repo whose extension isn't built. It also refuses one whose `emu-NAME:latest` wasn't built by
`emu build NAME`. After a base rebuild, or after you edit the extension's files, it still starts the session but shows
a note until you rebuild the extension.

### Refresh and all

`emu build refresh` (D-120) rebuilds the base only when it is out of date. Then it rebuilds every extension emu built
before that is on an earlier base or edited since. It never builds one you haven't built.

`emu build all` builds the base and every extension defined here, whether built before or not.

If one extension fails, it keeps its previous image and the others still build. `emu build` then exits non-zero and
names it.

### Writing one

- Switch to `USER root` for installs and back to `USER agent` at the end. Sessions run as uid 1000 in any case.
- The base image's `HOME`, `CARGO_HOME`, `RUSTUP_HOME` and `NPM_CONFIG_PREFIX` point into the HOME volume, which hides
  whatever the image puts there. Install into `/usr/local` or `/opt` instead, for example
  `RUSTUP_HOME=/opt/rustup CARGO_HOME=/opt/cargo rustup target add ...` or
  `NPM_CONFIG_PREFIX=/usr/local npm install -g ...`.
- Keep caches out of `/home/agent`.
- Download everything at build time, pinned by version and checked by sha256. A session reaches only the allowlisted
  hosts. `api.github.com` is denied, and most "latest release" installers query it.

## Templates

The templates were built and checked on arm64. The amd64 pins were only compared with GitHub's digests.

Keep any version check in an extension's build steps from writing to `/home/agent`. Build steps run as root, and
whatever they write there seeds every new session HOME. Run them with `HOME=/root`.

| Template | For | Adds | Size over `emu:latest` |
|---|---|---|---|
| `web-test` | a full-stack web repo with a Playwright suite (#75) | Chromium, PostgreSQL, web tools (see below) | 1.84 GB |
| `audio-rust` | an audio-plugin Rust workspace (#87) | audio and graphics headers (see below) | 62 MB |
| `shell-prompt` | a shell-prompt project's gate (#95) | shells, linters, a Windows Rust target (see below) | 0.93 GB |
| `python-dev` | a Poetry or uv Python repo's gate | poetry, ruff, ty, basedpyright, pyright, pytest | 0.64 GB |
| `neovim-lua` | a Neovim plugin's gate | Neovim, Lua 5.4, luarocks, busted, luacheck, stylua | 91 MB |
| `moon` | a repo whose justfile runs `moon run` | the moon task runner | 108 MB |
| `java` | a Maven or Gradle repo | Eclipse Temurin JDK, Maven, Gradle | not measured |
| `ruby` | a Bundler repo | Ruby with Bundler and the headers for native gems | not measured |
| `dotnet` | a .NET repo | the .NET SDK | not measured |

What the first three add in full:

- `web-test`: Chromium (and headless shell) with Playwright's system libraries, PostgreSQL from PGDG with `emu-pg`,
  pnpm, dotenvx, goose, ast-grep, nc, rsync.
- `audio-rust`: ALSA, JACK, OpenGL, X11/XCB and xkbcommon headers, python3-dev.
- `shell-prompt`: fish 4.x (upstream static build, with `fish_indent`), zsh, actionlint, prek, starship, the
  `x86_64-pc-windows-gnu` Rust target and mingw-w64.

The sizes were measured before the shared tools below moved into the base image (D-119). Each template is now smaller
by its share of them.

### Shared tools in the base image

More than one of these repos needs `just`, `cargo-nextest`, `cargo-deny`, `gitleaks`, `shellcheck`, `golangci-lint`,
`cargo-audit`, `cargo-machete` and `lsof`, so they are in the base image (D-053, D-119). A Go repo's lint gate,
emu's own included, needs no extension.

`semgrep` is in the base image too, pinned by hash in `image/semgrep-requirements.txt`. It adds 353 MB
(`/opt/semgrep`, semgrep 1.188.0 on arm64). Metrics and the version check are off. Local rule files
(`semgrep --config rules/`) work. Registry rules (`--config auto`, `p/...`) need semgrep.dev, which is not on the
allowlist. `semgrep mcp` does not run as a repo's `.mcp.json` stdio server: at startup it fetches OAuth metadata from
semgrep.dev, the proxy refuses it, and the server exits (D-119, #100).

A tool moves to the base image once a second template would need it. A repo that needs another version of one can
still install it in its extension: `/usr/local/bin` is the extension's to overwrite.

### web-test notes

**PostgreSQL** runs as a process of the session:

- `emu-pg start 5433` creates a cluster in HOME on first use and starts it. The cluster lives in
  `~/.local/share/emu-pg/<major>`, with superuser `postgres`, trust authentication, and localhost only.
- `emu-pg stop` and `emu-pg status` do what they say.
- Create the databases the repo expects with `createdb -h localhost -p 5433 -U postgres NAME`.
- A server left running when the session ends is killed with it. The next start recovers.

**Playwright version.** The baked Chromium matches `PLAYWRIGHT_VERSION`. A repo on another `@playwright/test` version
looks for its own browser build in the read-only `/opt/ms-playwright` and fails. You have two fixes:

- Bump the pin and rebuild. This works for any Playwright version (see the next note).
- Only for a repo on Playwright 1.60 or later: in the repo's policy table, set `allow_dev = ["cdn.playwright.dev"]` and
  give `env` the line `PLAYWRIGHT_BROWSERS_PATH = "/home/agent/.cache/ms-playwright"`. Then
  `npx playwright install chromium` downloads into HOME from that host in a `dev` session. emu's own allowlist does not
  have it, and Playwright's fallback hosts stay refused.

Don't use that in-session install for Playwright 1.59 or earlier. The session's Node is 26, and those versions hang
forever extracting the downloaded archive. For them, build the extension with the repo's `PLAYWRIGHT_VERSION`
instead.

**Browser download stage.** Rule: the browsers download in a separate build stage on the Node 22 image named by
`PLAYWRIGHT_NODE_IMAGE` in `pins`, not on the base image's Node 26. Reason: Playwright 1.59 and earlier extract their
archives with a yauzl that hangs forever on Node 24.16 and later. `npx playwright install` then stalls right after
"100% of ... MiB". Playwright 1.60 fixed this.

- The same stage works for any `PLAYWRIGHT_VERSION`.
- Each Playwright step has a 15 minute `timeout`, so a stall fails the build with a message instead of hanging.
- Keep `PLAYWRIGHT_NODE_IMAGE` on Node 22 and trixie.

**Other browsers.** Only Chromium is installed by default. For Firefox or WebKit, set `PLAYWRIGHT_BROWSERS` in
`pins` to a comma-separated list, for example `chromium,firefox,webkit`, then rebuild. It drives both `playwright
install` and `playwright install-deps`; any other name fails the build. On arm64 with Playwright 1.65.1 the browser
files take 412 MB for Chromium plus 283 MB for its headless shell, 303 MB for Firefox and 269 MB for WebKit
(`/opt/ms-playwright`). The system libraries `install-deps` adds for Firefox and WebKit are not measured apart.

**Another PostgreSQL major.** A repo that needs a different major than `POSTGRES_MAJOR` in `pins` keeps its own copy
of the template (see the setup above) with `POSTGRES_MAJOR` changed there.

**How downloads are checked:**

- Playwright's browser archives are pinned by the Playwright version (its own browser manifest), not by a sha256 in
  `pins`.
- Its npm package is checked by npm's registry integrity.
- The PGDG and Playwright system packages come from apt, unpinned like the base image's apt line.
- Everything else is checked against a pinned sha256.

**npm packages without a lockfile.** The templates' npm packages (`playwright` here, `pyright` in python-dev) are
pinned by exact version and installed with `--ignore-scripts`. They have no lockfile. Each dependency tree is one
pinned package (`playwright-core` at the same version) plus an optional macOS-only `fsevents` that never installs on
Linux. So on Linux nothing floats beyond the registry's integrity-checked tarballs. The base image's agent CLIs have
large trees, so they are locked (`image/clis/package-lock.json`).

**Not included:** Caddy and toxiproxy (the compose-csp lane needs Docker and stays host-only), Firefox, WebKit.

### audio-rust notes

- Its packages come from the base image's Debian release at build time. It has no other downloads, and its `pins`
  file holds comments only.
- Not included: `semgrep`, `moon` (optional in #87).

### shell-prompt notes

- The Windows target goes into the image's toolchain in `/opt/rustup`.
- The entrypoint links a toolchain into the repo's HOME only when HOME lacks it. So a HOME seeded before you used the
  extension keeps its earlier links. Fix it one of two ways:
  - run `rustup target add x86_64-pc-windows-gnu` once in a session (it downloads from `static.rust-lang.org`, which
    is allowed), or
  - delete that toolchain's directory under `~/.rustup/toolchains/` in a session, so the next session relinks it.
- `cargo audit` and `cargo deny` fetch the RustSec advisory database from `github.com` at run time. In `dev` that goes
  through emu's registry proxy when the tool follows git's `insteadOf` settings, which has not been checked for either.
- `prek` clones hook repositories with git and installs from PyPI and npm, all through emu's registry proxy in `dev`. A
  hook that downloads a release itself is refused.
- `starship` is pinned to 1.27.0, the version one shell-prompt project's lock file uses. The sums come from the
  release's asset digests; the amd64 one equals that lock's. Change the pin to match your repo's lock.

### python-dev notes

- The tools live in `/opt/python-dev`, symlinked into `/usr/local/bin`. They install from `requirements.txt`, which
  holds every wheel's sha256 for all platforms.
- `pins` names the Python tool versions. The build refuses a `requirements.txt` that doesn't match them.
- After changing a version, regenerate the file from an `in.txt` of `NAME==VERSION` lines (poetry, ruff, ty,
  basedpyright, pytest):
  `uv pip compile --universal --generate-hashes --python-version 3.13 in.txt -o requirements.txt`.
- pyright comes from npm (registry integrity).
- The versions are the ones two Python projects pin in their CI and `pyproject.toml` (poetry 2.4.1, ruff 0.17.0, basedpyright 1.39.10,
  ty 0.0.75, pytest 9.1.1).
- The repo's own `.venv` and dependencies are made in the session (`poetry install`; PyPI is allowed). The base
  image's Python is 3.13.

### Verify and an extension's environment (#247)

`emu import` and `emu verify` run the repo's policy `verify` command in a container from the repo's extension image.
That container gets what a session of the repo gets from host policy:

- `include` paths,
- the `[repo.env]` table,
- `siblings`,
- the `base` branch as `refs/remotes/origin/<base>`,
- `shm`.

It does not get the session's HOME or the workspace volume. So a `.venv` or `node_modules` made in a session is not
there.

Its only network reaches emu's read-only registry proxy, with the registry settings a `dev` session gets plus
`RUSTUP_DIST_SERVER` (D-181). So the command can install from the committed lockfile itself
(`npm ci`, `uv sync`, `cargo build --locked`, `mix deps.get`, a `rust-toolchain.toml` pin), and an extension is no
longer needed only to hold a repo's dependencies. It still is for what the proxy does not serve: git dependencies, a
download from any other host, or a toolchain and caches too large for the run's 1 GiB HOME.

The command is a host-authored `bash -c` line, so it can link the extension's own copy itself, with no setup key. For
example, with a Python environment built into the image at `/opt/venv`:

```toml
[repo."/abs/path/to/repo"]
image = "python-dev"
verify = "ln -s /opt/venv .venv && just check"
```

Changing `verify`, `image` or any of those inputs runs the check again on the next import.

### neovim-lua notes

- Neovim is `/opt/nvim` (symlinked). stylua and luarocks are pinned by sha256.
- luarocks installs busted and luacheck at the pinned versions from luarocks.org, whose rocks carry no hash.
- They go to `/usr/local` and run on the apt Lua 5.4, not on Neovim's LuaJIT. Some plugin specs call `load`
  on a string, which Lua 5.1 lacks.

### moon notes

This template is for a Rust repo that uses moon.

- The repo's `prepush` moon tasks `audit` and `machete` call the base image's cargo-audit and cargo-machete.
  `cargo audit` fetches the RustSec database from `github.com` at run time (see
  [shell-prompt notes](#shell-prompt-notes)).
- moon 2.2.4 is the version that repo's owner runs. The repo pins none (no `versionConstraint`, no `.prototools`).
- Its toolchain config provisions nothing, so moon drives the base image's cargo. The `rust` entry in the repo's
  `mise.toml` is for mise, which the image lacks.

### java notes

- Set `JDK_VERSION` to the Java version the repo builds with, and `GRADLE_VERSION` to the one in
  `gradle/wrapper/gradle-wrapper.properties`. The comments in `pins` name the vendor's checksum files.
- Run `gradle` in place of `./gradlew`, which cannot download its own Gradle in a session. `./mvnw` works.
- The caches (`~/.m2`, `~/.gradle`) are in HOME.

### ruby notes

- The build compiles Ruby, which takes minutes. Set `RUBY_VERSION` to the repo's `.ruby-version`.
- Gems install into `~/.gems` (`GEM_HOME`). Their commands come last on `PATH`.
- A gem that needs a system library needs its Debian package in the `Dockerfile`'s `apt-get install` line.

### dotnet notes

- Set `DOTNET_SDK_VERSION` to the version in the repo's `global.json`.
- A restore reads `/etc/emu-nuget.config` alone, and no `nuget.config` of the repo.

How the three reach their registries, and what does not work, is in
[Maven, RubyGems and NuGet](../../docs/reference/allowlist.md#maven-rubygems-and-nuget).

## Hosts

No template needs a host beyond `proxy/allow-dev.txt` at session time, except for the in-session browser install in the
[web-test notes](#web-test-notes). Every other install happens at build time. On a Linux host it uses the host's network.
On macOS it goes through the proxy VM, which allows the extension's `build-hosts` besides the dev list. Check
`emu denied` after the first sessions.
