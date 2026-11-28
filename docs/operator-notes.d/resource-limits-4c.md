- **`agentbus run --cap` inside an agent's cap B (resource-limits step 4c, spec §6, §12.7).** In an agent's scope
  (or, later, its `holder/agents/<…>` cgroup), the command is born in its own `cmd-<pid>` cgroup beside the
  `client` leaf: `memory.max` from `--mem` (bytes), `memory.swap.max` 0, `cpu.max` from `--cpu`, no `RLIMIT_AS`.
  An OOM kill there is exact: exit 137 with `killed at memory cap <mem>`. What is left in it is killed and the
  cgroup removed on exit. An agent's scope is never escaped with `systemd-run` (before this step, a run inside a
  4b-2 scope took the user-manager row and left caps A and B). A cgroup that cannot be made falls back to
  `RLIMIT_AS`, said on stderr; a soft root changes nothing.
