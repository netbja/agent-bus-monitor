# REVIEW.md: how changes to acme-shop are reviewed

Written by `agentbus doctor setup`. Reviewers read this file at the base branch, never at the head
under review: a change that edits it is judged by the base's rules. It is a guardrail path, so a
change to it needs the person's typed word `guardrail` to merge.

## What a review looks for

- Data loss: a write that drops, overwrites or corrupts what was there.
- Security: a secret exposed, a check bypassed, an input trusted that should not be.
- User-visible breakage: a command, page or output that stops working or changes unannounced.

## Risky paths

A change to one of these needs two approvals, one of them foureyes (`agentbus review class`):

- `.agentbus/**`
- `REVIEW.md`

## Skip

- Lockfiles: `go.sum`, `package-lock.json`, `yarn.lock`, `pnpm-lock.yaml`, `Cargo.lock`, `poetry.lock`, `uv.lock`, `Gemfile.lock`, `composer.lock`.
- Generated code: a file whose header says it is generated (`Code generated ... DO NOT EDIT.`).
- Vendored code:
  - `vendor/**`

## Rules for every finding

- Every finding cites `file:line`.
- Say when a bug is a pattern, and name its other sites.
- At most 5 nits.
- A removed or skipped test is a failure, unless the spec says so.

## Areas (draft: from the README's headings)

- Install
- Checkout

## Recent changes (draft: the base's last merged changes)

- cart: keep the coupon on reload (#41)
- checkout copy (#40)

## Lessons

Each accepted retro lesson adds one line here, through a guardrail change.
