- **A role that does not deliver is denied a direct push to the base and main, where its client can express it (guardrail-push-deny).**
  Every role without `delivers = true` (all but master and docs, which deliver and promote) gets, at each
  launch, denies of `git push` to the project's delivery base and to `main`, never committed: Claude Code in
  its `--settings` (`Bash(git push * dev)`, `* dev *`, `*:dev`, `*:refs/heads/dev`, `* +dev`, `* +refs/heads/dev`, `--all`, `--mirror`),
  grok as `--deny` flags in the same form (held even under `bypassPermissions`), agy as exact prefixes in its
  session file (each remote of the launch folder, no flag, `-u`, `--set-upstream`, `-f`, `--force`,
  `--force-with-lease`; the branch, `HEAD:<branch>`, `+<branch>`, `+HEAD:<branch>`, `<branch>:<branch>`). A feature branch push is not denied here; the push lock refuses it (push-lock).
  **Not covered: codex and kimi-cli.** Their deny rules live only in the person's own config (every session
  of that client on the host) or in a trusted project's folder, never in one session; the launch prints
  `note: a push to … is not denied for codex` and adds no deny; codex's line is not printed when the push lock
  holds (push-lock). **The limits:** agentbus enforces these
  rules only inside the client's session, not on the forge; a rule matches command text, so `git -C <dir>
  push`, an env prefix, a full path to git, `sh -c`, an alias or a bare `git push` on a branch that tracks
  the base pass. agy cannot name a flag after the branch or a `refs/heads/` target. For a plain push these
  denies are the barrier: the forge's branch protection here refuses only a force-push or a deletion
  (the person's correction, 2026-12-20), unless the person sets it to require a pull request, which
  `agentbus doctor setup` prints the steps for; the codex/kimi note says nothing in the session stops it. `agentbus deliver` and promotion push from agentbus itself, not through the client, and only
  master and docs run them: unaffected.
