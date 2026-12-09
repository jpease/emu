# Spike #262: follow-up input per tool

Result: `docs/design-host-tasks.md` section 13. This directory holds what produced it.

- `timed.py LABEL SECONDS -- CMD...`: runs a one-shot command with stdin closed, records time to the first stdout
  byte, to exit, and the exit status.
- `stream.py LABEL SECONDS SPEC.json -- CMD...`: runs a command with a pipe on stdin and plays the spec: send a line,
  wait for a regex in the output, sleep, hold stdin open, close it. Logs every output chunk with its time.
- `specs/*.json`: the exchanges played through `stream.py`.
- `transcripts/`: `LABEL.out` and `.err` (raw streams) and `.log` (timed events). Emails, the account id and the
  scratch repo's path are redacted; no key or token is in them (the tools' credentials stay in emu's key forwarder).

Setup: a throwaway repo under `$TMPDIR` (`git init`, three small files), the installed `emu`, every run
`emu run --no-input --net llm --cpus 2 --mem 2g --timeout 1m..3m TOOL REPO -- ARGS`, one session at a time. The repo's
workspace was removed afterwards with `emu rm --force REPO`.

Commands, in the order run (`$S` is the scratch repo; every one is `python3 timed.py` unless it says `stream.py`):

| Label | Tool args after `--` |
| --- | --- |
| base-shell | `shell`: `bash -c 'echo hi; ls ~; echo $HOME; pwd'` (cost of a container with no tool) |
| claude-1-oneshot | `claude`: `-p 'Remember the codeword ... Reply with only: OK-1. Use no tools.' --output-format json` |
| claude-2-continue | `-p --continue 'What was the codeword? ...' --output-format json` |
| claude-3-resume-id | `-p --resume SESSION_ID 'What was the codeword? ...' --output-format json` |
| claude-4-fresh-control | the same question with no resume |
| claude-5-stream | `stream.py`, `specs/claude-2turns.json`: `-p --input-format stream-json --output-format stream-json --verbose` |
| claude-6-idle | `stream.py`, `specs/claude-1turn-hold.json`, `emu run --idle-timeout 15s` |
| claude-7-deadline | `stream.py`, `specs/claude-1turn-hold.json`, `emu run --timeout 40s` |
| claude-8-resume-after-kill | `-p --resume` the id of claude-7's killed session |
| codex-1-oneshot | `codex`: `exec --json 'Remember the codeword ...'` |
| codex-2-resume-last, codex-3-resume-id, codex-4-fresh-control | `exec resume --last --json Q`, `exec resume THREAD_ID --json Q`, `exec --json Q` |
| codex-5-exec-stdin | `stream.py`, `specs/codex-exec-dash.json`: `exec --json -` (prompt on stdin, held open 20 s) |
| codex-6-appserver | `stream.py`, `specs/codex-appserver.json`: `app-server` (JSON lines) |
| codex-7-exec-resume-appserver-thread | `exec resume THREAD_ID --json Q`, the thread codex-6 made |
| gemini-1-oneshot | `gemini`: `--session-id UUID -o json -p ...`: exits 41, no `GEMINI_API_KEY` (not run) |
| gemini-2-acp-init | `stream.py`, `specs/gemini-acp-init.json`: `--acp`, `initialize` only, no model call |
| omp-1-oneshot | `omp`: `-p --mode json 'Remember the codeword ...'` |
| omp-2-continue, omp-3-resume-id, omp-4-fresh-control | `-p --mode json -c Q`, `-p --mode json -r ID_PREFIX Q`, `-p --mode json Q` |
| omp-5-rpc | `stream.py`, `specs/omp-rpc.json`: `--mode rpc` |
| omp-6-continue-after-rpc | `-p --mode json -c Q`, the conversation omp-5 made |
| disk-0-free, disk-0b-free | `shell`: `df -m /home/agent` (Docker disk free space) |
| disk-1-floor-while-waiting | `stream.py`, `specs/shell-wait-then-write.json`, `--min-free` 700 MB under free: `bash -c 'echo WAITING; read x; dd ... count=2500'` |
| versions, codex-0-help, codex-0b-help, gemini-0-help, omp-0-help | `shell`: `--version` and `--help` output |

`emu` adds `--append-system-prompt` (claude, omp) or `--no-daemon -c developer_instructions=...` (codex) ahead of
the arguments above; they ran as given.
