# Upgrading

[`emu upgrade`](../install.md#upgrading), run from the new build, takes every step an upgrade needs on this host. This
section says what each step is for, what `emu upgrade` leaves to you, and what to do about a VM session that was killed.

**Before you upgrade, with the old build still installed.** If a macOS VM session was killed before it exported, its
clone is in `vm_dir/sessions/`. Running `emu import` in that repo boots the clone and exports it into the store. A clone
made by an older build has no `Started` record, so the new build treats it as one that never started. It deletes the
clone, with a note, on the next `emu run`, `emu rm`, `emu reap` or `--fresh`. `emu upgrade` finds such clones and stops
before it installs the new build.

`emu upgrade` renews what is out of date of these: the container image and the image extensions, the Linux golden, the
proxy, and on a host with the macOS VM route the host helper and the macOS golden. The rest of this list is yours to do.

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
