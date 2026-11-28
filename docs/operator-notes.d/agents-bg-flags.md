- **busmon's Agents row: background work is a flag, the message stands alone (agents-bg-flags).** The work an agent
  runs in the background is the last flag, in a slot of its own that keeps its place whatever flags come before it:
  `bg3` when its Claude Code hooks counted three tasks, `bg?` when the count is unknown (work it declared with
  `agentbus background`, processes the dispatcher saw, or a failed read), `◷` after it or alone for a scheduled
  wakeup. It is dim, and amber once the oldest work is older than `display.bg_warn_after` (30m by default, 0 keeps it
  dim; read at busmon's start). The message column shows the agent's last message alone. Each task, its kind, status
  and age, stays on the agent's page (Background); no task's command is stored, by design. On a wide row too narrow
  for mem and cpu, the ctx column shows the fill's percent without its bar, to make room for the slot.
