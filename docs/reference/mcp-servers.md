# MCP servers in a session

MCP (Model Context Protocol) servers give an agent extra tools. Two kinds reach a session:

- stdio servers from the repo's `.mcp.json`, which run inside the session;
- remote servers from `policy.toml`, which a host-held MCP gateway serves ([design/mcp-gateway.md](../design/mcp-gateway.md)).

Issues: #110.

## Servers from `.mcp.json`

The tool inside the session reads `.mcp.json`, so a server it declares runs in the session, not on the host. It works there only when all of these hold:

- Its program is in the session: in the base image (Node with `npx`, Python 3 with `pip`, `uv`), in the repo's image extension (`image`, see `emu build NAME`), or, on the macOS VM route, in the golden's `vm_tools`.
- It needs no credential. No API key, OAuth login or token reaches a session except the tool's own provider keys.
- Every host it contacts is on the allowlist of the session's `--net` profile. A package registry for `npx -y` or `uvx` is reached through emu's registry proxy on `dev`, and not at all on `llm`.

`semgrep mcp` fails the last condition as shipped: `semgrep` 1.150 and later fetch OAuth metadata from semgrep.dev at startup, even on stdio, and exit when the proxy refuses it. To run it, allow that host for the repos that need it, on `dev`:

```toml
[repo."/abs/path/to/repo"]
allow_dev = ["semgrep.dev"]
```

That lets the repo's sessions reach semgrep.dev: emu gives them no Semgrep token, but one they get otherwise could send data there. Scans with local rule files (`semgrep --config rules/`) work without it.

On the macOS VM route, the golden's `semgrep` is a `pip` entry of `vm_tools`. Its `mcp` command needs a release that does not require the Pro Engine (1.189.0 works), and so a `python3` of 3.10 or later among the `vm_tools` archives.

`.mcp.json` can't enable a remote server. A remote server's host is on no session's allowlist, so an HTTP entry that names it directly doesn't connect. `emu import` blocks a change to `.mcp.json` like other agent settings, so a session can't add a server to the repo on its own.

Design: D-119 ([DECISIONS.md](../../DECISIONS.md)).

## Remote servers through the MCP gateway

- **Policy.** `[mcp_server.NAME]` (global only; NAME is 1-32 characters of `a-z0-9-`) sets:
  - `url`: https, a host name, port 443, no user info, query or fragment;
  - the tool lists `read`, `auto` and `write`. A tool in none of them is hidden from sessions;
  - optionally `auto_budget` (auto calls per session before they queue; default 20), `issuer`, `scopes`, `client_id` and `unattended_writes`.

  A repo enables servers with `mcp = ["NAME"]`. `mcp_dev = true` lets `--net dev` sessions have them too (default: `llm` only). `[repo."...".mcp_pins.NAME]` binds named arguments to listed strings. `emu policy show` lists them, and `emu policy check HOST` adds an `mcp` line.
- **Login.** `emu mcp login NAME` runs OAuth in the host's browser and stores the tokens in `$EMU_STATE/mcp/tokens.env`. The file has mode 600 and is dotenvx-encrypted when the env file is.
  - emu reads the server's protected resource metadata and finds its authorization server, which must be the policy `issuer` when that is set. `--new-issuer` accepts an authorization server other than the stored login's.
  - It registers emu as a client: with a Client ID Metadata Document, else Dynamic Client Registration, else the policy `client_id`.
  - It prints the authorization host and the scopes it asks for, waits for Enter at a terminal, opens the browser and waits up to five minutes for the redirect to a loopback port. Then it prints the granted scopes and the expiry, never a token.
  - `emu mcp status` lists every `[mcp_server]` with its login: logged in (scopes, expiry), not logged in, or void (a login made for another url or issuer, or one whose refresh the server refused). It never prints a token.
  - `emu mcp logout NAME` revokes the stored refresh token where the authorization server offers revocation, and deletes the login.
- **Approval.** `emu mcp tools NAME` fetches the server's tools from the host with the stored login, through the proxy's `mcp` listener.
  - Each tool shows its name, its policy class (`read`, `auto`, `write`, or `hidden` when no list names it), whether its current definition is approved, the annotations the server claims (hints only: they decide nothing) and its cleaned description.
  - Tools that no list names are printed as suggested TOML for `[mcp_server.NAME]`: those that claim `readOnlyHint` under `read`, the rest under `write`.
  - `emu mcp tools NAME --approve [TOOL...]` (at a terminal) records the hash of each named tool's cleaned definition in `$EMU_STATE/mcp/approved/NAME.json`; with no TOOL, of every tool policy lists. A session sees a tool only while its definition matches the approval, so a changed definition needs approving again.
- **The session.** `emu run` starts a gateway for a session whose repo enables at least one server with a valid login. A server without a login is left out, with a note naming `emu mcp login`.
  - On the docker route the gateway is the container `<session>-mcp`: image `emu-mcpgw:<digest>`, 128 MiB, 1 CPU, 64 pids, the session's hardening, labelled for `emu watch` and `emu reap`. It sits on the session's network and on `<session>-mcpnet`, a /28 from the MCP pool whose only other member is the proxy. The session reaches it at `http://<session>-mcp:8080/NAME/mcp`, and the name is in its `NO_PROXY`.
  - On the VM routes it is a container of the MCP gateway's image in the instance's proxy VM, started over the proxy VM admin's ssh. An owner-only `mcpgw.sock` in a fresh mode 700 `$EMU_TMP/mcp-<pid>.*` directory is forwarded to it, and the tunnel forwards the guest's `127.0.0.1:3130` to that socket (`--publish 3130` is refused).
  - Configuration and access tokens reach the gateway on stdin only. It refreshes tokens at 80% of their lifetime or on a 401, leaves only through the proxy's `mcp` listener, and exits with `emu run`.
