- **A request nobody can accept can still be closed.** A tracked request whose body cmd retention
  removed and the history archive does not hold (`availability: missing`), or that expired before anyone accepted it, refuses `accept`,
  and `done` needed an accept, so it stayed open forever (concierge-memory-opinion, 98 h). Its
  target, or its sender (usually master), now closes it with `agentbus request done <task> <why>`,
  unaccepted. The board entry records `closed_unaccepted` (`body missing` or `expired`), and the
  reply goes to the other side. A request whose body is there, in the stream or in the archive, still needs an accept (an archive
  that cannot be read refuses the close: run it again), and the sender never completes one its target accepted. The accept refusal names the command.
