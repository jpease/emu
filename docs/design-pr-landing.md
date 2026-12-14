# Design: land a reviewed task branch as a pull request (#43)

This document proposes how a reviewed branch, from a task or from the repo's own workspace, can leave the host as a
pull request, so that CI runs on it before the owner merges. It is part of #38. docs/design-host-tasks.md section
10.2 and section 14 record the same feature as deferred (#275 there).

Status: proposal. Nothing here is built, and no DECISIONS.md entry is added. The owner decides section 7 first.

Evidence used, all read on 2026-12-14:

- DECISIONS.md D-030, D-045, D-054, D-055, D-056, D-066, D-080, D-081, D-104, D-109, D-123, D-125, D-126, D-128,
  D-129, D-130, D-134, D-135, D-141, D-146, D-147, D-149, D-150, D-157, D-158, D-175 and D-176;
- docs/concepts.md ("From session to push", "GitHub access", "Host agents") and docs/design-host-tasks.md (sections
  2, 3, 4.5, 5.6, 6.1, 9.4, 10.2, 11.1, 12.3 and 14);
- docs/reference.md ("Landing a commit");
- the code: `internal/emu/land.go` (`Land`, `planLand`, `landConfirmer`), `internal/importer/land.go`
  (`ParseLand`, `Confirmation`, `ConfirmationFormat`, `PrepareLand`, `landHead`, `checkHostTree`),
  `internal/importer/state.go` (`StateLanded`, `StatePushed`), `internal/taskctl/tools.go` (`landRequest`,
  `landDoc`), `internal/ghctx/gh.go` (`Runner`, `HostGH`, `ghEnv`), `internal/ghctx/scopes.go` (`WideScopes`),
  `internal/emu/ghcontext.go`, `internal/importer/importer.go` (the path rules), `internal/policy/policy.go`,
  `internal/workspace/taskrecord.go` (`NoteTaskLand`, `LandMerge`, `LandApply`) and
  `vm/Sources/EmuConfirmCore/Confirmation.swift` (`documentFormat`, `Request`, the window's `reason`).

One thing was run: git 2.47.3 in a scratch directory, against a local bare repository, to check the git behaviour
section 6.3 relies on (hooks off, no force, a repeated push, `insteadOf`). Statements about GitHub's own behaviour
were not checked in this session and are marked [INFERENCE]; section 9 lists them for the owner's live check.

## 1. Problem and goal

### 1.1 Problem

The delegated flow ends at "landed" (D-128): `emu land` merges or applies the reviewed commit into the checked-out
branch after the owner's confirmation in emu-confirm (D-149, D-150, D-157), and the owner then runs `git push`. emu
never pushes (D-045, D-128, rule R7). So:

- there is no worker → branch → pull request → CI → owner merges path;
- CI first runs on a task's work after the owner has merged it locally and pushed the result;
- a host agent under the lock-down profile (D-147, D-153) cannot end the flow in a pull request at all: it has no
  shell, and emu offers nothing.

### 1.2 Goal

1. After the same confirmation the local landing needs, a pull request exists on the owner's remote, carrying the
   reviewed commits and nothing else, with a body that shows the flag lists and the verify result.
2. Without the confirmation nothing is pushed and nothing is created on GitHub.
3. The push and the pull request use the owner's own git and `gh` credentials, on the host. No session credential
   or token is used, and none enters a session.
4. Nothing a session writes chooses the remote, the repository, the pushed branch name, the base or the pull
   request's title (rule R2).
5. The flow adds no host-tree write: the work reaches the host tree only when the owner merges and pulls.

Not a goal: emu merging a pull request, reading CI results, or pushing to any branch the owner works on.

## 2. Current behaviour, with evidence

| Step | What happens today | Evidence |
| --- | --- | --- |
| Import | Branches land under `refs/agent/<slug>/*`; nothing is checked out or merged. | D-030, D-125 |
| Review | `emu review --branch` at a terminal records the reviewed tip. A task's `task_review` does not. | D-081, D-146 |
| Land request | `task_land_request` checks the branch is imported and not landed, records the request and returns `emu land --task NAME --branch B REPO` as `owner_step`. It lands nothing. | `taskctl.(*Server).landRequest`, `landDoc`, D-146 |
| Confirmation | `emu land` builds an `emu-land-confirm/2` document and runs emu-confirm beside emu; nothing selects another confirmer or skips it. Confirm needs LocalAuthentication. | `emu.Land`, `landConfirmer`, `importer.ConfirmationFormat`, D-149 |
| Landing | Merge with `core.hooksPath=/dev/null`, or `read-tree` for `--apply`, under the git directory's import lock, journaled. A clean tree is required. | `importer.PrepareLand`, `checkHostTree`, D-150 |
| Series | One window covers an ordered list; each commit lands with every single-landing check. | D-157 |
| Push | The owner's `git push`. The repo's pre-push hook runs on the host, on the landed commit. | D-045, D-128, design-host-tasks 9.4 |
| Branch state | `landed` when the checked-out branch holds the tip; `pushed` when its upstream does (ancestor, or merging would change nothing). | `importer.StateLanded`, `StatePushed`, D-158 |
| GitHub from the host | emu already runs the host's `gh` for issue context and the outbox: always `-R <repo>`, in emu's temp directory, with `GH_REPO`, `GH_HOST` and the like dropped and the host pinned. Pull request operations stay host-only. | `ghctx.HostGH`, `ghEnv`, D-055, D-176 |
| Token scope | emu warns when the host's `gh` token carries `repo` or `workflow`, and asks for a token limited to Issues. | `ghctx.WideScopes`, `internal/emu/ghcontext.go` |

Two facts shape the design:

- The confirmation window shows the commit, the commits it brings, the diff stat and every list of the import report,
  with the session's text escaped under an untrusted heading (`Confirmation.Untrusted`, D-149). It does not show the
  handoff note, which is per workspace and may be an earlier session's (D-141).
- The authentication prompt's reason is written by emu-confirm from checked values only: `land commit <sha12>
  (<mode>)` (`Confirmation.swift`, `reason`). The mode is one of `merge` and `apply`.

## 3. Threat model

### 3.1 Actors and what each controls

As in design-host-tasks section 2.2:

- **The session** is assumed compromised. It controls the commits (content, messages, author fields, file names), the
  branch name, the handoff note, verify output and its test report, outbox drafts, and anything else it writes (R1).
- **The host agent** is honest but acts on session text it reads. Under the profile it has the seven task tools and
  nothing else; unconfined it has the owner's shell and credentials (design-host-tasks 1.2).
- **The owner** answers emu-confirm and runs `emu land`.
- **emu** decides from host policy, refs and its own records.

New for this feature:

- **CI on the remote** runs whatever workflow files the pushed commit holds, with whatever the remote gives a run of
  that kind: secrets, a token for the repository, cloud identity [INFERENCE].
- **The remote's readers**: every person and bot that can see the repository sees the pushed branch and the pull
  request's title and body.

### 3.2 What crosses to the host, and on to the remote

| Item | Who writes it | Today | Under a pull-request landing |
| --- | --- | --- | --- |
| Commits under `refs/agent/` | session | host repo only | pushed to the remote, before any merge |
| Branch name | session | ref name under `refs/agent/<slug>/`, shown escaped | never used as the remote branch name or in the title; shown fenced in the body |
| Handoff note | session | shown by `emu task result` and `emu run`, never acted on (D-141) | in the pull request body, if the owner chooses (decision 7.5) |
| Flag lists, verify result | emu, over session-chosen paths and output | window and `emu review` | in the body, in emu's words with the paths fenced |
| Remote, repository, base | owner policy and host `.git/config` | not used | chooses where the push goes |
| Credentials | owner | used by the owner's `git push` | used by emu's push and `gh`, on the host |

### 3.3 What a malicious branch or session text could do

The attacks below assume the session wrote the branch to cause harm, and that the host agent may have been steered by
it. Each row gives the effect under option 1 (emu pushes after confirmation), option 2 (emu returns a command) and
option 3 (emu confirms, the owner pushes), defined in section 4.

| # | Attack | Option 1 | Option 2 | Option 3 |
| --- | --- | --- | --- | --- |
| A1 | A branch name built to read as an option or a refspec (`-f`, `+main`, `x:refs/heads/main`) | No effect: the pushed ref is emu's own name, the source is a checked object name | Same, if the command holds only emu's values | Same as option 1 |
| A2 | Commits that change CI workflow files, so the push runs them with the repository's secrets, or with a write token that can move the pull request's branch or another branch | The push runs them before any merge. Today they run only after the owner merges and pushes | Same as today: the owner's push | Same as today |
| A3 | The tip's history carries the owner's own unpushed commits, so the push publishes them | Possible unless emu refuses it (section 6.4) | The owner's command pushes them | Possible unless refused |
| A4 | Body text acted on by GitHub or bots: closing keywords (`Fixes #12`), mentions, links, hidden HTML comments, bidi text, commands a bot reads | Possible unless emu fences the text (section 6.6) | Same, through the body file emu writes | Same |
| A5 | Body text interpolated into a workflow's shell by the repository's own CI (`github.event.pull_request.body`) | Possible whatever the rendering; only leaving the note out prevents it (decision 7.5) | Same | Same |
| A6 | Host data the session was sent (a start prompt, `send` text, R10) copied into the note, then published in the body | gitleaks scan of the body, and the window shows the body in full (section 6.6) | Not scanned unless emu writes the file | As option 1 |
| A7 | The branch moves on the remote after the confirmation (another push, or a workflow with a write token), so the owner merges commits nobody reviewed | Possible; emu prints the merge command pinned to the confirmed head (section 6.8) | Same | Same |
| A8 | Text that pushes the owner to confirm quickly ("CI will catch it") | The window is the same gate as today; CI is a second gate, never the first | No window; only the owner's own review | The window |
| A9 | The host agent alters the command it shows the owner (another commit, another remote) | Not reachable: `emu land --pr` takes no remote, repo or commit | Reachable: the push is a raw `git push` the owner pastes | `emu land --pr` is fixed; the push command it prints comes from emu, on the owner's terminal |
| A10 | Pre-push hooks that call scripts the branch changed | emu pushes with hooks off, so they do not run | The owner's push runs them, on agent-written code | Same as option 2 |
| A11 | Repeated requests, so confirmations become a reflex | As today (D-157's reason); each window names the remote it publishes to | n/a | As option 1 |

A2 is the largest new exposure. Today an agent-written workflow file also runs in CI, but only after the owner has
merged the branch locally and chosen to push. A pull-request landing runs it earlier, and invites a lighter review
because CI follows. Section 6.5 and decision 7.3 address it.

### 3.4 Out of scope

As in design-host-tasks 2.2: a host agent hostile from the start, and any other process running as the owner. Such a
process can rewrite `.git/config` (and so where a remote points), the policy file, or emu itself. The repository's
own CI configuration on the base branch (for example a workflow that checks out a pull request's head with secrets)
is the owner's, and emu cannot see or fix it.

## 4. Options

### 4.1 Option 1: `emu land --pr` pushes and opens the pull request after the confirmation

**End to end.**

1. The host agent calls `task_land_request`. When the repo's policy enables pull-request landing (section 6.1), the
   result carries a second owner step: `emu land --pr --task NAME --branch B REPO`.
2. The owner runs it. emu fetches the base branch from the policy's remote, works out what the push would add to the
   remote, refuses the cases of sections 6.4 and 6.5, renders the body, scans it, and builds an
   `emu-land-confirm/3` document with a `publish` block.
3. emu-confirm shows, in its own words: "Push commit X to `<remote>` as branch `emu/...` and open a pull request on
   `<owner/name>` into `<base>`". It shows every commit the push adds, the diff stat against the remote base, every
   flag list, and the body exactly as it will be posted. The authentication reason names the commit and the
   repository.
4. Under the import lock emu checks again that the tip and the remote base are what the window showed, journals the
   step, and pushes the commit by object name with hooks off and no force.
5. It runs the host's `gh pr create -R <owner/name> --head emu/... --base <base> --body-file -`, checks that the pull
   request's head is the confirmed commit, records the URL, and prints the pinned merge command for the owner.
6. CI runs. The owner reads the pull request and merges on GitHub. After the owner's next `git fetch`, the branch
   state reads `pushed` through the existing check (D-158).

**Security.** Gives the push the same gate as a local landing (R6), with emu choosing every name and value that
reaches git and `gh`. The push runs with hooks off, so no agent-written hook script runs on the host. It needs a
recorded amendment of D-045 and D-128: emu pushes, though only to an emu-named branch of an owner-named remote, and
only from `emu land`. The host tree is not touched, so an accepted `AGENTS.md` is not in the host tree until the owner
merges and pulls (compare D-125's consequence).

**Cost.** Section 8: about 1,900 lines of code and 800 of tests, across Go and Swift, roughly 6 to 8 working days.

**Rules out later.** Nothing that options 2 and 3 allow; a repo that never enables it keeps today's flow.

### 4.2 Option 2: `task_land_request` returns a push and `gh pr create` command; emu pushes nothing

**End to end.** `task_land_request` returns, besides `emu land ...`, two commands with emu's values only: `git push
<remote> <commit>:refs/heads/emu/<task>/<sha12>` and `gh pr create -R <owner/name> --base <base> --head <that branch>
--title <emu's title> --body-file <path>`, with the body written by emu under `$EMU_STATE`. The owner runs them.

**Security.** D-045 and D-128 stand unchanged. But there is no emu-controlled confirmation in front of the push: the
owner's review is whatever the owner does before pasting. The command reaches the owner through the host agent,
which can alter it (A9). The owner's push runs the pre-push hook on agent-written code (A10), as today.

**Cost.** Small: about 400 lines (taskctl, a body renderer shared with option 1, docs). No Swift change.

**Rules out later.** Nothing, but it does not meet the acceptance as written ("without the confirmation nothing is
pushed" holds only in the sense that nothing is pushed until the owner pushes).

### 4.3 Option 3: `emu land --pr` confirms, then hands the push to the owner

**End to end.** As option 1 up to the confirmation. Then emu creates a local ref `refs/emu-pr/<slug>/<sha12>` at the
confirmed commit, writes the body file, records the request, and prints the two commands of option 2 pointing at
them. The owner runs them at a terminal.

**Security.** D-045 and D-128 stand literally. The confirmation exists, but nothing ties the owner's later `git push`
to it: the owner may push anything. The pre-push hook runs on agent-written code (A10). It does not end the delegated
flow for a host agent under the profile: the owner must still run two commands per task.

**Cost.** About 2,000 lines with tests: most of option 1's planning and Swift work, without the push, the `gh` step
and their journal steps.

**Rules out later.** Nothing; it can grow into option 1 by adding the push.

### 4.4 Comparison

| | Option 1 | Option 2 | Option 3 |
| --- | --- | --- | --- |
| emu-controlled confirmation before publishing | yes | no | yes, not binding the push |
| Manual steps per task after the request | one `emu land --pr` | two commands | `emu land --pr` and two commands |
| Agent-written hook scripts run on the host at push | no | yes (as today) | yes (as today) |
| D-045 / D-128 | amended | unchanged | unchanged |
| Works for a host agent under the profile | yes | yes, with owner commands | yes, with owner commands |
| Size, with tests | about 2,700 lines | about 400 lines | about 2,000 lines |

## 5. Recommendation

Option 1, with the safeguards of section 6. It is the only option where the action that publishes is the action the
owner confirmed in a window no other process can answer, and it runs no agent-written hook on the host. Options 2
and 3 keep the letter of D-128 but leave the push unbound to any review, which is the property D-149 was built for.

Best long-term: option 1. Option 2 is a fallback only if the owner declines to amend D-045 and D-128.

## 6. The recommended design in detail

### 6.1 Enabling it: host policy only

Two new repo-only keys in the host policy file, in the repo's `[repo]` table. They are never read from the repo.

```toml
pr_remote = "origin"          # the git remote emu pushes to; must exist in the host repo's .git/config
pr_repo   = "owner/name"      # the GitHub repository the pull request is opened on (ghctx.ParseRepo)
```

- With both unset, `emu land --pr` refuses and names the policy file, as `--issue` does without `issues_repo`
  (`internal/emu/ghcontext.go`). `task_land_request` then returns only the local owner step.
- `pr_repo` is separate from `issues_repo`: the tracker may be another repository.
- emu checks that the remote's configured URL (`git config --get remote.<name>.url`, not `git remote get-url`)
  names `pr_repo` on the policy's `gh_host`, in the https or ssh form. A remote that names another repository
  refuses. `pushurl`, when set, must name the same.
- A caller cannot set or widen either key (R3). `task_land_request` takes no new argument.

### 6.2 What is pushed, and under which name

- The source is the confirmed commit's full object name; the destination is `refs/heads/emu/<task>/<sha12>`, or
  `refs/heads/emu/land/<sha12>` for the repo's own workspace. `<task>` is the validated task name
  (`repo.ParseTaskName`). The session's branch name never appears in a ref, a title or an argument.
- The base is the checked-out branch's upstream on `pr_remote` (`branch.<name>.merge`). A checked-out branch with no
  upstream there refuses. The base is a host value, checked as a branch name, and shown in the window.
- The title is emu's: `emu: <task> <sha12>` (or `emu: land <sha12>`). The owner can edit it on GitHub. The
  commit's subject is in the body, fenced.

### 6.3 The push

```text
git -c core.hooksPath=/dev/null -c core.fsmonitor=false push --no-verify --porcelain \
    --recurse-submodules=no --no-follow-tags <pr_remote> <commit>:refs/heads/emu/<task>/<sha12>
```

Checked here with git 2.47.3 against a local bare repository:

- with `core.hooksPath=/dev/null` a failing `pre-push` hook does not run; without it, the push fails on the hook;
- pushing another commit to an existing name without force is refused (non-fast-forward);
- pushing the same commit again reports the ref up to date, so a rerun after a kill is safe;
- `git remote get-url` applies `url.<base>.insteadOf`, and `git config --get remote.<name>.url` does not. Section 6.1
  checks the configured value. A test can point an https URL at a local bare repository with `insteadOf` (section
  8.3).

It never force-pushes, never pushes the base or any branch the owner works on, and never deletes a remote branch.
The push uses the owner's git credential helper or ssh agent, from the owner's own environment, at the terminal where
the owner runs `emu land`. `emu host serve` never pushes: it only returns the owner step.

The repository's pre-push hook does not run. That is deliberate (decision 7.4): it would run scripts the branch may
have changed, on the host, with the owner's credentials. CI is the gate that replaces it for a pull-request landing.
An owner who wants the local gate lands locally and pushes as today.

Git LFS objects are uploaded by git-lfs's pre-push hook, which does not run. A landing whose commits add LFS pointer
files refuses `--pr` in this version and names the local landing; section 7.8 asks whether to run `git lfs push`
instead.

### 6.4 Only the reviewed commits

- Before planning, emu fetches the base alone: `git fetch --no-tags <pr_remote> refs/heads/<base>`, with hooks off.
- "What the push adds" is `git rev-list <commit> --not --remotes=<pr_remote>`. Every commit in it must be one the
  task's session made: reachable from the imported ref and not from any host branch. A commit the host holds on a
  local branch but the remote does not (A3) refuses the landing with the commit names: the owner pushes the base
  first, or lands locally.
- The window lists exactly those commits, and the diff stat is from the merge base with `<pr_remote>/<base>` to the
  commit.
- Under the lock, after the window, emu checks again that the imported tip is the confirmed commit and that the
  remote-tracking base is where the window saw it. Either moving refuses, as D-149 does for a moved tip.
- After `gh pr create`, emu reads `gh pr view -R <pr_repo> <number> --json headRefOid,baseRefName,url` and checks the
  head is the confirmed commit and the base is the shown one. A mismatch is reported as an error with the URL; emu
  does not close or change the pull request.

### 6.5 CI configuration in the branch

A commit that changes a path matching the CI rule refuses `--pr` unless the repo-only policy key
`pr_allow_ci_changes = true` is set (decision 7.3). The rule is a new path list, `ci_config`, separate from "review
before building" (`importer.go`, the `riskReview` rule that already covers `.github/`): `^\.github/workflows/`,
`^\.github/actions/` and the paths of a repo-only `ci_paths` key for other CI systems.

When allowed, the window shows the list under its own emu-written title, "Runs in CI with the repository's secrets
when pushed", above the other lists. The body repeats it.

The refusal names the local landing, which keeps today's order: the owner merges, reviews the workflow change in the
host tree, and pushes.

### 6.6 The pull request body

Rendered by emu, passed to `gh` on stdin (`--body-file -`), at most 64 KiB, and shown in full in the window as it
will be posted. Its parts:

1. emu's own words: the task, the confirmed commit (full name), the base, when and how it was confirmed
   (`touch_id` or `password`), and that verify is a flag, never an approval (D-130).
2. The verify state in emu's words (`passed`, `flagged`, `not run`, from `importer.VerifyDoc`), and the base
   comparison counts when `verify_report` is set (D-148).
3. Each flag list's title in emu's words with its count; its entries (paths, the session's text) inside a fenced
   block.
4. The secret scan's state and finding count, never a finding's text.
5. Under a heading "Untrusted: written by the session", fenced: the branch name, the commit subjects, and, if decision
   7.5 says so, the handoff note.

Fencing: every block of session text is opened with a fence of tildes one longer than the longest tilde run in it,
after the sanitizer of D-141 (controls dropped, invisible and bidi characters as `<U+XXXX>`). Inside a fenced block
GitHub renders no link, mention, image or HTML, and does not act on closing keywords [INFERENCE; section 9].

The rendered body is scanned with gitleaks before the window opens, as `send` text is (D-135). A finding refuses the
landing and names the scan; nothing is posted.

Fencing does not stop A5: a workflow that interpolates the body into a shell receives the raw text whatever GitHub
renders. Only leaving session text out of the body prevents it, which is decision 7.5.

### 6.7 The confirmation document and emu-confirm

`emu-land-confirm/3` adds to `importer.Confirmation`:

- `target`: `local` or `pr`. With `local` the document means what `/2` means.
- `publish` (with `pr` only): `remote` (name, checked), `url` (host config, shown escaped), `repo` (checked as
  owner/name), `host` (checked as `ghctx.ParseHost` does), `base` (checked as a branch name), `head` (checked:
  `emu/` plus a task name or `land`, `/`, 12 hex digits matching the commit), `body` (untrusted, shown in full) and
  `body_sha256`.

emu-confirm refuses `pr` with `apply`, a `head` that does not match its commit, or a missing field. Its window opens
with the publishing sentence of section 4.1, in its own words, and its authentication reason becomes
`push commit <sha12> and open a pull request on <owner/name>` (both values checked). The answer adds `target` and
`body_sha256`; emu publishes only when both match what it sent, as it already checks the commit list (D-157).

### 6.8 Journal, rerun and record

- A pull-request landing has its own journal beside the land journal (`$EMU_STATE/land/<hash>.pr.json`, 0600, written
  with `config.WriteAtomic`), with steps `started`, `pushed`, `opened`. It holds the commit, the remote, the repo,
  the head and base names, the body digest, and the URL once known. It is validated on read as D-150's amendment
  validates the land journal.
- A rerun after `started` or `pushed` repeats the push (a no-op when the ref already holds the commit) and, before
  creating, asks `gh pr list -R <pr_repo> --head <head> --state all --json number,url,headRefOid`. An existing pull
  request for that head is recorded, not created again, as D-176 avoids a second issue.
- `--abort` drops the journal and prints the remote branch and any pull request it knows of. It changes nothing on
  the remote: removing a published branch is the owner's step.
- The record line is `NoteTaskLand` with mode `pr`, plus the URL. `emu log` shows it.
- The final output prints the URL and the owner's merge command pinned to the confirmed head:
  `gh pr merge <number> -R <pr_repo> --match-head-commit <commit>` [INFERENCE: the flag exists in current `gh`; section
  9]. This addresses A7 for an owner who merges that way; one who merges in the browser is told to check the head.

### 6.9 Branch state

A new state, `proposed`, between `reviewed` (or `imported`) and `pushed`: emu's own pull-request record names the
tip. It comes from emu's records only (R5), never from GitHub. `allowed_actions` offers nothing new for it; a local
`land` stays offered, since the owner may close the pull request and land locally. Once the owner has merged on
GitHub and fetched, `importer.StatePushed` applies as today: the upstream holds the tip, or merging it would change
nothing, which covers a squash merge (D-158).

### 6.10 A series

`emu land --pr` with several `--branch` opens one pull request per landing, each based on the remote base alone,
behind one confirmation that lists them all (decision 7.6). The first failure stops the series, as D-157 says. A
combined pull request would need emu to make and push merge commits of its own, under the owner's identity; that is
left out.

### 6.11 Tokens

The push uses git's credentials; `gh` needs pull-request write access on `pr_repo`. The `WideScopes` warning stays as
it is for issue context. The reference gains the narrow token for this: a fine-grained token limited to `pr_repo`
with Pull requests write and Contents read, and the advice to make the Actions token read-only by default and to
protect `emu/**` branches with a ruleset that lets only the owner push [INFERENCE on GitHub's settings].

## 7. Owner decisions

Each with a recommendation. ★ marks the best long-term option where it differs from or confirms the recommendation.

1. **Which option.** 1, 2 or 3 (section 4). Recommended: option 1. ★ Option 1.
2. **Amend D-045 and D-128.** Proposed text: "emu pushes only from `emu land --pr`, after emu-confirm, to a branch
   `emu/...` it names, of the remote that host policy names, by object name, with hooks off and without force. It
   never pushes the base or any branch the owner works on, and has no `emu push` command." D-045's rejection of `emu
   push` and of a token in the session stand. Recommended: yes, with this text. ★ Same.
3. **CI configuration in a pull-request landing** (A2). (a) refuse unless `pr_allow_ci_changes`; (b) flag only;
   (c) refuse always. Recommended: (a). ★ (a), with `ci_paths` for systems other than GitHub Actions.
4. **The pre-push hook.** (a) never run it on a pull-request push; (b) run the owner's pre-push hook. Recommended:
   (a): (b) runs agent-written scripts on the host with the owner's credentials, which `emu land` avoids today.
   ★ (a).
5. **The handoff note in the body** (A4 to A6). (a) include it, fenced, sanitized, scanned and shown in the window;
   (b) leave it out and put only emu's words, the flags and the commit subjects in the body; (c) a policy key choosing
   per repo. Recommended: (c), default (b), because only leaving the note out closes A5, and a repo's workflows
   decide whether A5 applies. ★ (c).
6. **A series.** (a) one pull request per landing; (b) also one combined pull request. Recommended: (a) now. ★ (a); a
   combined one needs emu-made merge commits pushed under the owner's name, which is a further amendment.
7. **The owner's unpushed commits in the tip's history** (A3). (a) refuse; (b) show and publish them. Recommended:
   (a). ★ (a).
8. **Git LFS.** (a) refuse `--pr` when the commits add LFS pointers; (b) run `git lfs push` for exactly those objects
   with hooks off. Recommended: (a) now. ★ (b) once the owner's live check shows it works without the hook.
9. **Push target.** (a) a branch of `pr_repo` itself; (b) also the owner's fork, with `--head owner:branch`. A fork's
   pull request gets no secrets and a read-only token [INFERENCE], which closes most of A2, but a person cannot fork
   their own repository into their own account [INFERENCE]. Recommended: (a) now; a fork needs a key naming the
   fork's repository, since 6.1 refuses a remote that names another one. ★ (b) as an option for repos with secrets in
   CI.
10. **Which owner step `task_land_request` returns.** (a) both, `owner_step` (local) and `owner_step_pr`, when
    policy enables it; (b) only the policy's preferred one. Recommended: (a); the window states which action the owner
    confirms. ★ (a).

## 8. Implementation plan (option 1)

### 8.1 Code

| File | Change | Lines (about) |
| --- | --- | --- |
| `internal/importer/land.go` | `--pr` in `ParseLand`; usage errors with `--apply` and `--abort`; `Confirmation` `/3` with `Target` and `Publish`; `Confirmed` gains `Target`, `BodySHA256` | 150 |
| `internal/importer/land_pr.go` (new) | plan: fetch the base, compute what the push adds, refuse host commits, CI paths and LFS pointers, diff stat against the remote base, the head name | 450 |
| `internal/importer/pr_body.go` (new) | body rendering, fencing, sanitizing, size cap | 200 |
| `internal/importer/land_journal.go` | the pull-request journal kind, its steps and validation | 200 |
| `internal/importer/state.go` | `StateProposed` from emu's pull-request record | 60 |
| `internal/ghctx/pr.go` (new) | `CreatePR`, `FindPR`, `ViewPR` through `Runner`, `-R`, body on stdin, URL and head checks | 180 |
| `internal/emu/land.go` | route `--pr`; push under the lock; gitleaks on the body; record; output | 200 |
| `internal/policy` | `pr_remote`, `pr_repo`, `pr_allow_ci_changes`, `ci_paths`, `pr_body_note` (repo-only); `emu policy show` | 120 |
| `internal/workspace/taskrecord.go` | `LandPR` mode, URL field | 30 |
| `internal/taskctl/tools.go` | `owner_step_pr` in `landDoc` when policy enables it | 40 |
| `vm/Sources/EmuConfirmCore/Confirmation.swift`, `vm/Sources/emu-confirm` | `/3`: `target`, `publish`, checks, wording, reason, answer | 250 |

### 8.2 Tests

All with a local bare repository as the remote and no network:

- `internal/emu/land_test.go`, end to end, with `fakeConfirmer` and a stub `gh` script first on `PATH` that records
  its arguments and stdin and prints a pull request URL:
  - confirmed: the bare remote holds `refs/heads/emu/<task>/<sha12>` at the confirmed commit and no other new ref;
    `gh pr create` got `-R pr_repo`, the base, the head and the rendered body; the record line carries mode `pr`;
  - declined, or the helper missing: the bare remote has no new ref and `gh` was never called;
  - the tip moved after the window, or the remote base moved: nothing pushed;
  - the push succeeds and `gh` fails, then a rerun: one pull request, found by `gh pr list`, not two;
  - a series where the second landing refuses: the first pull request exists, the second branch is not pushed.
- `internal/importer`: the plan refuses a host-only commit in the tip's history, a CI path without the key, an LFS
  pointer, a remote URL naming another repository, a checked-out branch with no upstream on the remote; the body's
  fence is longer than any tilde run in the note; a session branch named `-f` or `x:refs/heads/main` never reaches
  an argument; the journal resumes from each step.
- `internal/ghctx`: argument lists, a returned URL for another repository refused, a head mismatch reported.
- `vm/Tests/EmuConfirmCoreTests`: `/3` documents accepted and refused as section 6.7 says; the reason holds only
  checked values.
- `internal/taskctl`: `owner_step_pr` present only with the policy keys.
- The test uses an https remote URL rewritten to the bare repository by `insteadOf` in the test repo's config, so the
  URL check of 6.1 runs as it would against GitHub.

No session credential is used by construction: `emu land` runs in the owner's process on the host, and reads from the
session only the handoff note, through the existing helper of D-141. The stub `gh` records its environment, and the
end-to-end test checks it is the test process's own (with `ghEnv`'s pins), holding no variable from the task's
workspace or HOME.

### 8.3 Documentation and decisions

- DECISIONS.md: one entry for the pull-request landing (option 1 with decisions 7.3 to 7.10), an `Amended` note on
  D-045 and on D-128 with decision 7.2's text, one entry for `emu-land-confirm/3`; the topics index.
- docs/concepts.md: "From session to push", "Landing", "GitHub access" and "What an injected host agent can still do"
  (a pull-request landing publishes; A2 and A7).
- docs/reference.md: "Landing a commit" (`--pr`), the policy keys, the token advice of 6.11.
- docs/design-host-tasks.md: section 10.2 points here; section 14 marks the item done.
- `internal/hostprofile/host-agent-guide.md`: point 3 ("emu never pushes") changes to say the owner may land as a pull
  request through the owner step, and that the agent never pushes.
- The session guide (`internal/guide`) is unchanged: a session still has no remote and no push.

### 8.4 Size and order

About 1,900 lines of code and 800 of tests, roughly 6 to 8 working days, in three pieces that each pass `just check`:

1. policy keys, the plan and the body (no push), with `/3` in Go and Swift and the window: about 3 days;
2. the push, `gh`, the journal and the record: about 2 to 3 days;
3. branch state, taskctl, docs and decision entries: about 1 to 2 days.

## 9. Not verified here, for the owner's live check

- Whether GitHub acts on closing keywords and mentions inside a fenced block of a pull request body.
- What a workflow run for a same-repository branch receives (secrets, token permissions), and what a fork's receives.
- Whether a person can fork their own repository into their own account.
- That `gh pr merge --match-head-commit` exists in the owner's `gh` and refuses a moved head.
- That `gh pr create` refuses a second pull request for the same head, and what `gh pr list --head` returns for it.
- That emu-confirm's `/3` window opens and authenticates as `/2` does (the same check as #273).
