- **Acceptance tests before code** (claude-bp item 3): a spec with new behaviour carries an `## Acceptance
  tests` section, and the architect writes them first under `tests/acceptance/` on the spec's branch,
  reviewed by one reviewer with the spec; master sends the coder's request only once they are on the base,
  the plan task's `check` naming them. A coder's PR touching `tests/acceptance/` is a guardrail change
  (the line is in doctor setup's `.agentbus/guardrails`, not in the floor). An onboarded project's "How to
  verify" block names the acceptance runner, so `scripts/check.sh` runs them. A small task needs none.
