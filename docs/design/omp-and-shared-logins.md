# Design: omp as a session tool, and sign in once (#180, #181)

This document covers two things: adding omp as a session tool (#180), and letting one login serve every session (#181).

Status: built.

- The key forwarder holds a Claude subscription token (`CLAUDE_CODE_OAUTH_TOKEN`; section 6, DECISIONS.md D-024). The
  owner verified it live on both routes.
- The codex login is held on the host (section 6.1, DECISIONS.md D-025), and its access token by the key forwarder
  (D-715).
- The omp tool has a ChatGPT login held on the host (sections 4 and 6.2, DECISIONS.md D-106 and D-107).
- The codex login and the omp tool are tested with fake tokens only. Section 9's acceptance lines are the owner's live
  checks.

Evidence used, all read or run on 2026-11-29:

- omp 19.3.0. The Homebrew formula `can1357/tap/omp` (`Formula/omp.rb`), and the npm packages
  `@oh-my-pi/pi-coding-agent`, `@oh-my-pi/pi-ai`, `@oh-my-pi/pi-catalog` and `@oh-my-pi/pi-utils` at 19.3.0, which ship
  their TypeScript sources. They were downloaded with `npm pack` into a scratch directory. Paths below are relative to
  each package's `src/`. `omp --help` and its sub-commands were run with a scratch `HOME`, `OMP_AUTH_ENCRYPT=0` and a
  dead proxy, so the owner's `~/.omp` and the Keychain were never opened.
- Claude Code 2.1.331, the image's pin. `@anthropic-ai/claude-code` and its `-darwin-arm64` platform package, a Bun
  executable whose embedded JavaScript was read with `strings`.
- codex 0.172.0, the image's pin. The Rust sources at tag `rust-v0.172.0` of `openai/codex`, under `codex-rs/`.
- Offline captures. The pinned `claude` and omp's `omp-linux-arm64` 19.3.0 release binary (sha256 checked against the
  formula) ran in the `emu:latest` image with `--network none`. They were pointed by `ANTHROPIC_BASE_URL` at a local
  listener that logged each request's headers and answered 401. Only fake tokens were used, and nothing reached a
  provider.
