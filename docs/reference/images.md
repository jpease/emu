# Images and toolchains

This page covers adding a toolchain to the base image, building images with `emu build`, image extensions, and finding
and removing stale images and the disk space they hold.

Contents:

- [Adding a toolchain](#adding-a-toolchain)
- [Building images (`emu build`)](#building-images-emu-build)
- [Image extensions](#image-extensions)
- [Stale images](#stale-images)
- [Reclaiming disk space](#reclaiming-disk-space)

## Adding a toolchain

The base image is `image/Dockerfile`, which every repo's sessions share. A language or tool that most repos need, or
that more than one extension would carry, goes there. To add one:

1. Add it in a stage, as an `apt-get install` line, or as a release binary checked by sha256 (like `just`,
   `cargo-nextest`, `cargo-deny`, `gitleaks`, `shellcheck`, `golangci-lint`, `cargo-audit` and `cargo-machete`). `semgrep`
   is a hashed requirements file in a uv venv (`image/semgrep-requirements.txt`).
2. `COPY` it into the final stage.
3. Add its registry hosts to `allow_dev` in `policy.toml`.
4. Run `emu build refresh`.

Tools only one repo needs go in an image extension instead (below).

Design: D-119 ([DECISIONS.md](../../DECISIONS.md)).

## Building images (`emu build`)

`emu build` takes targets and has no default:

- `refresh`: rebuild what emu built before and is out of date.
- `all`: the base and helper images, then every extension defined under `~/.config/emu/images/`, built before or not.
- `base`: the base and helper images only.
- one or more extension names, which may follow `base`.

`all` and `refresh` stand alone. Bare `emu build` is a usage error that lists the targets and the extensions defined.
`base`, `all` and `refresh` reserve their names: no extension may take them.

On macOS `emu build` needs no Docker. It pulls a published image into the host's image cache
(`<host state>/images`) and tags it there. It builds any other image (`--local`, changed sources, an extension) in a
build VM: a throwaway Linux VM cloned from the build bundle `emu vm golden linux` keeps, one per `emu build`. The
build VM reaches the network only through the proxy VM: the dev profile's allowlists, plus the Debian archive
(`deb.debian.org`, `security.debian.org`). Every image a Dockerfile's `FROM` or `--from` names is pulled on the host
by its digest and loaded into the build VM, which pulls none; one with no digest is refused. Sessions never
get the Debian archive from emu. The helper images build first with no network at all: the host pulls their pinned Go
image itself, and the build VM gets its tunnel only after them, since the proxy VM runs them. So any `emu build`, an
extension's too, first makes a helper image that is missing. RUN steps of the base
and extensions see the proxy, and a Dockerfile that declares `ARG npm_config_registry`
(or another of a dev session's registry settings, such as `UV_DEFAULT_INDEX` or `GOPROXY`) without a default gets
emu's registry proxy for it. After `emu build`, run `emu vm golden linux` so the golden holds the new images. In a
checkout whose session image is not published yet, the first `emu vm golden linux` makes only the build bundle and
names `emu build base && emu vm golden linux`. On a Linux host `emu build` pulls and builds in the host's Docker.

`refresh` rebuilds `emu:latest` only when its `emu.assets` label is not this binary's (see [Stale images](#stale-images)).
It builds a helper image only when its content-named tag is missing. It rebuilds only the extensions emu built before
that are `built on an earlier base` or `edited since build` (the states `emu ls` shows). An extension never built, or
whose image emu did not build, is left alone. It prints `... is up to date` for what it skips, and
`no image extension needs a rebuild` when none does. Run it after `just install`, an emu update or a pin edit.

The base image and the three helper images are pulled, not built, when this build's `image.pin` pins a published image
for their sources. `image.pin` holds one `<asset digest> <repository>@sha256:<manifest digest>` line per
image.

- `base`, `all` and `refresh` (the base when it is out of date, a helper when its tag is missing) run
  `docker pull <repository>@sha256:<digest>` per image. The repositories are `ghcr.io/jpease/emu` for the session image and
  `ghcr.io/jpease/emu-keyproxy`, `emu-mcpgw` and `emu-goproxy` for the helpers. `$EMU_REGISTRY` replaces the session
  image's repository, and each helper then comes from a repository of the same parent path under its own name, with
  the same digests.
- They refuse an image unless its `emu.assets` label is this binary's digest for it. For the session image that is the
  digest of the files the base Dockerfile reads (`imageInputs`); for a helper, the digest of its build inputs, which is
  its tag. A refused image is not tagged, so sessions keep refusing as before. The fix is `emu build base --local`.
- They tag a pulled image `emu:latest` or `emu-keyproxy:<digest>` and so on, as the local build does.
- With `--local`, or for an image that `image.pin` has no line for at these sources (the sources changed since the
  last release), they build it here from the embedded Dockerfile and print that they do.
- While the GHCR (GitHub Container Registry) packages are private, run `docker login ghcr.io` first, with a token that
  can read packages. A failed pull refuses with `emu build base --local` as the fix.
- Images are published only by `.github/workflows/release-image.yml` (one matrix job per image), which prints the
  `image.pin` line to commit for each. A release runs it by hand on `main` before tagging, commits the lines, and tags
  that commit. The tag's run then finds every image pinned and only adds the version tag, and `release-binaries.yml`
  refuses a tag whose pins do not match its sources. An image whose sources are unchanged keeps its pinned image.

Design: D-120, D-162, D-163, D-512 ([DECISIONS.md](../../DECISIONS.md)).

## Image extensions

An extension is `~/.config/emu/images/NAME/` (`$EMU_CONFIG/images/NAME/`): a `Dockerfile` that starts `ARG BASE` and
whose final stage is `FROM ${BASE}`, and a `pins` file of `NAME=VALUE` build arguments. It lives on the host, never in
a repo.

`emu build NAME`:

1. checks both files: other stages pinned by digest, no `ENTRYPOINT` in the final stage, `COPY --from` and
   `RUN --mount ...,from=` naming an earlier stage or a digest-pinned image, no `# syntax=` or `# escape=` directive,
   no heredoc without its terminator, every pin an `ARG`, every `ARG` without a default pinned.
2. builds to `emu-NAME:building` on the local `emu:latest`. Build the base first: it refuses when the base is missing,
   with `emu build base` as the fix. `keyproxy`, `mcpgw`, `goproxy`, `all`, `base` and `refresh` are not valid NAMEs.
3. labels it `emu=1`, `emu.image=NAME`, `emu.base=<base image ID>` and `emu.pin.NAME=VALUE` per pin, and also
   `emu.def=<sha256 over the extension's Dockerfile, pins and context files>`.
4. checks that its layers start with the base's, that its `ENTRYPOINT` and `User` are the base's (end the Dockerfile
   with `USER agent`), and that its `ENV` sets none of the variables emu sets in every session. Those are the proxy
   variables, `HOME`, locale and job settings, the provider key and base-URL variables, the tools' sandbox variables
   and anything `EMU_`-prefixed. `PATH` additions are fine, and a value the base already sets passes.
5. only then tags it `emu-NAME:latest`. On any failure the staging tag is removed and `:latest` stays as it was.

`emu run` and `emu ls` compare the image with the base's ID (`emu.base`) and the definition on disk (`emu.def`). A base
rebuilt since (even one that changed only the image configuration) or an edited definition is reported
(`built on an earlier base`, `edited since build`). The session runs with a note until `emu build NAME` (or
`emu build refresh`).

A build that is killed after docker built the image can leave an `emu-NAME:building` tag. `emu ls` (and `--json`, in
`notes`) names each one. The next `emu build NAME` removes its own, and `emu build base`, `all` or `refresh` removes
every one that no running build holds.

Each extension build holds an exclusive `flock` on `$EMU_TMP/locks/image-build-NAME.lock` from before it removes a
stale tag until its own ends; the kernel drops it with the build, however it dies. A base build skips a tag whose lock
is held, and `emu ls` does not call it a leftover, so the two may run together. A second `emu build NAME` while one
runs refuses.

Extensions build after the base, in the order named (`all`: name order), each printing
`building image extension NAME` first. A failure (a bad name, a refused definition, a failed build or check) is printed
as `image extension NAME not rebuilt: ...` and does not stop the others. That extension keeps its previous `:latest`,
so its sessions run with the `built on an earlier base` note. `emu build` then exits non-zero with
`image extensions not rebuilt, each keeps its previous image: NAME, ...`. After `emu build base`, the extensions emu
built that it left on the earlier base are named
on stderr, with `emu build refresh` as the fix.

`image = "NAME"` in a repo's `[repo]` table makes that repo's container sessions run `emu-NAME:latest`. The seed, sync,
export, status and clean helpers keep the base image.

- `emu run` refuses when the image is not built, or was not built by `emu build NAME`, and notes when the base was
  rebuilt after it.
- The Linux VM route runs the Linux golden's copy of the image: `emu vm golden linux` loads every extension built
  on the current base, and a session refuses a golden that lacks it or holds another build than the host's. An
  extension built from other image sources than the golden's base is left out, and a golden that holds one is refused:
  run `emu build refresh`, then `emu vm golden linux`.
- The macOS VM route ignores the key, with a note.
- `emu policy show` prints the image (`image ... # default` or `# policy [repo]`), and `emu ls` lists each container
  workspace's extension image and whether it is built.

**Pin drift.** When a session runs an extension, `emu run` compares the image's `emu.pin.NAME` labels with the
repo on the host, for two known pairs. It notes on stderr each one that disagrees; it does not refuse.

- `POSTGRES_MAJOR` against the major version of the `postgres:` image in the repo root's `docker-compose.yml`,
  `compose.yaml` or `compose.yml`.
- `PLAYWRIGHT_VERSION` against the `@playwright/test` version in the root's `pnpm-lock.yaml`, `package-lock.json` or
  `yarn.lock` (the first file that has one).

A missing pin, file or match is skipped. The note names both values; fix it by editing
`~/.config/emu/images/NAME/pins`, then `emu build NAME`.

Install everything at build time, pinned by version and sha256: sessions reach only the allowlist, and
`api.github.com` is denied. Build-time downloads use the host's network, not emu's proxy.

**Templates.** None is enabled by default. `image/extensions/` among emu's assets has (`emu build NAME` names its path
when no extension NAME is defined):

- `web-test`: Chromium and Playwright's libraries, PostgreSQL with `emu-pg`, pnpm, dotenvx, goose, ast-grep, nc.
- `audio-rust`: ALSA/JACK/GL/X11/XCB headers, python3-dev.
- `shell-prompt`: fish 4.x, zsh, actionlint, prek, starship, the Windows GNU target and mingw-w64.
- `python-dev`, `neovim-lua` and `moon`.

The README lists what each adds, with size estimates and per-template notes. To use one, copy it to
`~/.config/emu/images/`, edit `pins` to the repo's own versions, and build it. None needs a session-time host beyond
`allow-dev.txt`. A Go repo's lint gate, emu's own included, needs none: `golangci-lint` and `shellcheck` are in the
base image (CONTRIBUTING.md "Developing emu in an emu session").

Design: D-114, D-412 ([DECISIONS.md](../../DECISIONS.md)).

## Stale images

A base build also labels the base image `emu.assets=<digest of the embedded image/ files the base Dockerfile reads: the Dockerfile, clis/package.json and package-lock.json, and the files it COPYs; the extension templates and the helper images' Dockerfiles are not among them>`.

A container session, and every helper that runs the image, refuses with `emu build refresh` as the fix when the image's
label is missing or is not the binary's, as after a pin bump and `just install` without a rebuild. `emu build refresh`
uses the same label to decide whether the base is current.

With an agent CLI override (a version `emu run` matched from the host, see
[Matching the host's agent CLI versions](cli-match.md)), the digest the image must carry covers the override's
`image/clis` instead of the embedded one. The published image never carries an override, so `emu build` builds the
base locally while one is active, and says so. `emu run` at a terminal offers the rebuild of an image that is behind
the pins in use; the refusal names it otherwise.

On the macOS VM route a session refuses when the installed `vm-pf` differs from the copy this binary ships (`emu vm
install`). The key forwarder and the MCP gateway are the proxy VM's images, checked by their layers when it boots.

## Reclaiming disk space

emu labels the base image `emu=1`. Between sessions no container uses `emu:latest`, so `docker image prune -af` removes
it. `emu run` then fails with `image emu:latest not found; run: emu build refresh`, before anything is created.
`docker builder prune -af` removes emu's build cache as well; Docker cannot label build cache, so there is no exclusion
for it. To prune images but keep emu's:

```
docker image prune -af --filter label!=emu=1
```

The helper images are:

- the key forwarder image: `emu-keyproxy:<digest of its embedded sources>`, built from `image/keyproxy/Dockerfile`.
- the MCP gateway image: `emu-mcpgw:<digest of its embedded sources>`, built from `image/mcpgw/Dockerfile`. It is a
  scratch image with the static `emu-mcpgw` and the CA roots, run as user 65532.
- the Go module proxy image: `emu-goproxy:<digest of its embedded sources>`, built from `image/goproxy/Dockerfile`, the
  same kind of image. compose runs it as the host user so that it can write `$EMU_STATE/gomod`, and never pulls it.

Each is built with its embedded sources sent to `docker build` as a tar stream, rather than read from the state
directory. `emu build base` and `all` build them beside the base image, and `emu build refresh` and `emu up` build them
when their tag is missing. `emu run` builds the Go module proxy's when it is missing. They carry the same `emu=1` label,
so the filter above keeps them, and each is rebuilt only when its sources change.

Each source change gives a new tag. So a base build (`base`, `all`, `refresh`) removes the other `emu-keyproxy:*`,
`emu-mcpgw:*` and `emu-goproxy:*` images that carry the `emu=1` label once it has the current ones (`emu up` leaves them
for the next one). An image that a running session's forwarder or gateway container, or the running `emu-goproxy`,
still uses is kept, with a note, and goes with a later base build. When `image.pin` pins a helper image for its current
sources, `emu build` pulls it instead of building it (see [Building images](#building-images-emu-build)).
`emu up` still builds a missing one.

The proxy image (`ubuntu/squid`) is pulled by compose, not built, and is not labelled; it is kept while `emu-proxy` is
running.

Design: D-163 ([DECISIONS.md](../../DECISIONS.md)).
