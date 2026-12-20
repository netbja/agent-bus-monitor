- **The check gate (claude-bp item 1).** A role with `check_gate` (default: `coder`, `coder2`) runs
  `agentbus roles turn stop` as its Claude Code Stop hook: the base's `scripts/check.sh`, at the
  base tip the dispatcher recorded (never the worktree's `origin/<base>`), runs on the worktree
  under `check.timeout` (8m); a failure keeps the agent going (exit 2), at most `check.max_tries`
  (3) times an episode, then the stop goes through and master gets one report. With no recorded or
  fetchable tip nothing runs (`unverified`, never a pass). `request done` and `report --done` from a
  gated role need `--commit <sha>` where the last `agentbus check` passed on a clean tree, or
  `--no-code "<why>"`. Every record is the agent's own (`{p}:checks`): a guard against mistakes, not a
  barrier; the proof is the base's check.sh run again at the merge (CI). `agentbus doctor hooks`
  lists what is missing; `agentbus doctor setup --write` renders `scripts/check.sh` from BUILD.md's
  How to verify block and proposes the CI job, on `setup/guardrails`, never overwriting, never
  pushing.
