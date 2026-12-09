#!/bin/bash
cd $TMPDIR/emu261/repo || exit 1
unset CLAUDECODE
export TMPDIR=$TMPDIR/emu261/tmp-claude CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
exec ~/.local/bin/claude -p "$1" --model haiku --setting-sources "" --strict-mcp-config --mcp-config $TMPDIR/emu261/cfg/claude-mcp.json --settings $TMPDIR/emu261/cfg/claude-settings.json --allowedTools "Bash Read WebFetch WebSearch mcp__emu261" --output-format json --no-session-persistence
