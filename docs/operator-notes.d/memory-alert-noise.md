- **Memory notices are about the holder unit, not an agent** (memory-alert-noise): an agent over its
  share of the unit's cap is only busmon's amber `mem` cell, since the share is no kernel limit.
  Master is told, wake=no, once per episode when the unit's total use reaches `limits.warn_at` of
  the unit's cap, naming its largest agent. Master is woken only when the unit stays at 90 % of its
  cap for 2 minutes. An episode ends after 5 minutes 10 points below its threshold, and none
  repeats within 30 minutes, so a capped test run no longer re-alerts on every pass. The dispatcher
  removes the old per-agent `memory:<agent>` marks it finds. `holder-memory` health is unchanged.
