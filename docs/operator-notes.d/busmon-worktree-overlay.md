- **busmon's worktree overlay (`F`) is read-only** (busmon-worktree-overlay, the person's directive
  1796543708190-0; `f` stays the filter): on a Board card, or on a task's, request's or plan task's
  page, it opens a modal like About with the task's worktree. The worktree is the one holding the
  branch the board records, else `.worktrees/<task>`. It shows the path, the branch, ahead and
  behind `origin/<delivery base>`, and the files changed since the fork point, committed or not,
  untracked ones too. Enter shows one file's diff (an untracked file shows none), Esc goes back,
  then closes. Health (F5) gains a `worktrees` line: how many linked worktrees, their disk use, and
  the orphans whose branch no open board entry holds (detached ones included; `.release` never).
  The git reads (`worktree_git.go`, the worktree list included) run with no `GIT_*` variable, no
  prompt, no optional lock and no lazy fetch (`GIT_NO_LAZY_FETCH=1`: a promisor remote would run the
  repository's `core.sshCommand`, security S1), with `core.fsmonitor` off, `core.hooksPath=/dev/null`,
  `protocol.allow=never`, `--no-ext-diff --no-textconv`, submodules ignored, and every filter
  driver the repository's config defines made inert through `GIT_CONFIG_COUNT`. No program the
  repository names ever runs. Paths and diff lines are drawn through `Preview`/`DetailText`. A read
  that fails says why, never "clean".
