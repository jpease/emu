#!/bin/bash
# Seeds the repo's writable rustup state (RUSTUP_HOME, under HOME) from the image's toolchain in /opt/rustup, then
# runs the session command. It links instead of copying: a toolchain's big files stay symlinks into the read-only
# image, so the first session downloads nothing and costs little (librustc_driver, about 105 MB, is the one big
# copy: see link_tree). Only the directories rustup writes to when it adds a component or target (bin, lib/rustlib,
# lib/rustlib/<triple>/bin and lib/rustlib/<triple>/lib) are real; their files are links except rustlib's metadata,
# which is copied. Idempotent; a failure never blocks the session.
#
# HOME persists between sessions, so at every start the image toolchains' bin links are restored (relink_bin): the
# image's cargo and rustc are not replaced through ~/.rustup/toolchains/<image toolchain>/bin. A rust-toolchain.toml
# or `rustup default` can still select another toolchain, which then runs from HOME as installed. A toolchain an
# earlier image seeded and this one lacks is removed, and a default that named it moves to this image's (drop_stale).
# EMU_RUSTUP_SRC moves the image's rustup tree for the entrypoint's test; the image never sets it.
src=${EMU_RUSTUP_SRC:-/opt/rustup}
dst=${RUSTUP_HOME:-/home/agent/.rustup}

shopt -s nullglob

# link_tree SRC DST DEPTH: depth 0 is the toolchain root, 1 its lib, 2 lib/rustlib, 3 a triple dir under it, 4 its bin or lib.
link_tree() {
  local s=$1 d=$2 depth=$3 e n rc=0 links
  mkdir -p "$d" || return 1
  for e in "$s"/* "$s"/.[!.]*; do
    [ -e "$e" ] || [ -L "$e" ] || continue
    n=${e##*/}
    case "$depth:$n" in
    0:lib | 1:rustlib | 2:* | 3:bin | 3:lib)
      if [ -d "$e" ]; then link_tree "$e" "$d/$n" $((depth + 1)); else cp -p "$e" "$d/$n"; fi || rc=1 ;;
    1:librustc_driver-*.so)
      # rustc, rustdoc and clippy-driver find their sysroot from where this library resolves (links followed). A link
      # into the image would make the sysroot /opt/rustup and hide targets and components added under RUSTUP_HOME
      # (E0463 on an added target), so this one file, about 105 MB, is a copy.
      cp -p "$e" "$d/$n" || rc=1 ;;
    0:*)
      if [ -d "$e" ]; then
        links=("$e"/*) # nullglob: empty for an empty directory, which is no failure
        mkdir -p "$d/$n" && { [ "${#links[@]}" -eq 0 ] || ln -s "${links[@]}" "$d/$n"/; }
      else
        ln -s "$e" "$d/$n"
      fi || rc=1 ;;
    *) ln -s "$e" "$d/$n" || rc=1 ;;
    esac
  done
  return "$rc"
}

# relink_bin SRC DST: points every entry of DST/bin named like one of SRC/bin back at the image's file, whatever a
# session put there (a script, a copy, a link elsewhere, a directory). Entries rustup added beside them stay.
relink_bin() {
  local s=$1/bin d=$2/bin e n
  [ -d "$s" ] || return 0
  if [ -L "$d" ] || [ ! -d "$d" ]; then
    rm -rf "$d" && mkdir -p "$d" || return 1
  fi
  for e in "$s"/*; do
    n=${e##*/}
    [ -L "$d/$n" ] && [ "$(readlink "$d/$n")" = "$e" ] && continue
    rm -rf "${d:?}/$n" && ln -s "$e" "$d/$n"
  done
}

# default_toolchain FILE: the default toolchain a rustup settings.toml names, empty when it names none.
default_toolchain() { sed -n 's/^default_toolchain = "\(.*\)"$/\1/p' "$1" 2>/dev/null; }

