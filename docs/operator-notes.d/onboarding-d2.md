- **`agentbus init` starts an onboarding (onboarding step d2).** The person's command, refused from an agent (its
  environment and its process tree), like `init --resume`, `init --replace` and `init wrap-up`. It needs the
  project set up (keys on the broker, `master` and `architect` in the roles manifest), proceeds with a plan
  loaded (it prints the plan and names it in the directive), and refuses while an onboarding (branch
  `onboard/<project>`, locally or on origin, read with `git ls-remote`, never a prompt: in a session of its own with no controlling terminal, your ssh command with `-o BatchMode=yes` first, no askpass; an unreadable origin, an ssh command that is not plain `ssh` (a wrapper, shell syntax) or `GIT_SSH` alone is a warning and skips it) or a
  draft exists: `--resume` continues it, `--replace` drops the draft and restarts the interview (asked on a
  terminal, the flag is the confirmation without one; `init` itself writes no draft key). A `wrapped`
  onboarding starts its next cycle, named `, cycle <n>` in the directive. The mode is `existing` when the base
  holds a file other than `README*`, `LICENSE*`, `.gitignore`, `.gitattributes` at its root (`--existing`
  forces it). It starts the architect as `agentbus pop` does when no live terminal runs it, then sends it one
  `human=yes` directive (never `typed=yes`: agentbus composed it). `init wrap-up` re-sends the wrap-up after an
  approve as the newest verdict on `grade:<project>-<loaded plan>`, the onboarding at `v0`, `graded` or `wrapped`.
  A holder that does not answer leaves whether the architect runs unknown: refused, nothing sent. The setting
  `onboarding.scope_min_tasks` (10) is the size above which the architect asks a scope round before the draft;
  the architect's `agent-bus-onboard` skill reads it, the project's own value first
  (`agentbus --project <p> config get onboarding.scope_min_tasks`).
