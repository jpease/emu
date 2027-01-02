# Logging in

Each repo keeps its logins in its own HOME: the volume `emu-home-<slug>` for containers, and the agent's home in the
macOS VM store's `home.tar` (restored at each session start, minus `~/Library`). You can log in once per repo
(a login the repo's sessions [can read](#logins-in-home)), use provider keys, or, for Claude, Codex and omp, use one
host-held credential that every repo's sessions share.

The sandbox has no browser and no inbound ports, so use sign-in flows that don't need a local callback:

| Tool | Works | Doesn't |
|---|---|---|
| Claude | `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` in the env file | `/login` inside a session, unless the repo [allows it](#claude-logins) |
| Codex | `emu login add codex` on the host once; or `OPENAI_API_KEY`; or, per repo, `emu run codex <repo> -- login --device-auth` | plain `codex login` (localhost callback) |
| Gemini | `GEMINI_API_KEY` in the env file (preferred), or `NO_BROWSER=true` (manual code paste) | default Google login |
| omp | Anthropic: `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` in the env file. ChatGPT: `emu login add omp` on the host once. The key forwarder holds both | `omp login` inside a session |

- **Claude.** `claude setup-token`, run on the host once, prints a one-year subscription token. With it in the env file,
  every claude session of every repo runs on the subscription with no login.
- **Codex.** Both device flows need "device code sign-in for Codex" enabled in ChatGPT Settings > Security.
- **Gemini.** The API key is preferred because the Google login requests the broad `cloud-platform` scope. The default
  Google login listens on a local port in the session, which your browser cannot reach.
- **omp.** A login made with `omp login` lives in the repo's `~/.omp` and bypasses the forwarder. Its provider's hosts
  are refused to a session whose forwarder holds a key or login.

## Claude logins

A claude session needs a key the [key forwarder](#the-key-forwarder) holds. `emu run` refuses one without it, and one
whose repo's HOME holds `~/.claude/.credentials.json`, because a full claude login reaches past the sandbox. With
claude 2.1.334, a session logged in with `/login` on `--net llm` created a cloud session, which ran on Anthropic's
machines and reached a host emu refuses. It also listed the account's scheduled tasks. A held token started neither on
`--net dev`.

To allow it for one repo, set `claude_login = true` in its `[repo]` table. The claude sessions you start there with
`emu run` then hold no key, also when the env file has one: run `/login`, open the printed URL on the host and paste the
code. `emu task` and scheduled runs are unattended, so they still hold the env file's key and are refused without one.
Staging a public tracker's issues into a session that uses its own login is checked on `--net llm` too
([Tracker](github-outbox.md#the-tracker-and-the-hosts-gh)).

## Logins in HOME

A login made inside a session is readable by every session of that repo, whatever its tool. The tool stores it in the
repo's HOME as a file the agent can open, refresh token included:

| Tool | File in HOME |
|---|---|
| Claude | `~/.claude/.credentials.json` |
| Codex | `~/.codex/auth.json` |
| Gemini | `~/.gemini/oauth_creds.json` |
| omp | `~/.omp/agent/agent.db`, which also holds omp's settings |

In a macOS guest Claude may use the guest's Keychain instead, which emu doesn't keep between sessions.

With such a login a session can use everything the account can do at the vendor. That may include work on the vendor's
own machines, such as cloud sessions and scheduled tasks. emu's network rules do not apply there: that work has the
network access and the connected services the vendor gives it. [Claude logins](#claude-logins) says what was tested.

A credential that the [key forwarder](#the-key-forwarder) holds passes inference and the model list only, so prefer one
where the tool has it.

`emu run` warns when HOME holds the session's tool's file. It looks for the file by name and never opens it. For omp it
prints nothing, because `agent.db` is there without a login too. The warning names what keeps the login on the host:

- `emu login add codex`;
- `CLAUDE_CODE_OAUTH_TOKEN` or `GEMINI_API_KEY` in the env file.

The file stays until you delete it. `emu clean --home` deletes the repo's HOME, tool settings and caches included. If a
session may have read the login, sign out of it in the provider's settings too.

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
3. gives the access token to the session's [key forwarder](#the-key-forwarder), never to the session.

The session gets:

- `~/.codex/auth.json` with the placeholder `emu-proxy-held` as an API key. This is a read-only file at `/emu-login` in a
  container, or root-owned at `/private/var/emu-login` in a macOS guest, linked into HOME before codex starts.
- `-c openai_base_url=...` in codex's arguments, which points it at the forwarder.

codex therefore takes itself for an API key client. It shows no plan or usage limits, and lists the models built into it.

Rules:

- `OPENAI_API_KEY` in the env file wins: the key forwarder holds the key, and the shared login is not used. The session
  gets the same `~/.codex/auth.json`, without which codex opens its sign-in screen.
- A repo's own `~/.codex/auth.json` (an earlier in-session login, refresh token included) is removed at the repo's first
  session with the shared login or a held key. A session with neither keeps the repo's own login, and a link left from
  an earlier session is removed.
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
is best effort: a failure is reported and the command continues. `--force` works as for `add`. The key forwarders of
running sessions keep the access token until it expires.

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, with no login stored:

```text
$ emu login ls
no shared logins; emu login add TOOL adds one (TOOL: codex, omp)
```

Every codex session of every repo draws on the one ChatGPT account. A session can spend it through the forwarder until
the session ends or the access token expires. It cannot read, keep, refresh or change the login. A codex session with the
shared login reaches no OpenAI host itself, so `codex login` inside it fails.

## The shared omp login

`emu login add omp` runs the host's `omp` as `omp login openai-codex` in your terminal. Install omp on the Mac first:
`brew install can1357/tap/omp`. Open the printed URL; if the browser's redirect to `localhost` fails, paste the
address-bar URL back. emu then reads the new access token with `omp token openai-codex` and pins its ChatGPT account.

A first login that fails is removed: emu revokes what omp stored, where it can, and deletes the store. A failed
replacement deletes nothing. A login interrupted between the two steps shows in `emu login ls` as started and not
finished; run `emu login add omp` to finish it or `emu login rm omp` to revoke and delete it.

The store is `$EMU_STATE/logins/omp/` (mode 700). It holds omp's own `agent/` directory (its `agent.db` holds the
refresh token), a `home/` for omp's runs, `credential.json` (the access token omp printed last), `account` and `lock`.

emu runs omp only against that store: `HOME`, the working directory and `PI_CODING_AGENT_DIR` point into it, and
`OMP_AUTH_ENCRYPT=0` is set. No other variable of yours is passed except `PATH`, `TERM` and the locale, so omp reads no
file a session could have written. No session runs, reaches or receives omp's store, and no omp auth broker is started.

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

On the docker and macOS VM routes, a key in the env file is not placed in the session. `emu run` starts a key forwarder
that holds it, and the session gets the placeholder `emu-proxy-held` and the tool's base-URL setting.

- **Docker route.** The forwarder is a container (`<session>-keys`) on the session's internal network.
- **VM routes (macOS and Linux).** The forwarder is a container in the instance's proxy VM (see
  [The proxy VM](linux-vm-route.md#linux-vm-route)), started over the proxy VM admin's ssh with the key on that ssh's
  stdin. An owner-only Unix socket under `$EMU_TMP` (directory mode 700, socket mode 600, no TCP port) is forwarded to
  it, and the session's ssh tunnel forwards the guest's `127.0.0.1:3129` to that socket. It sends upstream through the
  proxy VM's `keys` listener. It ends when `emu run` ends or dies.

| Tool | Session environment | Forwarder upstream |
|---|---|---|
| Claude | `ANTHROPIC_BASE_URL`, and `CLAUDE_CODE_OAUTH_TOKEN=emu-proxy-held` for a subscription token or `ANTHROPIC_AUTH_TOKEN=emu-proxy-held` for a key | `api.anthropic.com` |
| Gemini | `GOOGLE_GEMINI_BASE_URL`, `GEMINI_API_KEY=emu-proxy-held`, `GEMINI_CLI_SYSTEM_SETTINGS_PATH=/etc/emu-gemini-held-key.json` (selects api-key auth and nothing else) | the Gemini API host |
| Codex | the placeholder in `~/.codex/auth.json`, and for a key `OPENAI_API_KEY=emu-proxy-held` too; `-c openai_base_url=...` added to codex's arguments, plus `-c web_search="disabled"` unless the repo's `provider_tools` allows `web_search` | `api.openai.com`; `chatgpt.com` for the codex login |
| omp | `ANTHROPIC_BASE_URL`, and `ANTHROPIC_OAUTH_TOKEN=sk-ant-oat01-emu-proxy-held` for a subscription token or `ANTHROPIC_API_KEY=emu-proxy-held` for a key; with the shared omp login, `~/.omp/agent/models.yml` and `PI_CODEX_WEBSOCKET=0` | `api.anthropic.com` as for Claude; `chatgpt.com` for the omp login |

- **Claude.** The forwarder sends a subscription token from `CLAUDE_CODE_OAUTH_TOKEN` as a bearer token, with the
  `oauth-2025-04-20` beta added to `anthropic-beta`. It sends a key from `ANTHROPIC_AUTH_TOKEN` as a bearer token, and
  one from `ANTHROPIC_API_KEY` as `X-Api-Key`. With several in the file, the subscription token is held, then
  `ANTHROPIC_API_KEY`.
- **Codex.** The forwarder refuses the Responses WebSocket with 426, on which codex 0.173.0 falls back at once to its
  HTTPS `POST /v1/responses`, or `POST /backend-api/codex/responses` with the codex login.
- **omp.** The subscription placeholder starts with `sk-ant-oat01-` because omp takes its OAuth path only for a value
  containing `sk-ant-oat`. On `api.anthropic.com` a subscription token gets the OAuth beta, as for Claude. For the omp
  and codex logins, the forwarder allows only `POST /backend-api/codex/responses` and `GET /backend-api/codex/models` on
  `chatgpt.com`, applies the OpenAI body rules, and sets the `chatgpt-account-id` and residency headers from the held
  token. One forwarder holds omp's two keys and picks the key by path.

Claude and omp open without their welcome screens in such a session, because those check or sign in at hosts it does not
reach. emu sets `hasCompletedOnboarding` in the session's `~/.claude.json` when the key is absent, and leaves the rest
of the file. Choose Claude's theme with `/theme`. omp skips its setup in every session, with or without a held key.

Gemini folder trust is off in every Gemini session on the docker and macOS VM routes, with or without a held key.
`emu run gemini` sets `GEMINI_CLI_TRUST_WORKSPACE=true`, because `gemini -p` exits 55 in a folder it does not trust,
and the sandbox is the boundary. gemini-cli reads the variable before any settings file, so your own
`~/.gemini/settings.json` is not touched, and a `security.folderTrust` setting there has no effect. Repo policy `env`
cannot name it.

## What the forwarder passes on

The forwarder passes on only what plain inference needs. It answers anything else itself, without calling the
provider.

| Checked | Rule |
|---|---|
| Paths and methods | Only the provider's inference paths, each with its one method: `POST` for messages, `count_tokens`, `responses` and the three Gemini verbs, `GET` for `/v1/models`. Another path gets 403, another method 405, any protocol upgrade (WebSocket included) 403, except 426 for codex's Responses WebSocket. |
| Gemini query | Only `alt=sse`, once. Another parameter or value gets 403 naming the parameter (Google takes a key, `key` or `$key`, and a project there). |
| Betas | An `anthropic-beta` value outside the betas Claude Code sends for plain inference (plus the OAuth beta) gets 403 naming it, so a new beta after a pin bump fails visibly. |
| Body size | Up to 32 MiB and 250,000 JSON values (else 413). It must arrive within 60 s (else 408). |
| Bodies at once | At most 16 are read at once, and those not yet sent on hold at most 64 MiB together (else 503 with `Retry-After`). |
| Body form | A compressed body gets 415. The body must be one JSON object (else 400). |

**Headers.** Only `Content-Type`, `Accept`, `Accept-Encoding`, `User-Agent` and the provider's own headers pass:

| Provider | Headers |
|---|---|
| Anthropic | `Anthropic-Version`, `Anthropic-Beta`, `X-Stainless-*`, `X-App`, `X-Claude-Code-*`, `Anthropic-Dangerous-Direct-Browser-Access` |
| OpenAI | `OpenAI-Beta`, codex's `originator`, `version`, session and thread ids, `X-Codex-*`, `X-OpenAI-Internal-Codex-Responses-Lite` |
| Gemini | `X-Goog-Api-Client`, `X-Gemini-Api-Privileged-User-Id`, `Accept-Language`, `Sec-Fetch-Mode` |
| ChatGPT | codex's and omp's `originator`, `version`, session and thread ids, `X-Codex-*`, `X-OpenAI-Subagent`, `X-OpenAI-Internal-Codex-Responses-Lite` |

Every other header is dropped, including the client's credentials, `Cookie`, and the headers that move a request to
another organization, project or workspace (`OpenAI-Organization`, `OpenAI-Project`, `X-Goog-User-Project`,
`Anthropic-Workspace-Id`, `X-HTTP-Method-Override`).

**Requests that ask the provider to act.** A body gets 403, with the reason, when it asks for:

- a provider-side tool: web search, web fetch or URL context, hosted code execution, file search, remote MCP, image
  generation, and any other tool type the client does not run itself;
- a remote MCP server (`mcp_servers`);
- a reusable container;
- a stored object: a file id, a URL the provider would fetch, `previous_response_id`, `conversation`, a stored
  `prompt`, a stored response, `background`, an item reference or an input item with an `id` but no `type` or `role`,
  Anthropic's `thread`, Gemini's `cachedContent`, `store` and `fileData`.

The tools are checked wherever a request can define or choose one: in `tools`, in a message, in a content block that
adds a tool to the conversation, in the changes a compaction block lists, and in the Responses routes' `tool_choice`.

An Anthropic content block of a type the forwarder does not know is refused, and so is a Gemini part with an unknown
field. The reason names it.

The Responses API stores a response unless the request sets `store: false`, so the OpenAI route refuses a request
without it. The ChatGPT route refuses `store: true` only.

On both Responses routes, every object under `input`, whatever its item type, is checked for a file id, a file URL, a
container id, an image or audio URL that is not `data:` and an item reference. The exception is the `env` of a
`local_shell_call` action: a map of variable names whose values must be strings, so a variable named `FILE_ID` passes. A
`shell_call` in a hosted environment is refused.

A checked field holding a JSON type the checks do not read there is refused (one object or a string where a list is
expected, a number for a message's content, a list element that is not an object). A key sent twice in one object is
refused. A key that differs from a checked name only in case or underscores counts as that name.

## Allowing provider tools and betas

The repo-only policy key `provider_tools = ["web_search"]` re-allows named provider-side tools for that repo's held-key
sessions. The names are `web_search`, `web_fetch` and `code_execution`; any other value is a policy error. Remote MCP
servers and stored objects stay refused. With `code_execution` allowed:

- OpenAI's `code_interpreter` passes only with a new container (`{"type": "auto"}`) given no `file_ids`. A
  `network_policy` other than `{"type": "disabled"}` is refused, so the container cannot be given network access.
- A `code_interpreter_call` item sent back in `input` is refused: it names the container that ran it, which OpenAI would
  reuse, and its outputs can name URLs. Leave those items out of the next turn's `input`.
- An Anthropic code execution result that lists the files the code wrote by file id is refused when the client sends
  it back on the next turn. The forwarder cannot tell it from a reference to another repo's file.

The provider runs these tools on its own machines, outside emu's allowlist. So with `web_search` or `web_fetch` allowed,
staging a public tracker's issues is checked on `--net llm` as it is on `dev`
([Tracker](github-outbox.md#the-tracker-and-the-hosts-gh)).

The session banner says which tools the forwarder allows (`provider-side tools refused`, or
`provider-side tools allowed: web_search`), and `emu policy show` lists the key.

The repo-only key `allow_betas = ["name-2026-01-01"]` extends the Claude route's built-in `anthropic-beta` allowlist
for that repo's held-key sessions, so a new Claude Code beta needs no emu release. Each value must be a
`name-YYYY-MM-DD` beta; a malformed one is a policy error. A beta that turns on a provider-side tool (`web-search-`,
`web-fetch-`, `code-execution-`) is refused there, since only `provider_tools` allows those. Any other beta is refused
with a 403 naming it. `emu policy show` lists the key.

A session whose login lives in HOME (`/login`, `codex login`, Gemini's login) talks to the provider directly. No
key is held, so none of this applies to it.

## Limits of the key forwarder

The key is spendable but not readable. A prompt-injected agent can send inference requests through the forwarder for the
session's lifetime, so set hard provider spend caps on every key emu holds before relying on this. A held subscription
token has no spend cap to set: the subscription's own usage limits bound it.

The forwarder is the session's one route to the provider's API host. Squid refuses that host, and the vendor's other
hosts, to a held-key session's own listener on both routes. Only the forwarder reaches the API host, through the `keys`
listener (see [Customising the allowlist](allowlist.md)).

A client that ignores the base-URL setting gets no key and fails visibly. Logins made inside a session stay in HOME and
are not covered.

Not yet verified:

- Behaviour with real keys, and of the shared codex login with a real ChatGPT account.
- Whether the API accepts a `claude setup-token` token through the forwarder is checked only with the owner's real
  token.
- Whether each provider acts on the refused tool fields is not yet checked against the live APIs.

## Keys from a host command

A key may instead come from a host command: `NAME!=COMMAND` (note the `!`) in the same file, for example
`ANTHROPIC_API_KEY!=op read op://Private/anthropic/key`. `NAME!` is not a variable name, so such a line can never be
mistaken for a literal value.

At every session start (container and macOS VM routes), emu runs COMMAND with `/bin/sh -c` on the host, in the temp
directory (not your repo), with a 30 second limit. The trimmed output is the value, which reaches the session exactly as
a literal one does. Only the running tool's keys are resolved; commands for other tools' keys do not run.

A command that fails, times out, prints nothing, prints more than one line, or ends and leaves a process holding its
output open for more than 5 seconds aborts the start with `env file: the command for NAME failed ...`. The message names
the key, never the output. Giving a key both literally and by command is refused. Commands come only from this
host-owned, owner-only file, never from a repo or from policy.toml.

## Encrypting the env file

`emu secrets encrypt` encrypts `~/.config/emu/env` (`$EMU_CONFIG/env`) once with [dotenvx](https://dotenvx.com). The
`dotenvx` binary must be on `PATH`.

- `NAME=VALUE` lines become `NAME="encrypted:..."`. An unquoted value is kept exactly as written, `$`, `#`,
  backslashes and spaces included, and a value in matching quotes is kept without them. A value that would read back
  differently is refused by name, and the plaintext stays as it was.
- `NAME!=COMMAND` lines and comments stay as written, so command-sourced keys keep working beside encrypted ones.
- The private key goes into your login Keychain: service `emu-dotenvx`, account `env:` followed by the file's
  `DOTENV_PUBLIC_KEY`, so every encrypted file has its own item and the file can be moved. A store encrypted by an
  earlier emu keeps the account `env`. emu removes the private directory in which dotenvx makes the keypair before it
  returns, so the key is never left on disk.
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
env file: run `emu secrets encrypt` first. It refuses a symbolic link, as `emu secrets encrypt` does. The write is crash-safe: emu checks that the new file decrypts to the old
secrets plus the new value before it renames it over the old one. Any failure, or a kill in the middle, keeps the old
file, and the command fails. `dotenvx set` by hand also works, but it writes a world-readable file and is not atomic.

**Limits.** Encryption protects the file at rest (backups, Time Machine, copies), not the live account: any process
running as you can ask the Keychain for the private key. Backups and snapshots made before encrypting still hold the
plaintext, so rotate the keys that mattered. dotenvx and `security` take a value as a command-line argument, so another
process of yours can read it from the process table while `emu secrets set` or `emu secrets encrypt` runs. The MCP OAuth
token store is encrypted the same way, with the account `mcp:` followed by its public key, or `mcp` for a store made by
an earlier emu.

## Host credentials (`[credential]`)

A `[credential.NAME]` table in the policy (global only) declares a token for one HTTPS host. The table below serves an
HTTP API; [`kind = "git"`](#private-git-repositories-kind--git) fetches git repositories, and [`kind = "npm"` and `kind
= "pypi"`](#private-npm-and-python-registries-kind--npm-kind--pypi) install packages. The `--net dev` sessions of a repo
that lists NAME in `credentials` use the token without ever holding it. Without that key a repo gets none. The session's
key forwarder holds the value: the same `<session>-keys` container or proxy VM container as for provider keys, started
for a credential alone too. The session gets a base URL at the forwarder and a placeholder. `llm` sessions get no
credential.

```toml
[credential.github]
host = "api.github.com"                # the one host the forwarder sends to (exact; not a provider's API host)
source = "EMU_GITHUB_READ_TOKEN"       # the env-file variable holding the value: literal, NAME!=COMMAND or encrypted
paths = ["/repos/jpease/", "/search/"] # required; ending in / is a prefix, otherwise one exact path
headers = ["X-GitHub-Api-Version"]     # client headers forwarded beyond the built-in read set
url_env = ["GITHUB_API_URL"]           # session variables set to the base URL; at least one
token_env = ["GH_TOKEN", "GITHUB_TOKEN"]   # session variables set to emu-proxy-held
# header = "Authorization" and scheme = "Bearer " are the defaults; scheme defaults to "" for another header

[repo."/abs/path/to/repo"]
credentials = ["github"]               # this repo's dev sessions get it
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
- **Per repo.** A `[repo]` table cannot declare a credential. It takes declared ones:
  - `credentials = ["github"]` names the tables the repo's dev sessions get. The default is none.
  - `[repo."...".credential_paths]` `github = ["/repos/jpease/emu/"]` replaces a table's paths with narrower ones. Each
    must equal or lie under one of the table's prefixes. It has no effect on a repo without `credentials`.
  - `emu policy show` prints the line to add for a repo without `credentials`:
    `credentials (none; to use them, add credentials = ["github"] to [repo."/abs/path/to/repo"]) # default`.
- **Refused declarations.** emu refuses:
  - a table without `paths`. `["/"]` allows every path of the host.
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

### Private git repositories (`kind = "git"`)

A table with `kind = "git"` lets a session's git clone and fetch private repositories, such as a private dependency. A
push is refused.

```toml
[credential.private]
kind = "git"
host = "github.com"
source = "EMU_GIT_READ_TOKEN"          # the env-file variable holding the token
paths = ["/owner/lib", "/team/"]       # repositories; ending in / is every repository below
# user = "x-access-token" is the default; GitHub and GitLab access tokens take any name, a GitLab deploy token needs its own

[repo."/abs/path/to/repo"]
credentials = ["private"]              # this repo's dev sessions get it
```

- **Session.** The session's git settings hold a `url.<forwarder>.insteadOf` for each path. git then fetches
  `https://HOST/PATH`, `ssh://git@HOST/PATH` and `git@HOST:PATH` through the forwarder, and a manifest keeps the address
  it has. `header`, `scheme`, `headers`, `url_env` and `token_env` are refused.
- **What the forwarder sends.** Two requests, each on a declared repository, with or without `.git`:
  - `GET .../info/refs?service=git-upload-pack`;
  - `POST .../git-upload-pack` with the content type `application/x-git-upload-pack-request` and a body of at most 4 MiB.
    A gzipped body is unpacked first and counts at both sizes. Any other content encoding is refused.
- **What it refuses.** `git-receive-pack`, which a push needs, Git LFS, and any other service, method, query or path. git
  prints the reason. An answer that is a redirect or an error becomes a 502 with the status, so a renamed repository
  needs its current path in `paths`.
- **Public repositories.** Every other `github.com` address goes through emu's registry proxy without a token
  ([GitHub](allowlist.md#github)). A declared path is the longer match, so it goes to the forwarder.
- **Token scope.** `paths` limits the repository URL. A host that shares objects between forks may serve a commit of a
  related fork by its SHA, so use a token scoped to the declared repositories.
- **Load.** A session has at most 8 pack requests in flight. Another gets a 503 until one ends. A git
  that reads nothing for 20 s loses the connection.
- **Names that continue a declared one.** git matches `insteadOf` by prefix. With `/owner/lib` declared, a fetch of
  `owner/lib-docs` also goes to the forwarder, which refuses it. Declare that repository too when a session needs it.
- **Go modules.** Set `GOPRIVATE = "github.com/owner/lib"` in `[repo."...".env]`, so go fetches the module with git and
  does not ask the public proxy and checksum database for it.
- **Verify runs.** The import's verify run gets no credential. Vendor what it needs.

### Private npm and Python registries (`kind = "npm"`, `kind = "pypi"`)

A table with one of these kinds lets a session install packages from a private registry. Publishing is refused.

```toml
[credential.acme]
kind = "npm"
host = "npm.pkg.github.com"
source = "EMU_NPM_READ_TOKEN"          # the env-file variable holding the token
paths = ["/@acme/", "/download/@acme/"]   # where the registry keeps the packages and their files
scopes = ["@acme"]                     # npm asks this registry for these scopes alone

[credential.wheels]
kind = "pypi"
host = "gitlab.example.com"
source = "EMU_PYPI_READ_TOKEN"
index = "/api/v4/projects/42/packages/pypi/simple/"   # default "/simple/"; for npm "/"
paths = ["/api/v4/projects/42/packages/pypi/"]
url_env = ["UV_INDEX"]                 # session variables set to the index's address at the forwarder
# user = "__token__" is the default for pypi; npm sends the token as a bearer token unless user is set

[repo."/abs/path/to/repo"]
credentials = ["acme", "wheels"]
```

- **npm.** The session gets `npm_config_@acme:registry` for each scope, which replaces the address in the repo's
  `.npmrc`. npm and pnpm 10 read it. Unscoped packages still come from emu's [registry
  proxy](allowlist.md#npm-pypi-and-cratesio).
  - `url_env` and `token_env` are optional. An `.npmrc` that names `${NPM_TOKEN}` needs it in `token_env`.
- **Python.** No variable of pip or uv is set for you. Name the one you want in `url_env`:
  - `UV_INDEX`: uv asks the private index first and does not look a package up elsewhere once it is found there.
  - `PIP_EXTRA_INDEX_URL`: pip asks both indexes and takes the highest version. Anyone can publish a higher version of
    your package's name on PyPI.
- **What the forwarder sends.** `GET` and `HEAD` without a body, on `paths`, with the token. A package page or packument
  comes back with every `https://HOST/` address in it pointed at the forwarder, which again allows `paths` only. A page
  is at most 128 MiB and a file at most 2 GiB.
- **What it refuses.** Every other method, so `npm publish`, `npm unpublish` and `twine upload` fail. So does an answer
  that is a login page. An error of the registry keeps its status without its text.
- **Redirects.** One to a path in `paths` leads back to the forwarder. One to another host, where some registries keep
  their files, goes to the session, which reaches that host only if its own list allows it. When an install fails there,
  `emu denied` shows the name to add to `allow_dev`.
- **package-lock.json.** A session with an npm credential writes it without the `resolved` address of registry packages,
  since that address would be the forwarder's. npm does not need the field.
  - `npm ci` with a lockfile that holds the registry's own addresses goes there directly and fails. Rewrite the lockfile
    once on the host: `npm install --package-lock-only --omit-lockfile-registry-resolved`.
- **uv.lock.** It holds the forwarder's addresses in the work tree, and git stages it with the registry's.
- **Not covered.** yarn, bun and pnpm 11 do not read the scope variable. A plain `sh` drops it, so an npm script that
  itself runs npm does not see it.
- **Verify runs.** They get no credential, as for git.