- **The tool's configuration.** Server names get an `emu-` prefix.
  - claude gets `--mcp-config '{"mcpServers":{"emu-NAME":{"type":"http","url":".../NAME/mcp"}}}'` ahead of its own arguments (the repo's stdio servers still load).
  - codex gets `-c mcp_servers.emu-NAME.url="..."`.
  - gemini gets a read-only system settings file named by `GEMINI_CLI_SYSTEM_SETTINGS_PATH`, which also carries the held-key auth selection (docker: `/etc/emu-gemini-mcp.json`; VM: `/private/var/emu-gemini-mcp.json`, installed root-owned by the guest admin).
  - omp gets `--plugin-dir` naming a directory whose only file is a read-only `.mcp.json` with `mcpServers.emu-NAME` (`"type":"http"`), so omp lists each server as `emu-mcp:emu-NAME` (docker: `/etc/emu-mcp`; VM: `/private/var/emu-mcp`, installed root-owned by the guest admin).

  The repo's and the user's own servers still load in every CLI. These forms are unverified against the pinned CLIs.
- **Calls.** What happens to a call depends on the tool's class:
  - `read` calls are forwarded.
  - `auto` calls are forwarded within the budget and queue after it.
  - `write` calls are never forwarded. The agent gets an `isError` result "emu: NOT RUN ... queued this call as mcp-XXXXXXXX", and `emu run` records the call in `$EMU_STATE/mcp/queue/<slug>/<id>.json` (mode 600; at most 200 per session, 64 KiB of arguments each). A task's session records its calls and its audit log under the task's own workspace.

  Every request is logged to `$EMU_STATE/mcp/audit/<slug>/YYYY-MM.jsonl`, without arguments, results or tokens, and kept 90 days. `emu mcp log [REPO] [--json]` prints it, oldest first: one line per request a session's gateway handled and per queued call filed, declined or dropped, with the time, the session, the server, the method, the tool, its class and the outcome. `--json` prints the entries as a JSON array. It first deletes the month files whose month ended more than 90 days ago. Logins and token refreshes are logged in `$EMU_STATE/mcp/audit/auth/`, kept the same 90 days, and pruned with the repo's log, also at every session with a gateway.
- **Filing.** Queued calls wait for you on the host. REPO defaults to the repo of the current directory.
  - `queue`, `show`, `file`, `drop` and `log` take `--task NAME` for the calls a task's session queued: its own queue, filed record and audit log. `emu task result` reports how many it holds. The commands then print `--task NAME` and the repo in their follow-ups.
  - `emu mcp queue [REPO] [--json]` lists queued calls (ID, server, tool, age, status). `--json` prints them as a JSON array, each call's arguments included as the stored text. Nothing runs until `emu mcp file`.
  - `emu mcp show ID [REPO]` prints one: its server, tool, the session that queued it, when, its status, the SHA-256 of the tool definition the session was shown, and the arguments exactly as stored, with only terminal control characters made visible. A call whose last run was sent without an outcome, or failed, also shows when and why.
  - `emu mcp drop ID [REPO]` deletes one under the run lock. A call sent without an outcome may have run, so it is dropped only after a yes at a terminal.
  - `emu mcp file [REPO] [ID...] [--yes]` asks about each call, or with no ID about every queued call. It shows the server and its URL, the arguments, the tool's policy class and its current definition (fetched with `tools/list`), with a note when its hash differs from the one the session saw. It sends the stored bytes unchanged through the `mcp` listener, with the stored login.
  - `y` or `yes` runs the call and prints its result, sanitized and cut at 8 KiB. `n` or `no` records a decline. The call stays as `declined`, and only naming its ID at a terminal files it.
  - `--yes` skips declined calls, calls whose tool policy no longer lists under `write`, calls whose definition changed, calls already filed, and calls sent without an outcome (below).
  - Filing needs a terminal unless every server involved sets `unattended_writes = true`, and then only with `--yes`.
  - A call the server answered, an `isError` result included, leaves the queue for `$EMU_STATE/mcp/filed/<slug>.json` (ID, argument checksum, server, tool, time, outcome and result cut at 8 KiB; no arguments). The next `emu run` stages the results it has not staged yet at `$EMU_CONTEXT/mcp-results.md` as untrusted input.
  - A run that fails stays in the queue with the error recorded. `emu mcp queue` lists it as `queued, last attempt failed` when the request never went out (the login can't refresh, the connection is refused). It lists it as `queued, sent without an outcome` when the request went out and no answer came back, or when `emu mcp file` was killed meanwhile. Such a call may have run, so the next `emu mcp file` says so when it asks, and `--yes` leaves it.
  - One call at a time runs per repo, so two `emu mcp file` never run the same call.
  - `emu outbox` never files an MCP call.
  - While the repo is quarantined (`emu quarantine`), `emu mcp file` refuses; the other queue commands still work.
  - `emu rm` and `emu gc --delete` of a repo's last workspace remove its queue and filed record. The audit log stays.

Design: D-113 ([DECISIONS.md](../../DECISIONS.md)).
