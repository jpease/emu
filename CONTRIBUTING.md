# Contributing

This page covers how to build emu, check a change and submit it, then the rules for fuzzing, style and integration
tests.

## How emu is written

I utilize coding agents while working on emu's code and documentation. I decide what gets built and record design
decisions in DECISIONS.md. Changes have to pass the checks above and CI before they are released.

## Build and check

Install the tools listed under [Requirements](docs/install.md#requirements). Then:

```sh
just build         # bin/emu and its helpers (listed below); macOS only
just check-fast    # vet, golangci-lint, bash -n, shellcheck, gofmt, and a vet of the staged files; no tests
just check         # check-fast plus go test, `docker compose config` and, when Swift is installed, vm-test
just worktree-setup  # maintainer only: in a linked git worktree, link the main checkout's local commit hooks (a clone without them has nothing to link)
just vm-test       # Swift unit tests of bin/emu-vm's parsing, stop logic and locks; boots no VM
just audit         # report-only: advisories in go.mod, the lockfiles, the built emu image and the Squid image (osv-scanner)
just vuln          # report-only: govulncheck of the Go code, against the toolchain pinned in go.mod
just vm-check      # print bin/emu-vm's signature; fails without com.apple.security.virtualization
```

`just build` starts with `scripts/preflight.sh`, which exits on any system but macOS, so the build runs on macOS only.
`just go-bins` builds the Go binaries alone, on any host: all that emu on Linux needs.
The checkout's path must not contain a single quote: `just build` refuses it before it builds anything, because the path goes into `bin/emu`'s `-ldflags` value (#230). Clone the repo to a path without one.
It makes:

- `bin/emu`;
- `bin/emu-taskctl`, the MCP front a lead agent's tool starts;
- `bin/emu-vm`, the Swift VM tool in `vm/`;
- `bin/emu-confirm`, the `emu land` window;
- `bin/emu-precheck-<os>-<arch>`, the import pre-check, one per session platform.

## Submitting a change

- Run `just check` before you push.
- CI scans the whole history for secrets. `ci/secrets/scan.sh` runs the same scan locally (it needs the gitleaks version
  the script names). A `gitleaks:allow` comment does not exempt a line there: add a false positive's exact value to
  `.gitleaks.toml`. The rules are `internal/importer/gitleaks.toml`, which `ci/secrets/rules.sh` writes.
- Use Conventional Commits for commit messages.
- Add a user-visible change to Unreleased in [CHANGELOG.md](CHANGELOG.md). Before tagging a release, rename that
  section to the version and date and add its compare link: the release workflow publishes the tag's section as the
  release notes and fails without one.
- Publish a release's images before tagging it, so its tarballs pull them (DECISIONS D-528):
  1. On `main`, run the release-image workflow and the release-linux-image workflow by hand (Actions, Run workflow;
     for release-linux-image, uncheck `build_only`).
  2. Copy the lines their summaries print into `image.pin` and `linux-image.pin`, and merge them into `main` through a
     pull request. A workflow that finds its image already pinned prints the existing line.
  3. Check with `go run ./ci/image-assets -check-pins`, then tag that commit of `main`. The release workflow runs the
     same check and refuses a tag that fails it.
  - Every job that publishes waits for the owner's approval of the `release` environment, on the run's page
    (DECISIONS D-831).
- Record any design decision in DECISIONS.md (see [Style](#style)).

## Developing emu in an emu session

You can work on emu's own repo from an emu `dev` session, on either route. emu's repo contains `vm/Package.swift`, so
Apple-repo detection sends it to the macOS VM route unless the policy pins `route`.

- **macOS VM route (fuller):** give the golden `vm_tools` for `go`, `just`, `golangci-lint` and `shellcheck` at the
  versions the repo uses. `just check` then runs everything but `config`, including the darwin-only code and the Swift
  tests. It takes one of the two VM slots and boots a clone per session.
- **Container route (lighter):** pin `route = "container"` in the repo's table. No image extension is needed: the base
  image has Go, `just`, `golangci-lint` and `shellcheck`. `just check` runs vet, golangci-lint, the Go unit tests on
  Linux, `bash -n`, shellcheck and gofmt. It says `config` and `vm-test` are skipped (no docker, no Swift).

On both routes, Go modules come through emu's module proxy, and `config` skips itself without docker.

These stay on the host:

- `just install` (launchd);
- `just integration`;
- running emu itself, which needs docker (not available in a session) or Virtualization.framework on the host.

Bring the work back with `emu import` and `emu review`, and run the host's `just check` before pushing.

## Fuzzing

Every parser of bytes a session wrote has a native Go fuzz target: `Fuzz*` in `fuzz_test.go` beside it, and
`FuzzInstructions` in `internal/imageext`. Each target states an invariant:

- `ParseDraft` never accepts a rune `unsafeRune` refuses.
- `parseRawDiff` and `parseLogRaw` round-trip every path.
- The risky classifier ignores ASCII case.
- `Sanitize` leaves no control, C1 or bidi rune.
- TOML reads back what `TOMLString` wrote, and `SanitizeLine` changes nothing in it.
- `parseImagePath` round-trips every path it accepts, and its digest names a cache file under the image route's
  directory.
- The terminal relay's filter gives the same output however its input is cut, and drops nothing from its own output.

`just test` runs their seed corpora as ordinary tests. Fuzzing itself is manual. Keep it short on a shared machine:

```sh
go test ./internal/ghctx -run '^$' -fuzz '^FuzzParseDraft$' -fuzztime 30s -parallel 2
```

A failure writes its input to `testdata/fuzz/<Target>/` beside the test. Fix the parser and keep that file as a
regression seed. A new parser of session bytes gets a target in the same change.

## Style

- Keep decision logic in pure functions that take values and return values. Keep process, filesystem and Docker calls
  in thin wrappers around them, and test the pure part directly.
- A package whose unit tests run git has `func TestMain(m *testing.M) { testgit.Main(m) }` (`internal/testgit`). git
  then ignores your global and system config and the config an emu session sets in the environment (`GIT_CONFIG_COUNT`
  and the rest), and commits as `test`, so a `commit.gpgsign` or hook of yours never runs
  in a test. A new package that commits in a test needs the same line. The docker package's integration tests pass
  `-c commit.gpgsign=false` and their own identity instead.
- The scripts in `vm/host/` stay Bash and must run under the system bash 3.2.
- Record a design decision, with its reason, in DECISIONS.md:
  - A new `###` entry ends its heading in `{#D-NNN}` with a number above the highest one, or the next number of the
    ID block the branch was given. IDs increase in file order and may have gaps (DECISIONS.md, "IDs and index").
  - It goes into a topic of the index at the top of the file.
  - Code comments and design docs cite it by that ID (`DECISIONS D-042`). User-facing pages don't cite IDs.
  - IDs are never reused or renumbered.
  - `go test .` (`decisions_test.go`, part of `just check`) fails on a missing, repeated or decreasing ID, an entry
    absent from the index, and a cited ID that does not exist.
- Write prose plainly: no filler, no marketing words, no emojis, no project history. State what the code does and why.
- In documentation, write one main fact per sentence and break up long blocks. Each page answers one reader's question,
  with edge cases after the main path or in a reference page. State a limit once and link to it.
- Show only output you captured from a real run.
- Use Conventional Commits for commit messages.

## Integration tests

`just integration` runs the `integration`-tagged tests, which start real containers and, on macOS, VM sessions. They are
opt-in and not part of `just check`. They need:

- a Docker engine (Docker Desktop on macOS);
- the tests' instance's images (see [Your emu stays running](#your-emu-stays-running));
- for the VM tests, the macOS VM route set up (`emu vm install`, which needs sudo, and a golden image).

What runs depends on the host, because emu has its container route on a Linux host only (D-512):

| Tests | macOS | Linux |
|---|---|---|
| docker package: the tests that call the driver or its containers directly | yes | yes |
| docker package: the tests that go through `emu run`, `emu import` or `emu reap` | no: skipped, and listed at the end of the run | yes |
| proxy package | yes | yes |
| vm package | yes | no |

The `integration` job of `.github/workflows/linux.yml` runs the Linux column on every pull request and push to `main`,
except one that changes only documentation (`ci/changes/integration.sh` names the paths). A new docker test
starts with `needContainerRoute(t)` when it runs the emu command, else with `needDocker(t)`. A docker or proxy test that
lacks what it needs (Docker, an image, disk space, the network) fails; it does not skip.

`TestImageHasNoWorldWritableFiles` and `TestImageSetuidBinariesAreKnown` run `find` over the built image in a
network-less container. `just test` checks the Dockerfile's side of the first one statically.

### Two processes on Linux

On a Linux host `just integration` starts two `go test` processes at once, each as an emu instance of its own:

| Part (`EMU_IT_PART`) | Instance | Tests |
|---|---|---|
| `keys` | `it2` | the docker package's `TestKeyProxy*` and `TestMCP*`, and the proxy package |
| `rest` | `it` | every other test of the docker package |

`internal/testinstance` selects a part's tests by name. `TestLinuxRecipeRunsEveryTestOnce` there, part of `just test`,
reads the recipe and fails when an integration test runs in no process or in two, or when a process has none.

`EMU_IT_PART=keys just integration` (or `rest`) runs one part alone, and `EMU_IT_SHARD=1/2` with it runs one share of
the docker package's tests in that part. CI gives each part a runner of its own and splits `rest` over two;
`TestWorkflowRunsEveryTestOnce` fails when the workflow's entries leave a test out or run it twice.

The output of each process is printed whole, under its name, once both have ended. Either one failing fails the run. So
does a container or network of the tests that is still there up to 90 seconds later: the run lists what is left and
removes it. Ctrl-C stops both processes and removes their containers and networks.

A new docker test must hold beside another instance's tests:

- Limit a Docker listing to its own objects, by the session's name or the label `emu.instance.name`.
- Give a fixed name or host port to one test only.
- Each instance has an `EMU_HOST_STATE` of its own, and so its own container memory budget: 14 GiB on a 16 GB host. A
  test that runs two sessions at once gives them a small `--mem`.
- Free space on Docker's disk is shared. A test that measures it calls `testinstance.QuietDisk(t)`. A `keys` test that
  builds an image or runs a session starts with `testinstance.WritesDisk(t)`; the two wait for each other.

With `EMU_IT_INSTANCE` set there is one instance, so one process runs every test.

### The Linux route in a checkout (macOS)

On macOS a session's image comes from the Linux golden, which loads it from emu's image cache (D-512). When a branch
changes `image/` or a helper's sources, `image.pin` has no published image for them, so the first golden can't hold
one. Build it in a build VM and make the golden again:

```sh
emu vm golden linux                       # makes the build bundle only, and names the next command
emu build base                            # builds emu:latest and the helpers in a build VM (with --local: always)
emu vm golden linux                       # the golden, with those images in it
```

The build VM takes a Linux VM slot and counts against `vm_mem`. Its network is the proxy VM's dev allowlists and the
Debian archive; the host pulls every image a Dockerfile names. With no golden yet, the proxy VM clones the build bundle.
These images are in emu's cache, which Docker does not read, so the integration tests below need their own.

### Your emu stays running

The docker and proxy packages' integration tests run as an emu instance of their own (`TestMain`,
`internal/testinstance`), so an installed emu keeps its proxy, containers, networks, volumes, images and state while
they run. Whatever your environment says, the instance `it` sets:

- `EMU_INSTANCE=it`: the proxy stack is `emu-it-proxy` and `emu-it-goproxy`, helper images are `emu-it.emu-*`, and
  everything they create carries `emu.instance.name=it`;
- `EMU_PORT_BASE=4128` and the pools `172.31.64.0/18`, `172.31.128.0/18` and `172.31.192.0/18`;
- `EMU_IMAGE=emu-it.emu:latest`, the instance's own image;
- `EMU_STATE` and `EMU_TMP` in a scratch directory, removed afterwards.

The second instance of a Linux run, `it2`, has the same under its own name, with `EMU_PORT_BASE=5128` and the pools
`172.28.64.0/18`, `172.28.128.0/18` and `172.28.192.0/18`.

The tests do not build the session image. Build it into your Docker first, from the checkout's root:

```sh
just integration-images
```

On a Linux host this runs `emu build` for both instances, the second from the layers Docker then has, and builds the
`shell-prompt` extension one test needs. On macOS, where `emu build` does not put images in Docker, it runs the same
`docker build`, with your agent CLI override if one is active. Set `BUILDX_BUILDER` to a docker-container
builder with a CPU cap to keep the session image's build from taking the whole machine. Run it again after a change to
`image/`: with `emu-it.emu:latest` missing or built from other assets, the docker package fails before any test and
names this command.

To delete everything the tests' instance has in Docker, those images included, run
`EMU_INSTANCE=it bin/emu down --purge`, and on Linux the same with `EMU_INSTANCE=it2`
([Deleting an instance](docs/reference/environment.md#deleting-an-instance-emu-down---purge)).

The docker package stops its instance's proxy stack when it ends. After a full passing run on a Linux host it writes
`verified.json` into your default instance's state directory (`~/.local/state/emu`), the only file a test run writes
outside its instance, so your `emu run` knows this Docker engine passed.

### Your config stays out

The docker package's integration tests run emu with `EMU_CONFIG` set to an empty scratch directory (`TestMain` in
`internal/driver/docker/integration_test.go`), whatever your environment says. So your `~/.config/emu` policy and env
file do not reach them. Otherwise a `mem` in your policy would change the 6 GiB limit they assert, and your keys would
go into their sessions. A test that needs a policy or keys writes its own into a scratch directory and sets
`EMU_CONFIG` to it.

### Key forwarder tests

The `TestKeyProxy*` tests check the key forwarder with fake keys and never reach a provider. They build the forwarder,
and an emu (`bin/emu-keytest`), with the `integration` tag. The tag adds two test-only overrides:

- the forwarder's upstream, set by the linker (`internal/keyproxy/upstream_integration.go`);
- the forwarder image `emu run` uses (`EMU_TEST_KEYPROXY_IMAGE`, `internal/driver/docker/keyimage_integration.go`).

Neither exists in a build without the tag; `internal/keyproxy/override_test.go` fails if one leaks into a production
build. A run takes about five minutes, most of it the waits for a killed session's deadline and for the reap grace
period.