- This repository: `internal/tool/tool.go`, `internal/keyproxy`, both drivers' `keyproxy.go`,
  `proxy/allow-llm.txt`, DECISIONS.md D-057 (#85), D-022 (#124) and D-023 (#137).

Statements that rest on none of these are marked [INFERENCE].

## 1. Findings: omp

### 1.1 Package, pin and install

- The npm package is `@oh-my-pi/pi-coding-agent`; its `bin` is `omp` → `dist/cli.js`, and it needs Bun ≥ 1.4.4
  (`npm view`: `engines.bun`). The repository is `can1357/oh-my-pi`.
- The Homebrew formula installs no package. It installs one self-contained executable per platform:
  `omp-darwin-arm64`, `omp-darwin-x64`, `omp-linux-arm64` and `omp-linux-x64`. Each is pinned by sha256 and downloaded
  from `build.stencil.so`, with the GitHub release `v19.3.0` as the mirror. The host's copy is a 238 MB arm64
  Mach-O. Pins for 19.3.0:
  - linux-arm64: `4cd48a025a55673ea93d9d041697eed52d8805822a856b50b8e7d0261ed8a7a5`
  - linux-x64: `426c08121237d300912ae86359bc3d5c56feb52e0b8b2159d7ec782468faed96`
  - darwin-arm64: `4272ebfb50198999c5dce3789f431d680d7be53ca782abe3d08da8e186366d83`
- The linux-arm64 binary runs unchanged in `emu:latest`, which is Debian bookworm (the captures in section 2.3). The
  image and the golden can therefore install it the way the Dockerfile installs `just` and `gitleaks`: a pinned URL,
  a sha256 per architecture, then `chmod 755` into `/usr/local/bin`. No Bun and no npm are needed.
- Self-update is off by default: `update.auto` defaults to `false` (`pi-coding-agent` `modes/settings.ts:1525`). An
  update would write beside the binary (`cli/auto-update.ts`, header comment), and `/usr/local/bin` is read-only in a
  session.

### 1.2 Where logins live

- Logins and settings share one SQLite database, `agent.db`, in the agent directory
  (`pi-utils` `dirs.ts:1019-1021`, "SQLite database for settings and auth storage"). The agent directory is
  `~/.omp/agent`. `PI_CODING_AGENT_DIR` moves it, `PI_CONFIG_DIR` renames `.omp`, and on Linux `XDG_*_HOME` move it
  after `omp config migrate` (`dirs.ts:1-11`).
- The file is created mode 600 in a mode-700 directory (`pi-ai` `auth/sqlite-credential-store.ts:646-663`). It runs in
  WAL mode, which the scratch run showed: `agent.db-wal` and `agent.db-shm` sit beside it.
- Credentials are rows of `auth_credentials (provider, credential_type, data, salt, identity_key, ...)`, where `data`
  is JSON. This schema was read from a scratch store, never the owner's. A row may be sealed with AES-256-GCM under a
  master key kept in the OS vault: the Keychain on macOS, or a Secret Service keyring on Linux
  (`auth/credential-cipher.ts:1-11`). Hosts without a vault, which includes "containers" and macOS with `HOME` pointed
  away from the login keychain, store rows as plaintext. `OMP_AUTH_ENCRYPT` or `auth.encrypt` forces sealing on or off
  (`auth-broker/discover.ts:657-671`). In a session the rows are therefore plaintext.
- Refresh is safe across processes that share one `agent.db`. The table `auth_credential_refresh_leases` exists for
  that, and `auth/refresh.ts:168` describes "Single-flighted, lease-guarded OAuth refresh with compare-and-set
  persistence".
- `omp auth export` and `omp auth import` move credentials as JSON (`omp auth --help`).
- **Credential precedence.** A stored OAuth login beats an environment variable. The order is: runtime override,
  config override, OAuth, login API key, environment variable, then another stored API key
  (`auth/cascade.ts:391-392`). An omp HOME that holds an Anthropic login would therefore bypass the forwarder.

### 1.3 The auth broker and the auth gateway

omp ships two host-side credential services that bear directly on #181:

- **`omp auth-broker serve`.** A credential vault over HTTP with bearer-token auth. It listens on
  `127.0.0.1:8765` by default (`auth-broker/types.ts:178`), on TCP only (`utils/parse-bind.ts`).
  - Clients find it through `OMP_AUTH_BROKER_URL` and `OMP_AUTH_BROKER_TOKEN` (`auth-broker/discover.ts:488-528`). They
    pull snapshots in which "Refresh tokens never leave the broker" (`auth-broker/remote-store.ts:1-8`); the broker
    refreshes them itself.
  - A client therefore holds short-lived access tokens only.
  - `omp auth-broker login <provider>` runs on the broker host, where a browser callback works.
  - The broker's API also accepts credential writes (`POST /v1/credential`, `auth-broker/server.ts:1054`), so a
    client can upload a login.
- **`omp auth-gateway serve`.** It translates any provider format (Anthropic Messages, OpenAI Responses,
  chat-completions) into omp's own request pipeline and injects credentials (`auth-gateway/server.ts:1-30`). It is a
  general LLM gateway: the kind of large dependency on the key path that DECISIONS D-022 (#124) rejected (option D,
  LiteLLM). This design does not use it.

### 1.4 Login flows that need no browser callback in the session

- **Every OAuth-code login can be completed by pasting.** omp races the local callback against a manual paste of the
  redirect URL or the code (`registry/oauth/callback-server.ts:659-683`). The terminal login honours the paste for
  every provider (`pi-coding-agent` `cli/oauth-terminal.ts:159`, `:191`).
  - In a session the browser's redirect to `localhost` fails on the host. The address bar then holds the code, and
    the owner pastes the whole URL.
- **anthropic.** OAuth code with PKCE: `claude.ai/oauth/authorize`, callback port 54545, and the token exchange at
  `api.anthropic.com/v1/oauth/token`. Refresh is at `platform.claude.com/v1/oauth/token`. The instructions say "paste
  the final redirect URL or authorization code" (`pi-catalog` `compat/rules/auth/anthropic.kdl`). A 1-year variant,
  `anthropic-long-lived`, mirrors `claude setup-token`: scopes `user:inference user:profile`, `expires_in 31536000`,
  no refresh token, stored as `anthropic` (`anthropic-long-lived.kdl`).
- **openai-codex.** OAuth code at `auth.openai.com`. The callback is fixed at `localhost:1455`, with no port fallback
  (`openai-codex.kdl`); pasting the redirect URL is the in-session path. Alternatively, `openai-codex-device` runs the
  device-code flow against `auth.openai.com/api/accounts/deviceauth/*` (`registry/oauth/openai-codex.ts:13-22`,
  `:207-213`, `openai-codex-device.kdl`), stored as `openai-codex`. Device sign-in must be enabled in ChatGPT, as
  docs/reference/logging-in.md says for codex.
- **antigravity-cli.** This is the 19.3.0 provider for Google's Antigravity models. `google-antigravity` was removed in
  19.3.0 (`pi-ai` `CHANGELOG.md:63`).
  - It runs Google's own `agy` CLI as a subprocess. The login parses an `accounts.google.com` URL from agy's output and
    asks the owner to "paste the authorization code or the callback URL" (`registry/oauth/antigravity-cli.ts:25`,
    `:224-230`).
  - agy is downloaded by omp at first use into `~/.omp/antigravity-cli/bin/<version>/agy`. The manifest comes from
    `antigravity-cli-auto-updater-974169037036.us-central1.run.app` and the release from `storage.googleapis.com`, with
    a daily update check (`providers/antigravity-cli/binary.ts:7`, `:25-45`, `:105`). `PI_AGY_PATH` names a
    preinstalled binary instead.

### 1.5 Base-URL overrides and environment credentials, per provider

| Provider | Base URL from the environment | Credential from the environment |
|---|---|---|
| anthropic | `ANTHROPIC_BASE_URL` for the first-party provider (`providers/anthropic-state.ts:22-30`); `FOUNDRY_BASE_URL` in Foundry mode | `ANTHROPIC_OAUTH_TOKEN`, else `ANTHROPIC_API_KEY` (`registry/hooks/env.ts:28`). OAuth handling is chosen by the value: one containing `sk-ant-oat` is an OAuth token (`pi-catalog` `utils.ts:55-57`; `providers/anthropic-headers.ts:148`) |
| openai-codex | none. A `models.yml` provider override sets `baseUrl` (`pi-coding-agent` `config/model-registry.ts:2348`), used for the Responses calls (`providers/openai-codex-responses.ts:1293`); the usage calls stay on `chatgpt.com` (`usage/openai-codex-base-url.ts`) | none: ChatGPT OAuth only |
| antigravity-cli | none: inference runs inside agy | none: an OAuth grant exported from agy into omp's store, refreshed at `oauth2.googleapis.com` (`providers/antigravity-cli/credentials.ts:229`) |
| openai (API) | no `OPENAI_BASE_URL`; a `models.yml` override only | `OPENAI_API_KEY` |

omp also reads `.env` files into its environment: `~/.env`, `~/.omp/.env`, `~/.omp/agent/.env` and the project's
`.env` (`pi-utils` `env.ts:289-293`). A variable already set in the process wins (the same file, comment above
`claimOmpOtelEnvFileEntry`). The values emu sets therefore stand, and a repo's `.env` can add variables only.

### 1.6 Hosts each provider calls (from source)

| Provider | Hosts |
|---|---|
| anthropic | `api.anthropic.com` (inference, the token exchange, `/api/claude_cli/bootstrap`: `registry/oauth/anthropic.ts:15`); `platform.claude.com` (refresh); `claude.ai` (authorize page, opened in the host's browser) |
| openai-codex | `chatgpt.com` (`/backend-api`, `pi-catalog` `wire/codex.ts:5`); `auth.openai.com` (login, device code, refresh) |
| antigravity-cli | `antigravity-cli-auto-updater-974169037036.us-central1.run.app`, `storage.googleapis.com` (agy download); `oauth2.googleapis.com` (refresh); `accounts.google.com` (host browser); agy's own inference hosts [INFERENCE: `cloudcode-pa.googleapis.com` or a sibling; not in omp's source] |
| omp itself | `build.stencil.so` and `registry.npmjs.org` for `omp update` only (`cli/build-service.ts:48`, `cli/npm-registry.ts:24`) |

### 1.7 Sub-agent and model routing inside one process

The `task` tool runs each subagent "on its home thread (a pooled worker when worker mode is on ...; else the calling
thread)" (`pi-coding-agent` `task/executor.ts:1-7`). Each subagent's model comes from its definition or the spawn's
`model` pattern, resolved against the parent's model registry (`resolveModelOverride`, `task/executor.ts:335`, `:378`).
The subagent shares the parent's `authStorage` (`task/executor.ts:5013-5016`). One omp session can therefore call
Anthropic, ChatGPT and Antigravity in the same process. Every provider its agent definitions name must be reachable,
and have a credential, inside the session. A missing one fails that subagent, not the session [INFERENCE].

