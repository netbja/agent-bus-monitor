- **The dispatcher stops a parking agent** (cleaning-up-agents §4.3, step 5b): while an agent's park
  intent stands (`{p}:park`, written by `ParkIntent`), the dispatcher types no wake line to it and
  escalates nothing; once it is idle, with no turn running and no wake being typed, it re-checks
  (`FencedParkStop`: no request targeted at it accepted, nothing actionable waiting), closes its
  terminal, waits for the process and marks it `parked`; registration and consumer group are kept.
  Something that came in drops the intent and tells the agent once ("park dropped: …"); a failed
  close tells master once and is retried at the next pass. Readers show `parked` only for a stopping
  or parked record; an unreadable record makes that agent alone lost ("unknown: park record"). The
  command that writes the intent, `agentbus park`, follows in its own step.
