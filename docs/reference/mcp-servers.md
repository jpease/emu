# MCP servers in a session

MCP (Model Context Protocol) servers give an agent extra tools. Two kinds reach a session:

- stdio servers from the repo's `.mcp.json`, which run inside the session;
- remote servers from `policy.toml`, served by a host-held MCP gateway ([design/mcp-gateway.md](../design/mcp-gateway.md)).

## Servers from `.mcp.json`

The tool inside the session reads `.mcp.json`, so its servers run in the session. One works only when:

- its program is in the session: the base image (Node with `npx`, Python 3 with `pip`, `uv`), the repo's image extension (`image`, `emu build NAME`) or, on the macOS VM route, the golden's Node and `vm_tools`;
- it needs no credential: no API key, OAuth login or token reaches a session except the tool's own provider keys;
- every host it contacts is on the allowlist of the session's `--net` profile. `npx -y` and `uvx` reach registries through emu's registry proxy on `dev` and reach none on `llm`.

`semgrep mcp` fails the last condition as shipped: `semgrep` 1.150 and later fetch OAuth metadata from semgrep.dev at startup, even on stdio, and exit when refused. To run it, allow that host on `dev` for the repos that need it:

```toml
[repo."/abs/path/to/repo"]
allow_dev = ["semgrep.dev"]
```

The sessions then reach semgrep.dev; emu gives them no Semgrep token, but one they get otherwise could send data there. Local rule files (`semgrep --config rules/`) work without it.

On the macOS VM route the golden's `semgrep` is a `pip` entry of `vm_tools`. `mcp` needs a release without the Pro Engine requirement (1.189.0 works), so a `python3` of 3.10 or later among the `vm_tools` archives.

`.mcp.json` can't enable a remote server: its host is on no allowlist. `emu import` blocks a change to `.mcp.json` like other agent settings, so a session can't add a server on its own.

## Remote servers through the MCP gateway

