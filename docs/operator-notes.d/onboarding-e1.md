- **The architect has the `agent-bus-onboard` skill (onboarding step e1).** `roles.toml` adds it to the architect's
  skills: the flow `agentbus init`'s directive names (interview in at most 3 rounds of busmon asks, BUILD.md
  with a checkable definition of done, `scripts/check.sh`, the v0 draft for your typed yes, the grade and the
  wrap-up), with its templates held to the readers agentbus uses. A running architect picks it up at its next
  launch (`agentbus up`, or a new pop). `init keep` and `init mac` (step d3) and `init grade` (step f) come
  later: until then the skill stops at those steps and tells master.
  `agentbus --project <p> config get <setting>` now prints a per-project setting (the scope threshold) as that
  project's services resolve it: its `[project.<p>]` table, its env file, config.toml, the default; never your
  shell's environment.
