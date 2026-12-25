#!/usr/bin/env bash
# Checks the tools `just install` needs before it compiles anything, and prints each missing one with how to get it.
# Exits 1 when a required tool is missing; an unlisted ~/.local/bin only warns, since it does not stop the build.
# macOS runs sessions in Linux VMs and needs no Docker, so this script never asks for it.
set -u

fail=0
miss() { printf 'preflight: error: %s: %s\n  get it: %s\n' "$1" "$2" "$3" >&2; fail=1; }
warn() { printf 'preflight: warning: %s: %s\n  %s\n' "$1" "$2" "$3" >&2; }

if [ "$(uname -s)" != Darwin ]; then
  echo "preflight: error: just install is macOS-only (it loads a LaunchAgent and builds the Swift tools)." >&2
  exit 1
fi

command -v go >/dev/null 2>&1 || miss go "not on PATH" "brew install go (1.27 or newer)"
command -v just >/dev/null 2>&1 || miss just "not on PATH" "brew install just"

# emu-confirm (emu land's window) and emu-vm are Swift, and `just install` always builds both.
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

case ":$PATH:" in
  *":$HOME/.local/bin:"*) ;;
  *) warn PATH "$HOME/.local/bin is not on PATH" "just install copies emu there; add it, e.g. echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> ~/.zshrc" ;;
esac

if [ "$fail" -ne 0 ]; then
  printf 'preflight: error: install what is missing above, then run this again\n  try: just install\n' >&2
  exit 1
fi
