# Upgrading

[`emu upgrade`](../install.md#upgrading), run from the new build, installs it and renews what it made on this host. It
does not edit your policy, credentials or scripts. This page says what each step is for, what is left to you, and what to
do about a VM session that was killed. Coming from 0.6.1, follow [0.6.1 to 0.7.0](#061-to-070).

**Before you upgrade, with the old build still installed.** If a macOS VM session was killed before it exported, its
clone is in `vm_dir/sessions/`. Running `emu import` in that repo boots the clone and exports it into the store. A clone
made by an older build has no `Started` record, so the new build treats it as one that never started. It deletes the
clone, with a note, on the next `emu run`, `emu rm`, `emu reap` or `--fresh`. `emu upgrade` finds such clones and stops
before it installs the new build.

`emu upgrade` renews what is out of date of these: the container image and the image extensions, the Linux golden, the
proxy, and on a host with the macOS VM route the host helper and the macOS golden. The rest of this list is yours to do.

## 0.6.1 to 0.7.0

Keep this order. 0.6.1 refuses the new policy keys, and 0.7.0 refuses `linux_vm_mem` before it can export anything.

1. With 0.6.1 still installed, end your sessions and run `emu import` in each repo whose VM session was killed before it
   exported.
2. Fetch 0.7.0 and build it, without installing: unpack the release tarball, or `git pull && just build` (on Linux
   `just go-bins`). Do not run `just install` first. `emu upgrade` installs, after it has looked for unexported work with
   0.6.1 still in place.
3. Change what applies to you in `~/.config/emu/policy.toml`, the env file and your scripts:
   - rename `linux_vm_mem` to `vm_mem`. It now caps macOS, Linux and proxy VMs together;
   - add `paths` to each `[credential.NAME]` table (`paths = ["/"]` for every path);
   - remove from `[repo]` tables `ghcr.io`, `pkg-containers.githubusercontent.com`, `plugins.gradle.org`,
     `rubygems.org`, `www.nuget.org`, `central.sonatype.com` and `ossrh-staging-api.central.sonatype.com`: emu serves
     their content itself;
   - remove `upload.pypi.org` and `test.pypi.org` from `[repo]` tables and `verify_allow`;
   - in the env file, set `CLAUDE_CODE_OAUTH_TOKEN` (`claude setup-token`) or `ANTHROPIC_API_KEY`. In a repo whose HOME
     holds a `/login`, run `emu clean --home`, or set `claude_login = true` in its `[repo]` table to keep that login;
   - a `dev` session that opens github.com itself (`curl`, prebuilt npm downloads, SwiftPM binary targets) needs
     `github.com` and its download host in the repo's `allow_dev`. Nothing can be pushed to GitHub from a session;
   - a repo that downloads Playwright's browsers needs `cdn.playwright.dev` in `allow_dev`, and a copy of the `web-test`
     extension needs it in `build-hosts`;
   - private Hex organizations do not work in sessions;
   - a `--net llm` run on issue text from outside collaborators needs `allow_public_tracker` when it has `web_search`,
     `web_fetch`, `claude_login`, a host in `allow_llm`, an MCP server with `read` or `auto` tools, or is codex or gemini
     without a key or shared login on the host;
   - an OpenAI client of your own must not set a `network_policy` other than `disabled`, or send back
     `code_interpreter_call` items that name a container;
   - remove from `home_exclude` claude's rules, plugins, output styles, workflows, agent memory and scripts, and
     `.zlogin` and `.zlogout`: a policy that names one does not load;
   - set `raw_terminal = true` in a repo whose tool must copy to your clipboard;
   - to run `mix local.hex` in a Linux session, set a writable `MIX_ARCHIVES` first;
   - in scripts, replace `emu import --accept-risky` for secrets with `--accept-secrets` (needs a terminal).
4. Run `emu upgrade --dry-run` from the new build (`./emu` or `bin/emu`), then `emu upgrade`.
5. Start a session in each repo. emu now scans the history, `home_seed`, `siblings` and `context` files with `gitleaks`,
   exempting no path, and refuses a secret: rotate a real key, add a history false positive's printed line to the repo's
   `acknowledged_secrets`, or narrow the copied paths.

## Every upgrade

**What some upgrades need:**

- **Container image.** When `image/` changes, the first session is refused until `emu build refresh`
  ([Stale images](images.md#stale-images)). At a terminal, `emu run` of an agent tool offers to run that rebuild (and, on
  the Linux VM route, `emu vm golden linux`) before refusing.
- **Agent CLI override.** An upgrade that changes `image/clis` suspends or drops an override
  ([After an emu upgrade](cli-match.md#after-an-emu-upgrade)).
- **Proxy.** An upgrade that changes the shipped allowlists leaves the running proxy on the older ones. Run `emu reload`
  when no session needs its connections ([Reloading the proxy](allowlist.md#reloading-the-proxy)).
  `emu doctor --task REPO` reports it as `proxy`.

- **Linux VMs without a network device.** After upgrading from v0.5.0 or before, run `emu vm golden linux` once: every
  VM session is refused, naming it, until you do. An older golden or build bundle answers ssh only over a network
  device, which Linux VMs no longer have. The proxy VM is then made again from the new golden, and its Go module cache
  starts empty. Before you upgrade, with the old build still installed:
  - end your sessions and run `emu vm proxy stop`. A proxy VM the old build left running is refused, naming that
    command;
  - run `emu import` in each repo whose Linux VM session was killed before it exported (its clone is in
    `vm_dir/linux-sessions/`). The new build keeps such a clone but cannot reach its guest: only the old build can
    export the work in it. `emu run --fresh --force` discards it.
- **macOS VM route, host helper.** `emu vm install` grants four commands (`vm-pf up`, `down`, `check` and
  `neighbours`). Run `emu vm install` again after an upgrade that changes `vm-pf`. `emu vm doctor` says when the
  installed helper or the sudoers rule no longer matches the binary.
- **macOS VM route, golden image.** Run `emu vm golden provision` once. `emu run` refuses a golden without a
  `.session-host-key` marker before booting. Provisioning also loads a pf filter in the guest, which an older golden
  lacks. `provision` says "already holds these inputs" when the installed `emu` binary is older than your checkout: run
  `just install` first.
- **macOS VM route, base image.** A base image that still keeps the admin password typed in Setup Assistant fails `emu
  vm golden provision` and `emu vm doctor`, which name the marker `/etc/emu/admin-password-kept`. Delete `base.bundle`
  in `vm_dir`, run `emu vm golden create IPSW` again and then `emu vm golden provision`. This needs the
  manual Setup Assistant step only where emu cannot set the image up by itself
  ([apple.md](../apple.md#setting-up-the-base-image)).
- **`emu host run` is now `emu lead`.** Change scripts, notes and shell history: `emu lead claude|codex|omp REPO`. Profiles
  you already wrote stay valid and are rewritten at each launch; with none, `emu lead` writes the default.
- **Host credentials.** A `[credential.NAME]` table without `paths` is now a policy error. Add the path prefixes the
  sessions need, or `paths = ["/"]` for every path. A repo gets a credential only when its `[repo]` table lists it in
  `credentials`. `emu policy show REPO` prints the line to add.
- **`emu policy show --json` path lists.** `settings[].value` is an array of paths for `include`, `context`, `siblings`
  and `build_output`. Before, it was one string with the paths joined by spaces. A script that reads it as a string must
  read the array instead, where each path with a space is one element. See
  [Checking the result](policy-file.md#checking-the-result-emu-policy-show).
- **Lead-agent profiles.** When the profiles' rules get stricter, run `emu host setup claude|codex|omp REPO` again for
  each repo you set up. `emu host check REPO` reports a profile that differs from the one the new build would write and
  exits non-zero. `emu lead` also rewrites the profile at its next launch.
