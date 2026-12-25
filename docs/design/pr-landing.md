# Design: land a reviewed task branch for review on the remote (#43)

This document proposes how a reviewed branch, from a task or from the repo's own workspace, leaves the host for review
on the owner's remote, so that CI runs on it before the owner merges. It is part of #38. docs/design/host-tasks.md
section 10.2 and section 14 record the same feature as deferred (#275 there).

Status: the first cut (section 6, "confirm, then push only") is built as `emu land --push` (#43, DECISIONS D-194;
D-045 and D-128 carry the amendments of section 8.4). The owner accepted every recommendation of section 8.2:
`--push` now and `--pr` later; CI configuration refused unless `push_allow_ci_changes = true`; "Diff not read" as the
window's first line and in the authentication prompt, warning only, for local landings too; the repo-only keys
`push_remote` and `push_repo`, with exactly one effective URL each way naming that repository; LFS pointers refused;
the base the checked-out branch's upstream on `push_remote`; the import lock held during the push; and the closing
keywords listed in the window. `emu-land-confirm/3` adds both lists to every landing, local ones included. The format
is `emu-land-confirm/4` now: it adds each verify's result and base, and a series' combined verify (D-530, D-531).
Creating the pull request from emu (`emu land --pr`, section 7) is not built; section 8.3 is still open. The rest of
this document is the design as reviewed.

The owner's decision and the design review's summary are the last two comments on #43. They were not staged in this
session; this revision follows the owner's summary of them.

Evidence used, all read on 2026-12-14:

- DECISIONS.md D-030, D-045, D-054, D-055, D-056, D-066, D-080, D-081, D-104, D-109, D-123, D-125, D-126, D-128,
  D-129, D-130, D-134, D-135, D-141, D-146, D-147, D-149, D-150, D-157, D-158, D-175 and D-176;
- docs/security.md ("From session to push", "GitHub access", "Lead agents") and docs/design/host-tasks.md (sections
  2, 3, 4.5, 5.6, 6.1, 9.4, 10.2, 11.1, 12.3 and 14);
- docs/reference/landing.md ("Landing a commit");
- the code: `internal/emu/land.go` (`Land`, `planLand`, `landConfirmer`, `refuseQuarantinedLand`),
  `internal/importer/land.go` (`ParseLand`, `Confirmation`, `ConfirmLanding.Reviewed`, `ConfirmationFormat`,
  `PrepareLand`, `landHead`, `checkHostTree`), `internal/importer/state.go` (`StateLanded`, `StatePushed`),
  `internal/taskctl/tools.go` (`landRequest`, `landDoc`), `internal/ghctx/gh.go` (`HostGH`, `ghEnv`, `ParseHost`),
  `internal/ghctx/repo.go` (`ParseRepo`), `internal/ghctx/scopes.go` (`WideScopes`), `internal/importer/importer.go`
  (the path rules), `internal/workspace/taskrecord.go` (`NoteTaskLand`, `LandMerge`, `LandApply`) and
  `vm/Sources/EmuConfirmCore/Confirmation.swift` (`documentFormat`, `Request`, `landingSummary`, the window's
  `reason`).

Run in this session, with git 2.47.3 in scratch directories and no network (section 6.7 gives the results):

- a push with `core.hooksPath=/dev/null` past a failing `pre-push` hook; a push without force onto an existing name;
  the same push repeated;
- `git remote get-url` and `get-url --push` under `insteadOf`, `pushInsteadOf`, one and two `pushurl`s;
- the owner-commit check of section 6.4 (`git rev-list ... --exclude='refs/agent/*' --all`);
- a push, fetch and `ls-remote` to a GitHub-shaped ssh URL served from a local bare repository through
  `GIT_SSH_COMMAND`, the test transport of section 9.2.

Statements about GitHub's behaviour were not checked in this session; they follow the design review and GitHub's
documentation as the review summarised it, and are marked [INFERENCE]. Section 10 lists them for the owner's live
check.

## 1. Problem and goal

### 1.1 Problem

The delegated flow ends at "landed" (D-128): `emu land` merges or applies the reviewed commit into the checked-out
branch after the owner's confirmation in emu-confirm (D-149, D-150, D-157), and the owner then runs `git push`. emu
never pushes (D-045, D-128, rule R7). So:

- there is no worker → branch → pull request → CI → owner merges path;
- CI first runs on a task's work after the owner has merged it locally and pushed the result;
- a lead agent under the lock-down profile (D-147, D-153) cannot end the flow on the remote at all: it has no shell,
  and emu offers nothing.

### 1.2 Goal of the first cut

1. After the same kind of confirmation a local landing needs, the confirmed commit is on the owner's remote under a
   branch emu names, `emu/<task>/<sha12>`, and emu prints the URL that opens a pull request for it.
2. Without the confirmation nothing is pushed.
3. The push uses the owner's own git credentials, on the host. No session credential or token is used, none enters a
   session, and emu's use of `gh` and its token does not change.
4. The push adds to the remote only commits the session made: none the owner holds that the remote base lacks.
5. Nothing a session writes chooses the remote, the URL, the pushed branch name or the base (rule R2).
6. The host tree is not written: the work reaches it only when the owner merges and pulls.

### 1.3 Long-term goal

`emu land --pr` (section 7): the same confirmation also opens the pull request with the host's `gh`, with a body
showing the flag lists and the verify result, and a series of landings may become pull requests behind one window.

Not a goal at any stage: emu merging a pull request, reading CI results, or pushing to a branch the owner works on.

## 2. Current behaviour, with evidence

| Step | What happens today | Evidence |
| --- | --- | --- |
| Import | Branches land under `refs/agent/<slug>/*`; nothing is checked out or merged. | D-030, D-125 |
| Review | `emu review --branch` at a terminal records the reviewed tip. `task_review` does not. | D-081, D-146 |
| Land request | `task_land_request` checks the branch is imported and not landed, records the request and returns `emu land --task NAME --branch B REPO` as `owner_step`. It lands nothing. | `taskctl.(*Server).landRequest`, `landDoc`, D-146 |
| Confirmation | `emu land` builds an `emu-land-confirm/2` document (`/4` now, section 6.6) and runs emu-confirm beside emu; nothing selects another confirmer or skips it. Confirm needs LocalAuthentication. | `emu.Land`, `landConfirmer`, `importer.ConfirmationFormat`, D-149 |
| "Diff read" | The document's `reviewed` says whether `emu review --branch` showed the commit at a terminal. When false, the window's summary says the diff has NOT been shown, inside the per-landing summary. Not reviewing does not refuse. | `ConfirmLanding.Reviewed`, `landingSummary`, D-149 |
| Quarantine | A quarantined repo or task workspace refuses a landing, before planning and again under the lock. | `refuseQuarantinedLand`, D-104, D-150 |
| Landing | Merge with `core.hooksPath=/dev/null`, or `read-tree` for `--apply`, under the git directory's import lock, journaled. A clean tree is required. | `importer.PrepareLand`, `checkHostTree`, D-134, D-150 |
| Rerun | A rerun records a landing that completed, and undoes one that had not, then lands again only behind a new confirmation. | D-150 |
| Series | One window covers an ordered list; each commit lands with every single-landing check. | D-157 |
| Push | The owner's `git push`. The repo's pre-push hook runs on the host, on the landed commit. | D-045, D-128, design/host-tasks 9.4 |
| Branch state | `landed` when the checked-out branch holds the tip; `pushed` when its upstream does (ancestor, or merging would change nothing). | `importer.StateLanded`, `StatePushed`, D-158 |
| GitHub from the host | emu runs the host's `gh` for issue context and the outbox only: always `-R <repo>`, in emu's temp directory, host pinned. Pull request operations stay host-only. | `ghctx.HostGH`, `ghEnv`, D-055, D-176 |
| Token scope | emu warns when the host's `gh` token carries `repo` or `workflow`, and asks for a token limited to Issues. | `ghctx.WideScopes` |

## 3. Threat model

### 3.1 Actors and what each controls

As in design/host-tasks section 2.2:

- **The session** is assumed compromised. It controls the commits (content, messages, author and committer names and
  emails, file names), the branch name, the handoff note, verify output and its test report, and anything else it
  writes (R1).
- **The lead agent** is honest but acts on session text it reads. Under the profile it has the seven task tools and
  nothing else; unconfined it has the owner's shell and credentials (design/host-tasks 1.2).
- **The owner** answers emu-confirm and runs `emu land`.
- **emu** decides from host policy, refs and its own records.

New for this feature:

- **CI on the remote** runs workflows for the pushed branch, with what the remote gives a run of that kind.
- **The remote's readers**: every person and bot that can see the repository sees the pushed branch and its commits.

### 3.2 What crosses to the host, and on to the remote

| Item | Who writes it | Today | First cut (push only) |
| --- | --- | --- | --- |
| Commits under `refs/agent/` | session | host repo only | pushed to the remote, before any merge |
| Commit messages, author and committer fields | session | shown escaped in the window and `emu review` | on the remote; in CI event data |
| Branch name | session | ref name under `refs/agent/<slug>/`, shown escaped | never used on the remote, in an argument or in the printed URL |
| Handoff note | session | shown, never acted on (D-141) | not used |
| Remote, URL, repository, base | owner policy and host `.git/config` | not used | choose where the push goes |
| Credentials | owner | used by the owner's `git push` | used by emu's push, on the host |

### 3.3 What a pushed branch gets on the remote

These hold for a branch pushed to the repository itself, whoever pushes it [INFERENCE: GitHub's behaviour as the
design review summarised it; not checked here].

1. **Every step that runs branch code gets what its job has.** A workflow that checks out the branch and runs its
   tests, build scripts, package install scripts or any repo script hands that code the job's environment: the
   secrets the job passes to the step, the job's `GITHUB_TOKEN` (which `actions/checkout` also leaves in the
   checkout's git configuration unless told not to), and any cloud identity the job can request. The branch need not
   touch a workflow file: a changed test or `Makefile` is enough. Refusing workflow edits (section 6.5) narrows what
   the branch can name, not what existing workflows hand it.
2. **`on: push` workflows fire on the push itself, before any pull request exists**, and the workflow definitions come
   from the pushed commit. A branch that edits a workflow can name any repository or organisation secret available to
   the repository, request wider token permissions, or remove a `branches-ignore` filter the owner set. Without a
   workflow edit, the definitions are the ones of the commit the session started from, which the owner wrote.
3. **`pull_request_target` workflows run with secrets and a write token even for a pull request from a fork**,
   because they run the base branch's workflow. One that checks out or runs the head's code gives it those
   secrets. Pushing to a fork instead of the repository therefore does not close (1) for a repository with such a
   workflow.
4. **Session-controlled commit text reaches workflows.** Commit messages and author and committer names and emails
   are in the event data (`github.event.head_commit`, `github.event.commits`). A workflow that interpolates them into
   a `run:` script executes session text as shell. Closing keywords in a commit message (`Fixes #12`) close the issue
   when the commit reaches the default branch, by a pull request merge or a push. A session-chosen author email can
   attribute the commit to another account.
5. **A job token with write access can move branches**, including `emu/<task>/<sha12>` after the owner confirmed it,
   so the pull request can come to hold commits nobody reviewed (attack A7 below), or push elsewhere when the
   repository does not protect its branches.

Most of these happen today too, once the owner has merged a task's work locally and pushed it. What the first cut
changes: they happen before any merge, on code the owner may have read only as a diff stat, and the owner's local
pre-push gate does not run first (section 6.7). The owner's GitHub configuration decides how much a pushed branch gets;
emu cannot see it. Section 3.5 gives the owner's guidance.

### 3.4 Attacks under each option

The options are defined in section 4: (1) confirm, then push only; (2) `emu land --pr`; (3) emu returns a command;
(4) emu confirms, the owner pushes.

| # | Attack | (1) push only | (2) `--pr` | (3) command | (4) confirm, owner pushes |
| --- | --- | --- | --- | --- | --- |
| A1 | A branch name built to read as an option or a refspec (`-f`, `+main`, `x:refs/heads/main`) | No effect: the pushed ref is emu's own name, the source a checked object name | As (1) | As (1), if the command holds only emu's values | As (1) |
| A2 | Branch code run by CI with the job's secrets and token (3.3 items 1 to 3) | At push, before any merge | As (1) | At the owner's push, before any merge | As (3) |
| A2w | A workflow edit naming secrets or widening permissions (3.3 item 2) | Refused unless policy allows (6.5) | As (1) | The owner's push runs it | As (3) |
| A3 | The tip's history carries the owner's own unpushed commits, so the push publishes them | Refused after a fresh fetch (6.4) | As (1) | The owner's command pushes them | Shown in the window; the owner's push publishes them |
| A4 | Commit text interpolated into a workflow's shell, or closing an issue on merge (3.3 item 4) | Reaches CI at push; the window shows the full commits | As (1) | As (1) | As (1) |
| A5 | Pull request body text acted on by GitHub, bots or workflows | No body: not applicable | Body text is session text unless left out (section 7.2) | Through the body file, if any | Through the body file, if any |
| A6 | Host data the session was sent (a start prompt, `send` text, R10), published | Only in commits, as today; gitleaks scans them at import (D-056) | Also the body, scanned (7.2) | As (2), unscanned | As (2) |
| A7 | The branch moves on the remote after the confirmation | The window pinned the commit; emu prints the commit to compare before merging (6.10) | emu checks the head at creation; merge pinned with `--match-head-commit` | Unchecked | Unchecked |
| A8 | Text that pushes the owner to confirm quickly ("CI will catch it") | The window is the gate, and says when the diff was not read (6.6) | As (1) | No window | As (1) for the window |
| A9 | The lead agent alters the command it shows the owner (another commit, another remote) | Not reachable: `emu land --push` takes no remote, URL or commit | As (1) | Reachable: a raw `git push` the owner pastes | The push command is emu's output on the owner's terminal |
| A10 | Pre-push hooks calling scripts the branch changed | Hooks off: they do not run | As (1) | The owner's push runs them on agent-written code | As (3) |
| A11 | A remote whose URL, after `insteadOf` or `pushInsteadOf`, is not the repository policy names | Refused on the effective URL (6.3) | As (1) | The owner's git decides | As (3) |
| A12 | Repeated requests, so confirmations become a reflex | As today (D-157's reason); each window names the remote | As (1) | n/a | As (1) |

A2 is the largest exposure, and emu can only narrow it: the owner's GitHub settings decide it.

### 3.5 Guidance for the owner's GitHub settings

The reference gains this list, as advice emu cannot check [INFERENCE: GitHub's settings as the review summarised
them]:

- Keep deployment and cloud secrets out of repository- and organisation-level secrets. Put them in environments with
  required reviewers and deployment branch rules that exclude `emu/**`, so no job on an `emu/` branch gets them
  without the owner's approval in GitHub.
- Give `emu/**` branches no secrets: `branches-ignore: ['emu/**']` on `on: push` workflows that use any. This holds
  only while the branch cannot edit workflows, which is decision 8.2.3.
- Make the default workflow token read-only, set `permissions:` per workflow, and use `persist-credentials: false`
  with `actions/checkout`.
- Never interpolate event text (commit messages, author names, branch names, pull request titles and bodies) into
  `run:`; pass it through `env:`.
- Do not use `pull_request_target` to check out or run a head's code.
- A ruleset on `emu/**` that lets only the owner create and update those branches, and that blocks workflow tokens
  from pushing to them; delete head branches automatically after merge.

### 3.6 Out of scope

As in design/host-tasks 2.2: a lead agent hostile from the start, and any other process running as the owner. Such a
process can rewrite `.git/config` (and so where a remote points), the policy file, or emu itself. The repository's
CI configuration on its own branches and its GitHub settings are the owner's.

## 4. Options

### 4.1 Option 1: confirm, then push only (`emu land --push`) — the owner's first cut

**End to end.**

1. The lead agent calls `task_land_request`. When the repo's policy enables pushing (section 6.1), the result carries
   a second owner step: `emu land --push --task NAME --branch B REPO`.
2. The owner runs it. emu checks the quarantine, fetches the base from the policy's remote, checks the effective
   fetch and push URLs, works out what the push would add to the remote, refuses the cases of sections 6.4 and 6.5,
   and builds an `emu-land-confirm/4` document with target `push` (`/3` when the push was built).
3. emu-confirm shows, in its own words, "Push commit X to `<owner/name>` as branch `emu/...`", the effective push URL,
   whether the diff was read, every commit the push adds, the diff stat against the remote base and every flag list.
4. Under the import lock emu checks the quarantine and the tip again, fetches again, checks the commits the push adds
   are exactly the ones shown, journals, and pushes the commit by object name with hooks off and no force.
5. It records the push and prints the compare URL that opens a pull request, and the commit the owner should see as
   the pull request's head.
6. CI runs on the push if the repository's workflows say so. The owner opens the pull request, reads it, and merges
   on GitHub. After the owner's next `git fetch`, the branch state reads `pushed` through the existing check (D-158).

**Security.** The push has the same gate as a local landing (R6), and emu chooses every name and value that reaches
git. No agent-written hook runs on the host. No `gh` call and no token change. It needs an amendment of D-045 and
D-128 (section 8.4).

**Cost.** About 1,000 lines of code and 700 of tests, Go and Swift; 4 to 5 working days (section 9.4).

**Rules out later.** Nothing: option 2 adds to it.

### 4.2 Option 2: `emu land --pr` — the long-term step

As option 1, then the host's `gh` opens the pull request with emu's title and a body carrying the flag lists and the
verify result, checks its head, and records it; a series may land as one pull request per landing. Section 7.

**Cost on top of option 1.** About 900 lines of code and 500 of tests; 3 to 4 working days. It changes the `gh` token
emu asks for.

### 4.3 Option 3: `task_land_request` returns a push and `gh pr create` command; emu pushes nothing

D-045 and D-128 stand unchanged. No emu-controlled confirmation binds the push, the lead agent relays (and can alter)
the command (A9), and the owner's push runs the pre-push hook on agent-written code (A10). About 400 lines. Not
chosen.

### 4.4 Option 4: emu confirms, then hands the push to the owner

D-045 and D-128 stand literally, but nothing ties the owner's later `git push` to the confirmation, the pre-push hook
runs on agent-written code, and two manual commands remain per task. About 1,400 lines. Not chosen.

### 4.5 Comparison

| | (1) push only | (2) `--pr` | (3) command | (4) confirm, owner pushes |
| --- | --- | --- | --- | --- |
| emu-controlled confirmation binds what is published | yes | yes | no | no |
| Owner steps per task after the request | `emu land --push`, then open the pull request from the URL | `emu land --pr` | two commands | `emu land` and two commands |
| Agent-written hook scripts run on the host at push | no | no | yes (as today) | yes (as today) |
| `gh` use or token change | none | yes | owner's | owner's |
| D-045 / D-128 | amended | amended further | unchanged | unchanged |
| Size, with tests | about 1,700 lines | about 1,400 more | about 400 lines | about 1,400 lines |

## 5. Decision and recommendation

The owner chose option 1 as the first cut, with option 2 as the long-term step on top of it. Option 1 publishes only
what the owner confirmed in a window no other process can answer, runs no agent-written hook on the host, and leaves
emu's GitHub token and `gh` use unchanged. Best long-term: option 2, once option 1 has been used and section 7's
decisions are made.

## 6. The first cut in detail: confirm, then push only

### 6.1 Command and policy

```text
emu land --push [--task NAME] --branch B [repo]
```

- `--push` with `--apply`, with a second `--branch`, or with `--abort` is a usage error. A single landing only; a
  series stays local (D-157).
- The branch stays a flag, so a session-chosen name is never read as an option (D-149).

Two new repo-only keys in the repo's `[repo]` table of the host policy file, never read from the repo:

```toml
push_remote = "origin"        # the git remote emu pushes to; must exist in the host repo's .git/config
push_repo   = "owner/name"    # the GitHub repository that remote must reach (ghctx.ParseRepo), on the policy's gh_host
```

- With either unset, `emu land --push` refuses and names the policy file, as `--issue` does without `issues_repo`.
  `task_land_request` then returns only the local owner step.
- A caller cannot set or widen either key (R3). `task_land_request` takes no new argument.

### 6.2 Names

- The source of the push is the confirmed commit's full object name. The destination is
  `refs/heads/emu/<task>/<sha12>`, or `refs/heads/emu/land/<sha12>` for the repo's own workspace. `<task>` is the
  validated task name (`repo.ParseTaskName`). The session's branch name never appears in a ref, an argument or the
  printed URL.
- The base is the checked-out branch's upstream when its remote is `push_remote` (`branch.<name>.remote` and
  `branch.<name>.merge`). A checked-out branch with no upstream there refuses. The base is a host value, checked as a
  branch name and shown in the window.

### 6.3 The effective URLs

- emu reads the effective push URL with `git remote get-url --push --all <push_remote>`. It applies `insteadOf` and
  `pushInsteadOf`, and lists every `pushurl`. Exactly one URL must come back: git pushes to every `pushurl`, and
  `get-url --push` without `--all` prints only the first.
- It reads the effective fetch URL with `git remote get-url --all <push_remote>` and requires exactly one. The
  owner-commit check of 6.4 reads the fetched base, so the fetch must reach the same repository as the push.
- Each must name `push_repo` on `gh_host`, in one of the forms `https://<host>/<owner>/<name>[.git]`,
  `ssh://git@<host>/<owner>/<name>[.git]` or `git@<host>:<owner>/<name>[.git]`, compared as `ghctx.Repo.Same` does.
  Anything else refuses and prints the URL escaped.
- The window shows the effective push URL (escaped) beside `push_repo`.

### 6.4 Only the session's commits

- Before planning, and again under the lock after the window, emu fetches the base alone:
  `git -c core.hooksPath=/dev/null fetch --no-tags <push_remote>
  +refs/heads/<base>:refs/remotes/<push_remote>/<base>`.
- The push range R is `git rev-list <commit> ^refs/remotes/<push_remote>/<base>`: what the push adds to the base.
- The session-only part S is `git rev-list <commit> --not refs/remotes/<push_remote>/<base> --exclude='refs/agent/*'
  --exclude='refs/remotes/<push_remote>/emu/*' --all`: R without every commit any host ref outside `refs/agent/`
  reaches (branches, tags, other remote-tracking refs, the stash). The tracking refs of `push_remote`'s `emu/`
  branches are left out: git push leaves one per push, it holds only what a confirmed push published, and it outlives
  the remote branch, so it would refuse a new push of a tip whose branch the owner deleted.
- R must equal S. A commit in R and not in S is one the owner holds that the remote base lacks; the landing refuses
  and names those commits: the owner pushes the base first, or lands locally. A commit already on another remote
  branch is refused too: safe, and the owner's wording.
- The window lists exactly R. After the second fetch, R must be the list the window showed; a change refuses, and the
  next `emu land --push` asks again.
- The diff stat is from the merge base of `refs/remotes/<push_remote>/<base>` and the commit, to the commit.

Checked here: with an owner commit on the local branch under a session commit, R listed both and S only the session's.

### 6.5 CI configuration in the branch

A commit that changes a path of a new `ci_config` list refuses `--push` unless the repo-only policy key
`push_allow_ci_changes = true` is set (decision 8.2.3). The list is `^\.github/workflows/`, `^\.github/actions/` and
the patterns of a repo-only `ci_paths` key for other CI systems. It is separate from "review before building"
(`importer.go`'s `riskReview` rule, which already covers `.github/`).

This closes A2w only: an `on: push` workflow comes from the pushed commit (3.3 item 2), so without the refusal the
branch could name any secret or drop the owner's `branches-ignore`. It does not close A2: existing workflows still run
the branch's code (3.3 item 1), which only the owner's GitHub settings limit (3.5). The refusal names the local
landing, where the owner reads the workflow change before pushing it.

A local action outside `.github/actions` (`uses: ./tools/action`, a root `action.yml`) or a script a workflow
`run:`s is A2, not A2w: it is a step of a job the base's workflow defines, and gets what that job has, as a changed
test does. emu does not parse the workflows to find them (#76, D-290); the owner lists those to read before a push in
`ci_paths`.

When allowed, the window shows the list first, under emu-confirm's own title "Runs in CI with the repository's
secrets when pushed".

### 6.6 The confirmation: `emu-land-confirm/3`, now `/4`

The format is `emu-land-confirm/4` now. `/4` adds each landing's verify `result` (passed, flagged or not_run) and
`base` (the base's state beside a flag), and a series' combined verify, `untrusted.verify` (D-530, D-531); an
emu-confirm that cannot show them refuses it. A push's one landing carries its verify's result and base too.

`/3` adds to `importer.Confirmation`:

- `target`: `local` (what `/2` means, with `mode` `merge` or `apply`) or `push`;
- `publish`, with `push` only: `remote` (the name, checked), `push_url` (host config, shown escaped), `repo` (checked
  as owner/name), `host` (checked as `ghctx.ParseHost` does), `base` (checked as a branch name) and `head` (checked:
  `emu/`, a task name or `land`, `/`, then the commit's first 12 hex digits);
- a sixth flag list, `ci_config` (6.5), required like the others.

emu-confirm refuses `push` with more than one landing, a `head` that does not match its commit, or a missing field.

**Diff not read.** When `reviewed` is false, the window's first line, above the publishing sentence, reads in
emu-confirm's own words "Diff not read: nobody ran emu review --branch on this commit at a terminal. Pushing publishes
it and runs CI on it." The authentication reason becomes `push unread commit <sha12> to <owner/name>`, and
`push commit <sha12> to <owner/name>` when reviewed. It does not refuse: D-149 rejected requiring the reviewed record,
because an agent in a pseudo-terminal can write it, and that reason holds. `task_review` does not write the record
(D-146), so a lead agent's review still reads as not read. Recommended for the local landing too (decision 8.2.4).

The answer adds `target`; emu pushes only when the answer's commit list is exactly the planned commit and its target
is `push`, as it checks the list today (D-157).

### 6.7 The push

```text
git -c core.hooksPath=/dev/null -c core.fsmonitor=false push --no-verify --porcelain \
    --recurse-submodules=no --no-follow-tags <push_remote> <commit>:refs/heads/emu/<task>/<sha12>
```

Checked here with git 2.47.3 against local bare repositories:

- with `core.hooksPath=/dev/null` a failing `pre-push` hook does not run; without it, the push fails on the hook;
- pushing another commit to an existing name without force is refused (non-fast-forward);
- pushing the same commit again reports the ref up to date;
- `git remote get-url` and `get-url --push` both apply `insteadOf`; only `--push` applies `pushInsteadOf`; an
  explicit `pushurl` is not rewritten by `pushInsteadOf`; with two `pushurl`s, `get-url --push` prints the first and
  `--push --all` both.

It never force-pushes, never pushes the base or any branch the owner works on, and never deletes a remote ref. The
push uses the owner's credential helper or ssh agent, from the environment of the terminal where the owner runs
`emu land`. `emu host serve` never pushes; it only returns the owner step.

The repository's pre-push hook does not run, deliberately: it would run scripts the branch may have changed, on the
host, with the owner's credentials. CI is the gate after the confirmation. An owner who wants the local gate lands
locally and pushes as today.

Git LFS objects are uploaded by git-lfs's pre-push hook, which does not run. A landing whose commits add LFS pointer
files refuses `--push` and names the local landing (decision 8.2.6).

### 6.8 Quarantine and the lock

- The quarantine (D-104) is checked as `refuseQuarantinedLand` does, for the repo and the task workspace: before
  planning, and again under the lock immediately before the push. A repo quarantined while the window was open pushes
  nothing.
- The import lock of D-134 is taken without waiting (D-150), held while the landing is planned and from the answer
  until the push ends, not while the window waits. Under it emu checks again the imported tip, the quarantine, the
  effective URLs and R.
- The host tree is not read or written, so a dirty tree does not refuse a push (unlike D-150's clean-tree rule).

### 6.9 Journal and rerun

The push uses the land journal path of D-150 (one pending landing of either kind per work tree), with mode `push` and
the steps `started` (written under the lock before the push) and `pushed`. It holds the commit, the remote, the
effective push URL, the base, the head and the `land_id`, and is validated on read as D-150's amendment says.

A rerun of `emu land` that finds a push journal first checks the remote's effective URLs as section 6.3 does, and
that the push URL is the journaled one: a remote rewritten since the push refuses, keeps the journal and is not asked,
since the question runs with the owner's credentials. It then asks the remote with `git ls-remote <push_remote>
refs/heads/<head>`:

- **The ref holds the commit:** the confirmed push completed. emu records it (once, by `land_id`), prints the URL and
  removes the journal. No new confirmation: nothing more is published.
- **No such ref:** the push did not happen. emu removes the journal, and a push goes ahead only behind a new
  confirmation, with a new fetch and plan. This is D-150's "undoes one that had not, then lands again behind a new
  confirmation"; there is nothing local to undo.
- **Another commit:** refuses, naming the remote ref and `--abort`. emu never overwrites it.
- **The remote unreachable:** refuses; the journal stays.

`emu land --abort` removes the journal and prints the remote branch if it exists (the remote is asked only when the
URL check passes). It changes nothing on the remote or in the host repo: removing a published branch is the owner's
step.

A later `emu land --push` for a tip emu's record shows pushed, once the URLs pass section 6.3's check and `ls-remote`
confirms, prints the URL again without a window. If the remote ref is gone, it is a new push behind a new
confirmation. A tip that moved is a new commit, a new `<sha12>` and a new confirmation; the old remote branch stays
until the owner removes it.

### 6.10 Output

On success emu prints:

- the remote branch and the commit;
- the compare URL, built from checked values only:
  `https://<gh_host>/<owner>/<name>/compare/<base>...emu/<task>/<sha12>?expand=1`, each part percent-encoded;
- that the pull request's head must be that commit before merging, and that `gh pr merge <number> --match-head-commit
  <commit>` merges only if it is.

With `--json`, the `LandDoc` gains a `pushed` object with the same fields.

### 6.11 Record, state and the control surface

- `NoteTaskLand` records mode `push` (`workspace.LandPush`) and the remote ref; `emu log` shows it.
- A new branch state, `published`, from emu's record when the remote ref held the commit at the push: between
  `reviewed` (or `imported`) and `pushed`. It comes from emu's records only (R5), never from GitHub. `allowed_actions`
  still lists a local `land`. Once the owner has merged on GitHub and fetched, `pushed` applies as today, a squash
  merge included (D-158).
- `task_land_request` returns `owner_step` (local) and, when both policy keys are set, `owner_step_push`. The note says
  that the owner chooses and that the window states which.
- The lead-agent guide says the agent never pushes and may offer the push step.

### 6.12 What the first cut leaves out

No pull request body, no `gh` call, no change to emu's `gh` token or `WideScopes` advice, no series, no fork remote, no
LFS upload, no reading of CI results.

## 7. Long term: `emu land --pr`, built on the push

`--pr` is `--push` plus the pull request. Each item adds to section 6 and changes none of it.

### 7.1 Opening the pull request

After the push, emu runs the host's `gh pr create -R <push_repo> --head emu/... --base <base> --title <emu's title>
--body-file -` through `ghctx.HostGH` (in emu's temp directory, host pinned), then `gh pr view --json
headRefOid,baseRefName,url` and reports a head or base that is not the confirmed one. The title is emu's: `emu:
<task> <sha12>`. The journal gains the step `opened`; a rerun first asks `gh pr list --head <head> --state all` and
records an existing pull request rather than opening a second, as D-176 avoids a second issue. The pull request URL
joins the record, and the state `proposed` follows `published`.

### 7.2 The body

Rendered by emu, at most 64 KiB, shown in full in the window and covered by the answer (`body_sha256`), scanned by
gitleaks before the window (D-135). In emu's words: the task, the commit, the base, how it was confirmed, the verify
state and that it is a flag, never an approval (D-130), each flag list's title and count. Paths and other session
text go in fenced blocks after the sanitizer of D-141.

Fencing stops GitHub rendering links, mentions and HTML [INFERENCE], but a workflow that interpolates the body into a
shell receives the raw text. So session text (the branch name, commit subjects, the handoff note) is left out unless a
repo-only key says otherwise (decision 8.3.2).

### 7.3 Series, token and fork

- A series opens one pull request per landing, each against the remote base, behind one window (D-157's rules). A
  combined pull request would need emu-made merge commits pushed under the owner's name: a further amendment.
- `gh` needs pull request write access on `push_repo`; `WideScopes` advice gains a fine-grained token limited to that
  repository with Pull requests write and Contents read.
- A fork remote (`--head owner:branch`) gives an ordinary `pull_request` workflow no secrets [INFERENCE], but not a
  `pull_request_target` one (3.3 item 3), and a person cannot fork their own repository into their own account
  [INFERENCE].

## 8. Owner decisions

### 8.1 Decided on #43

- First cut: confirm, then push only (option 1); `emu land --pr` is the long-term step (option 2).
- The push: the confirmed commit, to `emu/<task>/<sha12>`, with the host's credentials, no force, hooks off.
- The effective push URL is checked (`git remote get-url --push`, covering `insteadOf` and `pushInsteadOf`).
- A push that would publish owner commits not on `refs/remotes/<remote>/<base>` after a fresh fetch refuses.
- emu prints the compare URL; no pull request body, no `gh` pull request, no `gh` token change.
- A single landing only; the quarantine is honoured; rerun semantics are stated as D-150 states them (section 6.9).

### 8.2 Open for the first cut

Each has a recommendation; ★ marks the best long-term option.

1. **The D-045 and D-128 amendment text** (section 8.4). Recommended: as written. ★ Same.
2. **The flag's name.** (a) `--push` now, `--pr` later meaning push and open; (b) `--pr` now, printing the compare URL,
   later also opening it. Recommended: (a): the flag says what it does, and `--pr` never changes meaning. ★ (a).
3. **CI configuration in a pushed branch** (A2w, 6.5). (a) refuse unless `push_allow_ci_changes`; (b) flag only;
   (c) refuse always. Recommended: (a): it keeps the owner's `branches-ignore` and environment references in force,
   and the refusal points at the local landing. ★ (a), with `ci_paths` for other CI systems.
4. **"Diff not read" in the window** (6.6). (a) the window's first line and the authentication reason say it when the
   commit was not reviewed at a terminal, without refusing; (b) refuse a push of an unread commit; (c) leave the
   window as today. Recommended: (a), for the push and also for the local landing. (b) adds a terminal step an agent
   in a pseudo-terminal passes (D-149). ★ (a).
5. **Policy key names and the fetch URL rule** (6.1, 6.3). `push_remote` and `push_repo`, with the fetch URL required
   to name the same repository. Recommended: yes. ★ Same.
6. **Git LFS.** (a) refuse `--push` when the commits add LFS pointers; (b) run `git lfs push` for exactly those objects
   with hooks off. Recommended: (a) now. ★ (b) after a live check that it works without the hook.
7. **The base.** (a) the checked-out branch's upstream on `push_remote`; (b) a repo-only `push_base` key.
   Recommended: (a), the branch a local landing would land into. ★ (a).
8. **The lock during the network push** (6.8). (a) held, so no import moves the ref while the push runs; (b) released
   after the checks. Recommended: (a); a push is short next to an import. ★ (a).
9. **Closing keywords in commit messages** (3.3 item 4). (a) a seventh flag list in the window, "closes issues when
   merged": the issue references after a closing keyword in the commits' messages, found by emu; (b) nothing new.
   Recommended: (a), cheap and the owner may not notice them otherwise. It also helps the local landing. ★ (a).

### 8.3 Open for `emu land --pr` (later)

1. When to build it: after the first cut has been used on real tasks.
2. Session text in the body: (a) leave it out, with a repo-only key to include it fenced; (b) include it.
   Recommended: (a). ★ (a).
3. Series: one pull request per landing (recommended) or also a combined one. ★ One per landing.
4. Fork remotes: later, as an option for repositories without `pull_request_target`. ★ Optional.

### 8.4 Proposed amendment text

On D-045, appended:

> **Amended (#43, owner):** emu pushes in one place only, `emu land --push`, after the owner confirms in emu-confirm.
> It pushes one confirmed commit, by object name, to `refs/heads/emu/<task>/<sha12>` (`emu/land/<sha12>` for the
> repo's own workspace) of the remote the repo's host policy names (`push_remote`), when the effective fetch and push
> URLs name the policy's repository (`push_repo`), and when, after a fresh fetch of the base, the push adds no commit
> that a host ref outside `refs/agent/` holds. It pushes with the owner's git credentials on the host, with hooks off
> and without force; it never pushes or deletes another ref and opens no pull request. There is still no `emu push`
> command, a session still has no remote, token or `gh`, and the decision's rejections stand. The repo's pre-push
> hook does not run on this push; CI on the remote is the gate after the confirmation.

On D-128, appended:

> **Amended (#43, owner):** the delegated flow may end at "published": the confirmed commit on `emu/<task>/<sha12>`
> of the owner's remote (D-045's amendment). A lead agent still cannot push: `task_land_request` returns the owner
> step, and the push happens only behind emu-confirm. Rule R7 of docs/design/host-tasks.md section 3 reads: "Pushing
> is the owner's `git push`, or `emu land --push` behind the owner's confirmation." The pull-request landing (#275 in
> section 14) is reduced to opening the pull request (`emu land --pr`).

A new entry records the push landing itself (sections 6.1 to 6.11 and the answers to 8.2), and one records
`emu-land-confirm/3`.

## 9. Implementation plan for the first cut

### 9.1 Code

| File | Change | Lines (about) |
| --- | --- | --- |
| `internal/importer/land.go` | `--push` in `ParseLand` and its usage errors; `Confirmation` `/3` with `Target` and `Publish`; the `ci_config` and closing-keyword lists; `Confirmed.Target` | 140 |
| `internal/importer/land_push.go` (new) | the effective URL checks and URL parser; the fetches; R and S; refusals for owner commits, CI paths and LFS pointers; diff stat against the merge base; the head name; the compare URL | 380 |
| `internal/importer/land_journal.go` | mode `push`, its steps, the `ls-remote` rerun, `--abort` | 170 |
| `internal/emu/land.go` | route `--push`; the quarantine before planning and before the push; the lock; the push; the record; the output | 110 |
| `internal/policy` | `push_remote`, `push_repo`, `push_allow_ci_changes`, `ci_paths` (repo-only); `emu policy show` | 80 |
| `internal/importer/state.go` | `StatePublished` from emu's record | 40 |
| `internal/workspace/taskrecord.go` | `LandPush`, the remote ref field | 20 |
| `internal/taskctl/tools.go` | `owner_step_push` | 30 |
| `vm/Sources/EmuConfirmCore/Confirmation.swift`, `vm/Sources/emu-confirm` | `/3`: `target`, `publish`, the new lists, the checks, "Diff not read", the reason, the answer | 160 |

About 1,100 lines of code.

### 9.2 Tests

No network. The remote is a local bare repository reached through a GitHub-shaped ssh URL (`git@<gh_host>:o/n.git`):
the test sets `GIT_SSH_COMMAND` to a script that runs the requested `git-receive-pack` or `git-upload-pack` in a test
directory. So the effective-URL check runs as it would against GitHub. This transport was run here: push, fetch and
`ls-remote` all reached the bare repository. A stub `gh` first on `PATH` fails the test if it runs.

`internal/emu/land_test.go`, end to end with `fakeConfirmer`:

- confirmed: the bare repository gains exactly `refs/heads/emu/<task>/<sha12>` at the commit; the output has the
  compare URL; the record line has mode `push`; `gh` never ran;
- declined, or the helper missing: the bare repository's refs are unchanged;
- an owner commit under the session's: refused before the window, nothing pushed, the commit named;
- the base advanced between window and push so that R changes, or the tip moved: nothing pushed;
- the repo quarantined while the window was open (`fakeConfirmer.during`): nothing pushed;
- a `pushInsteadOf` to another URL, two `pushurl`s, a fetch URL naming another repository: refused;
- a workflow change without `push_allow_ci_changes`, an LFS pointer: refused;
- `--push` with `--apply`, with two `--branch`, with `--abort`: usage errors;
- a session branch named `-f` and one named `x:refs/heads/main`: only the emu ref appears in the bare repository;
- a `pre-push` hook in the host repo that writes a marker: no marker;
- a kill after the push (journal `started`, the remote holding the commit): the rerun records without calling the
  confirmer; journal `started` and no remote ref: the rerun calls the confirmer again; the remote holding another
  commit: refused, naming `--abort`; `--abort`: journal gone, remote unchanged.

Also: `internal/importer` (R and S on crafted histories, the URL parser's accepted and refused forms, the compare URL's
encoding, journal validation), `internal/taskctl` (`owner_step_push` only with both keys),
`vm/Tests/EmuConfirmCoreTests` (`/3` accepted and refused as 6.6 says; the reason and "Diff not read" hold only
checked values). About 700 lines.

No session credential is used by construction: `emu land` runs in the owner's process on the host and reads nothing
from the session's HOME for a push. The push's environment is the owner's.

### 9.3 Documentation and decisions

- DECISIONS.md: the amendments of section 8.4 on D-045 and D-128, an entry for the push landing, an entry for
  `emu-land-confirm/3`, the topics index.
- docs/security.md: "From session to push", "Landing" and "What an injected lead agent can still do" (a push
  publishes and runs CI; section 3.3).
- docs/reference/: "Landing a commit" (`--push`), the policy keys, the GitHub settings of section 3.5.
- docs/design/host-tasks.md: R7, section 9.4, section 10.2 and section 14 point here.
- `internal/hostprofile/host-agent-guide.md`: point 3 says the agent never pushes and may offer `owner_step_push`.
- The session guide (`internal/guide`) is unchanged: a session still has no remote.

### 9.4 Size and order

About 1,100 lines of code and 700 of tests, 4 to 5 working days, in two pieces that each pass `just check`:

1. policy keys, the URL checks, the fetches, R and S, the refusals, `/3` in Go and Swift with "Diff not read": about
   3 days;
2. the push, the journal and rerun, the record, `published`, taskctl, docs and decision entries: about 2 days.

`emu land --pr` (section 7) is about 900 lines of code and 500 of tests on top, 3 to 4 working days.

## 10. Not verified here, for the owner's live check

- What a workflow run for a same-repository branch receives on `on: push`, and that its definitions come from the
  pushed commit; what `pull_request_target` gives a fork's pull request.
- That `branches-ignore`, environment branch rules and a ruleset on `emu/**` behave as section 3.5 says.
- That closing keywords in a commit message close issues once the commit reaches the default branch.
- The compare URL format, and that `gh pr merge --match-head-commit` refuses a moved head.
- That emu-confirm's `/3` window opens and authenticates as `/2` does (the same check as #273).
