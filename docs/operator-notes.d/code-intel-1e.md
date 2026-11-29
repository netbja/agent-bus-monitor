- **The code-intel relay's rename rule and its record (code-intel step 1e).** `rename` applies only in the agent's own
  task worktree: the worktree's branch, read at the call, must be the work branch of a request the agent holds
  (accepted or in review: `agentbus request accept <task> --branch <b>` or `agentbus request branch <task> <b>`), and no
  other agent's open request may name it. Otherwise the call answers `rename refused: <worktree> is not one of your task
  worktrees`, and a board that cannot be read refuses too. The relay records its state in `{p}:helpers`, field
  `<agent>`: `on` at start, `refused` with the reason when the launch is not verified, `off` when its client ends, each
  with Redis's time. A failed write is said on its stderr and never stops the relay. Agent users may write the key.
