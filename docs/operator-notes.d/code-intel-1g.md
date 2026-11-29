- **The code-intel relay's memory guard (code-intel step 1g, spec §6).** Each backend has a budget (2G by default),
  reserved before it starts: a backend starts only when the agent's use (its client's process tree), each running
  backend's unused budget and the new budget fit under the agent's cap (cap B, else 30 % of RAM). Otherwise the call
  answers `memory cap reached (<used> + <budget> > <cap>): code-intel unavailable, use grep` and nothing starts. With a
  delegated cgroup root that has `cgroup.kill` or `cgroup.freeze`, each backend runs in its own `ci-<n>` under it
  (`memory.max` = budget, `memory.high` = 90 %, no swap), removed when the backend ends. Anywhere else (macOS, no
  delegated memory, no whole-cgroup kill) the mode is soft: no backend starts unless `code_intel.soft_memory_ok` is
  set; then `GOMEMLIMIT` and `NODE_OPTIONS=--max-old-space-size` carry the budget and a backend above it is killed at
  the next 2 s watch, later calls to its worktree saying so. A backend that outgrows its budget within those 2 s, the
  agent near its cap, can still push the agent over. `agentbus code-intel mcp` still starts no backend: the two
  settings come with the launcher step, and the server table waits for the gopls tool mapping.
