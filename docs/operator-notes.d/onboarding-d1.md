- **`agentbus init status` reads an onboarding (onboarding step d1).** Read only, anyone may run it: the phase,
  mode, cycle and topics from `docs/onboarding/state.json` on branch `onboard/<project>` (local, else origin's
  copy as last fetched, never fetched for you), what waits for whom (the person's open onboarding asks, a draft
  awaiting the typed yes or approved for master to load, the plan's progress, the grade), and every place
  `state.json` disagrees with the live facts, the live one named the truth. `--json` prints the same facts,
  `--build` prints `BUILD.md` in full (the draft record's, what the yes binds, else the branch's). Exit 0 with
  an onboarding, 1 with none, 2 on a read error; a `state.json` of a later version is refused with "upgrade
  agentbus". `agentbus init` itself comes in step d2.