### 1.8 What omp writes under HOME

Seen in a scratch HOME on macOS and in the container capture:

- `~/.omp/agent/`: `agent.db` (with `-wal` and `-shm`), `models.db`, `skill-descriptions.db` and its `.lock`,
  `sessions/`;
- `~/.omp/logs/omp.<date>.<pid>.log`;
- `~/.omp/natives/<version>/`, the native modules extracted on first run;
- `~/.omp/run/session-owners`.

From source: `~/.omp/update/` (`cli/auto-update.ts`), `~/.omp/antigravity-cli/` (`dirs.ts:831-834`),
`~/.omp/agent/models.yml` and `config.yml`, and per-feature caches named in `dirs.ts:667-1090`. A project-local
`.omp/` in the workspace holds project agents and settings (`dirs.ts:658`).

## 2. Findings: Claude Code `setup-token`

### 2.1 What it produces

`claude setup-token` is described as "Set up a long-lived authentication token (requires Claude subscription)". Its
lifetime is `LONG_LIVED_OAUTH_TOKEN_TTL_SECONDS = 31536000`, one year. The binary's own messages describe
"env-var and setup-token sessions" as defaulting to scope `user:inference` only, and a `CLAUDE_CODE_OAUTH_TOKEN`
session as one "which has no refresh token". All of these strings are in the 2.1.331 binary. omp's long-lived login
requests the same lifetime and calls it "like `claude setup-token`" (`anthropic-long-lived.kdl`). The token's prefix is
`sk-ant-oat01-` [INFERENCE: from omp's OAuth detection of `sk-ant-oat`, not from a real token].

### 2.2 Headers an OAuth token needs

Claude Code builds OAuth headers as `{Authorization: "Bearer <access token>", "anthropic-beta": OAUTH_BETA_HEADER}`,
with `OAUTH_BETA_HEADER = "oauth-2025-04-20"` (exported constant in the 2.1.331 binary). omp's OAuth branch sends the
same pair plus Claude Code's fingerprint: the `claude-code-20250219` beta, a `claude-cli/<version>` User-Agent, `x-app:
cli` and `anthropic-dangerous-direct-browser-access: true` (`providers/anthropic-headers.ts:54`, `:227-245`). Whether
the API also checks that fingerprint or the system prompt for a subscription token is not shown by either source.
omp's comments treat it as part of the "OAuth fingerprint" (`anthropic-headers.ts:164-165`) [INFERENCE: that the API
enforces it].

### 2.3 With `ANTHROPIC_BASE_URL`: captured

The listener recorded these requests (fake tokens):

| Client and environment | Path | Authorization | X-Api-Key | anthropic-beta (start) | User-Agent |
|---|---|---|---|---|---|
| claude, `CLAUDE_CODE_OAUTH_TOKEN=emu-proxy-held` | `/v1/messages?beta=true` | `Bearer emu-proxy-held` | none | `claude-code-20250219,oauth-2025-04-20,...` | `claude-cli/2.1.331 (external, sdk-cli)` |
| claude, the same plus `ANTHROPIC_AUTH_TOKEN=emu-proxy-held` | `/v1/messages?beta=true` | `Bearer emu-proxy-held` | none | `claude-code-20250219,interleaved-thinking-...` (no oauth beta) | same |
| claude, `ANTHROPIC_AUTH_TOKEN=emu-proxy-held` (the held-API-key form) | `/v1/messages?beta=true` | `Bearer emu-proxy-held` | none | no oauth beta | same |
| omp, `ANTHROPIC_OAUTH_TOKEN=emu-proxy-held` | `/v1/messages` | `Bearer emu-proxy-held` | `emu-proxy-held` | `effort-...,interleaved-thinking-...,context-management-...` | `omp/19.3.0` |
| omp, `ANTHROPIC_OAUTH_TOKEN=sk-ant-oat01-emu-proxy-held` | `/v1/messages?beta=true` | `Bearer sk-ant-oat01-emu-proxy-held` | none | `claude-code-20250219,oauth-2025-04-20,...` | `claude-cli/2.1.326 (external, cli)` |
| omp, `ANTHROPIC_API_KEY=emu-proxy-held` | `/v1/messages` | `Bearer emu-proxy-held` | `emu-proxy-held` | as the plain-placeholder row | `omp/19.3.0` |

These requests show four things:

- `CLAUDE_CODE_OAUTH_TOKEN` is honoured with `ANTHROPIC_BASE_URL`. No other variable is needed to make Claude Code
  send its OAuth requests through the forwarder.
- An `ANTHROPIC_AUTH_TOKEN` in the session takes precedence and drops the OAuth beta, so the session must not get one
  when a subscription token is held.
- Claude Code with OAuth puts `x-anthropic-billing-header: cc_version=...` as the first system block and sends `-p`
  requests as "a Claude agent, built on Anthropic's Claude Agent SDK". The forwarder passes the body unchanged.
- omp takes its OAuth path, with Claude Code's fingerprint and system prompt, only when the placeholder contains
  `sk-ant-oat`. With any other placeholder it sends an API-key-shaped request in its own identity.

### 2.4 What the forwarder must add or strip

For a held subscription token, on `/v1/messages`, `/v1/messages/count_tokens` and `/v1/models` (the existing
allowlist):

- strip the client's `Authorization`, `X-Api-Key` and `X-Goog-Api-Key`;
- set `Authorization: Bearer <token>`;
- make sure `anthropic-beta` contains `oauth-2025-04-20`, merged into the client's list. Claude Code sends it already;
  omp with a plain placeholder does not;
- leave everything else, the `?beta=true` query included.

Built: `--auth oauth` (section 6).

Claude Code also has its own "host holds the token" mode: `ANTHROPIC_UNIX_SOCKET` with
`CLAUDE_CODE_OAUTH_TOKEN=ssh-placeholder` (constant `hCe` in the binary, used by `claude ssh`). It confirms that the
client accepts a placeholder while a proxy supplies the token. emu keeps `ANTHROPIC_BASE_URL`, which works on both
routes and for omp too.

## 3. Findings: Codex shared login

- **Location.** `$CODEX_HOME/auth.json`; `CODEX_HOME` defaults to `~/.codex` (`codex-rs/utils/home-dir/src/lib.rs:6-7`,
  `codex-rs/login/src/auth/storage.rs:51`, `:167-169`). The store can instead be the keyring, `auto`, or `ephemeral`
  (memory only), set by `cli_auth_credentials_store` (`codex-rs/config/src/types.rs:136-149`).
- **Writes.** A save writes a temp file in the same directory, `fsync`s it and `rename`s it over `auth.json`, so a
  reader never sees a torn file (`storage.rs:281-293`). A symlinked `auth.json` is followed and its target replaced
  (`storage_file.rs:10-31`). A hard-linked or read-only file fails the save (`storage_file.rs:33-61`).
- **Two sessions refreshing one file.** Each commit is serialized by an exclusive lock on `auth.json.lock` beside the
  resolved target (`storage_commit.rs:29-60`) plus `auth.lock` in `CODEX_HOME` (`storage.rs:195-210`). The write is a
  compare-and-save: it fails with "Credentials changed before refresh commit" if the stored record changed
  (`storage.rs:222-231`, `manager.rs:1768-1802`).
  - Before a proactive refresh, codex reloads the file and skips the refresh if another process already rotated it
    (`manager.rs:2700-2706`, `:3486-3511`). On a 401 it first reloads from disk, then refreshes (`manager.rs:2045`).
  - The token exchange itself runs outside any lock ("network requests never hold it", `storage_commit.rs:2`). Two
    sessions that reload the same record at the same moment can both spend the same refresh token. The loser gets
    `refresh_token_reused`, classified as exhausted (`manager.rs:1870`).
  - Verdict: safe for sessions on one kernel sharing one file, apart from that narrow window. After losing it, a
    session recovers by reloading on its next 401 [INFERENCE: the reload step runs before the failed refresh is
    reported].
- **Read-only.** There is no read-only file mode. A read-only `auth.json` makes every refresh fail with "credential file
  is read-only" (`storage_file.rs:40-45`). `ephemeral` never reads the file.
- **Account pinning.** codex reloads from disk only "if the account id matches the one the current process is running
  as" (`manager.rs:2045`, `reload_if_account_id_matches`). A running session will not adopt another account written
  into the shared file. A newly started session would.
- **Externally managed tokens.** `auth.json` may say `"auth_mode": "chatgptAuthTokens"` (`codex-rs/protocol/src/auth.rs`,
  the serde name of `AuthMode::ChatgptAuthTokens`, "ChatGPT auth tokens supplied by an external host application").
  In this mode codex uses the tokens but never refreshes or writes them:
  - Loaded from the file, it becomes `CodexAuth::ChatgptAuthTokens`, which has no storage backend (`manager.rs:492`).
    codex therefore never writes the file.
  - `proactive_refresh_reason` returns nothing for it (`manager.rs:3660-3678`, `CodexAuth::Chatgpt` only). A forced
    refresh returns without a request (`manager.rs:3578`).
  - On a 401, codex re-reads the file (step "reload", `manager.rs:2045` ff.). If the file is unchanged, the refresh
    step does nothing and the 401 reaches the user.
  - `refresh_token` is a required field of `TokenData` (`token_data.rs:22`) and may be empty.
  - codex's own constructor for such tokens puts the access token's claims in `id_token`
    (`AuthDotJson::from_external_access_token`, `manager.rs:1915` ff.).
  - The CLI and TUI accept the mode as a ChatGPT login (`cli/src/login.rs:549`, `tui/src/onboarding/auth.rs:1195`).
- **Login and refresh requests.** These are what a host-side helper must send.
  - Device login, step 1: `POST auth.openai.com/api/accounts/deviceauth/usercode` with `{"client_id"}` returns
    `device_auth_id`, `user_code` and an `interval` given as a string.
  - Step 2: the owner enters the code at `auth.openai.com/codex/device`.
  - Step 3: `POST .../deviceauth/token` with `{device_auth_id, user_code}` answers 403 or 404 until the owner enters
    the code, for 15 minutes at most. Then it returns `authorization_code`, `code_verifier` and `code_challenge`
    (`device_code_auth.rs`).
  - Step 4: the code is exchanged at `auth.openai.com/oauth/token`, form-encoded: `grant_type=authorization_code`,
    `client_id`, `code`, `redirect_uri=https://auth.openai.com/deviceauth/callback`, `code_verifier` (`server.rs:714`
    ff., `oauth/client.rs`).
  - Refresh is a JSON `POST` to the same endpoint of `grant_type=refresh_token`, `client_id`, `refresh_token`. The
    answer's `id_token`, `access_token` and `refresh_token` are each optional (`manager.rs:1808-1895`).
  - The client id is `app_EMoamEEZ73f0CkXaXp7hrann` (`manager.rs:1897`).
  - The account is the `chatgpt_account_id` claim under `https://api.openai.com/auth` in the `id_token`
    (`server.rs:866-871`).

