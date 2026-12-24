# Logging in

Each repo keeps its logins in its own HOME: the volume `emu-home-<slug>` for containers, and the agent's home in the
macOS VM store's `home.tar` (restored at each session start, minus `~/Library`). You can log in once per repo, use
provider keys, or, for Claude, Codex and omp, use one host-held credential that every repo's sessions share.

Contents:

- [The shared codex login](#the-shared-codex-login)
- [The shared omp login](#the-shared-omp-login)
- [Provider keys](#provider-keys)
- [The key forwarder](#the-key-forwarder)
- [What the forwarder passes on](#what-the-forwarder-passes-on)
- [Allowing provider tools and betas](#allowing-provider-tools-and-betas)
- [Limits of the key forwarder](#limits-of-the-key-forwarder)
- [Keys from a host command](#keys-from-a-host-command)
- [Encrypting the env file](#encrypting-the-env-file)
- [Host credentials (`[credential]`)](#host-credentials-credential)

The sandbox has no browser and no inbound ports, so use sign-in flows that don't need a local callback:

| Tool | Works | Doesn't |
|---|---|---|
| Claude | `CLAUDE_CODE_OAUTH_TOKEN` in the env file; or `emu run claude <repo>`, then `/login` | |
| Codex | `emu login add codex` on the host once; or `OPENAI_API_KEY`; or, per repo, `emu run codex <repo> -- login --device-auth` | plain `codex login` (localhost callback) |
| Gemini | `GEMINI_API_KEY` in the env file (preferred), or `NO_BROWSER=true` (manual code paste) | default Google login |
| omp | Anthropic: `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` in the env file. ChatGPT: `emu login add omp` on the host once. The key forwarder holds both | `omp login` inside a session |

- **Claude.** Run `claude setup-token` on the host once. It prints a one-year subscription token. With it in the env
  file, every claude session of every repo runs on the subscription with no login. For `/login`, open the printed URL
  on the host and paste the code.
- **Codex.** With the shared login, every codex session of every repo gets an access token from that login (below).
  Both device flows need "device code sign-in for Codex" enabled in ChatGPT Settings > Security.
- **Gemini.** The API key is preferred because the Google login requests the broad `cloud-platform` scope. The default
  Google login listens on a local port in the session, which your browser cannot reach.
- **omp.** A login made with `omp login` lives in the repo's `~/.omp` and bypasses the forwarder. Its provider's host is
  refused to a session whose forwarder holds that provider. The shared omp login is below.

## The shared codex login

`emu login add codex` logs in from the host with codex's device-code flow. It prints
`https://auth.openai.com/codex/device` and a one-time code, then waits up to 15 minutes while you enter the code in a
browser on the Mac. It stores the login in `$EMU_STATE/logins/codex/` (mode 700):

- `credential.json`: the refresh token (mode 600).
- `account`: the ChatGPT account the login returned. Every later refresh must match it.
- `lock`.

Replacing a stored login asks first; `--force` skips the question and is required without a terminal or with
`--no-input`. No session mounts or receives the store; only `emu` on the host reads it.

At every codex `emu run` (both routes), emu:

1. takes the store's lock.
2. refreshes the login on the host when its access token expires before the session's deadline (`--timeout`) plus 10
   minutes, and writes the new tokens back atomically.
3. gives the session a private `~/.codex/auth.json` (`"auth_mode": "chatgptAuthTokens"`, the access token, an empty
   refresh token). This is a read-only file at `/emu-login` in a container, or root-owned at `/private/var/emu-login` in
   a macOS guest, linked into HOME before codex starts. codex never refreshes or writes such a file.

Rules:

- `OPENAI_API_KEY` in the env file wins: the key forwarder holds the key, and the shared login is not staged.
- A repo's own `~/.codex/auth.json` (a login made in a session earlier, its refresh token included) is removed at the
  repo's first session with the shared login staged. A session without the shared login staged keeps the repo's own
  login, and a link left from an earlier session is removed.
- If the refresh fails while the current access token is still valid for 10 minutes, the session starts on it with a
  warning naming its expiry. Once the token has expired, `emu run` refuses, naming `emu login add codex`.
- When even a fresh token ends before the deadline, `emu run` warns. codex then fails with an authorization error, and
  the session must be started again.
- A store entry that is symlinked, hard-linked, owned by another user, or readable by group or others is refused, never
  followed.

`emu login ls [--json]` lists the stored logins: tool, account, email, access token expiry and last refresh, never a
token. `--json` prints an array, `[]` when there are none, of one object per login: `tool`, `account`, `email`,
`expires` and `refreshed` (RFC 3339, `null` when unknown), and `error` (`""` unless the store cannot be read or no
longer matches its account).

`emu login rm [--force] codex` revokes the refresh token at OpenAI and deletes the store after asking. The revocation
is best effort: a failure is reported, not fatal. `--force` skips the question and is required without a terminal or
with `--no-input`. Running sessions keep their access token until it expires.

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, with no login stored:

```text
$ emu login ls
no shared logins; emu login add TOOL adds one (TOOL: codex, omp)
```

Every codex session of every repo draws on the one ChatGPT account. A session can spend it until its access token
expires, but cannot keep or refresh it.

## The shared omp login

`emu login add omp` runs the host's `omp` as `omp login openai-codex` in your terminal. Install omp on the Mac first:
`brew install can1357/tap/omp`. Open the printed URL; if the browser's redirect to `localhost` fails, paste the
address-bar URL back. emu then reads the new access token with `omp token openai-codex` and pins its ChatGPT account.

A first login that fails is removed: emu revokes what omp stored, where it can, and deletes the store. A failed
replacement deletes nothing. A login that was interrupted between the two steps shows in `emu login ls` as started and
not finished; run `emu login add omp` to finish it or `emu login rm omp` to revoke and delete it.

The store is `$EMU_STATE/logins/omp/` (mode 700). It holds omp's own `agent/` directory (its `agent.db` holds the
refresh token), a `home/` for omp's runs, `credential.json` (the access token omp printed last), `account` and `lock`.

emu runs omp only against that store: `HOME` and the working directory are in it, `PI_CODING_AGENT_DIR` is set to its
`agent/`, and `OMP_AUTH_ENCRYPT=0` is set. No other variable of yours is passed except `PATH`, `TERM` and the locale,
so omp reads no file a session could have written. No session runs, reaches or receives omp's store, and no omp auth
broker is started.

At every omp `emu run` (both routes) emu takes the store's lock. When the access token expires before the session's
deadline plus 10 minutes, it runs `omp token openai-codex --force-refresh` on the host. It gives the token to the
session's key forwarder, never to the session. The session gets:

- `~/.omp/agent/models.yml`, a read-only link like codex's `auth.json`. It points omp's `openai-codex` provider at the
  forwarder with the placeholder `emu-proxy-held`.
- `PI_CODEX_WEBSOCKET=0`.

The same forwarder also holds an Anthropic key or token from the env file. The refresh, pin and refusal rules are
codex's (above). `emu login rm [--force] omp` revokes the refresh token at OpenAI (read with `omp auth export`; best
effort) and deletes the store, omp's directories included.

## Provider keys

Provider keys go in `~/.config/emu/env` (mode 600 or 400, `KEY=VALUE` lines). Use spend-limited keys. A session
receives only its own tool's variables from that file, and other lines are ignored:

| Tool | Variables |
|---|---|
| claude | `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` |
| codex | `OPENAI_API_KEY` |
| gemini | `GEMINI_API_KEY`, `NO_BROWSER` |
| omp | `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY` |
| shell | none |

Blocked hosts such as `mcp-proxy.anthropic.com` (claude.ai connectors), `ab.chatgpt.com`, `downloads.claude.ai` and
`api.github.com` are denied; `emu denied` shows what else was refused.

## The key forwarder

On the docker and macOS VM routes, a key in the env file is not placed in the session. Instead, `emu run` starts a key
forwarder for the session. The forwarder holds the key, and the session gets the placeholder `emu-proxy-held` and the
tool's base-URL setting.

- **Docker route.** The forwarder is a container (`<session>-keys`) on the session's internal network.
- **VM routes (macOS and Linux).** The forwarder is a container of the key forwarder's image in the instance's proxy
  VM (see [The proxy VM](linux-vm-route.md#linux-vm-route)), started by the session over the proxy VM admin's ssh with the key on that
  ssh's stdin. An owner-only Unix socket under `$EMU_TMP` (directory mode 700, socket mode 600, no TCP port) is
  forwarded to it, and the session's ssh tunnel forwards the guest's `127.0.0.1:3129` to that socket. It sends
  upstream through the proxy VM's `keys` listener. It ends when `emu run` ends (or dies).

| Tool | Session environment | Forwarder upstream |
|---|---|---|
| Claude | `ANTHROPIC_BASE_URL`, and `CLAUDE_CODE_OAUTH_TOKEN=emu-proxy-held` for a subscription token or `ANTHROPIC_AUTH_TOKEN=emu-proxy-held` for a key | `api.anthropic.com` |
| Gemini | `GOOGLE_GEMINI_BASE_URL`, `GEMINI_API_KEY=emu-proxy-held`, `GEMINI_CLI_SYSTEM_SETTINGS_PATH=/etc/emu-gemini-held-key.json` | the Gemini API host; the settings file selects api-key auth and nothing else |
| Codex | `OPENAI_API_KEY=emu-proxy-held`, and `-c openai_base_url=...` added to codex's arguments, plus `-c web_search="disabled"` unless the repo's `provider_tools` allows `web_search` | `api.openai.com` |
| omp | `ANTHROPIC_BASE_URL`, and `ANTHROPIC_OAUTH_TOKEN=sk-ant-oat01-emu-proxy-held` for a subscription token or `ANTHROPIC_API_KEY=emu-proxy-held` for a key; with the shared omp login, `~/.omp/agent/models.yml` and `PI_CODEX_WEBSOCKET=0` | `api.anthropic.com` as for Claude; `chatgpt.com` for the omp login |

- **Claude.** The forwarder sends a subscription token from `CLAUDE_CODE_OAUTH_TOKEN` as a bearer token, with the
  `oauth-2025-04-20` beta added to `anthropic-beta`. It sends a key from `ANTHROPIC_AUTH_TOKEN` as a bearer token, and
  one from `ANTHROPIC_API_KEY` as `X-Api-Key`. With several in the file, the subscription token is held, then
  `ANTHROPIC_API_KEY`.
- **Codex.** The forwarder refuses the Responses WebSocket, and codex 0.173.0 falls back to its HTTPS
  `POST /v1/responses` (observed in a capture).
- **omp.** The subscription placeholder starts with `sk-ant-oat01-` because omp takes its OAuth path only for a value
  containing `sk-ant-oat`. On `api.anthropic.com` a subscription token gets the OAuth beta, as for Claude. For the omp
  login, the forwarder allows only `POST /backend-api/codex/responses` and `GET /backend-api/codex/models` on
  `chatgpt.com`, applies the OpenAI body rules, and sets the `chatgpt-account-id` and residency headers from the held
  token. One forwarder holds both keys and picks the key by path.

Gemini folder trust is off in every Gemini session on the docker and macOS VM routes, with or without a held key.
`emu run gemini` sets `GEMINI_CLI_TRUST_WORKSPACE=true`, because `gemini -p` exits 55 in a folder it does not trust,
and the sandbox is the boundary. gemini-cli reads the variable before any settings file, so your own
`~/.gemini/settings.json` is not touched, and a `security.folderTrust` setting there has no effect. Repo policy `env`
cannot name it.

Issues: #185.

## What the forwarder passes on

The forwarder passes on only what plain inference needs. It answers anything else itself, without calling the
provider:

- **Paths and methods.** Only the provider's inference paths, each with its one method: `POST` for messages,
  `count_tokens`, `responses` and the three Gemini verbs; `GET` for `/v1/models`. Another path gets 403, another method
  405, and any protocol upgrade (a WebSocket among them) 403.
- **Headers.** Only `Content-Type`, `Accept`, `Accept-Encoding`, `User-Agent` and the provider's own headers pass:
  - Anthropic: `Anthropic-Version`, `Anthropic-Beta`, `X-Stainless-*`, `X-App`, `X-Claude-Code-*`,
    `Anthropic-Dangerous-Direct-Browser-Access`.
  - OpenAI: `OpenAI-Beta`, codex's `originator`, `version`, session and thread ids, `X-Codex-*` and
    `X-OpenAI-Internal-Codex-Responses-Lite`.
  - Gemini: `X-Goog-Api-Client`, `X-Gemini-Api-Privileged-User-Id`, `Accept-Language`, `Sec-Fetch-Mode`.
  - The ChatGPT route: omp's `originator`, `version`, session and thread ids, `X-Codex-*`, `X-OpenAI-Subagent` and
    `X-OpenAI-Internal-Codex-Responses-Lite`.

  Every other header is dropped: the client's credentials, `Cookie`, and the headers that move a request to another
  organization, project or workspace (`OpenAI-Organization`, `OpenAI-Project`, `X-Goog-User-Project`,
  `Anthropic-Workspace-Id`, `X-HTTP-Method-Override`).
- **Query.** A Gemini request may carry only `alt=sse` in its query, once. Another parameter or value gets 403 naming
  the parameter: Google takes a key (`key`, `$key`) and a project there.
- **Betas.** An `anthropic-beta` value outside the betas Claude Code sends for plain inference (plus the OAuth beta)
  gets 403 naming the beta. A new beta after a pin bump therefore fails visibly.
- **Body limits.** The body is read up to 32 MiB (else 413). It must arrive within 60 s (else 408), and at most 16
  bodies are read at once (else 503). A compressed body gets 415. The body must be one JSON object (else 400).
- **Requests that ask the provider to act.** A body gets 403, with the reason, when it asks the provider to act for
  the session:
  - a provider-side tool: web search, web fetch or URL context, hosted code execution, file search, remote MCP, image
    generation, and any other tool type the client does not run itself.
  - a remote MCP server (`mcp_servers`).
  - a reusable container.
  - a stored object: a file id, a URL the provider would fetch, `previous_response_id`, `conversation`, a stored
    `prompt`, a stored response, `background`, an item reference or an input item with an `id` but no `type` or `role`,
    Gemini's `cachedContent` and `fileData`.
- **Stored responses.** The Responses API stores a response unless the request sets `store: false`, so the OpenAI route
  refuses a request without it. The ChatGPT route refuses `store: true` only.
- **Input items.** On both Responses routes, every object under `input` is checked for a file id, a file URL, an image
  URL that is not `data:` and an item reference, whatever its item type. The exception is the `env` of a
  `local_shell_call` action: a map of variable names whose values must be strings, so a variable named `FILE_ID`
  passes.
- **Unexpected shapes.** A field the checks walk that holds a JSON type they do not read there is refused: one object
  or a string where a list is expected, or a number for a message's content. So is a list element that is not an
  object. A key sent twice in one object is refused. A key that differs from a checked name only in case or
  underscores counts as that name.

## Allowing provider tools and betas

The repo-only policy key `provider_tools = ["web_search"]` re-allows named provider-side tools for that repo's held-key
sessions. The names are `web_search`, `web_fetch` and `code_execution`; any other value is a policy error. Remote MCP
servers and stored objects have no name and stay refused. With `code_execution` allowed:

- OpenAI's `code_interpreter` passes only with a new container (`{"type": "auto"}`) given no `file_ids`.
- An Anthropic code execution result that lists the files the code wrote by file id is refused when the client sends
  it back on the next turn. The forwarder cannot tell it from a reference to another repo's file.

The session banner says which tools the forwarder allows (`provider-side tools refused`, or
`provider-side tools allowed: web_search`), and `emu policy show` lists the key.

The repo-only key `allow_betas = ["name-2026-01-01"]` extends the Claude route's built-in `anthropic-beta` allowlist
for that repo's held-key sessions, so a new Claude Code beta needs no emu release. Each value must be a
`name-YYYY-MM-DD` beta; a malformed one is a policy error. A beta that turns on a provider-side tool (`web-search-`,
`web-fetch-`, `code-execution-`) is refused there, since only `provider_tools` allows those. Any other beta is refused
with a 403 naming it. The key reaches the forwarder as `--allow-betas` on both routes, and `emu policy show` lists it.

A session whose login lives in HOME (a subscription login, `/login`, `codex login`) talks to the provider directly. No
key is held, so none of this applies to it.

## Limits of the key forwarder

The key is spendable but not readable. A prompt-injected agent can still send inference requests through the forwarder
for the session's lifetime, so set hard provider spend caps on every key emu holds before relying on this. A
held subscription token has no spend cap to set: the subscription's own usage limits are what bound it.

The forwarder is the session's one route to the provider's API host. Squid refuses that host to a held-key
session's own listener on both routes. Only the forwarder reaches it, through the `keys` listener (see
[Customising the allowlist](allowlist.md)).

A client that ignores the base-URL setting gets no key and fails visibly. Logins made inside a session (above) stay in
HOME and are not covered.

Not yet verified:

- Verification with real keys is pending.
- Whether the API accepts a `claude setup-token` token through the forwarder is checked only with the owner's real
  token.
- Whether each provider acts on the refused tool fields is not yet checked against the live APIs.

Design: D-022, D-023, D-024, D-026, D-027; issues #129, #135, #181, #185, #186 ([DECISIONS.md](../../DECISIONS.md)).

## Keys from a host command

A key may instead come from a host command: `NAME!=COMMAND` (note the `!`) in the same file, for example
`ANTHROPIC_API_KEY!=op read op://Private/anthropic/key`. `NAME!` is not a variable name, so such a line can never be
mistaken for a literal value.

At every session start (container and macOS VM routes), emu runs COMMAND with `/bin/sh -c` on the host, in the temp
directory (not your repo), with a 30 second limit. It uses the output, trimmed, as the value. The value reaches the
session exactly as a literal one does. Only the running tool's keys are resolved; commands for other tools' keys do not
run.

A command that fails, times out, prints nothing, prints more than one line, or ends and leaves a process holding its
output open for more than 5 seconds aborts the start with
`env file: the command for NAME failed ...`. The message names the key, never the output. Giving a key both literally and by command
is refused. Commands come only from this host-owned, owner-only file, never from a repo or from policy.toml.

## Encrypting the env file

`emu secrets encrypt` encrypts `~/.config/emu/env` (`$EMU_CONFIG/env`) once with [dotenvx](https://dotenvx.com). The
`dotenvx` binary must be on `PATH`.

- `NAME=VALUE` lines become `NAME="encrypted:..."`. An unquoted value is kept exactly as written, `$`, `#`,
  backslashes and spaces included, and a value in matching quotes is kept without them. A value that would read back
  differently is refused by name, and the plaintext stays as it was.
- `NAME!=COMMAND` lines and comments stay as written, so command-sourced keys keep working beside encrypted ones.
- The private key goes into your login Keychain: service `emu-dotenvx`, account `env:` followed by the file's
  `DOTENV_PUBLIC_KEY`, so every encrypted file has its own item and the file can be moved. A store encrypted by an
  earlier emu keeps the account `env`. dotenvx makes the keypair in a private directory beside the file, which emu
  removes before it returns, so the key is never left on disk.
- The encrypted file, mode 600, replaces the plaintext only after it decrypts with the Keychain key. A failure leaves
  the plaintext as it was.
- A missing file becomes an empty encrypted store.
- A file that is already encrypted is refused.
- A symbolic link is refused, with nothing changed: move the file it names to the env file's path first.

At every session start emu runs `dotenvx get` and uses the decrypted values as if they were literal lines. It passes
arguments, never a shell string, in a clean environment that holds only the private key. A missing Keychain item, a
wrong key or a value that does not decrypt aborts the start with `env file: ...`, naming the file and never a value. A
plaintext env file is still read; emu warns once per run that it is plaintext and names `emu secrets encrypt`.

`emu secrets set NAME` writes one secret from standard input (`pbpaste | emu secrets set ANTHROPIC_API_KEY`): one line,
its newline trimmed. It is refused on a terminal, so the value is not typed into the shell history, and on a plaintext
env file: run `emu secrets encrypt` first. The write is crash-safe: emu builds the new file in a private directory
beside the old one, decrypts it to check that it holds the old secrets plus the new value, fsyncs it and renames it over
the old one. Any failure, or a kill in the middle, keeps the old file, and the command fails. `dotenvx set` by hand also
works, but it writes a world-readable file and is not atomic.

**Limits.** Encryption protects the file at rest (backups, Time Machine, copies), not the live account: any process
running as you can ask the Keychain for the private key. Backups and snapshots made before encrypting still hold the
plaintext, so rotate the keys that mattered. dotenvx and `security` take a value as a command-line argument, so another
process of yours can read it from the process table while `emu secrets set` or `emu secrets encrypt` runs. The MCP OAuth
token store uses the same encrypted-store code (`internal/secretstore`), with the account `mcp:` followed by its
public key, or `mcp` for a store made by an earlier emu.

Issues: #110.

## Host credentials (`[credential]`)

A `[credential.NAME]` table in the policy (global only) declares a token for one HTTPS host. `--net dev` sessions use
the token without ever holding it. The session's key forwarder holds the value: the same `<session>-keys` container or
proxy VM container as for provider keys, started for a credential alone too. The session gets a base URL at the
forwarder and a placeholder. `llm` sessions get no credential.

```toml
[credential.github]
host = "api.github.com"                # the one host the forwarder sends to (exact; not a provider's API host)
source = "EMU_GITHUB_READ_TOKEN"       # the env-file variable holding the value: literal, NAME!=COMMAND or encrypted
paths = ["/repos/jpease/", "/search/"] # default ["/"]; ending in / is a prefix, otherwise one exact path
headers = ["X-GitHub-Api-Version"]     # client headers forwarded beyond the built-in read set
url_env = ["GITHUB_API_URL"]           # session variables set to the base URL; at least one
token_env = ["GH_TOKEN", "GITHUB_TOKEN"]   # session variables set to emu-proxy-held
# header = "Authorization" and scheme = "Bearer " are the defaults; scheme defaults to "" for another header
```

- **Session.** The session gets `GITHUB_API_URL=http://<session>-keys:8080/cred/github` (macOS VM:
  `http://127.0.0.1:3129/cred/github`) and `GH_TOKEN=emu-proxy-held`. A client that takes an API base URL works
  (`curl "$GITHUB_API_URL/repos/o/r/issues"`, octokit's `baseUrl`, anything reading `GITHUB_API_URL`). The `gh` CLI
  does not, as it speaks only HTTPS to its host. The banner names the credentials held.
- **What the forwarder sends.**
  - `GET` and `HEAD` only (anything else gets 405), with no request body (400).
  - Only on a path under one of `paths` (403 otherwise). A `.`/`..` or empty segment, a backslash, or an encoded
    slash, backslash or dot is refused before matching.
  - The path below `/cred/NAME` and the query go to `https://HOST` unchanged.
  - Only `Accept`, `Accept-Encoding`, `User-Agent`, `If-None-Match`, `If-Modified-Since`, `Range`, `If-Range` and the
    table's `headers` are forwarded. The client's `Authorization`, cookies and every other header are dropped, and
    `header` is set to `scheme` plus the value.
  - Redirects go back to the client; the forwarder does not follow them.
  - The forwarder logs method, path and status only.
- **Egress.** The forwarder reaches HOST through Squid's `keys` listener, whose list (`allow-keys.txt`) gets every
  `[credential]` host. No session's own listener gains it. `api.github.com` stays off `allow-dev.txt`, so the forwarder
  is a dev session's one route there.
- **Per repo.** Every repo's dev sessions get every table. A `[repo]` table narrows this:
  - `credentials = ["github"]` keeps a subset (`[]` for none).
  - `[repo."...".credential_paths]` `github = ["/repos/jpease/emu/"]` replaces a table's paths with narrower ones. Each
    must equal or lie under one of the table's prefixes.

  A repo cannot declare a credential.
- **Refused declarations.** emu refuses:
  - a provider key or forwarder variable as `source`.
  - `url_env`/`token_env` names that emu sets (`EMU_*`, the proxy variables, `GOPROXY`, …) or that a provider
    forwarding sets.
  - a variable named by two tables; one table may use its `source` name for a session variable too.
  - a refused forwarded header (`Authorization`, `Cookie`, `Proxy-*`, `Host`, hop-by-hop and framing headers,
    `X-HTTP-Method-Override`, `Forwarded`, `X-Forwarded-*`).
  - more than 8 tables, or more than 32 paths or 16 headers in a table.
- **Missing value.** A source the env file does not set leaves that credential out, with a note. A value with a
  character outside `A-Za-z0-9._-~+/=` refuses the start.

Methods are read-only by design; writes go through `emu outbox`. Use a token that is also read-only at its
issuer, such as a fine-grained GitHub token with read permissions on the repos you name. The forwarder limits methods
and paths, not the token's account.

Design: D-116 ([DECISIONS.md](../../DECISIONS.md)).
