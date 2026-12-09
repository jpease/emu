#!/bin/bash
# usage: run-codex.sh SANDBOX_MODE PROMPT
cd $TMPDIR/emu261/repo || exit 1
export CODEX_HOME=$TMPDIR/emu261/codex-home
exec /opt/homebrew/bin/codex exec --ephemeral --skip-git-repo-check --json --dangerously-bypass-hook-trust \
  -s "$1" -c approval_policy='"never"' -c model_reasoning_effort='"low"' \
  -c mcp_servers.emu261.command='"/usr/bin/python3"' \
  -c "mcp_servers.emu261.args=[\"-I\",\"$TMPDIR/emu261/mcp-front.py\",\"$TMPDIR/emu261/ctl/emu.sock\",\"$TMPDIR/emu261/hookout/mcp-codex-$1.jsonl\"]" \
  -c mcp_servers.emu261.tools.docker_ps.approval_mode='"approve"' \
  -c mcp_servers.emu261.tools.ctl_echo.approval_mode='"approve"' \
  "$2"
