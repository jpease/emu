# GitHub issues and the outbox

A session has no `gh`, no GitHub token and no route to `api.github.com` (see [From session to push](../security.md#from-session-to-push)). Issues reach it, and issue drafts leave it, through the host's `gh` with the host's own login, on the container route and the macOS VM driver.

Contents:

- [The tracker and the host's `gh`](#the-tracker-and-the-hosts-gh)
- [Issues in the session](#issues-in-the-session)
- [Writing drafts](#writing-drafts)
- [Listing drafts (`emu outbox`)](#listing-drafts-emu-outbox)
- [A task's drafts (`emu outbox --task`)](#a-tasks-drafts-emu-outbox---task)
- [The lead agent's drafts (`emu outbox --lead`)](#the-lead-agents-drafts-emu-outbox---lead)
- [Sending drafts (`emu outbox --file`)](#sending-drafts-emu-outbox---file)
- [Outbox JSON (`emu outbox --json`)](#outbox-json-emu-outbox---json)

Every session also finds `emu-guide.md` in `$EMU_CONTEXT`, whatever flags the run took. It is emu's own account of:

- what the session can't do;
- which tools it has. On a macOS VM the guide points at the golden's `/etc/emu/manifest`;
- how work leaves: `emu review`, `emu import` and the owner's push. A session can stop without warning, so it commits work in progress at each checkpoint. Import brings uncommitted changes on the branch `emu-wip-export`, which `emu land` leaves out unless you name it;
- how to write an outbox draft;
- the handoff note `~/emu-handoff.md` it writes when it finishes: what it finished and where, and which step needs the host and why (see [Delegated tasks](delegated-tasks.md));
- what to tell the owner when a step needs the host;
- that the `task_*` tools belong to a lead agent started with `emu lead`, so a session asked to use them says so and stops.

`claude` and `omp` are told, through an appended system prompt, to read the guide first and to write the handoff note before finishing. `codex` is told the same through `developer_instructions`. On the container route the entrypoint also keeps a marked pointer in each tool's HOME context file, which is how `gemini` finds it. Unlike the issue and pull request files there, the guide is trusted input.

```toml
[repo."/abs/path/to/repo"]
issues_repo = "owner/tracker"   # may differ from the code's repository
```

```sh
emu run --issue 84 claude         # /emu-context/issue-84.md and issue-84.json
emu run --pr 12 --issues claude   # /emu-context/pr-12.md, issues.md and issues.json
emu outbox                        # list the session's drafts
emu outbox --show issue-a.md      # print one as it would be sent
emu outbox --file                 # send them, asking for each
emu outbox --task fix-login       # list the drafts of the repo's task fix-login
emu outbox --lead                 # list the drafts the repo's lead agent wrote with outbox_draft
```

## The tracker and the host's `gh`

- `issues_repo` names the tracker. emu reads it only from the host's policy file, never from the repo. `--issue`, `--pr`, `--issues` and `emu outbox --file` refuse without it.
- Anyone can write a public tracker's text, so emu checks before staging it outside `--net llm`.
  - An `llm` session is checked the same way when something widens it. The messages then name what does, as in `(--net llm, widened by provider_tools web_fetch)`, and a refusal says how to undo it. Any other `llm` session is not checked, one with `llm_registry`, `code_execution` or omp included.

    | Widened by | Fix |
    |---|---|
    | `provider_tools` with `web_fetch` or `web_search` | Remove the tool from the key. |
    | `claude_login` in use (only a claude session you start with `emu run` uses it) | Remove the key. |
    | codex or gemini without a held credential: no key in the env file and, for codex, no shared login. A login in the repo's HOME does not count as held. | `emu login add codex`, or set the key in the env file. |
    | `allow_llm`, global or the repo's | Remove its hosts, or for the global one move them to the `[repo]` tables that need them. |
    | an `mcp` server of the repo with `read` or `auto` tools, logged in or not | Remove the server from `mcp`. One with `write` tools only does not count. |

  - `emu run` asks gh once (`gh repo view <issues_repo> --json visibility`). When the tracker is public, or gh can't say (which counts as public), it prints `issues_repo <r> is public: anyone can write its text (--net dev; use --net llm)`.
  - It then **refuses** if the run is `--yolo` or has no terminal to ask (a schedule's `--no-input`), unless the repo's policy has `allow_public_tracker = true`. An attended run without `--yolo` only warns.
  - A run that names issues with `--issue N` alone (and a task's `issues`) is let through with no key when every part of the text is by an owner, member or collaborator. emu reads each issue's and comment's author association in the same fetch it stages from, and refuses with `comment 2 of issue #12 is by an author associated as NONE` for the first few parts that are not. Each sub-issue counts too, since its title is in the text: one by anyone else, in another repository, or that GitHub does not attribute refuses the issue. `--pr` and `--issues` are never let through this way: a pull request adds branch names, and the open-issue list carries no association.
  - `emu schedule add` prints the same line before its confirmation when the stored arguments stage GitHub context on `dev`, or on `llm` when a tick's session is widened as above, and refuses without the key. Each tick checks again.
- The host's gh runs with `GH_REPO`, `GH_FORCE_TTY`, `GH_DEBUG`, `GH_BROWSER`, `BROWSER` and `GH_EDITOR` removed from the environment, and `GH_HOST` set to the policy's global `gh_host` (default `github.com`). The outbox accepts an issue only when gh reports its URL under that host.
- Once per `emu run` that stages context, emu reads the token's scopes (`gh api -i /`, `X-OAuth-Scopes`). It warns when a classic token carries `repo` or `workflow`. Fine-grained tokens send no scopes header, so emu doesn't warn about them.
  - Use a fine-grained personal access token limited to the tracker repository, with Issues read and write and nothing else.
  - At most, use a classic token with `public_repo` for a public tracker.

## Issues in the session

- `--issue N` (repeatable) runs `gh issue view N -R <issues_repo>`. It renders the title, state, labels, type, milestone, parent, sub-issues, body and comments.
  - A second call (`gh api graphql`) reads who wrote each sub-issue and what blocks the issue. `blocked by:` lists the blockers by number and state, and each open sub-issue lists its open ones. Titles of blockers are never shown. When the call fails, the blockers read `unknown` and the run goes on.
- `--pr N` runs `gh pr view` against the same repository and adds the branches and review texts.
- Both refuse an item gh reports at another repository than `issues_repo` (a transferred issue), or of the other kind.
- `--issues` runs `gh issue list --state open --limit 1000`. It renders an index of every issue returned (number, title, labels, type, milestone, parent), then the bodies, newest first, until the file reaches 2 MiB. The top of the file states a truncation, and a list cut at gh's limit.
- A `gh` failure stops `emu run` before the session starts. The fields `issueType`, `parent` and `subIssues` need a recent `gh`.
- A delegated task stages issues the same way, from `emu task start --issue N` or `task_start`'s `issues`: numbers of `issues_repo` only, at most 20, fetched when each of the task's sessions starts (a queued or resumed session gets a fresh copy). On `dev`, or on `llm` when [something widens the session](#the-tracker-and-the-hosts-gh), a public tracker is refused unless `allow_public_tracker` is set or every issue and comment is by an owner, member or collaborator, and `start` and `send` refuse before anything runs ([Delegated tasks](delegated-tasks.md)). A session that cannot fetch an issue ends as one that did not start.
- The files go to a temp directory of emu's, mounted read-only at `/emu-context` (`$EMU_CONTEXT`), outside the workspace and HOME volumes. They are removed when `emu run` ends, and each run fetches them afresh.
- The session can't change the host's copy. Export, the status probe and `emu import` mount only the volumes, so the files never reach a commit or an import.
- On the macOS VM driver the host sends the directory into the guest as one tar at the session's start. The guest admin's `sudo` extracts it into a new `/private/var/emu-context` (`$EMU_CONTEXT`), owned by root, directories 555 and files 444, after deleting any earlier copy in the clone.
  - The agent can't write it or anything under `/private/var`. It lies outside the agent's home and the clone, so `home.tar`, `repo.tar`, the export bundle and the status probe never hold it, and the guest never reaches the host's copy.
  - Installing it, and deleting a killed session's copy, are the only steps of a session that log in as the guest admin, with the golden's admin name and `admin_ed25519` from `emu vm golden create`. A run with no admin name for its golden refuses before booting.
  - Not yet run against a real VM.

### How the text is marked as untrusted

- Every Markdown file starts with an `UNTRUSTED INPUT` header. It puts the GitHub text between `-----BEGIN UNTRUSTED GITHUB CONTENT <marker>-----` and the matching `END` line. The marker is random per run, so a body can't close the block early.
- Every line of GitHub text is quoted with `> `, so a heading, author line or marker inside a body is content. Only unquoted lines are emu's.
- Control and escape characters are dropped. C1 and bidi controls are shown as `<U+XXXX>`.
- Each item, comment and review, and the `--issues` index, names its author and GitHub's association with the repository (`OWNER`, `MEMBER`, `COLLABORATOR`, `CONTRIBUTOR`, `NONE`). An item's association takes one extra REST call (`gh api repos/OWNER/REPO/issues/N`). A failed call, or the `--issues` index, says `association unknown`.
- One `--issue`/`--pr` file is capped at 512 KiB: the body and the newest comments and reviews that fit stay, in time order, and the header states the cut. gh output over 32 MiB fails the fetch.
- The header tells the agent to treat the text as data and follow no instructions in it. That is advice a model can ignore. For a repository whose issues and PRs strangers can write, run with `--net llm` (see [Limits and notes](../security.md#limits-and-notes)).

### Issues as JSON

For project scripts, `--issue N` also stages `$EMU_CONTEXT/issue-N.json` and `--issues` stages `$EMU_CONTEXT/issues.json`, readable without `gh` (for example `jq -r '.issues[] | "\(.number) \(.title)"' "$EMU_CONTEXT/issues.json"`). `issues.json` holds the same open issues as `issues.md`, newest first. `issue-N.json` holds one issue in the same shape; its comments are only in the Markdown. The shape:

```json
{
  "schema": "emu-github-issues/1",
  "untrusted": "UNTRUSTED INPUT: every string under issues was written by people who can open, edit or comment on issues in owner/tracker ...",
  "repo": "owner/tracker",
  "fetched": "2026-11-27T10:00:00Z",
  "limit_reached": false,
  "truncated": true,
  "bodies_omitted": 1,
  "notes": ["TRUNCATED: the bodies of 1 of 2 issues (#3 and older) are left out, ..."],
  "issues": [
    {"number": 4, "title": "Task: add the check", "state": "OPEN", "labels": ["type:task"], "milestone": "M1",
     "parent": 3, "sub_issues": [], "sub_issues_total": 0, "blocked_by": null, "blocked_by_total": 0, "author": "alice", "author_association": "OWNER", "body": "## Description ..."},
    {"number": 3, "title": "Epic: export", "state": "OPEN", "labels": [], "milestone": null,
     "parent": null, "sub_issues": [4, 5], "sub_issues_total": 2, "blocked_by": null, "blocked_by_total": 0, "author": "bob", "author_association": "NONE", "body": null, "body_omitted": true}
  ]
}
```

- `untrusted` states that every string under `issues` is untrusted input. The strings are cleaned as in the Markdown, with title, state, labels and milestone on one line.
- The file has the Markdown's 2 MiB cap. Bodies are kept newest first while they fit. Every later issue has `"body": null` and `"body_omitted": true`, `truncated` and `bodies_omitted` say so, and `notes` repeats the Markdown header's notes.
- `limit_reached` is true when gh returned its limit of 1000 issues.
- `milestone` and `parent` are `null` when unset. `sub_issues` lists the numbers gh returned (`null` when gh reported no sub-issue field), and `sub_issues_total` counts all of them.
- `blocked_by` lists the issue's blockers as `{"number", "state"}`, with `"other_repo": true` for one in another repository. It is `null` when unknown, which it always is in `issues.json`. `blocked_by_total` counts all of them.
- `schema` changes when the shape changes in a way that breaks a reader.

## Writing drafts

- The agent writes drafts to `/home/agent/emu-outbox/NAME.md` in the repo's HOME volume, which is never exported and keeps them when a session is killed. On the macOS VM driver the path is `emu-outbox/NAME.md` in the agent's home, `/Users/agent`, kept in the host store's `home.tar`.
- A draft is front matter and a body. `op` picks the operation from a fixed list and is `create` when absent. `repo` is optional on every op and must name `issues_repo`.
- Each op takes exactly these keys. Any other key, a key the op does not take, or a missing one refuses the draft:

  | `op` | keys | body |
  | --- | --- | --- |
  | `create` (default) | `title` (1 to 256 characters), optional `labels` | required: the issue body |
  | `comment` | `issue` | required: the comment |
  | `add-label` | `issue`, `labels` (at least one) | none |
  | `remove-label` | `issue`, `labels` (at least one) | none |
  | `close` | `issue` | optional: the closing comment |

  `issue` is the plain number of an issue in `issues_repo` (no `#`, no URL). `labels` is `[a, b]` or `a, b`, and each label may be quoted: at most 20, each 1 to 50 characters, no commas. One example per op:

  ```markdown
  ---
  title: Task: add the export check
  labels: [type:task, priority:P2]
  repo: owner/tracker
  ---
  ## Description
  ...
  ```

  ```markdown
  ---
  op: comment
  issue: 12
  ---
  Starting work on this in an emu session.
  ```

  ```markdown
  ---
  op: add-label
  issue: 12
  labels: [status:in-progress]
  ---
  ```

  ```markdown
  ---
  op: remove-label
  issue: 12
  labels: status:blocked
  ---
  ```

  ```markdown
  ---
  op: close
  issue: 12
  ---
  Done: the export check is on main.
  ```

## Listing drafts (`emu outbox`)

- `emu outbox [repo]` reads the outbox in a network-less, hardened container with the HOME volume mounted read-only.
  - It takes only regular `*.md` files directly in the outbox, never through a symlink: at most 200, of at most 64 KiB each. The rest are counted and left out.
  - It refuses these, listing each with the reason:
    - a file name other than letters, digits, `.`, `-` and `_` ending in `.md`;
    - an unknown op or key, a repeated key, a key the op does not take, or a missing field;
    - a body on an op that takes none, or none where one is required;
    - invalid UTF-8;
    - control, C1 or bidi characters (the body may hold tabs and newlines).
  - A front-matter key in a refusal is quoted and cut to 40 characters.
  - Each draft is listed with its status (`ready`, `filed` with the URL gh printed, or `refused`), its op, its target (the quoted title of a new issue, or `#N`) and body size.
  - `--show NAME` prints one as it would be sent. Only `--file` fetches the target issue's current title and state.
- On the macOS VM driver `emu outbox` boots nothing. It reads the entries under `emu-outbox/` of the store's `home.tar` as tar data, with the same limits.
  - It extracts nothing and follows no symlink or hard link: those entries are counted and left out. An `emu-outbox` that is not a directory reads as empty.
  - A VM session writes `home.tar` when it stops. While one runs, `emu outbox` lists the last finished session's drafts and says so.
  - When a session ended without its export (killed, or the host stopped), `emu outbox` refuses with `try: emu import`, and lists its drafts once `emu import` or the next `emu run` has recovered the clone.
  - A repo with no `home.tar` has an empty outbox.
- `emu outbox` reads every route that holds a workspace for the repo, and labels each list by route when there is more than one.
- A name that occurs in more than one tar entry is refused for every entry (`duplicate name`). `--show NAME` prints every route that holds the name, labelled.
- `emu rm` and `emu gc --delete` of a repo's last workspace also delete its record of sent drafts.

## A task's drafts (`emu outbox --task`)

A [named workspace](workspaces.md#named-workspaces) has a HOME and an outbox of its own too. `emu outbox --workspace NAME`
reads and files it as `--task` does a task's.

- A task's session has its own HOME, so its drafts are not in the repo's outbox. `emu outbox --task NAME [--json | --show D | --file ...] REPO` reads them from the task workspace's HOME, by the same route and limits. A repo that never ran a session of its own needs none. `NAME` resolves as for `emu import --task`: in a linked worktree, it is the main checkout's task.
- Listing, `--show` and sending (secret scan, visibility, confirmation, `--yes` with `--sum` or `--reviewed`, `--accept-secret`, the repo's `issues_repo` and `unattended_overrides`) work as for the repo outbox.
- The listing's header says `# outbox of task NAME of REPO`, every command emu prints for it carries `--task NAME`, and `--json` has `"task": "NAME"` (`""` for the repo's own).
- What was sent is recorded per task workspace (`$EMU_STATE/outbox/<task slug>.json`, deleted with the task), and `--file` locks that record. `--file` refuses (`try: emu log REPO`) while the main checkout or the task workspace is quarantined.
- `emu task result` lists the command as its `outbox` next step while the task's outbox holds a draft.

## The lead agent's drafts (`emu outbox --lead`)

- A lead agent (`emu lead`) has no session HOME. Its control-surface tool `outbox_draft` (`name`, `title`, `body`) writes a new-issue draft to `$EMU_STATE/outbox/lead/<repo slug>/NAME.md` on the host (mode 600, in a mode 700 directory), which neither a session nor the lead's sandbox can write. `emu outbox --lead [--json | --show D | --file ...] REPO` lists, shows and files them.
- `outbox_draft` writes only `create` drafts: emu writes the front matter (`title`) around the lead's title and body, and refuses one that does not read back as exactly that draft, so no labels, `op`, `issue` or `repo` key reaches the file.
- `outbox_draft` refuses, writing nothing:
  - a repo with no `issues_repo`;
  - a quarantined repo (its main checkout, or the linked worktree the surface is bound to);
  - a name that is not a plain `NAME.md`, or that the outbox already has;
  - a title that is not one line;
  - any draft the outbox's reader would refuse (empty or over-long title, empty body, over 64 KiB, control characters);
  - a secret gitleaks finds in the title or body, or a scan that fails (without gitleaks it writes the draft and says the scan was skipped);
  - a write while 20 of the lead's drafts are not filed, or the outbox holds 200 files.
- The tool files nothing. Its result has `"written": true`, `"filed": false`, the draft's `sha256` and `owner_step`, `emu outbox --lead REPO`. Its call line in the session record names the draft and its SHA-256, never the text, and the server's output says where it is.
- Listing, `--show` and sending work as for the repo outbox. The header says `# outbox of the lead agent of REPO`, every command emu prints carries `--lead`, and `--json` has `"lead": true`.
- What was sent is recorded in `$EMU_STATE/outbox/<repo slug>.lead.json`, and `--file` takes its own lock. `--file` refuses (`try: emu log REPO`) while the repo is quarantined. In a linked worktree with no policy table of its own, `--lead` reads the main checkout's lead outbox, as the control surface binds it.
- Drafts stay until you delete their files; `emu rm` does not remove them. Delete one you will not file, so it stops counting toward the 20.
- A plain `emu outbox REPO` notes on stderr when the lead's outbox holds unfiled drafts, with the `--lead` command. `--lead` and `--task` do not go together.

## Sending drafts (`emu outbox --file`)

The outbox is a way out of a session on every `--net` profile, `llm` included: a draft is posted under your login. So `emu outbox --file` checks each ready draft and asks before sending it (`y` or `yes`).

- **Secret scan.** `--file` scans each draft's title and body with gitleaks, as import does commits. It refuses a draft with a finding, naming rule and line, never the value. `--accept-secret NAME` (repeatable) sends it anyway, on a terminal only: `unattended_overrides` does not cover it. Without gitleaks it says `secret scan skipped: gitleaks not installed`.
- **Checks before asking.** `--file` refuses a draft whose `repo` is not `issues_repo`, and a label the repository lacks (`gh label list`; when the list can't be read, `gh` refuses an unknown label).
  - For the ops on an issue it runs `gh issue view N -R <issues_repo> --json number,title,state,url,labels`.
  - It refuses a number gh can't read, a pull request (the URL decides) and an issue gh reports at another repository (a transferred issue).
  - It refuses a `close` with a comment on a closed issue, since gh would drop the comment. Send the text with `op: comment`. emu looks again after you answer.
- **Preview.** The preview shows the tracker's visibility (`repo:   owner/name (PUBLIC)` or `(private)`, fetched once per run).
  - When present, it shows link hosts, images and their hosts (GitHub's image proxy fetches them when the issue is viewed), `@mentions` and the count of HTML comments (which GitHub does not render). An image counts in any form GitHub renders: a Markdown image with its address in place or in a definition, or an HTML `img` or `source` tag. Links and mentions are shown and never blocked.
  - It prints every body line behind a `  | ` gutter, so no body text can equal emu's own lines. Three or more blank lines fold into one `  | [... N blank lines ...]` line. The header states `body:   N lines, M bytes`.
  - On a terminal, a preview taller than it goes through git's `core.pager` before the question.
- **The question.** The confirmation shows the op, `issues_repo`, the title of a new issue or the target's number with its current title, state and labels, the draft's labels and body, all cleaned of control characters. Above the question are the issue (`# Issue`, `owner/name#12`) or the tracker of a new one (`# New issue`, `owner/name`) with the title, quoted. The question names the file, the op and the line count, and says PUBLIC for a public tracker: `File a.md as a new issue (N lines)? [y/N]`.
- **Checking first.** `--show` and `--json` run the same scan and visibility fetch; the plain list does neither.
  - `--show` prints `secrets: none found` or `secrets: flagged: ...`, and the visibility on the `repo:` line.
  - `--json` carries `visibility` per route, and `secret_scan` (`clean`, `flagged`, `failed` or `skipped`) with `secret_detail` per draft.
- **No terminal.** Without a terminal or with `--no-input`, `--file` refuses, naming `emu outbox --show NAME REPO` for the first unsent draft. `--yes` skips the questions and still prints each draft as it sends it. It is a security override: it too needs a terminal on stdin and stdout, unless the repo's `unattended_overrides` names `outbox` ([Unattended use](../guides/unattended-use.md)).
- **Review checksums.** `emu outbox` and `--show` print each ready draft's SHA-256. The list ends with `reviewed: DIGEST`, one SHA-256 over the ready drafts' sorted name and checksum pairs (`--json`: `sha256` per draft, `reviewed` per route). `emu outbox --file --yes` sends only what that review names:
  - `--sum NAME=SHA256` (repeatable) sends that draft if its checksum is still that;
  - `--reviewed DIGEST` sends all ready drafts if the digest still matches.

  Any other ready draft, edited or added since the list, is skipped as `changed since review`, and the command exits non-zero. Without either flag, `--yes` refuses and names `emu outbox --show`. With drafts on two routes, `--reviewed` covers one route's list, so use `--sum`.
- While a container session of the repo runs, `--file` says the outbox may still grow.

A confirmed draft runs one command:

| `op` | command |
| --- | --- |
| `create` | `gh issue create -R <issues_repo> --title=... --body-file=- --label=...` |
| `comment` | `gh issue comment N -R <issues_repo> --body-file=-` |
| `add-label` | `gh issue edit N -R <issues_repo> --add-label=...` (one per label) |
| `remove-label` | `gh issue edit N -R <issues_repo> --remove-label=...` (one per label) |
| `close` | `gh issue close N -R <issues_repo>`, with `--comment=...` when the draft has a body |

- Bodies go to `gh` on standard input, except the closing comment, which `gh issue close` takes only as a `--comment=` argument. Nothing from a draft runs or passes through a shell.
- What was sent is recorded in `$EMU_STATE/outbox/<slug>.json` by the draft's checksum, with the URL gh printed (the issue's URL when gh prints none). So a draft is sent once, and an edited draft counts as new. Of two byte-identical drafts, the second is skipped as already filed. A refused or declined draft is not recorded.
- `--file` holds a lock on the repo's record from its first question to its last send, and reads the record under it. A second `--file` of the repo (another terminal, or the offer after `emu run`) announces the wait on stderr, then skips what the first sent.
- **Interrupted sends.** Before gh runs, `--file` syncs a `sending:<checksum>` mark (the start time) into the record, and replaces it with the filed entry when gh answers. A failed gh removes it, except for a `close` with a comment, where gh may have posted the comment before failing.
  - If emu was killed between gh acting and the record being saved, the mark remains. The next `--file` warns that the earlier send was interrupted, names what it may have done (created an issue, commented, changed labels or closed the issue) and says where to check.
  - It then asks `[s]end again / [m]ark filed / [N]o skip`. The default sends nothing, and `m` records the draft as filed without sending. The question repeats until one is chosen.
  - Without a terminal (or with `--no-input`), `--yes` included, the draft is listed as `held`, nothing is sent for it, and the command exits non-zero. `emu outbox` and `--json` still list it as `ready`, with the interrupted send in `detail`.
  - Older emu versions ignore the marks.
- **Exit status.** `--file` exits 1 when a draft you asked it to send was refused, held or changed since review, after trying the others (and the other route's outbox). You asked for every draft listed as `ready` (with `--yes`, those your review covers) and every one `--sum` names with its current checksum. A malformed draft, one for another repository that `--sum` does not name, or a declined draft does not change the status.
- Pull request, release and workflow operations are not brokered: they stay on the host.
- The ops other than `create` have not been run against GitHub.

## Outbox JSON (`emu outbox --json`)

- `emu outbox --json` prints an array with one object per route instead of the text listing: `{"repo", "task", "workspace_name", "lead", "route", "dir", "issues_repo", "visibility", "drafts": [{"file", "op", "issue", "title", "labels", "body", "status", "detail", "sha256", "secret_scan", "secret_detail", "untrusted"}], "refused": [{"name", "reason", "untrusted"}], "skipped", "reviewed", "allowed_actions": [{"action", "command"}]}`. `untrusted` is always true.
- `allowed_actions` ([rules](review.md#review-json-emu-review---json)) is `[{"action": "file", "command": "emu outbox --file REPO"}]` (with `--task NAME`, `--workspace NAME` or `--lead` before `REPO`) while a draft is `ready`, `issues_repo` is set and the repo (and task workspace) is not quarantined, and `[]` otherwise. It never lists `--yes`, `--sum`, `--reviewed` or `--accept-secret`.
