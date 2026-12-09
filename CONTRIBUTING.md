# Contributing

This page covers how to build emu, check a change and submit it, then the rules for fuzzing, style and integration
tests.

## Build and check

Install the tools listed under [Requirements](README.md#requirements) in the README. Then:

```sh
just build         # bin/emu and its helpers (listed below); macOS only
just check-fast    # vet, golangci-lint, go test, bash -n, shellcheck
just check         # check-fast plus `docker compose config` and, when Swift is installed, vm-test
just worktree-setup  # maintainer only: in a linked git worktree, link the main checkout's local commit hooks (a clone without them has nothing to link)
just vm-test       # Swift unit tests of bin/emu-vm's parsing, stop logic and locks; boots no VM
just audit         # report-only: advisories in go.mod, the lockfiles, the built emu image and the Squid image (osv-scanner)
just vuln          # report-only: govulncheck of the Go code, against the toolchain pinned in go.mod
just vm-check      # print bin/emu-vm's signature; fails without com.apple.security.virtualization
```

`just build` starts with `scripts/preflight.sh`, which exits on any system but macOS, so the build runs on macOS only.
It makes:

- `bin/emu`;
- `bin/emu-keyproxy`, the macOS VM route's host key forwarder;
- `bin/emu-mcpgw`, the MCP gateway;
- `bin/emu-taskctl`, the MCP front a host agent's tool starts;
- `bin/emu-vm`, the Swift VM tool in `vm/`;
- `bin/emu-confirm`, the `emu land` window;
- `bin/emu-precheck-<os>-<arch>`, the import pre-check, one per session platform.

## Submitting a change

- Run `just check` before you push.
- Use Conventional Commits for commit messages.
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
  then ignores your global and system config and commits as `test`, so a `commit.gpgsign` or hook of yours never runs
  in a test. A new package that commits in a test needs the same line. The docker package's integration tests pass
  `-c commit.gpgsign=false` and their own identity instead.
- The scripts in `vm/host/` stay Bash and must run under the system bash 3.2.
- Record a design decision, with its reason, in DECISIONS.md:
  - A new `###` entry ends its heading in `{#D-NNN}` with the next unused number.
  - It goes into a topic of the index at the top of the file.
  - Code comments and docs cite it by that ID (`DECISIONS D-042`).
  - IDs are never reused or renumbered.
  - `go test .` (`decisions_test.go`, part of `just check`) fails on a missing or repeated ID, an entry absent from
    the index, and a cited ID that does not exist.
- Write prose plainly: no filler, no marketing words, no emojis, no project history. State what the code does and why.
- Use Conventional Commits for commit messages.

## Integration tests

`just integration` runs the `integration`-tagged tests, which start real containers and macOS VM sessions. They are
opt-in and not part of `just check`. They need:

- Docker Desktop;
- the built image (`emu build refresh`);
- for the VM tests, the macOS VM route set up (`emu vm install`, which needs sudo, and a golden image).

`TestImageHasNoWorldWritableFiles` and `TestImageSetuidBinariesAreKnown` run `find` over the built image in a
network-less container. `just test` checks the Dockerfile's side of the first one statically.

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
