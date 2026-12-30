# Images and toolchains

This page covers adding a toolchain to the base image, building images with `emu build`, image extensions, and finding
and removing stale images and the disk space they hold.

Contents:

- [Adding a toolchain](#adding-a-toolchain)
- [Building images (`emu build`)](#building-images-emu-build)
- [Debian packages (`apt`)](#debian-packages-apt)
- [Image extensions](#image-extensions)
- [Stale images](#stale-images)
- [Reclaiming disk space](#reclaiming-disk-space)

## Adding a toolchain

The base image is `image/Dockerfile`, which every repo's sessions share. A tool that most repos need, or that more than
one extension would carry, goes there. For a repo that needs Debian packages alone, list them in
[`apt`](#debian-packages-apt). Other tools only one repo needs go in an [image extension](#image-extensions). To add one
to the base:

1. Add it in a stage, as an `apt-get install` line, or as a release binary checked by sha256 (like `just`,
   `cargo-nextest`, `cargo-deny`, `gitleaks`, `shellcheck`, `golangci-lint`, `cargo-audit` and `cargo-machete`). `semgrep`
   is a hashed requirements file in a uv venv (`image/semgrep-requirements.txt`).
2. `COPY` it into the final stage.
3. Add its registry hosts to `allow_dev` in `policy.toml`.
4. Run `emu build refresh`.

## Building images (`emu build`)

`emu build` takes targets and has no default:

| Target | Builds |
|---|---|
| `refresh` | What emu built before and is out of date. |
| `all` | The base and helper images, then every extension under `~/.config/emu/images/` and every [`apt`](#debian-packages-apt) image, built before or not. |
| `base` | The base and helper images only. |
| extension names | Those extensions; they may follow `base`. |

`all` and `refresh` stand alone. Bare `emu build` is a usage error that lists the targets and extensions. `base`, `all`
and `refresh` are reserved names. `emu build --print NAME` prints an extension's Dockerfile and builds nothing.

After `emu build` on macOS, run `emu vm golden linux` so the golden holds the new images. A run that builds an `apt`
image makes the golden itself. In a checkout whose session image is not published yet, the first `emu vm golden linux`
makes only the build bundle and names `emu build base && emu vm golden linux`.

On a Linux host `emu build` pulls and builds in the host's Docker. On macOS it needs no Docker:

- It pulls a published image into the host's image cache (`<host state>/images`).
- It builds any other image (`--local`, changed sources, an extension) in a throwaway build VM cloned from the build
  bundle `emu vm golden linux` keeps, one per `emu build`.
- The build VM reaches the network only through the proxy VM: the dev profile's allowlists, plus the Debian archive
  (`deb.debian.org`, `security.debian.org`) and GitHub's download hosts (`github.com`, `codeload.github.com`,
  `raw.githubusercontent.com`, `objects.githubusercontent.com`, `release-assets.githubusercontent.com`), and Hex's
  (`builds.hex.pm`, `repo.hex.pm`). An extension adds the hosts its own build needs in a `build-hosts` file beside its
  Dockerfile, one exact hostname per line, `#` for comments; a registry host is refused. `emu build` names them.
  Sessions never get any of these hosts from emu.
- Every image a `FROM` or `--from` names is pulled on the host by digest and loaded into the build VM, which pulls none.
  One with no digest is refused.
- The helper images build first with no network at all, because the proxy VM runs them. So any `emu build` first makes
  a missing helper image.
- RUN steps of the base and extensions see the proxy. A Dockerfile that declares `ARG npm_config_registry` (or another
  dev-session registry setting, such as `UV_DEFAULT_INDEX` or `GOPROXY`) without a default gets emu's registry proxy.

`refresh` rebuilds `emu:latest` only when its `emu.assets` label is not this binary's ([Stale images](#stale-images)), a
helper image only when its content-named tag is missing, and only the extensions emu built before that are
`built on an earlier base` or `edited since build`. It prints `... is up to date` for what it skips, and
`no image extension needs a rebuild` when none does. Run it after `just install`, an emu update
or a pin edit.

The base and the three helper images are pulled, with no build, when `image.pin` pins a published image for their sources
(one `<asset digest> <repository>@sha256:<manifest digest>` line per image).

- emu pulls by digest from `ghcr.io/jpease/emu` (session image), `ghcr.io/jpease/emu-keyproxy`, `emu-mcpgw` and
  `emu-goproxy`. `$EMU_REGISTRY` replaces the session image's repository; each helper then comes from the same parent
  path under its own name, with the same digests.
- It refuses, and does not tag, an image whose `emu.assets` label is not this binary's digest for it. The fix is
  `emu build base --local`.
- With `--local`, or with no pin for these sources, it builds from the embedded Dockerfile and says so.
- While the GHCR (GitHub Container Registry) packages are private, run `docker login ghcr.io` first, with a token that
  can read packages. A failed pull refuses with `emu build base --local` as the fix.
- Images are published only by `.github/workflows/release-image.yml`, which prints the `image.pin` lines to commit. A
  release runs it on `main` before tagging, and `release-binaries.yml` refuses a tag whose pins do not match its
  sources. An image whose sources are unchanged keeps its pinned image.

## Debian packages (`apt`)

A session has no root and no apt. List the Debian packages a repo needs in its `[repo]` table:

```toml
[repo."/abs/path/to/repo"]
apt = ["libasound2-dev", "protobuf-compiler"]
```

At a terminal the next `emu run` offers to build an image with them. After that the repo's sessions and verify runs
use it. Without a terminal, or after a no, `emu run` refuses and names the command:

```sh
emu build apt-<digest>
```

- **The name.** `apt-` and a digest of the list. `emu policy show` prints it. Another list gives another image, so a
  session never runs with an earlier list. Two repos with the same list share one.
- **What is built.** An [image extension](#image-extensions) emu writes: the base image and one `apt-get install`.
  `emu build --print apt-<digest>` shows it. The user and the read-only root filesystem of a session stay as they are.
- **macOS.** The same command brings the base image up to date and makes the Linux golden, so it takes many minutes. The
  macOS VM route ignores the key, with a note.
- **Versions.** The packages are unpinned, like the base image's own. `emu build refresh` rebuilds the image after a new
  base.
- **Old images.** Building one removes the images of lists no repo has any more.
- **With `image`.** The two keys together are an error. Install the packages in that extension's `Dockerfile` instead.

A package that needs another apt source or a file of yours needs an image extension.

## Image extensions

An extension is `~/.config/emu/images/NAME/` (`$EMU_CONFIG/images/NAME/`): a `Dockerfile` that starts `ARG BASE` and
whose final stage is `FROM ${BASE}`, and a `pins` file of `NAME=VALUE` build arguments. It lives on the host, never in
a repo.

`emu build NAME`:

1. checks both files: other stages pinned by digest, no `ENTRYPOINT` in the final stage, `COPY --from` and
   `RUN --mount ...,from=` naming an earlier stage or a digest-pinned image, no `# syntax=` or `# escape=` directive,
   no heredoc without its terminator, every pin an `ARG`, every `ARG` without a default pinned.
2. builds to `emu-NAME:building` on the local `emu:latest`. It refuses when the base is missing, with `emu build base`
   as the fix. `keyproxy`, `mcpgw`, `goproxy`, `all`, `base` and `refresh` are not valid NAMEs.
3. labels it `emu=1`, `emu.image=NAME`, `emu.base=<base image ID>`, `emu.pin.NAME=VALUE` per pin, and
   `emu.def=<sha256 over the extension's Dockerfile, pins and context files>`.
4. checks that its layers start with the base's, that its `ENTRYPOINT` and `User` are the base's (end the Dockerfile
   with `USER agent`), and that its `ENV` sets none of the variables emu sets in every session: the proxy variables,
   `HOME`, locale and job settings, the provider key and base-URL variables, the tools' sandbox variables and anything
   `EMU_`-prefixed. `PATH` additions are fine, and a value the base already sets passes.
5. only then tags it `emu-NAME:latest`. On any failure the staging tag is removed and `:latest` stays as it was.

`emu run` and `emu ls` compare the image with the base's ID (`emu.base`) and the definition on disk (`emu.def`). A base
rebuilt since (even only its image configuration) or an edited definition is reported (`built on an earlier base`,
`edited since build`). The session runs with a note until `emu build NAME` or `emu build refresh`.

A killed build can leave an `emu-NAME:building` tag, which `emu ls` (and `--json`, in `notes`) names. The next
`emu build NAME` removes its own, and `emu build base`, `all` or `refresh` removes every one no running build holds. A
second `emu build NAME` while one runs refuses; a base build may run beside it, and `emu ls` does not call a running
build's tag a leftover.

Extensions build after the base, in the order named (`all`: name order). A failure is printed as
`image extension NAME not rebuilt: ...` and does not stop the others. That extension keeps its previous `:latest`, so
its sessions run with the `built on an earlier base` note. `emu build` then exits non-zero with
`image extensions not rebuilt, each keeps its previous image: NAME, ...`. After `emu build base`, extensions left on the
earlier base are named on stderr, with `emu build refresh` as the fix.

`image = "NAME"` in a repo's `[repo]` table makes that repo's container sessions run `emu-NAME:latest`. The seed, sync,
export, status and clean helpers keep the base image.

- `emu run` refuses when the image is not built, or was not built by `emu build NAME`, and notes when the base was
  rebuilt after it.
- The Linux VM route runs the Linux golden's copy, so run `emu vm golden linux` after building
  ([which golden a session refuses](linux-vm-route.md#linux-vm-route)).
- The macOS VM route ignores the key, with a note.
- `emu policy show` prints the image (`image ... # default` or `# policy [repo]`), and `emu ls` lists each container
  workspace's extension image and whether it is built.

**Pin drift.** When a session runs an extension, `emu run` compares its `emu.pin.NAME` labels with the host repo and
notes each disagreement on stderr; it does not refuse.

| Pin | Compared with |
|---|---|
| `POSTGRES_MAJOR` | major version of the `postgres:` image in the root's `docker-compose.yml`, `compose.yaml` or `compose.yml` |
| `PLAYWRIGHT_VERSION` | `@playwright/test` version in the root's `pnpm-lock.yaml`, `package-lock.json` or `yarn.lock` (first that has one) |

A missing pin, file or match is skipped. Fix by editing `~/.config/emu/images/NAME/pins`, then `emu build NAME`.

Install everything at build time, pinned by version and sha256: sessions reach only the allowlist, and
`api.github.com` is denied. On a Linux host build-time downloads use the host's network. On macOS they go through the
proxy VM's allowlists ([Building images](#building-images-emu-build)), so a Dockerfile that uses npm declares
`ARG npm_config_registry`, and any other host it downloads from goes in `build-hosts`.

**Templates.** None is enabled by default. `image/extensions/` among emu's assets has (`emu build NAME` names its path
when no extension NAME is defined):

- `web-test`: Chromium and Playwright's libraries, PostgreSQL with `emu-pg`, pnpm, dotenvx, goose, ast-grep, nc.
- `audio-rust`: ALSA/JACK/GL/X11/XCB headers, python3-dev.
- `shell-prompt`: fish 4.x, zsh, actionlint, prek, starship, the Windows GNU target and mingw-w64.
- `java`: Eclipse Temurin JDK, Maven and Gradle. `ruby`: Ruby with Bundler, built from source. `dotnet`: the .NET SDK.
  Each takes its packages from emu's registry proxy
  ([Maven, RubyGems and NuGet](allowlist.md#maven-rubygems-and-nuget)).
- `python-dev`, `neovim-lua` and `moon`.

The README has per-template notes and sizes. To use one, copy it to `~/.config/emu/images/`, edit `pins` to the repo's
own versions, and build it. None needs a session-time host beyond `allow-dev.txt`. A Go lint gate needs none:
`golangci-lint` and `shellcheck` are in the base image (CONTRIBUTING.md "Developing emu in an emu session").

## Stale images

A base build labels the base image `emu.assets=<digest>` of the embedded `image/` files the base Dockerfile reads (not
the extension templates or the helper images' Dockerfiles).

A container session, and every helper that runs the image, refuses with `emu build refresh` as the fix when the label is
missing or is not the binary's, as after a pin bump and `just install` without a rebuild.

With an [agent CLI override](cli-match.md), the image must carry the digest of the override's `image/clis`. The
published image never carries an override, so `emu build` builds the base locally while one is active, and says so.
`emu run` at a terminal offers the rebuild of an image behind the pins in use.

On the macOS VM route a session refuses when the installed `vm-pf` differs from the copy this binary ships (`emu vm
install`). The key forwarder and the MCP gateway are the proxy VM's images, checked by their layers when it boots.

## Reclaiming disk space

[`emu disk`](workspaces.md#disk-use-emu-disk) lists what emu keeps and the command that frees each part. Docker images
are not in it.

emu labels the base image `emu=1`. Between sessions no container uses `emu:latest`, so `docker image prune -af` removes
it, and `emu run` then refuses with `image emu:latest not found` (`try: emu build refresh`), before anything is created.
`docker builder prune -af` removes emu's build cache; Docker cannot label build cache, so there is no exclusion for it.
To prune images but keep emu's:

```
docker image prune -af --filter label!=emu=1
```

The helper images are each tagged `<name>:<digest of embedded sources>` and built from `image/<dir>/Dockerfile`:

| Image | Contents |
|---|---|
| `emu-keyproxy` (`image/keyproxy`) | the key forwarder |
| `emu-mcpgw` (`image/mcpgw`) | the MCP gateway: scratch image with the static `emu-mcpgw` and CA roots, run as user 65532 |
| `emu-goproxy` (`image/goproxy`) | the Go module proxy, the same kind of image; compose runs it as the host user so it can write `$EMU_STATE/gomod`, and never pulls it |

`emu build base` and `all` build them beside the base, `emu build refresh` and `emu up` build a missing one (`emu up`
even when `image.pin` pins it), and `emu run` builds a missing Go module proxy. They carry `emu=1`, so the filter above
keeps them.

Each source change gives a new tag. So a base build removes the other `emu=1` tags of the three once it has the current
ones; `emu up` leaves them. An image a running forwarder, gateway or `emu-goproxy` container still uses is kept, with a
note, until a later base build.

The proxy image (`ubuntu/squid`) is pulled by compose and is not labelled; it is kept while `emu-proxy` is running.
