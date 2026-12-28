# Network controls

How emu limits a session's traffic in and out. The summary is in the [security model](../security.md#model).

## Outbound traffic

### Egress

All outbound traffic from a session goes through one proxy, to hostnames on an allowlist.

#### Network

| Route | Session network |
|---|---|
| Linux host | Its own `--internal` Docker network (`<session>-net`), a /28 from a per-profile pool ([Session subnets](allowlist.md#session-subnets)). `emu run` creates and removes it, and `emu reap` removes any that a killed `emu run` left. |
| Linux VM on macOS | A VM with no network device ([Linux VM route](linux-vm-route.md#linux-vm-route)). Its only way out is an ssh tunnel to its slot's listeners in the proxy VM. |
| macOS VM | A VM whose one network device the guest's filter and the host's pf confine. Its only way out is its ssh tunnel. |

Sessions cannot reach each other's listening services.

#### Proxy

The only route out is the Squid proxy: CONNECT to port 443, to allowlisted hostnames only. It is the `emu-proxy`
container on a Linux host and runs in the proxy VM on macOS. Squid serves each listener only to its own profile's
sessions, so an `llm` session cannot use the `dev` listener.

#### Per-tool lists

Each session reaches its own tool's vendor hosts and no other vendor's. `shell` reaches none. The hosts per tool are in
[What each session reaches](allowlist.md#what-each-session-reaches).

#### Held keys

With a key or shared login the key forwarder holds, the session reaches none of its vendor's hosts, unless your policy
adds one. Its forwarder reaches the provider's API host (`api.anthropic.com`, `api.openai.com`,
`generativelanguage.googleapis.com`, or `chatgpt.com` for omp's and codex's logins), from a second network
(`<session>-keysnet`) the session is not on, through Squid's `keys` listener. No policy entry gives a session that API
host. [What a held key takes from each tool](allowlist.md#what-each-session-reaches).

#### Your additions

`allow_llm` and `allow_dev` in `~/.config/emu/policy.toml` add hosts, for all sessions or for one repo's ([Adding
hosts](allowlist.md#adding-hosts), [Hosts for one repo](allowlist.md#hosts-for-one-repo)). `allow_presets = ["docs"]`
adds the documentation hosts emu has checked ([Documentation hosts](allowlist.md#documentation-hosts-allow_presets)).

#### Go modules

A `dev` session fetches Go modules through emu's own module proxy, so `storage.googleapis.com`, which would also take
uploads, is on no session's list ([Go modules](allowlist.md#go-modules)).

#### How Squid tells sessions apart

It uses the source address: each tool, with and without a held key, has its own slice of the pool. On the macOS VM route
it uses the listener: each of the two VM slots has its own set of published ports.

#### Other refusals

- Private and loopback destinations are refused.
- Squid resolves a name only once it is on the session's list. A name off the list is refused without any DNS query
  leaving the proxy.
- DNS for external names fails inside the network.

#### Self-check

Before the tool starts, `emu run` checks all this from a short helper container on the session's network (same image and
hardening, no volumes). A failure refuses the session; `self-check FAIL:` lines say which check failed. If it starts failing after a Docker update, the update may have changed `--internal` or DNS behaviour.

These must fail or refuse:

- a direct connection to a public address;
- an external DNS lookup;
- the network's `.1` address;
- the other profile's listener and the `keys` listener;
- every other vendor's API host.

And these must hold:

- The Go module proxy answers on `dev`, and on `llm` with the repo's `llm_registry`. It is unreachable on any other `llm`
  session.
- The session's own listener passes a CONNECT to its vendor's API host. With a held key it must refuse every host of its
  vendor instead, except one your policy adds.
- On `dev` the listener passes a CONNECT to `static.rust-lang.org` and refuses a name on no list. On `llm` it refuses
  `github.com`.

An unreachable allowed host is reported as a network problem, apart from a confinement failure. Check the host's network
connection and start the session again.

- On the VM route, this covers an allowed host whose CONNECT got 502: the host was offline or its network changing.
- On the container route, it covers an allowed host whose CONNECT gets 503 within the helper's 8 s wait. A lookup or
  connection that takes longer shows as no answer, which stays a confinement failure.

#### Engine version note

`emu run` notes when the running engine's version differs from the one in `$EMU_STATE/verified.json`. On a Linux host
`just integration`, which runs as two emu instances of its own, records the version it passed on in the default
instance's `verified.json` (`~/.local/state/emu`). That is the only file a test run writes outside its instance.

### Remote MCP servers

emu reaches remote MCP (Model Context Protocol) servers through a gateway.

- The OAuth tokens of `[mcp_server]` tables stay in `$EMU_STATE/mcp/tokens.env` on the host. They reach only the
  gateway, on its stdin.
- The gateway is `<session>-mcp` on docker, and a container in the proxy VM behind the tunnel's guest port 3130 on the
  VM routes.
- It leaves only through Squid's `mcp` listener, from its own `<session>-mcpnet` network in the MCP pool (or the proxy
  VM's own network on the VM routes). No session can use that listener, so enabling a server adds no host to any
  session's allowlist.
- Read tools are forwarded. Write tools are queued for `emu mcp file` on the host. See
  [MCP servers in a session](mcp-servers.md).

### MCP gateway

The gateway's limits:

- Read tools return the service's data to the session, which can pass it on to any host its profile allows. The gateway
  limits which tools run, and leaves what a read returns unlimited.
- A queued write never runs in the session that queued it. An agent cannot build on its result until a later session
  reads `$EMU_CONTEXT/mcp-results.md`.
- The tool-configuration forms for claude, codex and gemini, and interoperability with real OAuth servers, are not yet
  checked live (the owner's manual list).
- Other local accounts cannot enter the VM gateway's mode 700 socket directory, as for the key forwarder.

Issues: #135.

### Held provider keys

A held key is spendable but not readable, so set hard provider spend caps on every key emu holds. The forwarder passes
plain inference only and refuses requests that ask the provider to act for the session, which would be a channel to
hosts outside the allowlist, or between repos sharing a key. The rules, the policy keys that relax them and what is
unverified are in [What the forwarder passes on](logging-in.md#what-the-forwarder-passes-on) and
[Limits of the key forwarder](logging-in.md#limits-of-the-key-forwarder).

### Proxy log rotation

The proxy log is rotated once above 8 MiB, to one `access.log.0`, checked every 5 s. A session that floods the proxy
with requests can so push older entries out of the log
([Reading the proxy log](allowlist.md#reading-the-proxy-log)).

## Inbound traffic

### Published ports

No session publishes a port unless asked. `emu run --publish PORT`, or the repo's policy `publish` key, publishes it on
the container and macOS VM routes at the session's own loopback address `127.0.0.N`, never `localhost` or `0.0.0.0`.

Publishing opens no egress, but the page is the agent's. Open it in a separate browser profile (see
[Previewing a session's port](environment.md#previewing-a-sessions-port)). Previewing after `emu import` instead runs
agent-written code on the host.

On the VM routes, ports 3128 to 3132 are refused, because emu's own tunnels use them.
