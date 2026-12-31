# Key forwarder request fixtures

The requests one plain turn of each pinned CLI sends, as the forwarder receives them from a session with a held key:
method, target, headers and body. `TestPinnedCLIRequestsPassUnchanged` sends each one through the forwarder and
requires it to reach the upstream unchanged, apart from the client's credential, which the held key replaces.

**Captured 2026-12-09 (#439)** from the CLIs in emu's session image (`emu:latest` as built on the owner's host, with the
CLIs at the versions `image/clis` pins installed beside it): Claude Code 2.1.334, codex-cli 0.173.0 and gemini-cli 0.72.0. One container
(`--network none`, `--cpus 1 --memory 2g`, entrypoint `bash`) ran a small Python listener on `127.0.0.1:8080` that
recorded each request and answered it with a minimal valid reply, then each CLI once, with the session environment
of a held key (`EMU_SESSION=1`, `DISABLE_AUTOUPDATER=1`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, the
placeholder `emu-proxy-held`) and its base URL on the listener:

- `claude.json`: `CLAUDE_CODE_OAUTH_TOKEN=emu-proxy-held ANTHROPIC_BASE_URL=http://127.0.0.1:8080 claude -p hello`
  (the subscription-token form; its one request).
- `codex.json`: `OPENAI_API_KEY=emu-proxy-held codex -c openai_base_url="http://127.0.0.1:8080/v1" -c
  web_search="disabled" exec hello`. codex first tried its Responses WebSocket (seven `GET /v1/responses` with
  `Upgrade: websocket`, `openai-beta: responses_websockets=2026-02-06`), which the listener refused with 403, then fell
  back to this HTTPS `POST /v1/responses`. The forwarder now answers that upgrade with 426, on which codex falls back
  at once (D-815).
- `codex-login.json`: the shared codex login's form. `CODEX_HOME` holds an `auth.json` of
  `{"auth_mode": "apikey", "OPENAI_API_KEY": "emu-proxy-held"}`, and codex runs with `-c
  openai_base_url="http://127.0.0.1:8080/backend-api/codex" -c web_search="disabled" exec hello`. It tried the WebSocket
  first here too. This one was captured on 2026-12-28 from codex-cli 0.173.0's macOS arm64 binary under
  `sandbox-exec`, which let it reach the listener alone. Its working directory is written as `/work/repo`.
- `gemini.json` and `gemini-router.json`: `GEMINI_API_KEY=emu-proxy-held GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:8080
  GEMINI_CLI_SYSTEM_SETTINGS_PATH=/etc/emu-gemini-held-key.json GEMINI_CLI_TRUST_WORKSPACE=true gemini -p hello`. The
  router is gemini-cli's model-routing classifier (`generateContent` on a flash-lite model, sent first); the turn
  itself is the `streamGenerateContent` request.

Trimmed for the repo: the connection headers (`Host`, `Connection`, `Content-Length`) dropped; every string in the
bodies (and in codex's JSON-valued `x-codex-turn-metadata` header) cut to 100 characters; tool schemas cut to their
first three properties. Every UUID is replaced by a numbered `00000000-...` one, consistently across headers and
bodies, and Claude Code's 64-hex `device_id` by zeros. Nothing else changed: header names, values and order, body keys,
tool lists and every request field are as sent. The listener and its environment ran in a throwaway container, so
paths are the session's (`/work/repo`).

Capture again on every pin bump. Leave a capture that this test refuses as it is, and review the filter
(headers.go, body.go, the route's query in keyproxy.go).
