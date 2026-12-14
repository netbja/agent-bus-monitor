- **security's review work is allowed outright only where the command is exact**
  (security-allow-rules, the person's typed answer). It ran on a manual profile until security-auto, and
  `[roles.security.tool_rules]` allows only these commands, typed exactly: the full suite in the
  review checkout, `agentbus run --cap --test-broker -- go test -C .worktrees/security-review ./...
  -count=1 -timeout 25m`, with and without `AGENTBUS_RELEASE_GATE=1` (a disposable Redis of its own,
  never the project broker); `go vet` there; removing that checkout; and `git status`, `git diff`,
  `git diff --stat`, `git log --oneline -20`, `git rev-parse HEAD`, `git worktree list`. No
  wildcard: a broad read allow filtered by ask rules was bypassed four times in review, so every
  command with a free argument has no allow rule: adding the checkout (it names a commit),
  `git show`, `git log -p`, `git diff-tree`, `git blame`, a focused test, `git fetch`, the redis
  tools and every bus command among them. Such a command prompted in the manual pane; since
  security-auto, Claude Code's auto mode decides it (it may run it, refuse it or ask). The test allow needs an agentbus with `--test-broker` (#950): an older
  one refuses the flag.
