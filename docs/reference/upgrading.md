# Upgrading

[install.md](../install.md#upgrading) has the upgrade commands (`git pull && just install && emu doctor`, then `emu build
refresh`; with a release tarball, unpack the new one and run `./emu install` in it instead of the first two). This
section lists what else an existing install may have to redo, and what to do about a VM session that was killed.

**Before you upgrade, with the old build still installed.** If a macOS VM session was killed before it exported, its
clone is in `vm_dir/sessions/`. Running `emu import` in that repo boots the clone and exports it into the store. A clone
made by an older build has no `Started` record, so the new build treats it as one that never started. It deletes the
clone, with a note, on the next `emu run`, `emu rm`, `emu reap` or `--fresh`.

**What to redo after some upgrades:**

- **Container image.** A change to what `image/` contains changes the image's digest, so the first session after the
  upgrade is refused until `emu build refresh` has pulled or built the new image. At a terminal, `emu run` of an agent
  tool offers to run that rebuild (and, on the Linux VM route, `emu vm golden linux` after it) before refusing.
- **Agent CLI override.** An override `emu run` matched from the host is suspended, with one notice, when the
  upgrade changes `image/clis`: nothing builds from it until the next `emu run` of that tool matches again. One the
  new pins have caught up with is dropped. `emu pins reset` removes overrides by hand
  ([Matching the host's agent CLI versions](cli-match.md#after-an-emu-upgrade)).
- **Proxy.** An upgrade that changes the shipped allowlists leaves the running proxy on the older ones. The next
  session start replaces it when no session runs, and is refused, naming `emu reload`, while one does. Run
  `emu reload` when no session needs its connections. `emu doctor --task REPO` reports it as `proxy`.
- **Linux VMs without a network device.** A golden or build bundle made by v0.5.0 or before answers ssh only over a
  network device, which Linux VMs no longer have, so every VM session is refused with `emu vm golden linux` until you
  run it once. The proxy VM is then made again from the new golden, and its Go module cache starts empty. Before you
  upgrade, with the old build still installed:
  - end your sessions and run `emu vm proxy stop`. A proxy VM the old build left running is refused, naming that
    command;
  - run `emu import` in each repo whose Linux VM session was killed before it exported (its clone is in
    `vm_dir/linux-sessions/`). The new build keeps such a clone but cannot reach its guest: only the old build can
    export the work in it. `emu run --fresh --force` discards it.
- **macOS VM route, host helper.** `emu vm install` grants four commands (`vm-pf up`, `down`, `check` and
  `neighbours`). Run `sudo emu vm install` again after an upgrade that changes `vm-pf`. `emu vm doctor` says when the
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
- **`emu policy show --json` path lists.** `settings[].value` is an array of paths for `include`, `context`, `siblings`
  and `build_output`. Before, it was one string with the paths joined by spaces. A script that reads it as a string must
  read the array instead, where each path with a space is one element. See
  [Checking the result](policy-file.md#checking-the-result-emu-policy-show).
- **Lead-agent profiles.** When the profiles' rules get stricter, run `emu host setup claude|codex|omp REPO` again for
  each repo you set up. `emu host check REPO` reports a profile that differs from the one the new build would write and
  exits non-zero. `emu lead` also rewrites the profile at its next launch.
