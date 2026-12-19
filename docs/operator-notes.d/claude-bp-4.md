- **How many must approve depends on what a change touches** (claude-bp-4, `review.depth`, default
  `paths`): a risky change (a path on `.agentbus/guardrails`, a protocol, setup, settings, skills or
  delivery file, or one whose paths could not be read) needs two approvals, one of them foureyes; a
  docs-only or a normal change needs one, and is refused while another reviewer's latest verdict is a reject.
  `agentbus deliver` and the merge queue apply the same rule;
  `agentbus review class` prints a branch's class and whom to challenge. `review.depth = off` keeps two
  everywhere, and under `paths` `delivery.single_approval = small` is ignored (`agentbus doctor` says so).
  `agentbus doctor setup` now also proposes `REVIEW.md`, which reviewers read at the base.
