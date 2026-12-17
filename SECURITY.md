# Security policy

## Reporting a vulnerability

Report vulnerabilities privately through GitHub private vulnerability reporting: open the repository's **Security**
tab and choose **Report a vulnerability**. Do not open a public issue for a security problem.

Expect an acknowledgement within 7 days.

## If a session looks compromised

To contain a session on your own machine, see [docs/incident-response.md](docs/incident-response.md). That page is for
cleaning up, not for reporting a flaw in emu.

## Scope

In scope: anything that lets code running inside a sandbox session break the
sandbox boundary. That includes reading or writing host files, escaping the
network allowlist, signalling or outliving the reaper, privilege escalation
through the root-owned helper `vm-pf` (`vm/host/`), and importing an untrusted commit
without the import checks catching it.

Out of scope: limits docs/concepts.md, docs/apple.md and DECISIONS.md already document, such as the
allowlist limiting destinations rather than accounts.

## Supported versions

Only the `main` branch is supported.