- **Policy.** `[mcp_server.NAME]` (global only) sets `url`, the tool lists `read`, `auto` and `write` (tools in none are hidden), and optionally `auto_budget`, `issuer`, `scopes`, `client_id` and `unattended_writes` ([key limits and defaults](policy-keys.md#credentials-and-mcp)). A repo enables servers with `mcp = ["NAME"]`; `mcp_dev = true` also gives them to `--net dev` sessions (default `llm` only). A server with `read` or `auto` tools has emu check [public trackers](github-outbox.md#the-tracker-and-the-hosts-gh) on `llm` too. `[repo."...".mcp_pins.NAME]` binds named arguments to listed strings; a tool that does not declare the argument passes, and `emu run` and `emu mcp tools NAME --approve` warn of a name no approved tool declares. `emu policy show` lists them, and `emu policy check HOST` adds an `mcp` line.
- **Login.** `emu mcp login NAME` runs OAuth in the host's browser and stores tokens in `$EMU_STATE/mcp/tokens.env` (mode 600, dotenvx-encrypted when the env file is).
  - emu finds the authorization server from the server's protected resource metadata. It must be the policy `issuer` when set. `--new-issuer` accepts one other than the stored login's.
  - It registers as a client with a Client ID Metadata Document, else Dynamic Client Registration, else the policy `client_id`.
  - It prints the authorization host and scopes, waits for Enter at a terminal, opens the browser, waits up to five minutes for the loopback redirect, then prints granted scopes and expiry, never a token.
  - `emu mcp status` shows each server as logged in (scopes, expiry), logged out, or void (a login for another url or issuer, or whose refresh the server refused), never a token.
  - `emu mcp logout NAME` revokes the refresh token where the server offers revocation and deletes the login.
- **Approval.** `emu mcp tools NAME` fetches the tools from the host with the stored login, through the proxy's `mcp` listener. On a Mac that is the proxy VM's, which the command starts if needed.
  - Each shows name, class (`read`, `auto`, `write`, `hidden`), approval of its current definition, the server's claimed annotations (hints that decide nothing) and cleaned description.
  - Unlisted tools are printed as suggested TOML: those claiming `readOnlyHint` under `read`, the rest under `write`.
  - `--approve [TOOL...]` (at a terminal) records each tool's cleaned-definition hash in `$EMU_STATE/mcp/approved/NAME.json`; with no TOOL, every tool policy lists. A session sees a tool only while its definition matches, so a changed definition needs approval again. It can call a tool only after listing it: a call with no earlier `tools/list` is refused.
- **The session.** `emu run` starts a gateway when the repo enables at least one server with a valid login; a server without one is left out with a note naming `emu mcp login`.
  - Docker route: container `<session>-mcp` (image `emu-mcpgw:<digest>`, 128 MiB, 1 CPU, 64 pids, the session's hardening, labelled for `emu watch` and `emu reap`), on the session's network and on `<session>-mcpnet`, a /28 from the MCP pool whose only other member is the proxy. The session reaches `http://<session>-mcp:8080/NAME/mcp`, and the name is in its `NO_PROXY`.
  - VM routes: a container of the gateway image in the instance's proxy VM, started over the proxy VM admin's ssh. An owner-only `mcpgw.sock` in a fresh mode 700 `$EMU_TMP/mcp-<pid>.*` directory is forwarded to it, and the tunnel forwards the guest's `127.0.0.1:3130` to that socket (`--publish 3130` is refused).
  - Configuration and access tokens reach the gateway on stdin only. It refreshes tokens at 80% of lifetime or on a 401, leaves only through the proxy's `mcp` listener, and exits with `emu run`.
- **The tool's configuration.** Server names get an `emu-` prefix. The repo's and user's own servers still load in every CLI. These forms are unverified against the pinned CLIs.
  - claude: `--mcp-config '{"mcpServers":{"emu-NAME":{"type":"http","url":".../NAME/mcp"}}}'` ahead of its own arguments.
  - codex: `-c mcp_servers.emu-NAME.url="..."`.
  - gemini: a read-only system settings file named by `GEMINI_CLI_SYSTEM_SETTINGS_PATH`, which also carries the held-key auth selection (docker `/etc/emu-gemini-mcp.json`; VM `/private/var/emu-gemini-mcp.json`, root-owned).
  - omp: `--plugin-dir` naming a directory whose only file is a read-only `.mcp.json` with `mcpServers.emu-NAME` (`"type":"http"`), listed as `emu-mcp:emu-NAME` (docker `/etc/emu-mcp`; VM `/private/var/emu-mcp`, root-owned).
- **Calls.**

  | Class | What happens |
  |---|---|
  | `read` | Forwarded. |
  | `auto` | Forwarded within the budget, queued after it. Logged as `sending` before it goes out, and refused when that line can't be written. |
  | `write` | Never forwarded. The agent gets an `isError` result "emu: NOT RUN ... queued this call as mcp-XXXXXXXX". |

  `emu run` records queued calls in `$EMU_STATE/mcp/queue/<slug>/<id>.json` (mode 600; at most 200 per session, 64 KiB of arguments each). The calls and audit log of a task or a [named workspace](workspaces.md#named-workspaces) are under its own slug. Every request is logged to `$EMU_STATE/mcp/audit/<slug>/YYYY-MM.jsonl`, without arguments, results or tokens, kept 90 days. `emu mcp log [REPO] [--json]` prints it, oldest first: gateway requests and filed, declined or dropped calls, with time, session, server, method, tool (names cut at 128 bytes), class and outcome. An `auto` call has a second line with its outcome; `sending` followed by `refused:upstream` or by nothing means it may have run. `--json` prints them as a JSON array. It first deletes month files whose month ended over 90 days ago. Logins and refreshes are logged in `$EMU_STATE/mcp/audit/auth/`, kept the same time and pruned with the repo's log and at every session with a gateway.
- **Filing.** Queued calls wait on the host. REPO defaults to the current directory's repo.
  - `queue`, `show`, `file`, `drop` and `log` take `--task NAME` for a task's queue, filed record and audit log, and print `--task NAME` and the repo in follow-ups. `--workspace NAME` does the same for a named workspace. `emu task result` reports the count.
  - `emu mcp queue [REPO] [--json]` lists calls (ID, server, tool, age, status; `--json` includes stored argument text). Nothing runs until `emu mcp file`.
  - `emu mcp show ID [REPO]` prints server, tool, queuing session, time, status, the SHA-256 of the definition the session saw, and the arguments as stored with only terminal control characters made visible. A call sent without an outcome, or failed, shows when and why.
  - `emu mcp drop ID [REPO]` deletes one under the run lock. A call sent without an outcome may have run, so dropping it needs a yes at a terminal.
  - `emu mcp file [REPO] [ID...] [--yes]` asks about each call (with no ID, every queued one), showing server and URL, arguments, policy class and current definition (from `tools/list`), noting a hash differing from the session's. It sends the stored bytes unchanged through the `mcp` listener with the stored login.
  - `y` or `yes` runs the call and prints its result, sanitized and cut at 8 KiB. `n` or `no` records a decline: the call stays `declined`, and only naming its ID at a terminal files it.
  - `--yes` skips declined calls, tools no longer under `write`, changed definitions, filed calls and calls sent without an outcome.
  - Filing needs a terminal unless every server involved sets `unattended_writes = true`, and then only with `--yes`.
  - An answered call, `isError` included, leaves the queue for `$EMU_STATE/mcp/filed/<slug>.json` (ID, argument checksum, server, tool, time, outcome, result cut at 8 KiB; no arguments). The next `emu run` stages unstaged results at `$EMU_CONTEXT/mcp-results.md` as untrusted input.
  - A failed run stays queued with the error: `queued, last attempt failed` when the request never went out (login can't refresh, connection refused), `queued, sent without an outcome` when no answer came back or `emu mcp file` was killed. The latter may have run, so the next `emu mcp file` says so, and `--yes` leaves it.
  - One call runs at a time per repo, so two `emu mcp file` never run the same call.
  - `emu outbox` never files an MCP call.
  - While the repo is quarantined (`emu quarantine`), `emu mcp file` refuses; other queue commands work.
  - `emu rm` and `emu gc --delete` of a repo's last workspace remove its queue and filed record. The audit log stays.
