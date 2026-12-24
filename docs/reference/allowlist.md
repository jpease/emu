# Customising the allowlist

The shipped image and the allowlists in `proxy/allow-*.txt` (embedded in the binary) are defaults tuned for Rust, Go,
Node, Elixir, Python and Swift. You can add your own hosts without rebuilding.

Contents:

- [What each session reaches](#what-each-session-reaches)
- [Adding hosts](#adding-hosts)
- [Hosts for one repo](#hosts-for-one-repo)
- [Checking a host](#checking-a-host)
- [Go modules](#go-modules)
- [npm, PyPI and crates.io](#npm-pypi-and-cratesio)
- [Container images](#container-images)
- [Reading the proxy log](#reading-the-proxy-log)
- [Reloading the proxy](#reloading-the-proxy)
- [Session subnets](#session-subnets)
- [Published ports](#published-ports)

## What each session reaches

Each tool's sessions reach their own vendor's hosts and no other vendor's:

| Session | Vendor hosts (`proxy/`) | With a key the forwarder holds |
|---|---|---|
| claude | `allow-llm-claude.txt`: `api.anthropic.com`, `console.anthropic.com`, `platform.claude.com`, `claude.ai` | all but `api.anthropic.com` |
| codex | `allow-llm-codex.txt`: `api.openai.com`, `auth.openai.com`, `chatgpt.com` | all but `api.openai.com` |
| gemini | `allow-llm-gemini.txt`: `generativelanguage.googleapis.com`, `cloudcode-pa.googleapis.com` (the Gemini API), `accounts.google.com`, `oauth2.googleapis.com` (sign-in and token refresh), `www.googleapis.com` | all but `generativelanguage.googleapis.com` |
| shell | none | (no key is held) |

An omp session reaches the vendor hosts of the providers emu configures it with: claude's and codex's. Its
`emu policy check` line names both.

On top of its vendor hosts:

- every session gets the `allow_llm` hosts.
- a `dev` session also gets `proxy/allow-dev.txt` and `allow_dev`.
- a macOS VM `dev` session also gets `proxy/allow-swift.txt`.
- a container session also gets the `allow_llm` of its repo's `[repo]` table, and on `dev` that table's `allow_dev`
  ([Hosts for one repo](#hosts-for-one-repo)).

`www.googleapis.com` fronts many Google APIs, not only the model API. So a gemini session can reach those too, and
uploads through it are possible (see [Limits and notes](../concepts.md#limits-and-notes)).

A held-key session's provider API host is reachable only through its key forwarder. The forwarder leaves through
Squid's `keys` listener (container port 3130). That listener's list (`allow-keys.txt`, rendered from the forwarder's
fixed upstreams) holds the three API hosts, and it serves no session. On the container route the forwarder reaches it
from its own network, `<session>-keysnet`; on the macOS VM route, from the host at the published port.

## Adding hosts

Add hosts with two keys in [`~/.config/emu/policy.toml`](policy-file.md) (`EMU_CONFIG` moves the directory). At the top
of the file they reach every session:

- `allow_dev` extends the `dev` profile (and the macOS VM route's `dev` listeners), for every tool.
- `allow_llm` extends both profiles, for every tool, `shell` included. Use it sparingly: `llm` is the narrow profile. A
  vendor host listed there reaches every tool's sessions, but a held-key session's own provider API host stays
  refused.

Each is a list of exact hostnames. Wildcards, leading dots, schemes, ports, paths, whitespace and IP literals are
rejected, and the error names the file and key. Duplicates are dropped, and so are `allow_dev` hosts the shipped dev
list already allows. A host that one repo needs belongs in that repo's table instead
([Hosts for one repo](#hosts-for-one-repo)).

```sh
$ cat ~/.config/emu/policy.toml
# private package index
allow_dev = [
  "packages.example.com",
  "api.example.com",          # hosts the shipped lists allow are dropped
]
$ emu reload              # re-renders the proxy files and restarts the proxy
```

## Hosts for one repo

`allow_dev` and `allow_llm` inside a `[repo."PATH"]` table reach that repo's sessions and no other repo's, on both
routes. `allow_llm` applies on both profiles, `allow_dev` on `dev` only. Typical cases are a model hub,
an advisory API, a Maven repository or a vendor's binary CDN that only one project uses.

```toml
[repo."/abs/path/to/repo"]
allow_dev = ["repo.maven.apache.org"]
allow_llm = ["huggingface.co"]
```

- The hosts are checked like the global keys. A registry host that emu's read-only registry proxy serves is refused:
  `registry.npmjs.org`, `registry.yarnpkg.com`, `pypi.org`, `files.pythonhosted.org`, `crates.io`,
  `index.crates.io` and `static.crates.io`. A session that reached one directly could also publish there.
- The image registry's hosts, which emu's read-only image route serves ([Container images](#container-images)), are
  refused the same way: `registry-1.docker.io`, `auth.docker.io`, `production.cloudflare.docker.com`,
  `production.cloudfront.docker.com` and `docker-images-prod.6aa30f8b08e16409b46e0173d6de2f56.r2.cloudflarestorage.com`.
  A session that reached one directly could push images there. The error names the image route and the `docker` key,
  whose engine is to pull through that route.
- A held-key session's own provider API host stays refused, as for the global keys.
- Squid tells container sessions apart by source address ([Session subnets](#session-subnets)). When a container
  session with such hosts starts, emu adds an allow rule for its own /28 and a host list of its own to the proxy, and
  removes them when the session ends.
- Every macOS VM session reaches the proxy from the same address, so Squid tells them apart by listener: each of the
  two VM slots has its own listeners ([Published ports](#published-ports)). When a VM session with such hosts starts,
  emu adds an allow rule for its slot's listeners and a host list of its own before the session's tunnel opens, and
  removes them when the session ends.
- emu applies each change with `squid -k reconfigure` ([Reloading the proxy](#reloading-the-proxy)), so no
  `emu reload` is needed and other sessions keep their connections.
- Each session gets the table's hosts as they were when it started. An edit reaches the repo's next session.
- A verify run does not get them. The table's `verify_allow` is its own list, reached the same way (see
  [Verifying imported branches](verify.md#verifying-imported-branches)).

Design: D-117, D-182, D-188, D-191 ([DECISIONS.md](../../DECISIONS.md)).

## Checking a host

`emu policy check [--json] HOST [--net llm|dev] [--tool TOOL] [--repo PATH]` reports, without a session, whether each
tool's sessions on each profile (or the profile and tool named) reach HOST. It also names the entry that decides it:
the `proxy/allow-*.txt` entry, the `allow_*` entry of `policy.toml`, or none. With `--repo`, the check is for that
repo's sessions, and its table's `allow_llm` and `allow_dev` count too; such a line names
`[repo."PATH"] allow_dev` (or `allow_llm`) as the source. It uses the same matching as the proxy, and `dev` includes
everything `llm` allows. A line for a tool's provider API host adds `with a held key only through the key forwarder`.

- `--tool` takes `claude`, `codex`, `gemini`, `omp` or `shell`. Without it, every tool is checked; without `--net`,
  both profiles.
- Without `--net` and `--tool`, a last line reports the `mcp` listener, which only the MCP gateways and the host use.
  HOST is allowed there when the `url` of a `[mcp_server]` table in `policy.toml` names it.
- With `--repo`, a host that only the repo's table allows is allowed on both routes.
- `--json` prints one object instead of the lines: `{"host", "results": [{"profile", "tool", "allowed", "source",
  "entry", "forwarder_only", "held_key_forwarder_only", "detail"}]}`, one result for each line of the text, in the
  same order. The `mcp` result has tool `""`.
- A denied host is an answer, not a failure: the exit status is 0 either way, 1 for a failure and 2 for a usage error.

Output from emu v0.5.1-0.20261217205053-892e2c3b03dc, with no `policy.toml`:

```text
$ emu policy check github.com
llm  claude denied   no entry in the llm allowlists of claude sessions
llm  codex  denied   no entry in the llm allowlists of codex sessions
llm  gemini denied   no entry in the llm allowlists of gemini sessions
llm  omp    denied   no entry in the llm allowlists of omp sessions
llm  shell  denied   no entry in the llm allowlists of shell sessions
dev  claude allowed  proxy/allow-dev.txt: github.com
dev  codex  allowed  proxy/allow-dev.txt: github.com
dev  gemini allowed  proxy/allow-dev.txt: github.com
dev  omp    allowed  proxy/allow-dev.txt: github.com
dev  shell  allowed  proxy/allow-dev.txt: github.com
mcp  -      denied   no [mcp_server] url names it
```

`emu denied --allow HOST [--net llm|dev] [--repo PATH]` adds HOST to `allow_dev` (default) or `allow_llm` after a
`[y/N]` confirmation. With `--repo` it adds HOST to the table of the repo at PATH (its main repo's, for a linked
worktree without a table of its own), and creates `[repo."PATH"]` at the end of the file when there is none. It keeps
the rest of `policy.toml` (comments, other keys) as written. It refuses a host every session of that profile already
reaches (with `--repo`, the repo's table included); a host on one vendor's list only can still be added, for every
tool. With `--repo` it also refuses the registry hosts above.

- Without a terminal or with `--no-input` it refuses, naming `emu policy check HOST --net NET` (with `--repo PATH`).
- `--yes` skips the question but is a security override: it too needs a terminal on stdin and stdout, unless the global
  `unattended_overrides` names `allow` ([Unattended use](../guides/unattended-use.md)).

Sessions already running are unaffected. For a global host, `emu reload` makes the proxy serve it to new container and
macOS sessions. A repo's host needs no reload: the repo's next container session gets it when it starts.

`emu policy check` and `emu policy show` compare the running proxy's `emu.proxy.digest` label with the digest the
current policy renders, without writing the files. They differ after a global `allow_dev` or `allow_llm` edit made
while the proxy runs: the proxy serves the older allowlist until `emu reload`. Then they print a warning on stderr
naming `emu reload` after their output, so `--json` stays whole. Nothing is printed when the proxy is not running or
serves the current files. A repo table's hosts are not part of the digest.

## Go modules

A `dev` session gets `GOPROXY=http://emu-goproxy:3150,direct` (on the macOS VM route `http://127.0.0.1:3131,direct`,
through its tunnel), emu's own Go module proxy, unless the repo's policy `env` sets `GOPROXY`.

The reason: `proxy.golang.org` answers every module download with a redirect to a signed URL on
`storage.googleapis.com`. That host would also take a session's uploads, because Squid sees only the host of an HTTPS
tunnel. So the shared `emu-goproxy` container fetches from `proxy.golang.org`, follows that redirect itself, and serves
the checksum database (`sum.golang.org`, the default `GOSUMDB`) through its `/sumdb/`. None of the three hosts is on a
session's list. The container reaches them only through Squid's `goproxy` listener (container port 3151, list
`allow-goproxy.txt`), which serves the container's own network and no session.

The container answers GET and HEAD for the module proxy protocol's paths only (anything else is 405 or 404). It logs
each request's client address, method, path and status (`docker logs emu-goproxy`). It caches each complete version's
`.info`, `.mod` and `.zip` in `$EMU_STATE/gomod`, least recently used first: a write that takes the cache past 10 GiB
prunes it to 9 GiB, and `emu gc --delete` prunes it to 10 GiB. An `.info` for a branch or a short version (`@main`,
`@v1.2`) is passed through to the upstream each time and not cached.

Private modules (`GOPRIVATE`, `GONOPROXY`) never reach it, as the go command fetches them directly. A module the public
proxy lacks falls back to `direct` too. Either way that is git over the dev listener, so GitHub only. `GOPROXY=direct`
in a session works the same way. An `llm` session gets no `GOPROXY` and cannot reach the container.

Design: D-111 ([DECISIONS.md](../../DECISIONS.md)).

## npm, PyPI and crates.io

The same `emu-goproxy` container serves npm, PyPI and crates.io read-only. Their hosts (`registry.npmjs.org`,
`registry.yarnpkg.com`, `pypi.org`, `files.pythonhosted.org`, `crates.io`, `index.crates.io`, `static.crates.io`) are
not on `allow-dev.txt`, so a `dev` session can install but never publish.

A `dev` session gets these settings, where `<proxy>` is `http://emu-goproxy:3150` (macOS VM: `http://127.0.0.1:3131`).
The repo's policy `env` overrides any of them.

- `npm_config_registry=<proxy>/npm/` (npm, pnpm 10 and earlier) and `pnpm_config_registry` (pnpm 11).
- `npm_config_audit=false`.
- `YARN_NPM_REGISTRY_SERVER` and `YARN_UNSAFE_HTTP_WHITELIST` (yarn 2+).
- `BUN_CONFIG_REGISTRY`.
- `PIP_INDEX_URL=<proxy>/pypi/simple/` with `PIP_TRUSTED_HOST`.
- `UV_DEFAULT_INDEX`.

cargo reads its source replacement (`crates-io` → `sparse+<proxy>/crates/`) from `/.cargo/config.toml` in the image
(`image/cargo-config.toml`) and `/Users/.cargo/config.toml` in the macOS golden (`provision.sh cargo-config`; an older
golden needs provisioning again). A repo's own `.cargo/config.toml` wins.

The proxy serves GET and HEAD only, for:

- an npm packument (`/npm/NAME`, scoped as `@scope/name` or `@scope%2fname`) and tarball (`/npm/NAME/-/FILE.tgz`).
- a PyPI project page (`/pypi/simple/PROJECT/`, HTML or JSON) and file (`/pypi/files/packages/...`).
- cargo's sparse index (`/crates/config.json`, the index files, `/crates/dl/NAME/VERSION/download`).

Index documents pass through uncached, with their package URLs rewritten to the proxy. Packages are cached in the Go
proxy's cache (`$EMU_STATE/gomod`, the same 10 GiB bound), with names escaped so case never collides. Search, audit,
login, publish, yank and the PyPI root index are not served.

**Hex and rustup, for verify only.** The proxy also serves, GET and HEAD only:

- Hex's repository at `/hex/`, as `HEX_MIRROR` expects: `/hex/names`, `/hex/versions` and `/hex/packages/NAME` pass
  through uncached, and `/hex/tarballs/NAME-VERSION.tar` is cached. Organizations' repositories, Hex installs and the
  API are not served.
- rustup's dist server at `/rustup/`, as `RUSTUP_DIST_SERVER` expects: `/rustup/dist/channel-rust-CHANNEL.toml` (and
  its `.sha256` and `.asc`) pass through uncached, and every file under a release date, `/rustup/dist/YYYY-MM-DD/FILE`,
  is cached.

It fetches them from `repo.hex.pm` and `static.rust-lang.org` (both on `allow-goproxy.txt`) and passes the bytes
unchanged, so Hex still checks the registry's signature and each tarball's checksum, and rustup its hashes. Only a
verify run gets `HEX_MIRROR` and `RUSTUP_DIST_SERVER` (see [Verifying imported branches](verify.md#verifying-imported-branches)).
A `dev` session reaches `repo.hex.pm` and `static.rust-lang.org` directly through the dev listener, as before:
`HEX_MIRROR` would also send `mix local.hex` and private Hex organizations to the proxy, which serves neither.

**Lockfiles.** npm's `package-lock.json` keeps `registry.npmjs.org` URLs, and pnpm's lockfile and Cargo.lock name no
proxy. uv, though, rewrites `uv.lock` to the proxy's URLs, because it has no mirror setting. So a dev session's git
also gets `GIT_CONFIG_COUNT`/`KEY`/`VALUE` for `core.attributesFile=/etc/emu-registry.gitattributes`
(`image/registry.gitattributes`; `provision.sh registry-attributes` in the golden), and a clean filter that maps the
URLs back to PyPI's on `git add`. The commit holds PyPI's lock while the work tree holds the proxy's, and
`git status` may list `uv.lock` as modified until it is added. `emu import`'s secret scan adds the rule
`emu-registry-proxy-url`, which stops an import whose commits hold either route's proxy URL in any file.

**Limits.**

- A lockfile that pins another host's URL (yarn 1's `registry.yarnpkg.com`) fails until it is re-locked against the
  proxy.
- Private registries and tokens are not supported (a `[credential]` can hold a read token for one later).
- poetry and other tools that ignore these settings need their own configuration.

**Load.** The proxy bounds what one session can make it do:

- Requests for one uncached file share a single fetch.
- At most 8 downloads and index rewrites run at once. A ninth waits up to 30 s for a slot, then gets 503.
- Index documents stream through the rewrite instead of being held in memory.
- A download counts against the 10 GiB cache cap while it is still a temporary file. A download that would pass the
  cap is refused with 502, and its temporary file is removed.

Design: D-117, D-118, D-181 ([DECISIONS.md](../../DECISIONS.md)).

## Container images

The same `emu-goproxy` container serves container images read-only, for a Docker daemon's `registry-mirrors`.
It is a listener of its own, container port 3248, whose root is the registry API's `/v2/`: a daemon
takes a mirror as a scheme, host and port, with no path. The port is not published on the host. The Linux VM route's
proxy VM publishes it on its own loopback for its relay, and a Linux VM session or verify run with Docker on `dev`
reaches it there, through its tunnel and the relay, as its engine's registry mirror ([Linux VM route](linux-vm-route.md#linux-vm-route)).

- GET and HEAD only, for `/v2/`, `/v2/NAME/manifests/TAG`, `/v2/NAME/manifests/DIGEST` and `/v2/NAME/blobs/DIGEST`.
  NAME, TAG and DIGEST (`sha256` or `sha512`) follow the distribution specification's grammar. Any other method is 405
  and any other path 404, so push, the catalog, tag lists and logins fail.
- The public default registry only, anonymously. The proxy asks `auth.docker.io` for a pull-only token per repository
  and keeps it until it expires. It sends nothing of the client's request upstream, credentials included. A repository
  the registry refuses (missing or private) is 404; private images are not served.
- Manifests and blobs named by digest are cached under `$EMU_STATE/gomod/oci/` (the same 10 GiB bound), filed by
  digest, and stored only once their bytes match it. A tag passes through uncached: a GET is served only when its bytes
  match the digest the registry names, and a HEAD is the registry's HEAD. A HEAD of a blob not in the cache is the
  registry's HEAD too, so it downloads nothing.
- A manifest is at most 4 MiB and a blob at most 2 GiB. An answer over its bound, a manifest that is not an OCI or
  Docker schema 2 index or manifest, or content that does not match its digest is 502 and never cached.
- Downloads share the 8 slots above. Each request is logged as for the other routes.

The registry's hosts (`registry-1.docker.io`, `auth.docker.io`, `production.cloudflare.docker.com`,
`production.cloudfront.docker.com` and the registry's `r2.cloudflarestorage.com` blob host) are on `allow-goproxy.txt` and on no session's list. An image of any
other registry is not served: an engine sends its pull to the registry itself, through its own proxy, where the
session's list refuses it. A `[repo]` table may not list them ([Hosts for one repo](#hosts-for-one-repo)).

Design: D-430 to D-432, D-471 ([DECISIONS.md](../../DECISIONS.md)).

## Reading the proxy log

`emu denied --json` and `emu allowed --json` print a JSON array with one object per logged request, `[]` when the log
has no match:

`{"time", "client", "result", "status", "bytes", "method", "url", "untrusted", "session", "vm_background"}`

- `time` is RFC 3339.
- `result` is squid's `TCP_DENIED` or `TCP_TUNNEL`, and `status` the HTTP status it logged.
- `untrusted` is always true: the URL is what a session asked for.
- `session` is the session that had the client address then, from the session record (`""` when none did; see
  [Session record and quarantine](session-record.md)).
- `vm_background` is `true` for the macOS VM route's background traffic (below). It is always `false` in
  `emu allowed`.

The text mode prints the same entries as time, client, session (`-` when unknown, `vm-background` for the background
traffic), result and url. The time is `HH:MM:SS` for requests of today and `YYYY-MM-DD HH:MM:SS` for earlier days.

Squid's access.log is rotated (`squid -k rotate` once it is above 8 MiB) to a single `access.log.0`, so the log holds
at most about 16 MiB. The check runs where a docker call is already paid: when `emu up` or a session start had to start
or replace the proxy (never when it found it up), at `emu reload`, and after `emu denied` / `emu allowed` read the log.
Both commands read `access.log.0` and then `access.log`, so recent entries survive a rotation. They read the proxy VM's
log the same way, over its admin's ssh, and rotate it the same way after the read ([The proxy VM](linux-vm-route.md#linux-vm-route)).

`emu denied [--session NAME] [--repo PATH] [--all] [N]` shows the last N denied requests that pass its filters. The
filters apply before the cut, so entries they drop never push the wanted ones out.

- `--session NAME` keeps the requests of that session id (the one in the `emu denied` session column and in
  `emu log --json`).
- `--repo PATH` keeps those of the sessions the record lists for that repo (the `start` lines' `slug`).
- Both together keep the sessions that match both.

A request from the macOS VM route that no macOS session's `start` and `end` lines cover is the guest's own background
traffic (Apple services, such as `sylvan.apple.com`). It is printed as `vm-background` in the session column.
`emu denied` leaves it out unless `--all`, saying on stderr how many it left out. A `--session` or `--repo` filter never
includes it. While a macOS session runs, requests from the VM route are attributed to that session, background ones
included. With two macOS sessions running at once, each request goes to the session whose VM slot
(the `start` line's `vm_slot`) owns the listener it came in on: the access log records each request's listener port.
A request logged before that, or on the `keys` or `mcp` listener, goes to the macOS session that started
last.

Requests the Go module proxy makes for a session reach Squid from the goproxy network, not from the session's own
subnet, so no session's `start` and `end` lines cover that address. They appear in `emu denied` with an empty session
column, and no `--session` or `--repo` filter keeps them. They are the proxy's requests, not the session's, and cannot
be attributed to one session.

Design: D-112, D-188 ([DECISIONS.md](../../DECISIONS.md)).

## Reloading the proxy

`emu up` starts the egress proxy and the Go module proxy, and builds the Go module proxy, key forwarder and MCP
gateway images that are missing ([Building images](images.md#building-images-emu-build)). On macOS it starts the instance's proxy VM
instead ([The proxy VM](linux-vm-route.md#the-proxy-vm)), which stops again after 10 minutes without a session.
`emu reload` applies an edit of the global `allow_dev` or `allow_llm`. A `[repo]` table's hosts need no reload: each
session of the repo gets them when it starts.

`emu up`, `emu run` and `emu reload` render `squid.conf` and the allowlists into `$EMU_STATE/proxy/` (default
`~/.local/state/emu/proxy/`), which `compose.yaml` mounts. The allowlists are the shipped vendor, dev and Swift lists,
`allow-llm-extra.txt` holding `allow_llm`, `allow-dev.txt` with `allow_dev` merged in, `allow-keys.txt`,
`allow-goproxy.txt`, and `allow-mcp.txt` holding the hosts of the `[mcp_server]` urls.

The proxy container carries the digest of those files as its `emu.proxy.digest` label. `emu run` and `emu up` compare
it with the digest of the files they just rendered. When they differ (a global allowlist edit, an emu that changes
`squid.conf.in`):

- if no session network exists, the proxy is recreated.
- while container sessions are live, it is not restarted. The new session is refused with
  `the proxy is running an older allowlist; emu reload restarts it (live sessions: N)`, because a restart resets the live sessions' open
  connections and cuts their network until the proxy is rejoined.

`emu reload` always recreates the proxy and the Go module proxy, and warns about live sessions. A recreated container
is on no session network, so `emu reload` then joins it to every live container session's networks again:

- the proxy to each `<session>-net`, and under the aliases `emu-proxy-keys` and `emu-proxy-mcp` to
  `<session>-keysnet` and `<session>-mcpnet`.
- the Go module proxy to each dev `<session>-net`, and to each running verify's network (`emu-verify-...-vnet` or,
  for a run with `verify_allow` hosts, `emu-verify-...-vhnet`), and the proxy to a `-vhnet` network too; a `-vnet`
  network never gets the proxy.

A running session's network is back once `emu reload` returns, and it then reaches the hosts of the new allowlist.

`emu down` stops both containers and drops live sessions' network until `emu up` (or the next `emu run`) starts the
proxy again, which joins it to the live sessions' networks the same way. It also stops the instance's proxy VM, which
the Linux VM route uses instead of these containers ([Linux VM route](linux-vm-route.md#linux-vm-route)); it stays down, running Linux VM
sessions without egress, until the next `emu run` or `emu up`; the watches of running sessions do not start it again.
`emu reload` stops it too, and since the proxy VM renders its files at each boot, a running session boots it again at
once with the new policy, and otherwise the next session does.

Only one emu process of an instance brings the proxy up at a time. `emu run`, `emu up`, a task's session start, a
verify run, `emu reload` and `emu down` each hold an exclusive `flock` on `$EMU_TMP/locks/proxy-up` while they render
the proxy's files and run `docker compose` on it, through its health wait. A second one prints
`emu: another emu is starting or replacing the proxy; waiting for it` and waits; it then checks the proxy again, so
two sessions started at once after an upgrade both start, and the proxy is recreated once. The `docker compose` run holds
the lock too, so when its emu is killed the lock stays held until that run ends.

Removing a host from `allow_dev` takes effect for new sessions without remembering it. `emu policy check` still answers
from the files on disk.

On macOS the same holds for the proxy VM, which reads the allowlists when it boots. Before a session, verify run, build
or golden provisioning starts, and at `emu up`, emu compares the files it booted with to those the policy renders now.
When they differ:

- if no other emu process uses the proxy VM, emu restarts it and the start goes on.
- otherwise the start is refused with
  `the proxy VM is running an older allowlist and another emu process uses it; emu reload restarts it`, and the running
  sessions are left alone.

`emu policy check`, `emu policy show` and `emu doctor --task` warn about an older proxy VM as they do about an older
proxy container.

The Go module proxy container (`emu-goproxy`) starts with the proxy. When emu's build of it changed, `emu run` and
`emu up` replace it if no session is live. Otherwise they keep the older one, which live dev sessions are attached to,
with a note naming `emu reload`.

A live session, for that check, is one of:

- a container session's network (`<session>-net`) that the sweep would not remove. A network left by a killed
  `emu run` stops counting once it is past its deadline and holds nothing but the proxy, the Go module proxy and the
  session's own sidecars, as `emu run` and `emu reap` sweep it. A network whose deadline cannot be read counts.
- a running macOS VM session. It counts while `emu-vm` holds its clone's lock, so the proxy is not recreated under it,
  which would reset its connections. Its tunnel's `ssh` forwards to the proxy's published host ports and keeps
  running, so connections made after the proxy is back work.
- a macOS VM that `emu vm golden provision`, `emu vm doctor` or a VM-route verify run booted. It counts the same
  way, while `emu-vm` holds the lock of its scratch bundle in `vm_dir`; a leftover bundle whose lock is free does not.

### Per-session hosts

A repo table's `allow_dev` and `allow_llm` ([Hosts for one repo](#hosts-for-one-repo)) need no digest change and no
restart. They live in `$EMU_STATE/proxy/sessions/`, which `compose.yaml` mounts as a directory and `squid.conf`
includes after the held-key refusals:

- `sessions.conf`: for each live session with repo hosts, a rule for where it is allowed from (a container session's
  subnet as a `src` rule, a macOS VM slot's listeners as a `myportname` rule), a `dstdomain` rule for its list, and
  the allow rule joining them.
- `<session>-net.txt`: a container session's hosts. `vm-slot-N.txt`: the hosts of the VM session in slot N.
- `vm-slot-N.lease`: which VM session holds slot N's rule (its clone, repo slug and `emu run`'s pid).
- `sessions.json`: the state emu renders them from.

`emu run` changes them once the session's network exists and before its container starts, or once a VM session's
clone has booted and before its tunnel opens, and again when the session ends. It then runs `squid -k parse` and
`squid -k reconfigure` in the proxy container, once the container sees every file emu just wrote there as written
(checked by SHA-256 every 0.2 s, for up to 15 s: a bind mount can lag behind the host's writes). Squid rereads
its configuration in place: the proxy is not recreated, its network joins stay, and the digest does not change. A start
or end that changes nothing (no live session has repo hosts) costs no docker call.

- If the files do not show in the container within 15 s, or the reconfigure fails, `sessions.conf` and the host lists
  are put back and the session is refused. A start that changes no rule still rewrites and reconfigures when a file on
  disk differs from the state (a list a killed `emu run` left half written), so a slot's list never carries another
  repo's hosts into the next reconfigure.
- A container session whose `emu run` was killed keeps its rule until a new session takes an overlapping subnet. That
  session's start removes the rule before its container runs, so it never inherits another repo's hosts.
- A VM session writes its slot's lease before its rule and removes it after the rule is gone, so a slot has a rule
  only while it has a lease. A VM session whose `emu run` was killed leaves both. The slot's next session replaces the
  rule with its own, or removes it when its repo has no hosts, before its tunnel opens; `emu vm golden provision`
  removes it before its own tunnel to the slot's listeners. `emu reap` removes the rule and the lease of a slot no emu
  VM holds.
- Open risk: a reconfigure must leave live sessions' tunnels open. Squid's reconfigure is meant to keep established
  connections, and the integration test `TestReconfigureKeepsLiveTunnels` checks it, but it has not been run yet.
  Squid also closes and reopens its listening ports during a reconfigure, so a new connection made at that moment may
  be refused once.

Design: D-230, D-422 ([DECISIONS.md](../../DECISIONS.md)).

## Session subnets

Each session network is a /28 from a per-profile pool, by default `172.30.64.0/18` (`llm`) and `172.30.128.0/18`
(`dev`). Each pool is split into sixteen equal slices:

- one per tool and key state, from which that class's session networks come: claude, claude with a held key, codex,
  codex held, gemini, gemini held, omp with the ChatGPT login, omp with an Anthropic key and the ChatGPT login, and
  shell. omp with an Anthropic key alone shares claude's held slice.
- the last, for the key forwarders' networks.
- in the dev pool, the second-to-last, which holds the Go module proxy's own network (`emu-goproxy-net`, its first
  /28: `172.30.184.0/28` by default). Squid serves it the `goproxy` listener only.
- in the dev pool, the third-to-last (`172.30.180.0/22` by default), from which each verify run's network comes (see
  [Verifying imported branches](verify.md#verifying-imported-branches)). Squid is on such a network only for a run with
  `verify_allow` hosts, and serves the slice its `dev` listener alone, with no host but the run's own.

The slices between are unused. Squid serves each slice its own hosts. A third pool, `172.30.192.0/18` by default, holds
the MCP gateways' egress networks (see [MCP servers in a session](mcp-servers.md)); Squid serves it the `mcp`
listener only.

If those ranges clash with your VPN or Docker networks, set `EMU_NET_POOL_LLM` / `EMU_NET_POOL_DEV` /
`EMU_NET_POOL_MCP` to an aligned private IPv4 CIDR between /16 and /24, then run `emu reload`. Smaller pools cannot be
split and are refused, and no two may overlap. After changing `EMU_NET_POOL_DEV`, which moves the Go module proxy's
network, run `emu down` and `emu up` instead. The ACLs (access rules) in the rendered `squid.conf` come from the pools.

`emu run` skips slots that overlap an existing Docker network. Sessions already running keep their old subnets and lose
proxy access after the pools change.

Design: D-191 ([DECISIONS.md](../../DECISIONS.md)).

## Published ports

For the macOS VM route and the host, the proxy publishes these listeners on `127.0.0.1`:

- `keys` at 3130.
- `mcp` at 3131: the egress of the VM route's MCP gateway and of the host's own MCP client in `emu mcp tools` and
  `emu mcp file`. Its allowlist is `allow-mcp.txt`, and no session and no key forwarder may use it.
- one listener per VM slot, profile and class: slot 0's at 3132-3149 (`vm0-llm-claude` 3132, `vm0-llm-claude-held`
  3133, ... `vm0-llm-omp-codex` 3138, `vm0-llm-omp-claude-codex` 3139, `vm0-llm-shell` 3140, `vm0-dev-claude` 3141, ...
  `vm0-dev-shell` 3149) and slot 1's at 3152-3169 (`vm1-llm-claude` 3152, ... `vm1-dev-shell` 3169). A session's
  tunnel reaches the one for its slot, profile, tool and key state. Slot N is the VM slot the session took (at most
  two macOS VMs run at once), so Squid tells the two VMs apart by listener.
- one verify listener per VM slot: `vm0-verify` at 3170 and `vm1-verify` at 3171. A macOS VM verify run whose repo sets
  `verify_allow` reaches its slot's, which allows those hosts alone.
- the Linux VM route's four slots, VM slots 2 to 5: 3172-3247, each slot's 18 `vmN-<profile>-<tool>`
  listeners followed by its `vmN-verify`. Their dev listeners serve what a container's dev profile reaches, without
  the Swift list.

The Go module proxy (`emu-goproxy`, not Squid) is published at 3150, and a dev session's tunnel forwards its guest port
3131 to it. `EMU_PORT_BASE=N` moves them all by N-3128 (N from 1024 to 65416). A named instance (`EMU_INSTANCE`) must
set it, and the pools, clear of the default instance's (3128-3247).
Its image route listens on container port 3248 (see [Container images](#container-images)) and is not published: a
Linux VM's Docker engine reaches the proxy VM's through the relay.

Design: D-188, D-191, D-400, D-402 ([DECISIONS.md](../../DECISIONS.md)).
