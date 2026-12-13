- **busmon's card drawer says enough that `v` is not needed** (busmon-kanban PR2): `enter` on a
  Board card opens at most ten lines. The rule shows the card's age. Under it come, in order:
  what the card needs from you (an ask's open question, or a waiting agent's words); its last
  message in full (its thread's newest entry, else the waiting agent's report); its linked PRs
  (number, title, CI, approvals); and its plan's done and remaining (over the task's group, else
  the whole plan, with the next task). A message longer than the drawer ends with
  "… N more lines: v reads it". Older thread entries no longer show in the drawer; `v` still opens
  the full page.
