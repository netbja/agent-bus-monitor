- **An escalation ends with a `resolved` cmd from the dispatcher** (wake=no, to the escalation target,
  `ref` = the escalation's id): on rule 1's clear, the agent's progress, an identity change, a re-arm,
  and its own pop end's forget; busmon's Now then stops showing it. A new message alone ends nothing
  (the wake record carries `esc_id`). Master's own `retire --forget` sends none, so an escalation of an
  agent retired by hand stays shown until it trims (stale-queue-drain §2).
