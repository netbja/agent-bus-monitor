- **A refused attach names the command that works (attach-agy-prefix, 2026-12-10).** When the prefix is
  not verified for the agent's client (agy and Kimi record no key yet), or is bound by it, the refusal now
  ends on `e.g. agentbus --project <p> attach <agent> --prefix <key>`: the first key the client records
  free, else `ctrl+]`, quoted as a shell reads it (`'ctrl+]'`), so the line pastes as it is. An explicit
  prefix that is not verified still attaches, with its warning line (press it twice to send it to the
  program).
