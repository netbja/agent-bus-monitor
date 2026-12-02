- **A reply to agentbus is never an agent's backlog** (escalate-agentbus-noise). A retro, a
  friction signal or a trust reminder is sent from `agentbus` (or `retro`), and its target's reply
  is addressed back to that name. The dispatcher used to treat it as an unregistered agent and escalate
  `agentbus: no snapshot, escalating; N waiting` to master on every new reply. It now never wakes,
  groups or escalates `people`, `agentbus` or `retro` (`bus.SystemTarget`), even when an older
  dispatcher already made a group for one; those replies stay readable in the thread and roll off
  the cmd stream. An `agentbus` group left over from an older dispatcher is ignored.