# links_into DIR SRC: whether an entry of DIR is a symlink to a path under SRC, there or not.
links_into() {
  local e
  for e in "$1"/*; do
    case "$(readlink "$e")" in "$2"/*) return 0 ;; esac
  done
  return 1
}

# drop_stale removes the toolchains an earlier image seeded and this one lacks: their links lead nowhere. A default
# that named one becomes this image's, written first, so a start killed in between finishes at the next one. The
# directory is renamed before it is deleted: a part-deleted one under its own name may have lost the links that mark it,
# and rustup would take it for installed. A toolchain rustup installed in HOME has real files in bin and stays.
drop_stale() {
  local t name new tmp
  rm -rf "$dst"/toolchains/.stale.*
  new=$(default_toolchain "$src/settings.toml")
  for t in "$dst"/toolchains/*; do
    name=${t##*/}
    [ -d "$t" ] && [ ! -L "$t" ] && [ ! -d "$src/toolchains/$name" ] || continue
    links_into "$t/bin" "$src/toolchains/$name" || continue
    if [ -n "$new" ] && [ "$(default_toolchain "$dst/settings.toml")" = "$name" ]; then
      tmp=$(mktemp "$dst/settings.toml.XXXXXX") || continue
      sed "s/^default_toolchain = .*/default_toolchain = \"$new\"/" "$dst/settings.toml" >"$tmp" &&
        mv -f "$tmp" "$dst/settings.toml" || { rm -f "$tmp"; continue; }
    fi
    mv "$t" "$dst/toolchains/.stale.$name" && rm -rf "$dst/toolchains/.stale.$name"
  done
}

seed() {
  local t name
  # A HOME that is read-only or absent (a stray helper container) is skipped without a word.
  mkdir -p "$dst/toolchains" 2>/dev/null || return
  [ -e "$dst/settings.toml" ] || cp "$src/settings.toml" "$dst/settings.toml" 2>/dev/null
  drop_stale
  for t in "$src"/toolchains/*; do
    name=${t##*/}
    [ -d "$t" ] || continue
    # A toolchain directory replaced by a link would hide the whole seed; it is seeded again.
    [ -L "$dst/toolchains/$name" ] && rm -f "$dst/toolchains/$name"
    if [ -e "$dst/toolchains/$name" ]; then
      relink_bin "$t" "$dst/toolchains/$name"
      continue
    fi
    rm -rf "$dst/toolchains/.seed.$name"
    if link_tree "$t" "$dst/toolchains/.seed.$name" 0; then
      mv "$dst/toolchains/.seed.$name" "$dst/toolchains/$name"
    else
      rm -rf "$dst/toolchains/.seed.$name"
    fi
  done
}

[ -d "$src/toolchains" ] && seed

# point_to_guide FILE: keeps one marked block in a tool's HOME context file, telling the agent to read the emu guide
# staged at $EMU_CONTEXT. The block is replaced, never duplicated, and the rest of the file (a home_seed's or the
# agent's own) is left alone; a missing final newline is added. A begin marker is also found at the end of a line of
# text, which repairs a block that was appended to a file without one. A file that cannot be read, a HOME that is
# read-only, or a session without a guide (a helper container), is skipped.
guide=${EMU_CONTEXT:-}/emu-guide.md
point_to_guide() {
  local f=$1 tmp
  mkdir -p "$(dirname "$f")" 2>/dev/null || return 0
  tmp=$(mktemp "$f.XXXXXX" 2>/dev/null) || return 0
  { { [ ! -f "$f" ] || awk '
      !skip && sub(/<!-- emu:begin -->$/, "") { skip = 1; if ($0 != "") print; next }
      skip { if ($0 == "<!-- emu:end -->") skip = 0; next }
      { print }' "$f"; } && printf '%s\n' '<!-- emu:begin -->' \
      "You are running inside emu, a sandbox: there is no gh, no GitHub token and no git remote. Read $guide at the" \
      "start of the session, before any other work: it says how your work and issue drafts leave the session, how to" \
      "ask the owner a question, and what to tell the owner. Before you finish you must write ~/emu-handoff.md as it" \
      "describes." \
      '<!-- emu:end -->'; } >"$tmp" 2>/dev/null && mv -f "$tmp" "$f" 2>/dev/null || rm -f "$tmp"
  return 0
}
if [ -n "${EMU_CONTEXT:-}" ] && [ -f "$guide" ] && [ -n "${HOME:-}" ]; then
  for f in .claude/CLAUDE.md .codex/AGENTS.md .gemini/GEMINI.md .omp/agent/AGENTS.md; do point_to_guide "$HOME/$f"; done
fi
# The image's PATH, extensions' additions included: /etc/profile.d/emu-path.sh restores it after Debian's /etc/profile
# resets PATH in a login shell (`bash -l`).
export EMU_IMAGE_PATH="$PATH"
exec "$@"
