## What and why

<!-- What the change does and the problem it solves. Link the issue. -->

## Checks

- [ ] `just check-fast` passes (`just check` if you touched compose files or `vm/`)
- [ ] A change in behavior has a test, and a new parser of session bytes has a fuzz target
- [ ] A design decision is recorded in DECISIONS.md, and docs and the README match the new behavior
- [ ] A user-visible change has an entry under Unreleased in CHANGELOG.md
- [ ] Commits follow Conventional Commits
- [ ] The change does not weaken the sandbox boundary, or says exactly how and why it does
