# Image extensions

A repo whose gate needs tools the base image lacks gets them from an image extension: a Dockerfile built on the
local `emu:latest` and selected for that repo by the host's policy file, never by the repo. The base image stays the
same for every other repo. This directory holds templates; none is enabled or built by default.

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

`emu run` on that repo starts its container sessions from `emu-web-test:latest`; the helper containers (seed, sync,
export, status, clean) keep using `emu:latest`. `emu policy show` and `emu ls` name the image a repo's sessions run.

## What emu checks

An extension is a directory `~/.config/emu/images/NAME/` (`$EMU_CONFIG/images/NAME/`; NAME is lowercase letters and
digits in dash-separated words) holding:

- `Dockerfile`: `ARG BASE` (no default) before the first `FROM`, and a final stage `FROM ${BASE}`. Earlier stages may
  start from `${BASE}`, an earlier stage, or an image pinned by digest (`IMAGE@sha256:...`, possibly through an ARG
  default or a pin). The final stage may not replace the `ENTRYPOINT` (it seeds the repo's rustup state). The
  directory is the build context, so the Dockerfile can `COPY` files kept next to it. `COPY --from=` and `RUN
  --mount=...,from=` must name an earlier stage (or its index) or an image pinned by digest. emu refuses a Dockerfile
  it cannot read the way Docker does: a `# syntax=` or `# escape=` parser directive, or a heredoc (`<<WORD`) whose
  terminator line never comes (emu skips heredoc bodies, so it could not see the instructions after it).
- `pins`: `NAME=VALUE` lines (comments allowed), passed as build arguments and recorded on the image as labels
  `emu.pin.NAME`. Every pin must be an `ARG` of the Dockerfile, and every `ARG` without a default must be pinned.

`emu build NAME` refuses before building when one of these fails, and when `emu:latest` is missing (a build
would otherwise try to pull an image of that name). NAME may not be `keyproxy`, `mcpgw` or `goproxy` (emu's own
images) or a build target (`all`, `base`, `refresh`). It builds to `emu-NAME:building`, labelling the image `emu=1`,
`emu.image=NAME`, `emu.base=<emu:latest's image ID>` and `emu.def`, and checks that the image's layers start with
`emu:latest`'s, its labels match and its `ENTRYPOINT` equals the base's. Only then does it tag `emu-NAME:latest`; on
any failure the staging tag is removed and `emu-NAME:latest` is untouched, so a failed build never changes what `emu
run` uses. `emu run` refuses a repo whose extension is not built, or whose `emu-NAME:latest` was not built by `emu
build NAME`; after a base rebuild or an edit of the extension's files it starts the session with a note until the
extension is rebuilt.

`emu build refresh` (D-120) rebuilds the base only when it is out of date, then every extension emu built before that
is on an earlier base or edited since; it never builds one you have not built. `emu build all` builds the base and
every extension defined here, built before or not. An extension that fails keeps its previous image, the others still
build, and `emu build` exits non-zero naming it.

Writing one: switch to `USER root` for installs and back to `USER agent` at the end (sessions run as uid 1000 in
any case). The base image's `HOME`, `CARGO_HOME`, `RUSTUP_HOME` and `NPM_CONFIG_PREFIX` point into the HOME volume,
which hides whatever the image puts there; install into `/usr/local` or `/opt` (for example
`RUSTUP_HOME=/opt/rustup CARGO_HOME=/opt/cargo rustup target add ...`, `NPM_CONFIG_PREFIX=/usr/local npm install -g
...`) and keep caches out of `/home/agent`. Download everything at build time, pinned by version and checked by
sha256: a session reaches only the allowlisted hosts, and `api.github.com` (which most "latest release" installers
query) is denied.

## Templates

Templates were built and checked on arm64 (amd64 pins were only compared with GitHub's digests). Keep any version
check in an extension's build steps from writing to `/home/agent`: build steps run as root, and whatever they write
there seeds every new session HOME (run them with `HOME=/root`).

| Template | For | Adds | Size over `emu:latest` |
|---|---|---|---|
| `web-test` | a full-stack web repo with a Playwright suite (#75) | Chromium (and headless shell) with Playwright's system libraries, PostgreSQL from PGDG with `emu-pg`, pnpm, dotenvx, goose, ast-grep, nc, rsync | 1.84 GB |
| `audio-rust` | an audio-plugin Rust workspace (#87) | ALSA, JACK, OpenGL, X11/XCB and xkbcommon headers, python3-dev | 62 MB |
| `shell-prompt` | a shell-prompt project's gate (#95) | fish 4.x (upstream static build, with `fish_indent`), zsh, actionlint, prek, starship, the `x86_64-pc-windows-gnu` Rust target and mingw-w64 | 0.93 GB |
| `python-dev` | a Poetry or uv Python repo's gate (#179: blender-mcp, maya-smoothie) | poetry, ruff, ty, basedpyright, pyright, pytest | 0.64 GB |
| `neovim-lua` | a Neovim plugin's gate (#179: hex-outdated.nvim) | Neovim, Lua 5.4, luarocks, busted, luacheck, stylua | 91 MB |
| `moon` | a repo whose justfile runs `moon run` (#179: wlf-cli) | the moon task runner | 108 MB |

The sizes were measured before the shared tools below moved into the base image (D-119); each template is smaller
by its share of them.

`just`, `cargo-nextest`, `cargo-deny`, `gitleaks`, `shellcheck`, `golangci-lint`, `cargo-audit`, `cargo-machete` and
`lsof`, which more than one of these repos needs, are in the base image (D-053, D-119); a Go repo's lint gate, emu's
own included, needs no extension. A tool goes there once a second template would need it. A repo that needs another
version of one can still install it in its extension: `/usr/local/bin` is the extension's to overwrite.

### web-test notes

- PostgreSQL runs as a process of the session: `emu-pg start 5433` creates a cluster in HOME on first use
  (`~/.local/share/emu-pg/<major>`, superuser `postgres`, trust authentication, localhost only) and starts it;
  `emu-pg stop`, `emu-pg status`. Create the databases the repo expects with `createdb -h localhost -p 5433 -U
  postgres NAME`. A server left running when the session ends is killed with it; the next start recovers.
- The baked Chromium matches `PLAYWRIGHT_VERSION`. A repo on another `@playwright/test` version looks for its own
  browser build in the read-only `/opt/ms-playwright` and fails. Bump the pin and rebuild (works for any Playwright
  version, see the next note). Or, only for a repo on Playwright 1.60 or later, give the repo
  `PLAYWRIGHT_BROWSERS_PATH = "/home/agent/.cache/ms-playwright"` in its policy `env` and let `npx playwright install
  chromium` download into HOME (`cdn.playwright.dev`, already allowed; Playwright's fallback hosts are not). Do not
  use that in-session install for Playwright 1.59 or earlier: the session's Node is 26, and those versions hang
  forever extracting the downloaded archive (#177). For them, build the extension with the repo's
  `PLAYWRIGHT_VERSION` instead.
- The browsers are downloaded in a separate build stage on the Node 22 image named by `PLAYWRIGHT_NODE_IMAGE` in
  `pins`, not on the base image's Node 26: Playwright 1.59 and earlier extract their archives with a yauzl that hangs
  forever on Node 24.16 and later, so `npx playwright install` stalls right after "100% of ... MiB" (#177; fixed in
  Playwright 1.60). The same stage works for any `PLAYWRIGHT_VERSION`. Each Playwright step has a 15 minute
  `timeout`, so a stall fails the build with a message instead of hanging. Keep `PLAYWRIGHT_NODE_IMAGE` on Node 22 and
  trixie.
- Firefox and WebKit are not installed; add them to both `playwright install` and `playwright install-deps` lines if the inner loop needs them.
- Playwright's browser archives are pinned by the Playwright version (its own browser manifest), not by a sha256
  in `pins`; its npm package is checked by npm's registry integrity. The PGDG and Playwright system packages come
  from apt, unpinned like the base image's apt line. Everything else is checked against a pinned sha256.
- npm packages in the templates (`playwright` here, `pyright` in python-dev) are pinned by exact version, installed
  with `--ignore-scripts`, and have no lockfile: their dependency trees are one pinned package (`playwright-core` at the
  same version) plus an optional macOS-only `fsevents` that never installs on Linux, so nothing floats on Linux beyond
  the registry's integrity-checked tarballs. The base image's agent CLIs, whose trees are large, are locked
  (`image/clis/package-lock.json`).
- Not included: Caddy and toxiproxy (the compose-csp lane needs Docker and stays host-only), Firefox, WebKit.

### audio-rust notes

- Its packages come from the base image's Debian release at build time; it has no other downloads and its `pins`
  file holds comments only.
- Not included: `semgrep`, `moon` (optional in #87).

### shell-prompt notes

- The Windows target goes into the image's toolchain in `/opt/rustup`. The entrypoint links a toolchain into the
  repo's HOME only when HOME lacks it, so a HOME seeded before the extension was used keeps its earlier links: run
  `rustup target add x86_64-pc-windows-gnu` once in a session (downloads from `static.rust-lang.org`, allowed), or
  delete that toolchain's directory under `~/.rustup/toolchains/` in a session so the next one relinks it.
- `cargo audit` and `cargo deny` fetch the RustSec advisory database from `github.com` at run time (allowed in
  `dev`); `prek` installs hook environments from their repositories (github.com, PyPI, npm: allowed).
- `starship` is pinned to 1.27.0 (gpy's `benchmarks/compare-starship/versions.lock`; sums from the release's asset digests, the amd64 one equal to gpy's own lock). Change the pin to match the repo's lock.

### python-dev notes

- The tools live in `/opt/python-dev` (symlinked into `/usr/local/bin`), installed from `requirements.txt`, which holds
  every wheel's sha256 for all platforms; `pins` names the Python tool versions and the build refuses a file that does not
  match them. After changing a version, regenerate it: `uv pip compile --universal --generate-hashes --python-version
  3.13 in.txt -o requirements.txt` with the `NAME==VERSION` lines (poetry, ruff, ty, basedpyright, pytest). pyright comes from npm (registry integrity).
- The versions are blender-mcp's (poetry 2.4.1, ruff 0.17.0, basedpyright 1.39.10) and maya-smoothie's (ruff 0.17.0,
  ty 0.0.75, pytest 9.1.1). The repo's own `.venv` and dependencies are made in the session (`poetry install`, PyPI allowed); the
  base image's Python is 3.13.

### Verify and an extension's environment (#247)

`emu import` and `emu verify` run the repo's policy `verify` command in a container from the repo's extension image, with
what a session of the repo gets from host policy (`include` paths, the `[repo.env]` table, `siblings`, the `base` branch
as `refs/remotes/origin/<base>` and `shm`), but with no HOME of the session's and no workspace volume: a `.venv` or
`node_modules` made in a session is not there. The command is a host-authored `bash -c` line, so it can link the
extension's own copy in itself, with no setup key. With a Python environment built into the image at `/opt/venv`:

```toml
[repo."/abs/path/to/repo"]
image = "python-dev"
verify = "ln -s /opt/venv .venv && just check"
```

Changing `verify`, `image` or any of those inputs runs the check again on the next import.

### neovim-lua notes

- Neovim is `/opt/nvim` (symlinked), stylua and luarocks are pinned by sha256. busted and luacheck are installed by
  luarocks at the pinned versions from luarocks.org, whose rocks carry no hash; they go to `/usr/local` and run on the
  apt Lua 5.4 (hex-outdated.nvim's specs call `load` on a string, which Lua 5.1 lacks), not on Neovim's LuaJIT.

### moon notes

- wlf-cli's `prepush` moon tasks `audit` and `machete` call the base image's cargo-audit and cargo-machete; `cargo audit` fetches the
  RustSec database from `github.com` at run time. moon 2.2.4 is what the wlf-cli owner runs; the repo pins none (no `versionConstraint`, no `.prototools`). Its
  toolchain config provisions nothing, so moon drives the base image's cargo; the `rust` entry in wlf-cli's
  `mise.toml` is for mise, which the image lacks.

## Hosts

No template needs a host beyond `proxy/allow-dev.txt` at session time: every install happens at build time, which
runs on the host's network, not through emu's proxy. Check `emu denied` after the first sessions.
