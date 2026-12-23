# Updating pins

These steps move emu's pinned versions forward. What is pinned:

- Every base image (`image/Dockerfile`, the Squid image in `compose.yaml`) is pinned `tag@sha256:digest`.
- The agent CLIs (`claude-code`, `codex`, `gemini-cli`) are pinned by `image/clis/package.json` and `package-lock.json`: exact versions, plus the version and integrity hash of every package they pull in. They are installed with `npm ci --ignore-scripts`. Only `claude-code`'s own postinstall runs, through `npm rebuild`, to put its native binary in place.
- Hex and rebar3 are pinned in `image/Dockerfile` (`HEX_VERSION`, `EMU_REBAR3_VERSION`, `REBAR3_SHA512`).
- The Linux guest image's inputs are pinned in `vm/host/guest/linux/image.env`: the Debian base by its published
  sha512 and sha256, a snapshot.debian.org timestamp, Docker's repository key by fingerprint and each Docker package by
  exact version. `just pins` checks them (step 1). To bump, take a newer dated build from
  `https://cloud.debian.org/images/cloud/trixie/` (its line in `SHA512SUMS`, and `sha256sum` of the tarball and of its
  `disk.raw`), a snapshot timestamp just after it, and Docker versions at least 7 days old from
  `https://download.docker.com/linux/debian/dists/trixie/pool/stable/arm64/`. Build it (`just linux-image OUT`), check
  it in a VM (`emu vm golden linux --file OUT/disk.tar.xz`, then `guest.sh check` in a clone), and the next release
  publishes it.

Nothing changes on a rebuild or `up` until you edit a pin. The exceptions are apt packages, an extension's npm packages (see `image/extensions/README.md`), and an agent CLI override: a host version `emu run` matched for this host. Its lock is generated at build time and shown, not reviewed and committed, and it never changes these pins, `just pins`, `just audit` or `image.pin` ([Matching the host's agent CLI versions](cli-match.md)). An override is dropped once a pin bump passes it.

1. **Find what is behind.** `just pins` queries the registries, npm, GitHub, Debian and Docker (it builds nothing). It lists each pin that is behind: the base images, `uv`, the agent CLIs and Bun packages (read from `image/clis/package.json`), Hex, rebar3 and `semgrep` (from `image/semgrep-requirements.txt`), and the Linux guest image's inputs (`image.env`). It exits non-zero when any pin is behind.
   - **Linux guest image:** the Debian base is behind when a dated build in `https://cloud.debian.org/images/cloud/trixie/` is newer and dated before the cooldown; its pinned sha512 must be the one Debian's `SHA512SUMS` lists (the sha256 pins are checked only by the build); the snapshot timestamp must not be older than the base's build date; the key at Docker's key URL must have the pinned fingerprint (skipped with a note when `gpg` is not installed); and each Docker package is behind when the repository's trixie arm64 index has a newer version whose `.deb` was published (its `Last-Modified`) before the cooldown. A wrong sha512, snapshot or key also exits non-zero.
   - **Cooldown:** a pin counts as behind only when a release at least 7 days old is newer (`PINS_COOLDOWN_DAYS` changes the window). A newer release or image digest inside the window is noted as "under N days old" and is not a reason to bump.
   - The Go toolchain and the release binaries listed below are outside `just pins`.
   - `just audit` scans go.mod and the lockfiles (`image/clis`' among them). It then runs `osv-scanner scan image` on the built emu image and the Squid image, covering the Debian packages, npm trees and toolchains in the image. An image that is not built or pulled is skipped with a note.
   - `just vuln` runs `govulncheck ./...` against the Go toolchain pinned by `go.mod`'s `toolchain` line.
   - `just audit` and `just vuln` are report-only. Neither covers the release binaries (`just`, `cargo-nextest`, `cargo-deny`, `gitleaks`, `shellcheck`, `golangci-lint`, `cargo-audit`, `cargo-machete`) or an extension's `pins`. Bump those by hand, replacing each sha256 with the release asset's (its published checksum file, or the GitHub release's asset digest).
2. **Edit the pin.** Take the new digest from `docker buildx imagetools inspect <tag>` (the top-level `Digest:`), or the new version from `npm view <package> version`, and edit the pin.
   - For an agent CLI, edit `image/clis/package.json`. Regenerate the lock with `npm install --package-lock-only --ignore-scripts --before=<cutoff>` in `image/clis`, where `<cutoff>` is the UTC time the cooldown ago, so the packages the CLIs pull in respect it too. Review the lock diff (new packages, changed `hasInstallScript`).
   - Then capture the CLIs' requests again with `internal/keyproxy/testdata/capture/run.sh` and run `go test ./internal/keyproxy`. A capture the forwarder refuses is a filter to review, not a fixture to edit.
   - For rebar3, replace `REBAR3_SHA512` with `shasum -a 512` of the release's `rebar3` file.
   - For `semgrep`, regenerate `image/semgrep-requirements.txt` with the command in its header, the old file in place as the `-o` target so uv keeps the other pins. Keep the header's dependency overrides until the new semgrep allows the fixed versions.
   - A new Squid, Node, Go, Elixir or uv release series also needs a new tag.
3. **Rebuild.** Skim the upstream release notes (Squid is the egress boundary), then run `emu build refresh` and `emu up`.
   - A bumped image pin makes sessions refuse until `emu build refresh` has run.
   - A changed Squid pin or `squid.conf.in` recreates the proxy on the next `emu run`/`emu up` when no sessions are live (`emu reload` otherwise).
   - For the macOS VM route, `agentCLIs` in `internal/driver/vm/golden_tools.go` carries the same versions. A test checks them against `image/clis`, and checks that every locked package has an integrity value. Run `emu vm golden provision` to publish a golden with them.

On a Linux host, after each Docker Engine update, also run `just integration-images` and `just integration`. An update can change how `--internal` networks, the isolated gateway mode (`gateway_mode_ipv4=isolated`) or `docker exec` behave, and the session isolation depends on all three.
