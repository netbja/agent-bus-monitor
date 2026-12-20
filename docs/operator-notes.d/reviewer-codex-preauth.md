- **reviewer-codex runs a challenged head's tests without asking (the person's yes, 1797238655356-0).**
  For a review challenge addressed to it, its role (`roles/reviewer-codex.md`) now treats three more
  steps as authorised in advance: its own review worktree at the head, its own disposable test broker
  (`agentbus run --cap --test-broker`) and the test run, all removed afterwards. Every other step still
  asks the person (the read-only `git log`, `git diff` and `git show` of a review never did), and a test still never points at the project's broker. This is the role's text: the
  Codex sandbox or client may still ask you to approve a call it blocks.
