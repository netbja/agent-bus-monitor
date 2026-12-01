- **`agentbus roles codex-allows` lists the broad allows in your Codex `default.rules`**
  (`$CODEX_HOME/rules/`, `~/.codex` by default; codex-auto-approve Q2): saved "don't ask again"
  answers that cover `agentbus deliver`/`promote`/`merge-queue`, `git push`/`merge`/`add`/`commit`,
  any `redis-cli`, `docker compose exec` or `ssh`, which every Codex session, reviewer-codex's
  included, runs outside its sandbox with no prompt. `--prune` is yours: refused for an agent and
  outside a terminal, it prints the exact diff, writes `default.rules.bak-<UTC time>` (0600) and
  removes them only on a typed `yes`. agentbus edits that file nowhere else.
