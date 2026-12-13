- **A gone agent's untied queue is drained, not escalated** (stale-queue-drain §3): when its pane is
  gone with its process ended, or it is not registered and not retired, and nothing ties the queue
  (a person's entry, an open ask, request, task, gate or mission, a swap intent, a terminal named for
  it, an entry newer than the judged one or younger than the escalation threshold), the dispatcher
  acks it and tells the escalation target "drained N message(s) for <agent> …: <ids>". Nothing is
  deleted: `agentbus thread <id>` shows each; to have them delivered again, move the group back by hand
  (`XGROUP SETID {p}:cmd <agent> <id before the first>`). Any tie escalates as before.