## 4. Design: the omp tool

- **Install.** The npm package `@oh-my-pi/pi-coding-agent` (pinned in `image/clis`, 19.4.1) through `image/clis`'
  lockfile (#204) with install scripts off, and the Bun runtime it runs on (`#!/usr/bin/env bun`) from the same lock's
  `@oven/bun-*` platform packages, linked as `bun`: no script runs, in the image or the VM golden. `just pins` reports
  both. The release-binary route of section 1.1 is not used.
- **Tool entry.**
  - `ToolOmp Tool = "omp"` in `ToolTable` with the env-file keys `CLAUDE_CODE_OAUTH_TOKEN` and `ANTHROPIC_API_KEY`.
  - `YoloFlag` returns `--auto-approve` (`omp --help`).
  - `omp` leaves DECISIONS D-057's (#85) rejected list.
- **Session variables.**
  - `PI_CODING_AGENT_DIR` is not set: omp keeps its per-repo `~/.omp/agent` on the repo's HOME, like the other tools.
  - `PI_CONFIG_FILES=/etc/emu-omp-settings.yml` in every omp session: a settings overlay (`image/omp-settings.yml`,
    installed in the image and by a golden step) that omp reads on top of the repo's settings and never writes. It
    turns off the npm update and plugin checks and disables every provider but `anthropic` and `openai-codex`, so omp
    makes none of the model-catalog fetches listed in section 8.
  - `ReservedEnv` gains the two variables emu sets for omp, `PI_CONFIG_FILES` and `PI_CODEX_WEBSOCKET`. A repo policy
    that sets another omp variable (`PI_CODING_AGENT_DIR`, `OMP_AUTH_BROKER_URL`) can only lose the forwarder's
    placeholders or reach a host the session's egress refuses; no credential is in the session to redirect.
- **Anthropic forwarding.**
  - A held subscription token gives the session `ANTHROPIC_BASE_URL=<forwarder>` and
    `ANTHROPIC_OAUTH_TOKEN=sk-ant-oat01-emu-proxy-held`. The placeholder must contain `sk-ant-oat` so that omp takes its
    OAuth path (section 2.3). `KeyForm` therefore has a placeholder value as well as names.
  - A held API key gives `ANTHROPIC_API_KEY=emu-proxy-held`, with the forwarder in its default form. omp's extra
    `Authorization: Bearer` is replaced there.
- **Egress (#186 classes).** An omp session reaches the vendor host lists of the providers emu configures it with.
  Each list leaves out the host the forwarder reaches for that provider. The lists are claude's for a held Anthropic
  key or token, and codex's for the held ChatGPT login. This gives four cases:
  - Anthropic alone: claude's held class (the same hosts).
  - The ChatGPT login alone: `omp-codex`.
  - Both: `omp-claude-codex`.
  - Neither: the shell class (no vendor host).

  The two new classes take two more pool slices and VM listeners. Each profile's pool therefore splits into 16 slices
  (the smallest pool is a /24), and the macOS listeners run 3132-3149.

## 5. Design: credential routing per provider

| Provider | Route | Why |
|---|---|---|
| Anthropic (claude, omp) | key forwarder, `CLAUDE_CODE_OAUTH_TOKEN` or an API key from the env file | both clients honour a base URL and a placeholder (section 2.3); the token stays on the host |
| Gemini API key (gemini) | key forwarder, unchanged | #124 |
| OpenAI API key (codex) | key forwarder, unchanged | #124 |
| ChatGPT (codex) | one host-held codex login (section 6.1): emu refreshes it on the host, the key forwarder holds the access token | codex takes `openai_base_url` for the Codex backend, so the forwarder can stand in for `chatgpt.com` |
| ChatGPT (omp) | one host-held omp login (section 6.2): the host's `omp token` reads its access token, the key forwarder holds it | omp takes a `models.yml` base URL for openai-codex, so the forwarder can stand in for `chatgpt.com` |

The forwarder holds both ChatGPT access tokens because both clients accept a base URL for the Codex backend: omp in
`models.yml`, codex in `openai_base_url`. emu, on the host, is the OAuth client that refreshes codex's.

Antigravity (omp's `antigravity-cli`) is left out. It downloads Google's agy binary at first use, and pinning agy
would be a separate step.

## 6. Design: the shared logins, and the forwarder change (built)

### 6.0 The forwarder: OAuth bearer mode (built)

- `keyproxy.AuthOAuth` (`--auth oauth`), valid for Anthropic only. It sets `Authorization: Bearer <token>` and adds
  `oauth-2025-04-20` to `anthropic-beta` (merged, de-duplicated, one line). The client's credential headers are
  stripped; the path allowlist is the same as for keys.
- `tool.ToolTable` gives claude `CLAUDE_CODE_OAUTH_TOKEN`, preferred over `ANTHROPIC_API_KEY` and
  `ANTHROPIC_AUTH_TOKEN`. It is the token `claude setup-token` prints, given literally or as `!=` command-sourced.
- `tool.Forwarding` holds `Forms map[string]KeyForm` (`Auth` and `Placeholders` per key).
  `HeldKey.SessionEnv` gives a held subscription token `ANTHROPIC_BASE_URL` plus `CLAUDE_CODE_OAUTH_TOKEN=
  emu-proxy-held`, and no `ANTHROPIC_AUTH_TOKEN`.
- Both routes pick it up unchanged: the docker sidecar's arguments and the VM host process's arguments come from
  `HeldKey.Auth()`, and the session environment from `HeldKey.SessionEnv`.
- Unit tests, all with fake tokens:
  - `internal/keyproxy`: the header forms, the beta merge, refusal for OpenAI and Gemini;
  - `internal/tool`: the key order, the auth form, the session environment;
  - `internal/driver/docker`: the plan holds the token, the sidecar gets `--auth oauth`, the session gets the
    placeholder and no other Anthropic credential;
  - `internal/driver/vm`: the forwarder arguments and the guest environment.

### 6.1 Codex: one host-held login (built)

Sessions never mount the shared store (security review on #181). One helper on the host holds it, refreshes the token
before it expires, and gives each session's key forwarder the access token.

The helper is `emu` itself, on the host: `emu login add codex` and every codex `emu run`. No container and no guest
ever mounts or receives the store.

- **Store.** `$EMU_STATE/logins/codex/` (mode 700), checked on every use: a real directory, not a symlink, owned by the
  owner, no group or other bits. It holds `credential.json`, codex's own auth.json format with `"auth_mode":
  "chatgpt"` and the refresh token (mode 600, a regular file with one link, opened with `O_NOFOLLOW`); `account`, the
  pin; and `lock`.
- **Login.** `emu login add codex` runs the device flow of section 3 from the host (direct HTTPS, the host's own
  network; no session, no Squid): it prints the URL and the one-time code, polls, exchanges the code, and writes
  `credential.json` and `account`. The account is the `chatgpt_account_id` claim of the `id_token` the token endpoint
  returned to the host over TLS: host-held data, never anything a session wrote. A login over an existing one asks
  first (`--force` without a terminal).
- **Refresh, ahead of expiry.** At the start of every codex session, `emu run` does the following:
  - It takes the store's lock (`flock` on `lock`), so concurrent `emu run`s of different repos refresh once.
  - It reads `credential.json` and refreshes when the access token's `exp` falls before the session's deadline
    (`--timeout`, 8 h by default) plus 10 minutes.
  - It writes the new tokens back atomically: a temp file created `O_EXCL|O_NOFOLLOW` in the store, written,
    `fsync`ed, renamed over `credential.json`, then the directory `fsync`ed. A failed request or write leaves the old
    file as it was.
  - It refuses a refreshed `id_token` for an account other than the pin, and does not write it.
  - A symlinked or hard-linked `credential.json`, `account` or `lock`, or a symlinked store directory, refuses the
    read and the write. Nothing is written through it.
- **What the session gets.** Its key forwarder gets the access token, on the `chatgpt` route of section 6.2. The session
  gets `-c openai_base_url="<forwarder>/backend-api/codex"` and a private `auth.json` with no token.
  - Contents: `"auth_mode": "apikey"` and `"OPENAI_API_KEY": "emu-proxy-held"`.
  - The ChatGPT modes do not work behind the forwarder. codex 0.173.0 then asks `chatgpt.com` itself for the
    workspace's backend before each request and fails without an answer (`model-provider/src/provider.rs`,
    `route_responses_api_provider`). Run against a local listener with every other host refused, a `chatgptAuthTokens`
    login with a fake JWT ended with "workspace routing discovery failed". The API key form sent its
    `POST /backend-api/codex/responses` and completed the turn.
  - As an API key client, codex sends no routing hint and no account header. The forwarder adds the account and residency
    headers from the token's claims.
  - Docker route: the file is written into a per-session temp directory (`login-<pid>.*` under `$EMU_TMP`, which is
    owner-only), bind-mounted read-only at `/emu-login`. Before codex starts, a link step in the container makes
    `~/.codex/auth.json` a symlink to `/emu-login/codex-auth.json`. The rest of `~/.codex` stays per repo. The temp
    directory goes when `emu run` returns, or with the next command's temp sweep if `emu run` was killed.
  - macOS VM route: the same file goes in as a tar that the guest admin's `sudo` installs root-owned and read-only at
    `/private/var/emu-login` (as the GitHub context is installed), followed by the same link step run as the agent
    without its startup files. `/private/var` is outside the agent's home, so `home.tar` never holds the file; the
    link it holds dangles until the next session.
  - In both, a link from an earlier session is removed when no login is staged, and a file a per-repo login left at
    `~/.codex/auth.json` is replaced: that repo's own refresh token leaves its HOME.
- **Session length versus token lifetime.** The refresh rule makes the access token outlive the session's deadline.
  If even a fresh token expires before the deadline, `emu run` says when codex's login in the session ends. If the
  refresh fails, a session whose current token is still valid starts with a warning naming its expiry; one whose
  token has expired is refused, naming `emu login add codex`. When the token expires in a running session, codex gets
  a 401 through the forwarder and reports the failure; the owner restarts the session.
- **With `OPENAI_API_KEY` in the env file** the key forwarder holds the key and the login is not staged: one
  credential per session.
- **The helper's interface** (`internal/login`) is per tool (codex, omp): a login flow, a refresh, the account and
  expiry read from the store, the HOME paths a session's files are linked at, and a best-effort revoke. The store, its lock, the pin, the atomic write-back, the staging and both routes'
  delivery are shared.

### 6.2 omp: one host-held ChatGPT login, held by the forwarder (built)

**Sessions never talk to omp's auth broker** (security review of epic #183). A broker would run a large third-party
runtime that sessions can reach, with the owner's rights. It also accepts credential uploads from anyone holding its
bearer token (section 1.3). A session could then plant a login that later sessions of every repo would use.

Only the host's omp touches the store.

- **Store.** `$EMU_STATE/logins/omp/` (the same lock and pin as codex), holding omp's own agent directory `agent/`
  (`agent.db`, with the refresh token), a `home/` for omp's runs, and `credential.json`: the access token `omp token`
  printed last, which the shared expiry and pin checks read.
- **`emu login add omp`** runs the host's `omp login openai-codex` in the owner's terminal. The browser callback on
  localhost works there, or the redirect URL is pasted. It then runs `omp token openai-codex` and pins the token's
  ChatGPT account claim.
- **What host runs of omp see.** Every host run of omp gets only:
  - `HOME=<store>/home` and `PI_CODING_AGENT_DIR=<store>/agent`;
  - `OMP_AUTH_ENCRYPT=0` (the store is owner-only, and the Keychain is not reachable from that HOME);
  - the host's `PATH`, terminal and locale;
  - the store as its working directory.

  omp therefore reads no `.env`, settings or project file a session could have written, and no broker address
  reaches it.
- **Session start.** Under the store lock, emu reads `credential.json`. If the token would not outlive the session's
  deadline plus the margin, emu runs `omp token openai-codex --force-refresh` (no listener) and writes the new token
  back. It refuses a token for another account. The token goes to the session's key forwarder on its stdin, never to
  the session.
- **Forwarder.** A `chatgpt` route to `https://chatgpt.com`.
  - It allows only `POST /backend-api/codex/responses` and `GET /backend-api/codex/models`, with the OpenAI route's
    body rules and the Codex headers omp sends.
  - It sets the `chatgpt-account-id` and residency headers from the held token's claims, so the session needs neither.
  - One forwarder process holds the env file's Anthropic key and the ChatGPT token together, and picks the key by
    request path. It refuses two providers whose paths could overlap.
  - `emu-keyproxy` takes `--provider` once per key, each followed by its `--auth`, and reads one key per line on stdin.
    The key line limit is 8 KiB, to fit the JWT.
- **Session.** A `models.yml` linked at `~/.omp/agent/models.yml` (the link step of 6.1) sets openai-codex's `baseUrl` to
  the forwarder's `/backend-api`, its `apiKey` to the placeholder `emu-proxy-held` (a models.yml key outranks any
  stored login) and turns off remote compaction; `PI_CODEX_WEBSOCKET=0` keeps omp on HTTPS, which the forwarder serves.
  Both routes stage `models.yml` with the login and deliver it read-only.
- **`emu login rm omp`** reads the refresh token from the host's `omp auth export` and revokes it at `auth.openai.com`
  with the client id codex uses (best effort), then deletes the store, omp's directories included.

**Anthropic is never in the omp store.** Its key or subscription token comes from the env file through the forwarder
(section 4); `emu login add omp` logs in to openai-codex only. A stored Anthropic login in a repo's own `~/.omp/agent`
would outrank the environment variable (section 1.2) and send requests to `api.anthropic.com` directly, which the
session's egress refuses whenever the forwarder holds an Anthropic key.

### 6.3 Claude

Claude Code needs no shared store: the forwarder holds the subscription token on both routes. A `/login` made in a
session lives in that repo's HOME.

### 6.4 Lifecycle

- `emu login ls [--json]` lists the logins: tool, pinned account, the access token's expiry, the last refresh.
- `emu login rm codex|omp` revokes the refresh token at OpenAI (best effort; a failure is reported) and deletes the
  store, after asking (`--force` without a terminal).
- `emu clean` leaves them alone.
- They are in `$EMU_STATE`, which the Time Machine exclusion of #110 covers [INFERENCE: once #110 lands].

## 7. Threat-model delta

- **Subscription token, held.** No session can read it, as with a key.
  - A prompt-injected agent can still spend it through the forwarder for the session's lifetime, and a subscription
    has no spend cap. Its usage limits are the only bound.
  - Every session shares those limits, so one runaway session can use up the owner's interactive quota.
  - The token lives a year with scope `user:inference`. It sits in the env file or a password manager on the host, as
    keys do.
- **ChatGPT login, host-held (codex).** No session can read the refresh token, the access token or the store. The store is
  neither mounted into a container nor copied into a guest, and the session's file holds a placeholder.
  - A session can spend the login through the forwarder's two paths while it runs. It cannot send the token out.
  - Compared with per-repo logins, every codex session of every repo runs on the one account.
  - **No shared writable state.** Sessions share no file, volume or directory, so there is no account swap, no race
    between pin check and use, no read-write channel between repos and no symlink-following refresh write. The pin
    is read from what the host received at login and refresh, never from a file a session could write.
  - **Lockout.** Only the owner's own processes can change the store; a refresh token revoked or reused elsewhere
    fails the next refresh, and `emu login add codex` replaces the login.
  - **The host's helper is an OAuth client.** It sends the refresh token only to `auth.openai.com`, from the host,
    with the client id codex uses. The store's refresh token is as valuable as a key in the env file and is protected
    the same way (owner-only directory and file).
- **ChatGPT login, host-held (omp).** As for codex, no session holds a refresh or an access token: the forwarder
  holds the access token, and the session spends it only through the forwarder's two paths for its lifetime. No session reaches omp's store, and no omp process serves a session: the host runs `omp login`,
  `omp token` and `omp auth export` against the owner-only store, with an environment and working directory no session
  can write. omp on the host becomes a dependency of `emu login` and of each omp session start (`omp token`), not of
  the forwarder.
  - omp's OAuth path sends another client's identity (Claude Code's headers with an Anthropic subscription token, the
    Codex client's with the ChatGPT login) with a token every repo shares. That is an account-terms risk for the owner,
    outside what emu can enforce.
- **Egress.** omp adds no host: its session reaches the vendor lists of the providers it is configured with (section
  4), each provider's upstream only through the forwarder. Every provider an omp agent routes to is one of those, as
  #85 asked.
- **omp reads `.env` files.** omp loads variables from `.env` files in HOME and the project, but only names that are
  not already set. emu's variables stand, and a repo cannot redirect `ANTHROPIC_BASE_URL` away from the forwarder. A
  redirect would only lose the placeholder anyway.
- **Unchanged.** The forwarder's path allowlist, its credential stripping, its egress through Squid, and no TLS
  interception.

## 8. Hosts to allowlist

In the owner's spike B (`emu denied` for an omp session on `--net llm`), no OpenAI or ChatGPT host was denied, and the
openai-codex login and a prompt worked. The denied hosts were `registry.npmjs.org` (omp's update and plugin checks)
and the model catalogs of providers emu does not configure (`hyper.charm.land`, `catalog.stencil.so`,
`api.venice.ai`, `zenmux.ai`, `api.kilo.ai`, `api.commandcode.ai`, `coding-intl.dashscope.aliyuncs.com`); the
settings overlay (section 4) turns those requests off.

| Profile | Host | For |
|---|---|---|
| llm (already) | `api.anthropic.com`, `platform.claude.com`, `claude.ai`, `api.openai.com`, `auth.openai.com`, `chatgpt.com` | claude's and codex's vendor lists, which omp's classes reuse |
| keys listener (new) | `chatgpt.com` | the forwarder's chatgpt route |

No host is added to a vendor list. Antigravity's hosts are not needed while it is left out.

## 9. Implementation steps

1. **Forwarder holds the Claude subscription token (#181). Built.** Acceptance: the owner's spike, step A, passes on
   the docker route and the macOS VM route. A claude session in two repos runs on the subscription with no login, and
   the token is in neither session's environment, `/proc/*/environ`, `docker inspect` or HOME.
2. **Host-held codex login, both routes (#181). Built.** `internal/login` (store, lock, pin, atomic write-back,
   refresh, device login, session file), `emu login add|ls|rm`, the docker mount and link step, the VM install and
   link step. Unit tests with fake tokens. Acceptance (owner, live, step C of section 10): one `emu login add codex`;
   a codex prompt answers in two repos' sessions with no login in either, and neither session's file or HOME holds a
   refresh token.
3. (Merged into step 2: there is no separate VM store or copy-back.)
4. **omp in the image and the golden (#180). Built.** The npm package and Bun through `image/clis`' lockfile, script
   free, and the `just pins` entries. Acceptance: `omp --version` prints 19.3.0 in a container session and a VM
   session.
5. **omp tool entry and Anthropic forwarding (#180). Built.** `ToolOmp`, `YoloFlag`, the `KeyForm` placeholder value
   (`sk-ant-oat01-emu-proxy-held`), `ReservedEnv`, the settings overlay, the egress classes. Acceptance on both routes
   (owner, live): `emu run omp <repo> -- -p "say ok" --model anthropic/<model>` answers on the subscription or a key,
   with no real key or token in the session's environment, `/proc/*/environ` or `docker inspect`.
6. **omp shared login (#180). Built.** The host-held store run by the host's `omp`, the forwarder's chatgpt route and
   several keys per forwarder, `models.yml` on both routes, `emu login add|ls|rm omp`. Acceptance (owner, live): one
   `emu login add omp`, then an `openai-codex` prompt answers in omp sessions of two repos with nothing in `emu
   denied`; no session holds an access or refresh token.
7. **Allowlist (#180). Built.** No new vendor host (section 8); `chatgpt.com` joins the keys listener.
8. **DECISIONS. Built.** D-106 (omp is a session tool) supersedes D-057 (#85); D-107 (omp's ChatGPT login is held on the
   host and by the key forwarder); the omp egress classes.

## 10. Owner steps for the spike

Run from the worktree build (`cd <emu-wt-omp>`), whose forwarder has the OAuth mode.

**A. Subscription token through the forwarder (#181).**

```sh
claude setup-token                     # on the host; opens the browser; prints the token once
# Put it in the env file. Literal:
#   CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-...
# or command-sourced, so it stays in the password manager:
#   CLAUDE_CODE_OAUTH_TOKEN!=op read op://Private/claude-setup-token/credential
$EDITOR ~/.config/emu/env              # mode stays 600
just build && ./bin/emu build          # forwarder image with --auth oauth
./bin/emu run --net llm claude <repo-A> -- -p "reply with the word ok"
./bin/emu run --net llm claude <repo-B> -- -p "reply with the word ok"
./bin/emu denied 40                    # expect nothing Anthropic-related
```

While a session runs (an interactive one, `./bin/emu run claude <repo-A>`; its container is
`emu-claude-<repo>-<pid>` in `docker ps`, the forwarder the same name with `-keys`), check that the token is not in it:

```sh
docker exec <session> sh -c 'cat /proc/*/environ 2>/dev/null | tr "\0" "\n" | grep -c sk-ant-oat'   # expect 0
docker inspect <session> | grep -c sk-ant-oat                                                     # expect 0
```

Then the same for one repo on the macOS VM route. If the API refuses, the forwarder's log line shows the status. Keep
the response body: it names what the API wants, such as a header or the Claude Code system prompt.

**B. One omp login in a session, with `emu denied` afterwards (#180).** This uses a
shell session in a scratch repo. The binary goes in with `--include`, so the session can stay on `--net llm`.

```sh
mkdir -p /tmp/omp-scratch && cd /tmp/omp-scratch && git init -q && git commit -q --allow-empty -m init
curl -fsSLo omp https://github.com/can1357/oh-my-pi/releases/download/v19.3.0/omp-linux-arm64
echo "4cd48a025a55673ea93d9d041697eed52d8805822a856b50b8e7d0261ed8a7a5  omp" | shasum -a 256 -c -
chmod +x omp
cd <emu-wt-omp>
./bin/emu run --net llm --include omp shell /tmp/omp-scratch
# inside the session:
#   ./omp login openai-codex            # open the URL on the host; the redirect to localhost:1455 fails there:
#                                       # paste the whole address-bar URL back into the session
#   ./omp -p --model openai-codex/gpt-5.2 "reply with the word ok"
#   exit
./bin/emu denied 60                     # the hosts omp needed that llm lacks
```

If the owner wants Antigravity too, run `./omp login antigravity-cli` in the same session before exiting, then check
`emu denied` again. That login downloads agy, so expect `storage.googleapis.com` and the Cloud Run manifest host to
be denied. Afterwards, `./bin/emu rm /tmp/omp-scratch` deletes the session's HOME, and with it the login.

**C. One codex login serving two repos (#181).** On the host, with the worktree build:

```sh
just build && ./bin/emu build           # the session image; the VM route needs no golden change
./bin/emu login add codex               # prints a URL and a one-time code: open auth.openai.com/codex/device on the
                                        # host, sign in, enter the code ("device code sign-in for Codex" must be on
                                        # in ChatGPT Settings > Security)
./bin/emu login ls                      # codex, the account, the access token's expiry
./bin/emu run --net llm codex <repo-A> -- exec "reply with the word ok"
./bin/emu run --net llm codex <repo-B> -- exec "reply with the word ok"
./bin/emu run --net llm codex <apple-repo> -- exec "reply with the word ok"   # the macOS VM route
./bin/emu denied 40                     # expect nothing OpenAI-related
```

While an interactive codex session runs (`./bin/emu run codex <repo-A>`), check from another terminal that it holds
no token and no store:

```sh
docker exec <session> sh -c 'readlink ~/.codex/auth.json; cat /emu-login/codex-auth.json'
                                        # expect /emu-login/codex-auth.json and the placeholder emu-proxy-held
docker inspect <session> | grep -c logins/codex   # expect 0: the store is not mounted
```

`emu login ls` before and after a session shows whether it refreshed; a refresh happens only when the access token
would expire before the session's deadline. To see one, run a session with `--timeout` longer than the token's
remaining lifetime.

## 11. Unknowns

- Whether Anthropic accepts a `setup-token` token through the forwarder, and whether it wants more than the bearer and
  the beta for a client that is not Claude Code (spike A).
- Whether the ChatGPT backend wants more than the account and residency headers from a client that is not codex
  (step 6's live check).
- The ChatGPT access token's lifetime. emu reads it from each token's `exp`; the refresh rule and the warning depend
  on it, not on a constant. A capture during spike C shows it.
- Whether the ChatGPT backend accepts codex 0.173.0's requests in the form it sends them with an API key, with the account
  and residency headers the forwarder adds (spike C). A fake token cannot show it.
