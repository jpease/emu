# Updating pins

These steps move emu's pinned versions forward. What is pinned:

- Base images (`image/Dockerfile`, the Squid image in `compose.yaml`) as `tag@sha256:digest`.
- The agent CLIs (`claude-code`, `codex`, `gemini-cli`) by `image/clis/package.json` and `package-lock.json`: exact
  versions, plus version and integrity hash of every dependency. They install with `npm ci --ignore-scripts`; only
  `claude-code`'s postinstall runs, through `npm rebuild`, to place its native binary.
- The macOS golden's built-in Node (`nodeVersion` and `nodeSHA256` in `internal/driver/vm/golden_tools.go`): the version
  of the image's pinned Node, with the sha256 of its darwin-arm64 `.tar.gz`.
- Hex and rebar3 in `image/Dockerfile` (`HEX_VERSION`, `EMU_REBAR3_VERSION`, `REBAR3_SHA512`).
- The Linux guest image's inputs in `vm/host/guest/linux/image.env`: the Debian base by published sha512 and sha256, a
  snapshot.debian.org timestamp, Docker's repository key by fingerprint and each Docker package by exact version. To bump
  them:
  - Take a newer dated build from `https://cloud.debian.org/images/cloud/trixie/` (its line in `SHA512SUMS`, and
    `sha256sum` of the tarball and of its `disk.raw`).
  - Take a snapshot timestamp just after it.
  - Take Docker versions at least 7 days old from
    `https://download.docker.com/linux/debian/dists/trixie/pool/stable/arm64/`.
  - Build it (`just linux-image OUT`) and check it in a VM (`emu vm golden linux --file OUT/disk.tar.xz`, then
    `guest.sh check` in a clone). The next release publishes it.

Nothing changes on a rebuild or `up` until you edit a pin. The exceptions are apt packages, an extension's npm packages
(see `image/extensions/README.md`) and an [agent CLI override](cli-match.md), which never changes these pins and is
dropped once a pin bump passes it.

1. **Find what is behind.** `just pins` queries the registries, npm, GitHub, Debian and Docker (it builds nothing). It
   lists each pin that is behind (base images, `uv`, agent CLIs and Bun packages, Hex, rebar3, `semgrep` from
   `image/semgrep-requirements.txt`, and `image.env`) and exits non-zero when any is. The golden's Node is behind when
   it differs from the image's, and a sha256 that differs from nodejs.org's `SHASUMS256.txt` also exits non-zero.
   - **Linux guest image:** a wrong sha512, snapshot or key also exits non-zero.
     - The Debian base is behind when a newer dated build is older than the cooldown.
     - Its sha512 must match Debian's `SHA512SUMS` (the sha256 pins are checked only by the build).
     - The snapshot timestamp must not be older than the base's build date.
     - The key at Docker's key URL must have the pinned fingerprint (skipped with a note without `gpg`).
     - A Docker package is behind when the trixie arm64 index has a newer version whose `.deb` was published before the
       cooldown.
   - **Cooldown:** a pin is behind only when a newer release is at least 7 days old (`PINS_COOLDOWN_DAYS` changes the
     window). A newer release or image digest inside it is noted as "under N days old" and is not a reason to bump.
   - `just audit` scans go.mod and the lockfiles, then runs `osv-scanner scan image` on the built emu image and the
     Squid image (Debian packages, npm trees, toolchains). An image not built or pulled is skipped with a note.
   - `just vuln` runs `govulncheck ./...` against the toolchain in `go.mod`'s `toolchain` line.
   - `just audit` and `just vuln` are report-only. Neither they nor `just pins` cover the release binaries (`just`,
     `cargo-nextest`, `cargo-deny`, `gitleaks`, `shellcheck`, `golangci-lint`, `cargo-audit`, `cargo-machete`), and
     `just pins` does not cover the Go toolchain. Bump those and extension `pins` by hand, replacing each sha256 with the
     release asset's (its published checksum file, or the GitHub release's asset digest).
2. **Edit the pin.** Take the new digest from `docker buildx imagetools inspect <tag>` (the top-level `Digest:`), or the
   new version from `npm view <package> version`.
   - Agent CLI: edit `image/clis/package.json`. Regenerate the lock with
     `npm install --package-lock-only --ignore-scripts --before=<cutoff>` in `image/clis`, `<cutoff>` being the UTC time
     the cooldown ago. Review the lock diff (new packages, changed `hasInstallScript`).
   - Then capture the CLIs' requests again with `internal/keyproxy/testdata/capture/run.sh` and run
     `go test ./internal/keyproxy`. A capture the forwarder refuses means the filter needs review. Do not edit the fixture to make it pass.
   - `gitleaks`: also bump `.github/workflows/secrets.yml` and `ci/secrets/scan.sh`. Then put the SHA-256 of the new
     version's `config/gitleaks.toml` in `ci/secrets/rules.sh`, run it, and review the change to
     `internal/importer/gitleaks.toml`, the rules of every secret scan. A test fails while the versions differ.
   - rebar3: replace `REBAR3_SHA512` with `shasum -a 512` of the release's `rebar3` file.
   - `semgrep`: regenerate `image/semgrep-requirements.txt` with the command in its header, the old file in place as the
     `-o` target so uv keeps the other pins. Keep the header's dependency overrides until the new semgrep allows the fixed
     versions.
   - A new Squid, Node, Go, Elixir or uv release series also needs a new tag.
   - Node: set `nodeVersion` to the new image's `NODE_VERSION`, and `nodeSHA256` from
     `https://nodejs.org/dist/v<version>/SHASUMS256.txt`.
3. **Rebuild.** Skim the upstream release notes (Squid is the egress boundary), then run `emu build refresh` and
   `emu up`.
   - A bumped image pin makes sessions refuse until `emu build refresh` has run.
   - A changed Squid pin or `squid.conf.in` recreates the proxy on the next `emu run`/`emu up` when no sessions are live
     (`emu reload` otherwise).
   - For the macOS VM route, keep `agentCLIs` in `internal/driver/vm/golden_tools.go` matching `image/clis` (a test checks
     it), then run `emu vm golden provision`.

On a Linux host, after each Docker Engine update, also run `just integration-images` and `just integration`. An update
can change how `--internal` networks, the isolated gateway mode (`gateway_mode_ipv4=isolated`) or `docker exec` behave,
and session isolation depends on all three.
