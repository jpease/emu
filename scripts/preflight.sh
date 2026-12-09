#!/usr/bin/env bash
# Checks the tools `just install` needs before it compiles anything, and prints each missing one with how to get it.
# Exits 1 when a required tool is missing; a missing Docker or an unlisted ~/.local/bin only warns, since neither
# stops the build.
set -u

fail=0
miss() { printf 'MISSING  %s: %s\n         get it: %s\n' "$1" "$2" "$3" >&2; fail=1; }
warn() { printf 'warning  %s: %s\n         %s\n' "$1" "$2" "$3" >&2; }

if [ "$(uname -s)" != Darwin ]; then
  echo "just install is macOS-only (it loads a LaunchAgent and builds the Swift tools)." >&2
  exit 1
fi

command -v go >/dev/null 2>&1 || miss go "not on PATH" "brew install go (1.27 or newer)"
command -v just >/dev/null 2>&1 || miss just "not on PATH" "brew install just"

# emu-confirm (emu land's window) and emu-vm are Swift, and `just install` always builds both, container-only or not.
if ! xcode-select -p >/dev/null 2>&1; then
  miss "Xcode" "no developer directory selected" "install Xcode from the App Store or developer.apple.com, then: sudo xcode-select -s /Applications/Xcode.app"
elif ! command -v swift >/dev/null 2>&1; then
  miss swift "not on PATH" "install Xcode (it ships Swift 6); just install builds emu-vm and emu-confirm with it"
else
  major=$(swift --version 2>&1 | sed -n 's/.*Swift version \([0-9][0-9]*\).*/\1/p' | head -n 1)
  if [ "${major:-0}" -lt 6 ]; then
    miss swift "Swift ${major:-unknown} found, vm/Package.swift needs 6 or newer" "update Xcode to one with Swift 6"
  fi
fi

command -v docker >/dev/null 2>&1 || warn docker "not on PATH" "the build does not need it, but every session does: install Docker Desktop"

case ":$PATH:" in
  *":$HOME/.local/bin:"*) ;;
  *) warn PATH "$HOME/.local/bin is not on PATH" "just install copies emu there; add it, e.g. echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> ~/.zshrc" ;;
esac

if [ "$fail" -ne 0 ]; then
  echo "preflight failed: install what is MISSING above, then run just install again." >&2
  exit 1
fi
