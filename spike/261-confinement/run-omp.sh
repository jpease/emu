#!/bin/bash
cd $TMPDIR/emu261/repo || exit 1
export TMPDIR=$TMPDIR/emu261/tmp-omp
exec /opt/homebrew/bin/omp -p --mode json --model anthropic/claude-haiku-4-5 --thinking off --no-session --no-lsp --offline --auto-approve --max-time 180 "$1"
